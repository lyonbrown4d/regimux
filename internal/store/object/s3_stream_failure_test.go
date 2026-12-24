package object_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/lyonbrown4d/regimux/internal/store/object"
	ocidigest "github.com/opencontainers/go-digest"
	"github.com/stretchr/testify/require"
)

func TestS3MultipartCallerCancellationAbortsWithoutStartingQueuedPart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &cancelingS3MultipartClient{
			fakeS3Client: newFakeS3Client(),
			partEntered:  make(chan struct{}),
			t:            t,
		}
		store, err := object.NewS3WithClient(client, object.S3Options{
			Bucket: "cancel", Prefix: "cancel", PartSize: testS3PartSize, UploadConcurrency: 1,
		})
		require.NoError(t, err)

		ctx, cancel := context.WithCancel(context.WithValue(t.Context(), s3AbortContextKey{}, "caller"))
		defer cancel()
		const size = testS3PartSize + 1
		digester := ocidigest.Canonical.Digester()
		source := repeatedS3Bytes{value: 7}
		_, err = io.Copy(digester.Hash(), io.LimitReader(source, size))
		require.NoError(t, err)
		digest := digester.Digest().String()

		result := make(chan error, 1)
		go func() {
			_, err := store.Put(ctx, digest, io.LimitReader(source, size), object.PutOptions{})
			result <- err
		}()
		select {
		case <-client.partEntered:
		case err := <-result:
			t.Fatalf("upload returned before the first part started: %v", err)
		}
		// The first request occupies the only worker while submission waits for a slot.
		synctest.Wait()
		cancel()
		require.ErrorIs(t, <-result, context.Canceled)
		require.EqualValues(t, 1, client.partCalls.Load())
		require.EqualValues(t, 1, client.abortCalls.Load())
		require.Zero(t, client.uploadCount())
		_, found := client.object(testS3Key("cancel", digest))
		require.False(t, found)
	})
}

type s3AbortContextKey struct{}

type cancelingS3MultipartClient struct {
	*fakeS3Client
	partEntered chan struct{}
	partCalls   atomic.Int32
	abortCalls  atomic.Int32
	t           *testing.T
}

func (client *cancelingS3MultipartClient) UploadPart(
	ctx context.Context,
	_ *s3.UploadPartInput,
	_ ...func(*s3.Options),
) (*s3.UploadPartOutput, error) {
	if client.partCalls.Add(1) == 1 {
		close(client.partEntered)
	}
	<-ctx.Done()
	return nil, fmt.Errorf("upload test part: %w", ctx.Err())
}

func (client *cancelingS3MultipartClient) AbortMultipartUpload(
	ctx context.Context,
	input *s3.AbortMultipartUploadInput,
	opts ...func(*s3.Options),
) (*s3.AbortMultipartUploadOutput, error) {
	client.abortCalls.Add(1)
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 30*time.Second {
		client.t.Errorf("abort must have a live deadline within 30 seconds, got %v", deadline)
	}
	if got := ctx.Value(s3AbortContextKey{}); got != "caller" {
		client.t.Errorf("abort context lost caller value: got %v", got)
	}
	return client.fakeS3Client.AbortMultipartUpload(ctx, input, opts...)
}

func TestS3MultipartErrorAbortsAndReleasesSpoolAndAdmission(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	failure := errors.New("synthetic part failure")
	client := &failingMemoryS3Client{fakeS3Client: newFakeS3Client(), failure: failure}
	client.fail.Store(true)
	store, err := object.NewS3WithClient(client, object.S3Options{
		Bucket: "failed-stream", Prefix: "failed", PartSize: 5 << 20, MaxConcurrentUploads: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	const size = 6 << 20
	digester := ocidigest.Canonical.Digester()
	if _, hashErr := io.Copy(digester.Hash(), io.LimitReader(repeatedS3Bytes{value: 7}, size)); hashErr != nil {
		t.Fatal(hashErr)
	}
	digest := digester.Digest().String()
	_, err = store.Put(t.Context(), digest, io.LimitReader(repeatedS3Bytes{value: 7}, size), object.PutOptions{})
	if !errors.Is(err, failure) {
		t.Fatalf("multipart failure = %v, want synthetic part failure", err)
	}
	assertFailedS3StreamClean(t, client.fakeS3Client, tmp, digest)
	client.fail.Store(false)
	if _, err := store.Put(t.Context(), digest, io.LimitReader(repeatedS3Bytes{value: 7}, size), object.PutOptions{}); err != nil {
		t.Fatalf("retry after failed upload: %v", err)
	}
	if err := verifyMemoryS3Object(t.Context(), store, digest, size); err != nil {
		t.Fatal(err)
	}
	assertS3StreamFilesRemoved(t, tmp)
}

func TestS3MultipartReturnsBothPartAndAbortFailures(t *testing.T) {
	source, digest := makeMemoryMultipartSpool(t, testS3PartSize+1)
	partErr := errors.New("synthetic part failure")
	abortErr := errors.New("synthetic abort failure")
	client := &failingMemoryS3Client{
		fakeS3Client: newFakeS3Client(),
		failure:      partErr,
		abortFailure: abortErr,
	}
	client.fail.Store(true)
	store, err := object.NewS3WithClient(client, object.S3Options{
		Bucket: "failed-abort", PartSize: testS3PartSize,
	})
	require.NoError(t, err)

	_, err = store.Put(t.Context(), digest, object.ImmutableFileReader(source), object.PutOptions{})
	require.ErrorIs(t, err, partErr)
	require.ErrorIs(t, err, abortErr)
}

func assertFailedS3StreamClean(t *testing.T, client *fakeS3Client, tmp, digest string) {
	t.Helper()
	if _, found := client.object(testS3Key("failed", digest)); found {
		t.Fatal("failed multipart upload published an object")
	}
	if got := client.uploadCount(); got != 0 {
		t.Fatalf("failed multipart upload retained %d sessions", got)
	}
	assertS3StreamFilesRemoved(t, tmp)
}

func assertS3StreamFilesRemoved(t *testing.T, tmp string) {
	t.Helper()
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("upload retained %d temporary files", len(entries))
	}
}

type failingMemoryS3Client struct {
	*fakeS3Client
	failure      error
	abortFailure error
	fail         atomic.Bool
}

func (client *failingMemoryS3Client) UploadPart(
	ctx context.Context,
	input *s3.UploadPartInput,
	opts ...func(*s3.Options),
) (*s3.UploadPartOutput, error) {
	if client.fail.Load() {
		return nil, fmt.Errorf("write synthetic S3 part: %w", client.failure)
	}
	return client.fakeS3Client.UploadPart(ctx, input, opts...)
}

func (client *failingMemoryS3Client) AbortMultipartUpload(
	ctx context.Context,
	input *s3.AbortMultipartUploadInput,
	opts ...func(*s3.Options),
) (*s3.AbortMultipartUploadOutput, error) {
	if client.abortFailure != nil {
		return nil, fmt.Errorf("abort synthetic S3 upload: %w", client.abortFailure)
	}
	return client.fakeS3Client.AbortMultipartUpload(ctx, input, opts...)
}
