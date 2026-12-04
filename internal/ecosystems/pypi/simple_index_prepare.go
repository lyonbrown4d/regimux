package pypi

import (
	"bytes"
	"errors"
	"net/http"

	"github.com/lyonbrown4d/regimux/internal/upstreamhttp"
)

const pypiSimpleIndexMaxBytes int64 = 32 << 20

func (s *Service) prepareFetched(req Request, requestRoute Route, fetched *upstreamFetch) (*upstreamFetch, error) {
	if fetched == nil || fetched.body == nil || requestRoute.Kind != RouteSimple {
		return fetched, nil
	}
	body, err := upstreamhttp.ReadAllLimited(fetched.body, pypiSimpleIndexMaxBytes)
	if err != nil {
		closeReadCloser(fetched.body, s.logger, "close oversized pypi upstream index")
		return nil, wrapError(err, "read pypi upstream body")
	}
	closeReadCloser(fetched.body, s.logger, "close pypi upstream body")

	publicURL := requestPublicURL(s.publicURL, req.PublicURL)
	rewritten, err := rewriteSimpleIndexLinksLimited(
		body,
		requestRoute.Alias,
		fetched.requestURL,
		publicURL,
		pypiSimpleIndexMaxBytes,
	)
	if err != nil {
		return nil, err
	}
	headers := fetched.headers.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	headers.Set("X-Regimux-Metadata-Format", simpleIndexFormatForPublicURL(publicURL))
	payload := rewritten
	if bytes.Equal(body, rewritten) {
		payload = body
	} else {
		headers.Del("Content-Length")
	}
	if int64(len(payload)) > pypiSimpleIndexMaxBytes {
		return nil, errors.New("rewritten pypi simple index exceeds body limit")
	}
	materialized, err := materializeSimpleIndexBody(payload)
	if err != nil {
		return nil, wrapError(err, "spool rewritten pypi simple index")
	}
	return &upstreamFetch{
		status:     fetched.status,
		headers:    headers,
		body:       materialized,
		requestURL: fetched.requestURL,
	}, nil
}
