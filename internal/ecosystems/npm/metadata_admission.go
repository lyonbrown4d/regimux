package npm

import (
	"context"
	"errors"
)

func (s *Service) prepareAdmittedMetadata(
	ctx context.Context, req Request, requestRoute route, fetched *upstreamFetch,
) (*upstreamFetch, error) {
	if ctx == nil {
		closeReadCloser(fetched.body, s.logger, "close npm metadata before admission")
		return nil, errors.New("npm metadata admission context is nil")
	}
	if err := s.metadataGate.Acquire(ctx, 1); err != nil {
		closeReadCloser(fetched.body, s.logger, "close npm metadata after admission cancellation")
		return nil, wrapError(err, "admit npm metadata transformation")
	}
	defer s.metadataGate.Release(1)
	return s.prepareFetched(req, requestRoute, fetched)
}
