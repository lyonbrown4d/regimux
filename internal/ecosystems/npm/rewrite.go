package npm

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"

	"github.com/samber/oops"
)

var errMetadataOutputLimit = errors.New("rewritten npm metadata exceeds body limit")

type metadataRewrite struct {
	body         []byte
	output       io.Writer
	proxyBase    string
	registryBase string
	metadataURL  string
	budget       int64
	growthBudget int64
	copied       int
}

func (m *metadataRewrite) run() (bool, error) {
	// The body is already size-limited. Allocate decoded objects only after
	// applying the marker budget to each field or version.
	if err := checkNPMMetadataShape(m.body, len(m.body)); err != nil {
		return false, oops.In("npm").Wrapf(err, "validate npm metadata structure")
	}
	if bytes.Equal(bytes.TrimSpace(m.body), []byte("null")) {
		return false, m.write(m.body)
	}
	decoder := json.NewDecoder(bytes.NewReader(m.body))
	opening, err := readMetadataToken(decoder)
	if err != nil {
		return false, err
	}
	if opening != json.Delim('{') {
		return false, errors.New("npm metadata must be a JSON object")
	}
	for decoder.More() {
		if err := m.rewriteField(decoder); err != nil {
			return false, err
		}
	}
	return m.copied > 0, m.write(m.body[m.copied:])
}

func (m *metadataRewrite) rewriteField(decoder *json.Decoder) error {
	field, err := readMetadataToken(decoder)
	if err != nil {
		return err
	}
	remaining := bytes.TrimLeft(m.body[decoder.InputOffset():], " \t\r\n:")
	if field == "versions" && remaining[0] == '{' {
		return m.rewriteVersions(decoder)
	}
	_, err = readMetadataValue(decoder)
	return err
}

func (m *metadataRewrite) rewriteVersions(decoder *json.Decoder) error {
	if _, err := readMetadataToken(decoder); err != nil {
		return err
	}
	for decoder.More() {
		if _, err := readMetadataToken(decoder); err != nil {
			return err
		}
		raw, err := readMetadataValue(decoder)
		if err != nil {
			return err
		}
		if err := m.writeVersion(raw, int(decoder.InputOffset())); err != nil {
			return err
		}
	}
	_, err := readMetadataToken(decoder)
	return err
}

func (m *metadataRewrite) writeVersion(raw json.RawMessage, end int) error {
	replacement, err := m.rewriteVersion(raw)
	if err != nil || replacement == nil {
		return err
	}
	if err := m.write(m.body[m.copied : end-len(raw)]); err != nil {
		return err
	}
	if err := m.write(replacement); err != nil {
		return err
	}
	m.copied = end
	return nil
}

func readMetadataToken(decoder *json.Decoder) (json.Token, error) {
	token, err := decoder.Token()
	return token, wrapError(err, "read npm metadata token")
}

func readMetadataValue(decoder *json.Decoder) (json.RawMessage, error) {
	var raw json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		return nil, wrapError(err, "read npm metadata field")
	}
	if err := checkNPMMetadataShape(raw, npmMetadataMaxStructureMarkers); err != nil {
		return nil, oops.In("npm").Wrapf(err, "validate npm metadata field structure")
	}
	return raw, nil
}

func (m *metadataRewrite) write(data []byte) error {
	if int64(len(data)) > m.budget {
		return errMetadataOutputLimit
	}
	m.budget -= int64(len(data))
	_, err := m.output.Write(data)
	return wrapError(err, "write npm metadata")
}

func (m *metadataRewrite) rewriteVersion(raw json.RawMessage) ([]byte, error) {
	version, err := metadataObject(raw)
	if err != nil {
		return nil, err
	}
	dist, err := metadataObject(version["dist"])
	if err != nil {
		return nil, err
	}
	tarball := dist["tarball"]
	if len(tarball) == 0 || tarball[0] != '"' {
		return nil, nil
	}
	local, err := m.rewriteTarball(tarball)
	if err != nil || local == nil {
		return nil, err
	}
	dist["tarball"] = local
	version["dist"], err = json.Marshal(dist)
	if err != nil {
		return nil, wrapError(err, "encode npm distribution metadata")
	}
	encoded, err := json.Marshal(version)
	return encoded, wrapError(err, "encode npm version metadata")
}

func metadataObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	if len(raw) == 0 || raw[0] != '{' {
		return map[string]json.RawMessage{}, nil
	}
	var object map[string]json.RawMessage
	err := json.Unmarshal(raw, &object)
	return object, wrapError(err, "decode npm metadata object")
}

