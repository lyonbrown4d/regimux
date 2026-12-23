package prefetch

import (
	"fmt"
	"net/url"
	"path"
	"strings"

	collectionlist "github.com/arcgolabs/collectionx/list"
	"github.com/lyonbrown4d/regimux/internal/ecosystem"
	"github.com/magiconair/properties"
)

func parseGradleWrapper(source Source, opts ParseOptions) (*collectionlist.List[Artifact], error) {
	alias, err := aliasFor(opts, ecosystem.Dist)
	if err != nil {
		return nil, err
	}

	loader := properties.Loader{Encoding: properties.ISO_8859_1, DisableExpansion: true}
	// The loader consumes one newline character after a continuation backslash.
	body := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(source.Body))
	parsed, err := loader.LoadBytes([]byte(body))
	if err != nil {
		return nil, fmt.Errorf("parse Gradle Wrapper properties: %w", err)
	}

	artifacts := collectionlist.NewListWithCapacity[Artifact](1)
	// Both Java Properties.load and the Go loader keep the last definition.
	if value, ok := parsed.Get("distributionUrl"); ok {
		if artifact, ok := gradleDistributionArtifact(source, opts, alias, value, gradleDistributionLine(body)); ok {
			artifacts.Add(artifact)
		}
	}
	return artifacts, nil
}

// gradleDistributionLine locates ordinary keys for advisory provenance.
// The loader decodes the keys and values without exposing source positions.
func gradleDistributionLine(body string) int {
	line, found := 0, 0
	continued := false
	for physical := range strings.SplitSeq(body, "\n") {
		line++
		if !continued {
			content := strings.TrimLeft(physical, " \t\f")
			if strings.HasPrefix(content, "#") || strings.HasPrefix(content, "!") {
				continue
			}
			found = gradleDistributionKeyLine(content, line, found)
		}
		continued = (len(physical)-len(strings.TrimRight(physical, `\`)))%2 != 0
	}
	return found
}

func gradleDistributionKeyLine(content string, line, previous int) int {
	end := strings.IndexAny(content, " :=\t\f\\")
	if end < 0 {
		end = len(content)
	}
	if end < len(content) && content[end] == '\\' {
		// An escaped key could replace the last ordinary definition.
		return 0
	}
	if content[:end] == "distributionUrl" {
		return line
	}
	return previous
}

func gradleDistributionArtifact(source Source, opts ParseOptions, alias, distributionURL string, line int) (Artifact, bool) {
	parsed, err := url.Parse(strings.TrimSpace(distributionURL))
	if err != nil || parsed.Path == "" {
		return Artifact{}, false
	}
	file := path.Base(parsed.Path)
	if file == "." || file == "/" || file == "" {
		return Artifact{}, false
	}
	return withDefaults(Artifact{
		Ecosystem: ecosystem.Dist,
		Alias:     alias,
		Artifact:  "dist",
		Reference: file,
		Line:      line,
	}, source, opts), true
}
