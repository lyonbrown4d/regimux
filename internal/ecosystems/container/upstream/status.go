package upstream

import (
	"errors"
	"net/http"

	"github.com/lyonbrown4d/regimux/pkg/distribution"
)

type upstreamHTTPStatusError struct {
	status int
	err    error
}

type authenticatedUpstreamStatusError struct {
	err error
}

type publicMirrorForbiddenError struct {
	err    error
	reason string
}

func (e *publicMirrorForbiddenError) Error() string {
	if e == nil || e.err == nil {
		return "public mirror denied the repository based on provider coverage evidence"
	}
	return e.err.Error() + ": " + e.reason
}

func (e *publicMirrorForbiddenError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

func (e *authenticatedUpstreamStatusError) Error() string {
	if e == nil || e.err == nil {
		return "authenticated upstream returned an unsuccessful status"
	}
	return e.err.Error()
}

func (e *authenticatedUpstreamStatusError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

func (e *upstreamHTTPStatusError) Error() string {
	if e == nil || e.err == nil {
		return "upstream returned an unsuccessful status"
	}
	return e.err.Error()
}

func (e *upstreamHTTPStatusError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

// MapStatus maps an upstream HTTP status to a distribution error.
func MapStatus(status int, kind string) error {
	switch status {
	case http.StatusUnauthorized:
		return withUpstreamStatus(status, distribution.ErrUnauthorized)
	case http.StatusForbidden:
		return withUpstreamStatus(status, distribution.ErrDenied)
	case http.StatusNotFound:
		if kind == operationBlob {
			return withUpstreamStatus(status, distribution.ErrBlobUnknown)
		}
		return withUpstreamStatus(status, distribution.ErrManifestUnknown)
	case http.StatusTooManyRequests:
		return withUpstreamStatus(status, distribution.ErrTooManyRequests)
	default:
		if status >= 500 {
			return withUpstreamStatus(status, distribution.UpstreamStatus(status, kind))
		}
		return withUpstreamStatus(status, distribution.UpstreamStatus(status, kind))
	}
}

func mapStatus(status int, kind string) error {
	return MapStatus(status, kind)
}

func withUpstreamStatus(status int, err error) error {
	return &upstreamHTTPStatusError{status: status, err: err}
}

func withAuthenticatedUpstreamStatus(status int, kind string) error {
	return &authenticatedUpstreamStatusError{
		err: withUpstreamStatus(status, MapStatus(status, kind)),
	}
}

func withPublicMirrorForbidden(kind, reason string) error {
	return &publicMirrorForbiddenError{
		err:    withUpstreamStatus(http.StatusForbidden, MapStatus(http.StatusForbidden, kind)),
		reason: reason,
	}
}

func isPublicMirrorForbidden(err error) bool {
	mirrorErr, ok := errors.AsType[*publicMirrorForbiddenError](err)
	return ok && mirrorErr != nil
}
