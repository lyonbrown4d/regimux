package npm

import (
	"bytes"
	"strings"
	"testing"
)

func TestRewriteMetadataUsesExactOutputSizeLimit(t *testing.T) {
	body := []byte(`{"versions":{"1.0.0":{"dist":{"tarball":"https://registry.npmjs.org/demo/-/demo-1.0.0.tgz"}}}}`)
	proxyBase := "https://cache.example.test/a/longer/prefix"
	registryBase := "https://registry.npmjs.org"
	metadataURL := "https://registry.npmjs.org/demo"
	want, changed, err := rewriteMetadata(body, proxyBase, registryBase, metadataURL)
	if err != nil || !changed {
		t.Fatalf("rewrite fixture: changed=%t error=%v", changed, err)
	}
	got, changed, err := rewriteMetadataWithLimit(body, proxyBase, registryBase, metadataURL, int64(len(want)))
	if err != nil || !changed || len(got) != len(want) {
		t.Fatalf("rewrite at exact output size: length=%d changed=%t error=%v", len(got), changed, err)
	}
	if _, _, err := rewriteMetadataWithLimit(body, proxyBase, registryBase, metadataURL, int64(len(want)-1)); err == nil {
		t.Fatal("rewrite below exact output size succeeded")
	}
}

func TestRewriteMetadataStopsCumulativeTarballGrowth(t *testing.T) {
	const registryBase = "https://registry.npmjs.org"
	const metadataURL = "https://registry.npmjs.org/demo"
	proxyBase := "https://cache.example.test/" + strings.Repeat("x", 80)
	budget := int64(len(proxyBase) - len(registryBase))
	body := []byte(`{"versions":{"1":{"dist":{"tarball":"https://registry.npmjs.org/demo/-/demo-1.0.0.tgz"}},"2":{"dist":{"tarball":"https://registry.npmjs.org/demo/-/demo-2.0.0.tgz"}}}}`)
	_, _, err := rewriteMetadataWithLimit(body, proxyBase, registryBase, metadataURL, budget)
	if err == nil || !strings.Contains(err.Error(), "exceeds body limit") {
		t.Fatalf("cumulative growth error = %v", err)
	}
}

func TestRewriteMetadataPreservesRawFieldsAroundVersions(t *testing.T) {
	const oldTarball = "https://registry.npmjs.org/demo/-/demo-1.0.0.tgz?kind=full#data"
	const rewrittenTarball = "https://cache.example.test/npm/default/demo/-/demo-1.0.0.tgz?kind=full#data"
	body := []byte(` {
  "label": "\ud800", "label": 1e+003,
  "ver\u0073ions" : { "1.0.0" : {"dist":{"tarball":"` + oldTarball + `"}}, "unchanged" : { "extra": 1e+003 } },
  "dist-tags" : { "latest" : "1.0.0" }
} `)
	want := bytes.Replace(body, []byte(oldTarball), []byte(rewrittenTarball), 1)
	got, changed, err := rewriteMetadata(body, "https://cache.example.test/npm/default", "https://registry.npmjs.org", "https://registry.npmjs.org/demo")
	if err != nil || !changed || !bytes.Equal(got, want) {
		t.Fatalf("rewrite changed=%t error=%v\n got: %s\nwant: %s", changed, err, got, want)
	}
}

func rewriteMetadata(body []byte, proxyBase, registryBase, metadataURL string) ([]byte, bool, error) {
	return rewriteMetadataWithLimit(body, proxyBase, registryBase, metadataURL, npmMetadataMaxBytes)
}

func rewriteMetadataWithLimit(body []byte, proxyBase, registryBase, metadataURL string, limit int64) ([]byte, bool, error) {
	var output bytes.Buffer
	rewrite := metadataRewrite{
		body: body, output: &output, proxyBase: proxyBase, registryBase: registryBase, metadataURL: metadataURL,
		budget: limit, growthBudget: limit,
	}
	changed, err := rewrite.run()
	return output.Bytes(), changed, err
}
