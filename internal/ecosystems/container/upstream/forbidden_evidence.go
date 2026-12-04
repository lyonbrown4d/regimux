package upstream

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lyonbrown4d/regimux/internal/upstreamhttp"
)

const (
	maxForbiddenEvidenceBytes = 32 << 10
	forbiddenEvidenceTimeout  = time.Second
)

func isPublicAnonymousMirror(runtime upstreamRuntime) bool {
	return runtime.isMirror &&
		normalizeMirrorForbiddenPolicy(runtime.config.MirrorForbiddenPolicy) == mirrorForbiddenPolicyPublic &&
		!isAuthenticated(runtime.config.Auth)
}

// confirmPublicMirrorForbidden reads bounded evidence for GET responses. HEAD
// responses have no body, so it issues a GET to the same endpoint with the
// same endpoint-scoped credentials before treating the 403 as mirror coverage.
func (c *Client) confirmPublicMirrorForbidden(
	ctx context.Context,
	runtime upstreamRuntime,
	spec requestSpec,
	resp upstreamResponse,
) (string, error) {
	evidenceCtx, cancel := context.WithTimeout(ctx, forbiddenEvidenceTimeout)
	defer cancel()

	if resp.Body != nil {
		body, readErr := readBoundedBody(evidenceCtx, resp.Body)
		if readErr != nil {
			return "", requestContextError(ctx)
		}
		if spec.method != http.MethodHead {
			return publicMirrorForbiddenReason(body), nil
		}
	}

	confirmSpec := spec
	confirmSpec.method = http.MethodGet
	confirmed, err := c.execute(evidenceCtx, runtime, confirmSpec)
	if err != nil {
		return "", requestContextError(ctx)
	}
	if confirmed.StatusCode != http.StatusForbidden {
		if closeErr := closeBody(confirmed.Body); closeErr != nil {
			return "", wrapError(closeErr, "close public mirror evidence response")
		}
		return "", nil
	}
	body, err := readBoundedBody(evidenceCtx, confirmed.Body)
	if err != nil {
		return "", requestContextError(ctx)
	}
	return publicMirrorForbiddenReason(body), nil
}

func requestContextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return wrapError(err, "confirm public mirror forbidden response")
	}
	return nil
}

func readBoundedBody(ctx context.Context, body io.ReadCloser) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	closeResult := make(chan error, 1)
	stopClose := context.AfterFunc(ctx, func() { closeResult <- closeBody(body) })
	data, err := upstreamhttp.ReadAllLimited(body, maxForbiddenEvidenceBytes)
	var closeErr error
	if stopClose() {
		closeErr = closeBody(body)
	} else {
		closeErr = <-closeResult
	}
	if err != nil {
		return nil, wrapError(err, "read public mirror forbidden evidence")
	}
	if closeErr != nil {
		return nil, wrapError(closeErr, "close public mirror forbidden evidence body")
	}
	return data, nil
}

func publicMirrorForbiddenReason(body []byte) string {
	if len(body) == 0 || len(body) > maxForbiddenEvidenceBytes {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(string(body)), "only support mainland China") {
		return "provider reports mainland China restriction"
	}
	if isAllowlistForbiddenBody(body) {
		return "allowlist denial"
	}
	return ""
}

func isAllowlistForbiddenBody(body []byte) bool {
	var payload struct {
		Errors []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &payload) == nil {
		for _, item := range payload.Errors {
			message := strings.ToLower(item.Message)
			if strings.EqualFold(item.Code, "DENIED") && strings.Contains(message, "allowlist") {
				return true
			}
		}
	}
	text := strings.ToLower(string(body))
	if strings.Contains(text, "allowlist") && strings.Contains(text, "denied") {
		return true
	}
	return false
}
