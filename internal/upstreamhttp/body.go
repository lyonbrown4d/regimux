package upstreamhttp

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/lyonbrown4d/regimux/internal/spool"
)

var (
	ErrBodyTooLarge = errors.New("upstream response body exceeds limit")
	ErrInvalidLimit = errors.New("upstream response body limit must be positive")
)

func ReadAllLimited(reader io.Reader, limit int64) ([]byte, error) {
	if reader == nil {
		return nil, errors.New("upstream response body is nil")
	}
	if limit <= 0 {
		return nil, fmt.Errorf("%w: %d", ErrInvalidLimit, limit)
	}

	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read upstream response body: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%w: %d bytes", ErrBodyTooLarge, limit)
	}
	return body, nil
}

// MaterializeBody preserves an upstream 401 when its error body cannot be read.
// The caller still owns the upstream body and must close it.
func (r *Response) MaterializeBody(body io.ReadCloser, pattern string) (io.ReadCloser, error) {
	materialized, err := spool.MaterializeReadCloser(body, pattern)
	if err == nil {
		return materialized, nil
	}
	if r.Status != http.StatusUnauthorized {
		return nil, fmt.Errorf("spool upstream response: %w", err)
	}

	r.Headers.Del("Content-Length")
	r.Headers.Del("Content-Encoding")
	r.Headers.Del("Content-Range")
	return http.NoBody, nil
}