func (m *metadataRewrite) rewriteTarball(raw json.RawMessage) (json.RawMessage, error) {
	var tarball string
	if err := json.Unmarshal(raw, &tarball); err != nil {
		return nil, wrapError(err, "decode npm metadata tarball")
	}
	if strings.TrimSpace(tarball) == "" {
		return nil, nil
	}
	length, ok := localTarballURLLength(tarball, m.proxyBase, m.registryBase, m.metadataURL)
	if !ok {
		return nil, nil
	}
	growth := max(0, length-int64(len(tarball)))
	if growth > m.growthBudget {
		return nil, errMetadataOutputLimit
	}
	m.growthBudget -= growth
	local, ok := localTarballURL(tarball, m.proxyBase, m.registryBase, m.metadataURL)
	if !ok {
		return nil, nil
	}
	encoded, err := json.Marshal(local)
	return encoded, wrapError(err, "encode npm metadata tarball")
}

func localTarballURL(tarballURL, proxyBase, registryBaseURL, metadataURL string) (string, bool) {
	resolved, tail, ok := localTarballTarget(tarballURL, registryBaseURL, metadataURL)
	if !ok {
		return "", false
	}
	return formatLocalTarballURL(proxyBase, tail, resolved), true
}

func localTarballURLLength(tarballURL, proxyBase, registryBaseURL, metadataURL string) (int64, bool) {
	resolved, tail, ok := localTarballTarget(tarballURL, registryBaseURL, metadataURL)
	if !ok {
		return 0, false
	}
	base := strings.TrimRight(proxyBase, "/")
	length := int64(len(base) + len(tail) + 1)
	if base == "" {
		length = int64(len("/npm/") + len(tail))
	}
	if resolved.RawQuery != "" {
		length += int64(len(resolved.RawQuery) + 1)
	}
	if fragment := resolved.EscapedFragment(); fragment != "" {
		length += int64(len(fragment) + 1)
	}
	return length, true
}

func localTarballTarget(tarballURL, registryBaseURL, metadataURL string) (*url.URL, string, bool) {
	resolved, ok := resolveTarballURL(tarballURL, metadataURL)
	if !ok {
		return nil, "", false
	}
	registryURL, ok := parseRegistryURL(registryBaseURL)
	if !ok {
		return nil, "", false
	}
	tail, ok := registryTarballTail(resolved, registryURL)
	if !ok {
		return nil, "", false
	}
	return resolved, tail, true
}

func resolveTarballURL(tarballURL, metadataURL string) (*url.URL, bool) {
	parsed, err := url.Parse(tarballURL)
	if err != nil {
		return nil, false
	}
	if parsed.Scheme != "" && parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, false
	}
	baseURL, ok := parseRegistryURL(metadataURL)
	if !ok {
		return nil, false
	}
	return baseURL.ResolveReference(parsed), true
}

func parseRegistryURL(value string) (*url.URL, bool) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return nil, false
	}
	return parsed, parsed.Scheme == "http" || parsed.Scheme == "https"
}

func registryTarballTail(resolved, registryURL *url.URL) (string, bool) {
	registryBasePath := strings.TrimRight(registryURL.EscapedPath(), "/")
	tail := strings.TrimLeft(resolved.EscapedPath(), "/")
	if registryBasePath != "" && strings.HasPrefix(resolved.EscapedPath(), registryBasePath+"/") {
		tail = strings.TrimPrefix(resolved.EscapedPath(), registryBasePath+"/")
	}
	if tail == "" || !strings.Contains(tail, "/-/") || !strings.HasSuffix(strings.ToLower(tail), ".tgz") {
		return "", false
	}
	return tail, true
}

func formatLocalTarballURL(proxyBase, tail string, resolved *url.URL) string {
	base := strings.TrimRight(proxyBase, "/")
	local := base + "/" + tail
	if base == "" {
		local = "/npm/" + tail
	}
	if resolved.RawQuery != "" {
		local += "?" + resolved.RawQuery
	}
	if fragment := resolved.EscapedFragment(); fragment != "" {
		local += "#" + fragment
	}
	return local
}

func localBase(proxyBaseURL, alias string) string {
	proxyBaseURL = strings.TrimRight(strings.TrimSpace(proxyBaseURL), "/")
	if proxyBaseURL == "" {
		return "/npm/" + alias
	}
	return proxyBaseURL + "/npm/" + alias
}
