package ecosystem

import (
	"net/http"
	"strings"

	"github.com/lyonbrown4d/regimux/internal/config"
)

func CanFallbackMirrorStatus(cfg config.UpstreamConfig, endpoint string, status int) bool {
	switch status {
	case http.StatusUnauthorized:
		return IsAnonymousMirror(cfg, endpoint)
	case http.StatusNotFound, http.StatusGone, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return true
	default:
		return status >= http.StatusInternalServerError && status <= 599
	}
}

func IsAnonymousMirror(cfg config.UpstreamConfig, endpoint string) bool {
	auth := cfg.Auth
	kind := strings.TrimSpace(auth.Type)
	if (kind != "" && !strings.EqualFold(kind, "anonymous")) ||
		auth.Username != "" || auth.Password != "" || auth.Token != "" {
		return false
	}
	endpoint = normalizeEndpoint(endpoint)
	if endpoint == "" || endpoint == normalizeEndpoint(cfg.Registry) {
		return false
	}
	for _, mirror := range cfg.Mirrors {
		if normalizeEndpoint(mirror) == endpoint {
			return true
		}
	}
	return false
}
