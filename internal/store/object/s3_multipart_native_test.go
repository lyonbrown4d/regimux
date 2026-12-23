package object_test

import (
	"bytes"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/lyonbrown4d/regimux/internal/store/object"
	ocidigest "github.com/opencontainers/go-digest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestS3MultipartNativeRequestContract(t *testing.T) {
	t.Setenv("AWS_REQUEST_CHECKSUM_CALCULATION", "when_required")
	const prefix = "tenant/cache+space"
	const contentType = "application/x-regimux-object"
	payload := append(bytes.Repeat([]byte{'a'}, int(testS3PartSize)), bytes.Repeat([]byte{'b'}, 257)...)
	digest := ocidigest.FromBytes(payload).String()
	key := testS3Key(prefix, digest)
	parts := map[string][]byte{"1": payload[:testS3PartSize], "2": payload[testS3PartSize:]}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/bucket/"+key, r.URL.Path)
		checkMultipartChecksumHeaders(t, r.Header)
		query := r.URL.Query()
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusNotFound)
		case http.MethodPost:
			if query.Has("uploads") {
				assert.Equal(t, contentType, r.Header.Get("Content-Type"))
				assert.Equal(t, "multipart-test", r.Header.Get("x-amz-meta-source"))
				writeMultipartTestXML(t, w, "<InitiateMultipartUploadResult><UploadId>test-upload</UploadId></InitiateMultipartUploadResult>")
				return
			}
			assert.Equal(t, "test-upload", query.Get("uploadId"))
			checkMultipartCompletion(t, r.Body)
			writeMultipartTestXML(t, w, "<CompleteMultipartUploadResult><ETag>&#34;completed&#34;</ETag></CompleteMultipartUploadResult>")
		case http.MethodPut:
			assert.Equal(t, "test-upload", query.Get("uploadId"))
			checkMultipartTestPart(t, w, r, parts)
		default:
			t.Errorf("unexpected multipart request %s %s", r.Method, r.URL)
			http.Error(w, "unexpected multipart request", http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	store, err := object.NewS3(t.Context(), object.S3Options{
		Bucket: "bucket", Prefix: prefix, Endpoint: server.URL, ForcePathStyle: true, PartSize: testS3PartSize,
		AccessKeyID: "fixture", SecretAccessKey: "fixture",
	})
	require.NoError(t, err)
	info, err := store.Put(t.Context(), digest, bytes.NewReader(payload), object.PutOptions{
		ContentType: contentType, Metadata: map[string]string{"source": "multipart-test"},
	})
	require.NoError(t, err)
	require.Equal(t, &object.Info{
		Digest: digest, Path: key, Size: int64(len(payload)), ContentType: contentType, ETag: "completed",
	}, info)
}

func checkMultipartChecksumHeaders(t *testing.T, headers http.Header) {
	t.Helper()
	for _, name := range []string{
		"x-amz-checksum-algorithm", "x-amz-sdk-checksum-algorithm", "x-amz-checksum-crc32",
		"x-amz-trailer", "x-amz-mp-object-size",
	} {
		assert.Empty(t, headers.Get(name), name)
	}
}

func checkMultipartTestPart(t *testing.T, w http.ResponseWriter, r *http.Request, parts map[string][]byte) {
	t.Helper()
	number := r.URL.Query().Get("partNumber")
	expected, ok := parts[number]
	if !ok {
		t.Errorf("unexpected part number %q", number)
		http.Error(w, "unexpected part number", http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(r.Body)
	assert.NoError(t, err)
	assert.Equal(t, int64(len(expected)), r.ContentLength)
	assert.True(t, bytes.Equal(expected, body), "part %s body differs from the verified source", number)
	w.Header().Set("ETag", strconv.Quote("part-"+number))
}

func checkMultipartCompletion(t *testing.T, body io.Reader) {
	t.Helper()
	var completion struct {
		Part []struct {
			PartNumber int
			ETag       string
		}
	}
	assert.NoError(t, xml.NewDecoder(body).Decode(&completion))
	if assert.Len(t, completion.Part, 2) {
		for index, part := range completion.Part {
			number := index + 1
			assert.Equal(t, number, part.PartNumber)
			assert.Equal(t, strconv.Quote("part-"+strconv.Itoa(number)), part.ETag)
		}
	}
}

func writeMultipartTestXML(t *testing.T, w http.ResponseWriter, response string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/xml")
	_, err := io.WriteString(w, response)
	assert.NoError(t, err)
}
