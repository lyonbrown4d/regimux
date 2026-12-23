package prefetch_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lyonbrown4d/regimux/internal/dependencyproxy/prefetch"
	"github.com/lyonbrown4d/regimux/internal/ecosystem"
)

func TestParseGradleWrapperJavaProperties(t *testing.T) {
	t.Setenv("REGIMUX_GRADLE_TEST_VERSION", "9.0")
	tests := []struct {
		name      string
		body      string
		reference string
		line      int
	}{
		{
			name:      "colon separator and escaped URL",
			body:      "# distributionUrl=ignored.zip\n\tdistributionUrl : https\\:\\/\\/example.test/dists/gradle-9.0-bin.zip?download=1#zip",
			reference: "gradle-9.0-bin.zip",
			line:      2,
		},
		{
			name:      "whitespace separator and continued value",
			body:      "! comment ends here\\\r\n\r\ndistributionUrl\fhttps\\://example.test/dists/\\\r\n \tgradle-9.0-all.zip\r\n",
			reference: "gradle-9.0-all.zip",
			line:      3,
		},
		{
			name:      "escaped key overrides ordinary key",
			body:      "distributionUrl=earlier.zip\ndistribution\\u0055rl=gradle-\\u0039-bin.zip",
			reference: "gradle-9-bin.zip",
		},
		{
			name:      "last definition wins",
			body:      "distributionUrl=earlier.zip\rother=value\\\\\rdistributionUrl=winner.zip\rignored=continuation\\\r distributionUrl=ignored.zip\r",
			reference: "winner.zip",
			line:      3,
		},
		{
			name: "empty definition replaces earlier URL",
			body: "distributionUrl=earlier.zip\ndistributionUrl\n",
		},
		{
			name: "unusable definition replaces earlier URL",
			body: "distributionUrl=earlier.zip\ndistributionUrl=https://example.test/?file=ignored.zip",
		},
		{
			name:      "property and environment expressions stay literal",
			body:      "suffix=bin\ndistributionUrl=https://example.test/gradle-${REGIMUX_GRADLE_TEST_VERSION}-${suffix}.zip",
			reference: "gradle-${REGIMUX_GRADLE_TEST_VERSION}-${suffix}.zip",
			line:      2,
		},
		{
			name:      "Java stream encoding and Unicode escapes",
			body:      "distributionUrl=../dists/caf\xe9-\\u2603.zip",
			reference: "café-☃.zip",
			line:      1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const name = "gradle-wrapper.properties"
			artifacts, err := prefetch.Parse(prefetch.Source{Name: name, Body: []byte(tt.body)}, prefetch.ParseOptions{
				DefaultAliases: map[string]string{ecosystem.Dist: "gradle"},
				Accept:         "application/zip",
			})
			requireNoError(t, err)
			if tt.reference == "" {
				assertArtifacts(t, artifacts, nil)
				return
			}
			assertArtifacts(t, artifacts, []prefetch.Artifact{
				{Ecosystem: ecosystem.Dist, Alias: "gradle", Artifact: "dist", Reference: tt.reference, Accept: "application/zip", Source: name, Line: tt.line},
			})
		})
	}
}

func TestParseGradleWrapperReadsOnlyPayload(t *testing.T) {
	name := filepath.Join(t.TempDir(), "gradle-wrapper.properties")
	requireNoError(t, os.WriteFile(name, []byte("distributionUrl=from-disk.zip\n"), 0o600))
	artifacts, err := prefetch.Parse(prefetch.Source{Name: name}, prefetch.ParseOptions{
		DefaultAliases: map[string]string{ecosystem.Dist: "gradle"},
	})
	requireNoError(t, err)
	assertArtifacts(t, artifacts, nil)
}

func TestParseGradleWrapperInvalidUnicodeEscape(t *testing.T) {
	_, err := prefetch.Parse(prefetch.Source{
		Name: "gradle-wrapper.properties",
		Body: []byte("# comment\ndistributionUrl=gradle-\\u12xx.zip\n"),
	}, prefetch.ParseOptions{DefaultAliases: map[string]string{ecosystem.Dist: "gradle"}})
	if err == nil || !strings.Contains(err.Error(), "parse Gradle Wrapper properties") || !strings.Contains(err.Error(), "invalid unicode literal") {
		t.Fatalf("expected Gradle Wrapper Unicode escape error, got %v", err)
	}
}
