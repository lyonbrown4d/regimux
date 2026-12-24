package upstream

import (
	"context"
	"net/http"
	"time"

	"github.com/lyonbrown4d/regimux/pkg/distribution"
	"resty.dev/v3"
)

type requestOption func(*resty.Request)

type requestSpec struct {
	operation string
	method    string
	endpoint  string
	scope     string
	options   []requestOption
}

type requestAttempt struct {
	runtime upstreamRuntime
	spec    requestSpec
	state   requestAttemptState
	number  int
	total   int
}

func (c *Client) do(
	ctx context.Context,
	runtime upstreamRuntime,
	spec requestSpec,
) (upstreamResponse, error) {
	resp, err := c.execute(ctx, runtime, spec)
	if err != nil {
		return upstreamResponse{}, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return c.doBearerChallenge(ctx, runtime, spec, resp)
	}
	if resp.StatusCode == http.StatusForbidden {
		forbiddenEvidence, evidenceErr := c.publicMirrorForbidden(ctx, runtime, runtime, spec, resp)
		if evidenceErr != nil {
			return upstreamResponse{}, evidenceErr
		}
		if forbiddenEvidence != "" {
			return upstreamResponse{}, withPublicMirrorForbidden(spec.operation, forbiddenEvidence)
		}
	}
	return resp, nil
}

func (c *Client) doBearerChallenge(
	ctx context.Context,
	runtime upstreamRuntime,
	spec requestSpec,
	resp upstreamResponse,
) (upstreamResponse, error) {
	challenge := parseBearerChallenge(resp.Header.Get(distribution.HeaderWWWAuthenticate))
	if challenge.Realm == "" {
		return resp, nil
	}
	if drainErr := drainAndClose(resp.Body); drainErr != nil {
		return upstreamResponse{}, drainErr
	}

	token, err := c.fetchToken(ctx, runtime, challenge, spec.scope)
	if err != nil {
		return upstreamResponse{}, err
	}
	retryRuntime := runtime
	retryRuntime.config.Auth = AuthConfig{Type: distribution.AuthSchemeBearer, Token: token}
	retryResp, err := c.execute(ctx, retryRuntime, spec)
	if err != nil {
		return upstreamResponse{}, err
	}
	return c.handleBearerRetry(ctx, runtime, retryRuntime, spec, retryResp)
}

func (c *Client) handleBearerRetry(
	ctx context.Context,
	configuredRuntime upstreamRuntime,
	retryRuntime upstreamRuntime,
	spec requestSpec,
	retryResp upstreamResponse,
) (upstreamResponse, error) {
	if retryResp.StatusCode == http.StatusForbidden {
		forbiddenEvidence, evidenceErr := c.publicMirrorForbidden(ctx, configuredRuntime, retryRuntime, spec, retryResp)
		if evidenceErr != nil {
			return upstreamResponse{}, evidenceErr
		}
		if forbiddenEvidence != "" {
			return upstreamResponse{}, withPublicMirrorForbidden(spec.operation, forbiddenEvidence)
		}
	}
	if retryResp.StatusCode == http.StatusUnauthorized || retryResp.StatusCode == http.StatusForbidden {
		return upstreamResponse{}, closeBodyWithError(
			retryResp.Body,
			withAuthenticatedUpstreamStatus(retryResp.StatusCode, spec.operation),
		)
	}
	return retryResp, nil
}

func (c *Client) publicMirrorForbidden(
	ctx context.Context,
	configuredRuntime upstreamRuntime,
	requestRuntime upstreamRuntime,
	spec requestSpec,
	resp upstreamResponse,
) (string, error) {
	if resp.StatusCode != http.StatusForbidden || !isPublicAnonymousMirror(configuredRuntime) {
		return "", nil
	}
	return c.confirmPublicMirrorForbidden(ctx, requestRuntime, spec, resp)
}

func (c *Client) execute(
	ctx context.Context,
	runtime upstreamRuntime,
	spec requestSpec,
) (upstreamResponse, error) {
	if runtime.client == nil {
		return upstreamResponse{}, newError("upstream http client is not configured")
	}
	attempt := requestAttempt{
		runtime: runtime,
		spec:    spec,
		state:   requestAttemptState{startedAt: time.Now(), size: -1},
		total:   maxUpstreamAttempts(runtime.config.HTTP.Retry),
	}
	var response upstreamResponse
	var err error
	if attempt.total == 1 || ctx == nil {
		response, err = c.executeAttempt(ctx, &attempt)
	} else {
		response, err = c.executeWithRetry(ctx, &attempt)
	}
	c.publishAttempt(ctx, attempt, err)
	return response, err
}

type requestAttemptState struct {
	startedAt time.Time
	status    int
	size      int64
}

func (c *Client) executeAttempt(
	ctx context.Context,
	attempt *requestAttempt,
) (upstreamResponse, error) {
	attempt.number++
	resp, err := c.executeOnce(ctx, *attempt)
	attempt.state.status = resp.StatusCode
	attempt.state.size = contentLength(resp.Header)
	return resp, err
}

func (c *Client) publishAttempt(
	ctx context.Context,
	attempt requestAttempt,
	err error,
) {
	c.publishUpstreamRequest(
		ctx,
		attempt,
		time.Since(attempt.state.startedAt),
		err,
	)
}

func (c *Client) executeOnce(
	ctx context.Context,
	attempt requestAttempt,
) (upstreamResponse, error) {
	req := attempt.runtime.client.R().SetResponseDoNotParse(true)
	prepareRequest(req, attempt.runtime.config)
	for _, option := range attempt.spec.options {
		if option != nil {
			option(req)
		}
	}
	resp, err := attempt.runtime.client.Execute(
		ctx,
		req,
		attempt.spec.method,
		attempt.spec.endpoint,
	)
	if err != nil {
		return upstreamResponse{}, wrapError(
			err,
			"execute upstream request %s %s",
			attempt.spec.method,
			attempt.spec.endpoint,
		)
	}
	return rawUpstreamResponse(resp)
}
