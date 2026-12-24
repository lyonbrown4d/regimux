package npm

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/lyonbrown4d/regimux/internal/spool"
	"github.com/lyonbrown4d/regimux/internal/upstreamhttp"
)

const npmMetadataMaxBytes int64 = 64 << 20
const metadataTransformConcurrency = 2

func (s *Service) prepareFetched(req Request, requestRoute route, fetched *upstreamFetch) (*upstreamFetch, error) {
	if fetched == nil || fetched.body == nil {
		return fetched, nil
	}
	if requestRoute.Kind != routeMetadata {
		return fetched, nil
	}
	body, err := upstreamhttp.ReadAllLimited(fetched.body, npmMetadataMaxBytes)
	if err != nil {
		closeReadCloser(fetched.body, s.logger, "close oversized npm metadata body")
		return nil, wrapError(err, "read npm upstream body")
	}
	closeReadCloser(fetched.body, s.logger, "close npm upstream body")

	publicURL := requestPublicURL(s.publicURL, req.ProxyBaseURL)
	materialized, changed, err := materializeMetadata(&metadataRewrite{
		body: body, proxyBase: localBase(publicURL, requestRoute.Alias),
		registryBase: fetched.registryBaseURL, metadataURL: fetched.requestURL,
		budget: npmMetadataMaxBytes, growthBudget: npmMetadataMaxBytes,
	})
	if err != nil {
		return nil, wrapError(err, "rewrite npm metadata")
	}
	headers := fetched.headers.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	headers.Set("X-Regimux-Metadata-Format", metadataFormatForPublicURL(publicURL))
	if changed {
		headers.Del("Content-Length")
	}
	return &upstreamFetch{
		status:     fetched.status,
		headers:    headers,
		body:       materialized,
		requestURL: fetched.requestURL,
	}, nil
}

func materializeMetadata(rewrite *metadataRewrite) (*spool.TempBody, bool, error) {
	tmp, err := spool.NewTempBody("regimux-npm-metadata-*")
	if err != nil {
		return nil, false, fmt.Errorf("create npm metadata spool: %w", err)
	}
	writer := bufio.NewWriter(tmp)
	rewrite.output = writer
	changed, err := rewrite.run()
	if err != nil {
		return nil, false, errors.Join(err, tmp.Close())
	}
	if err := writer.Flush(); err != nil {
		return nil, false, errors.Join(err, tmp.Close())
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, false, errors.Join(err, tmp.Close())
	}
	return tmp, changed, nil
}
