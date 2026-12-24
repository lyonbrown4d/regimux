package pypi

import (
	"context"
	"errors"
	"io"

	"github.com/lyonbrown4d/regimux/internal/upstreamhttp"
)

const metadataTransformConcurrency = 2

func (s *Service) prepareAdmittedIndex(
	ctx context.Context, req Request, requestRoute Route, fetched *upstreamFetch,
) (*upstreamFetch, error) {
	if ctx == nil {
		closeReadCloser(fetched.body, s.logger, "close pypi index before admission")
		return nil, errors.New("pypi metadata admission context is nil")
	}
	if err := s.metadataGate.Acquire(ctx, 1); err != nil {
		closeReadCloser(fetched.body, s.logger, "close pypi index after admission cancellation")
		return nil, wrapError(err, "admit pypi index transformation")
	}
	defer s.metadataGate.Release(1)
	return s.prepareFetched(req, requestRoute, fetched)
}

func (s *Service) withSimpleIndexAdmission(ctx context.Context, body io.Reader, consume func([]byte)) bool {
	if ctx == nil || s.metadataGate.Acquire(ctx, 1) != nil {
		return false
	}
	defer s.metadataGate.Release(1)

	data, err := upstreamhttp.ReadAllLimited(body, pypiSimpleIndexMaxBytes)
	if err != nil {
		return false
	}
	consume(data)
	return true
}
