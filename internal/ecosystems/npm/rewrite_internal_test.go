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
	tarballs := []string{
		"https://registry.npmjs.org/demo/-/demo-1.0.0.tgz",
		"https://registry.npmjs.org/demo/-/demo-2.0.0.tgz",
	}
	growths := make([]int64, 0, len(tarballs))
	for _, tarball := range tarballs {
		length, ok := localTarballURLLength(tarball, proxyBase, registryBase, metadataURL)
		if !ok {
			t.Fatal("tarball fixture did not resolve")
		}
		growth := length - int64(len(tarball))
		if growth <= 0 {
			t.Fatalf("fixture tarball did not grow: %d", growth)
		}
		growths = append(growths, growth)
	}
	budget := max(growths[0], growths[1])
	body := []byte(`{"versions":{"1":{"dist":{"tarball":"https://registry.npmjs.org/demo/-/demo-1.0.0.tgz"}},"2":{"dist":{"tarball":"https://registry.npmjs.org/demo/-/demo-2.0.0.tgz"}}}}`)
	_, _, err := rewriteMetadataWithLimit(body, proxyBase, registryBase, metadataURL, budget)
	if err == nil || !strings.Contains(err.Error(), "exceeds body limit") {
		t.Fatalf("cumulative growth error = %v", err)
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
