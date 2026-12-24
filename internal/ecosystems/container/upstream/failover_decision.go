package upstream

import (
	"errors"
	"net/http"
	"strings"

	"github.com/lyonbrown4d/regimux/pkg/distribution"
)

func shouldFailover(req failoverRequest, err error) bool {
	if err == nil {
		return false
	}
	mirrorForbiddenErr, isMirrorForbidden := errors.AsType[*publicMirrorForbiddenError](err)
	if isMirrorForbidden && mirrorForbiddenErr != nil {
		return req.allowPublicMirrorForbidden && req.endpointIsMirror && !req.endpointAuthenticated
	}
	statusErr, hasStatus := errors.AsType[*upstreamHTTPStatusError](err)
	authenticatedErr, isAuthenticated := errors.AsType[*authenticatedUpstreamStatusError](err)
	if isAuthenticated && authenticatedErr != nil {
		// Negotiating an anonymous Bearer token does not make the mirror private.
		return hasStatus && statusErr.status == http.StatusUnauthorized && shouldFailoverStatus(req, statusErr.status)
	}

	if hasStatus {
		return shouldFailoverStatus(req, statusErr.status)
	}

	list := distribution.FromError(err)
	if list == nil {
		return isTransientTransportError(err)
	}
	return shouldFailoverStatus(req, list.Status)
}

func shouldFailoverStatus(req failoverRequest, status int) bool {
	switch status {
	case http.StatusUnauthorized:
		return req.allowPublicMirrorForbidden && req.endpointIsMirror && !req.endpointAuthenticated
	case http.StatusBadRequest, http.StatusForbidden:
		return false
	case http.StatusNotFound:
		return shouldFailoverNotFound(req.operation)
	case http.StatusTooManyRequests:
		return true
	default:
		return status >= http.StatusInternalServerError
	}
}

const (
	mirrorForbiddenPolicyTerminal = "terminal"
	mirrorForbiddenPolicyPublic   = "public"
)

func normalizeMirrorForbiddenPolicy(policy string) string {
	if strings.EqualFold(strings.TrimSpace(policy), mirrorForbiddenPolicyPublic) {
		return mirrorForbiddenPolicyPublic
	}
	return mirrorForbiddenPolicyTerminal
}

func isAuthenticated(auth AuthConfig) bool {
	typeName := strings.ToLower(strings.TrimSpace(auth.Type))
	if typeName == "" || typeName == "anonymous" {
		return auth.Token != "" || auth.Username != "" || auth.Password != ""
	}
	return true
}

func shouldFailoverNotFound(operation string) bool {
	switch operation {
	case operationManifest, operationBlob, operationTags, operationReferrers:
		return true
	default:
		return false
	}
}
