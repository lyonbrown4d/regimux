package object

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"golang.org/x/sync/errgroup"
)

const s3AbortTimeout = 30 * time.Second

type multipartUpload struct {
	store    *S3Store
	ctx      context.Context
	group    *errgroup.Group
	groupCtx context.Context
	key      string
	uploadID string
	size     int64
	parts    []types.CompletedPart
}

func (s *S3Store) uploadMultipart(
	ctx context.Context,
	key string,
	source io.ReaderAt,
	size int64,
	opts PutOptions,
) (result *s3UploadResult, resultErr error) {
	upload, err := s.startMultipart(ctx, key, size, opts)
	if err != nil {
		return nil, err
	}
	defer func() {
		if result == nil {
			abortErr := upload.abort(ctx)
			if abortErr != nil {
				resultErr = errors.Join(resultErr, abortErr)
			}
		}
	}()

	if uploadErr := upload.uploadParts(source); uploadErr != nil {
		return nil, uploadErr
	}

	return upload.complete()
}

func (s *S3Store) startMultipart(
	ctx context.Context,
	key string,
	size int64,
	opts PutOptions,
) (*multipartUpload, error) {
	partCount := (size-1)/s.partSize + 1
	if partCount > maxS3UploadParts {
		return nil, fmt.Errorf("S3 multipart upload exceeds %d parts", maxS3UploadParts)
	}
	input := &s3.CreateMultipartUploadInput{
		Bucket:   aws.String(s.bucket),
		Key:      aws.String(key),
		Metadata: maps.Clone(opts.Metadata),
	}
	if opts.ContentType != "" {
		input.ContentType = aws.String(opts.ContentType)
	}

	output, err := s.client.CreateMultipartUpload(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("create S3 multipart upload: %w", err)
	}

	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(s.uploadConcurrency)

	return &multipartUpload{
		store:    s,
		ctx:      ctx,
		group:    group,
		groupCtx: groupCtx,
		key:      key,
		uploadID: aws.ToString(output.UploadId),
		size:     size,
		parts:    make([]types.CompletedPart, partCount),
	}, nil
}

func (u *multipartUpload) uploadParts(source io.ReaderAt) error {
	readErr := u.submitParts(source)
	waitErr := u.wait()

	return errors.Join(readErr, waitErr)
}

func (u *multipartUpload) submitParts(source io.ReaderAt) error {
	for number := int32(1); int(number) <= len(u.parts); number++ {
		if err := u.groupCtx.Err(); err != nil {
			return fmt.Errorf("upload S3 parts: %w", err)
		}
		offset := int64(number-1) * u.store.partSize
		size := min(u.store.partSize, u.size-offset)
		u.submitPart(number, io.NewSectionReader(source, offset, size), size)
	}
	return nil
}

func (u *multipartUpload) submitPart(number int32, body io.Reader, size int64) {
	u.group.Go(func() error {
		// The worker slot may have become available after its context was canceled.
		if err := u.groupCtx.Err(); err != nil {
			return fmt.Errorf("upload S3 part %d: %w", number, err)
		}

		output, err := u.store.client.UploadPart(u.groupCtx, &s3.UploadPartInput{
			Body:          body,
			ContentLength: aws.Int64(size),
			Bucket:        aws.String(u.store.bucket),
			Key:           aws.String(u.key),
			PartNumber:    aws.Int32(number),
			UploadId:      aws.String(u.uploadID),
		})
		if err != nil {
			return fmt.Errorf("upload S3 part %d: %w", number, err)
		}

		// Each worker owns one slot, so receipts are already ordered after Wait.
		u.parts[number-1] = types.CompletedPart{
			ETag:       output.ETag,
			PartNumber: aws.Int32(number),
		}

		return nil
	})
}

func (u *multipartUpload) wait() error {
	if err := u.group.Wait(); err != nil {
		return fmt.Errorf("wait for S3 multipart upload: %w", err)
	}

	return nil
}

func (u *multipartUpload) complete() (*s3UploadResult, error) {
	output, err := u.store.client.CompleteMultipartUpload(
		u.ctx,
		&s3.CompleteMultipartUploadInput{
			Bucket:   aws.String(u.store.bucket),
			Key:      aws.String(u.key),
			UploadId: aws.String(u.uploadID),
			MultipartUpload: &types.CompletedMultipartUpload{
				Parts: u.parts,
			},
		},
	)
	if err != nil {
		return nil, fmt.Errorf("complete S3 multipart upload: %w", err)
	}

	return &s3UploadResult{
		etag: aws.ToString(output.ETag),
		size: u.size,
	}, nil
}

func (u *multipartUpload) abort(ctx context.Context) error {
	abortCtx, cancel := context.WithTimeout(
		context.WithoutCancel(ctx),
		s3AbortTimeout,
	)
	defer cancel()

	_, err := u.store.client.AbortMultipartUpload(
		abortCtx,
		&s3.AbortMultipartUploadInput{
			Bucket:   aws.String(u.store.bucket),
			Key:      aws.String(u.key),
			UploadId: aws.String(u.uploadID),
		},
	)
	if err != nil {
		return fmt.Errorf("abort S3 multipart upload: %w", err)
	}

	return nil
}
