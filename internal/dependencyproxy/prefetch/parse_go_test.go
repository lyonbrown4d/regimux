package prefetch_test

import (
	"testing"

	"github.com/lyonbrown4d/regimux/internal/dependencyproxy/prefetch"
	"github.com/lyonbrown4d/regimux/internal/ecosystem"
)

func TestParseGoSumEscapesProxyRoutes(t *testing.T) {
	const body = `github.com/Azure/azure-sdk-for-go v1.2.3 h1:zip
github.com/Azure/azure-sdk-for-go v1.2.3/go.mod h1:mod
example.com/mod v1.2.3-RC.1 h1:zip
example.com/mod v1.2.3-RC.1/go.mod h1:mod
example.com/mod v1.2.3 h1:zip
example.com/mod v1.2.3/go.mod h1:mod
`
	artifacts, err := prefetch.Parse(prefetch.Source{Name: "go.sum", Body: []byte(body)}, prefetch.ParseOptions{
		DefaultAliases: map[string]string{ecosystem.Go: "gomod"},
	})
	requireNoError(t, err)
	assertArtifacts(t, artifacts, []prefetch.Artifact{
		{Ecosystem: ecosystem.Go, Alias: "gomod", Artifact: "github.com/!azure/azure-sdk-for-go", Reference: "@v/v1.2.3.zip", Source: "go.sum", Line: 1},
		{Ecosystem: ecosystem.Go, Alias: "gomod", Artifact: "github.com/!azure/azure-sdk-for-go", Reference: "@v/v1.2.3.mod", Source: "go.sum", Line: 2},
		{Ecosystem: ecosystem.Go, Alias: "gomod", Artifact: "example.com/mod", Reference: "@v/v1.2.3-!r!c.1.zip", Source: "go.sum", Line: 3},
		{Ecosystem: ecosystem.Go, Alias: "gomod", Artifact: "example.com/mod", Reference: "@v/v1.2.3-!r!c.1.mod", Source: "go.sum", Line: 4},
		{Ecosystem: ecosystem.Go, Alias: "gomod", Artifact: "example.com/mod", Reference: "@v/v1.2.3.zip", Source: "go.sum", Line: 5},
		{Ecosystem: ecosystem.Go, Alias: "gomod", Artifact: "example.com/mod", Reference: "@v/v1.2.3.mod", Source: "go.sum", Line: 6},
	})
}

func TestParseGoSumSkipsMalformedEntries(t *testing.T) {
	const body = `example.com/mod v1.2.3
example.com/mod v1.2.3 h2:checksum
example.com/!mod v1.2.3 h1:checksum
example.com/mod v1.2.3-!rc h1:checksum
example.com/mod /go.mod h1:checksum
example.com/mod v1.2.3/extra h1:checksum
example.com/mod v1.2.3/extra/go.mod h1:checksum
example.com/mod v1.2.3/go.mod h1:checksum
`
	artifacts, err := prefetch.Parse(prefetch.Source{Name: "go.sum", Body: []byte(body)}, prefetch.ParseOptions{
		DefaultAliases: map[string]string{ecosystem.Go: "gomod"},
	})
	requireNoError(t, err)
	assertArtifacts(t, artifacts, []prefetch.Artifact{
		{Ecosystem: ecosystem.Go, Alias: "gomod", Artifact: "example.com/mod", Reference: "@v/v1.2.3.mod", Source: "go.sum", Line: 8},
	})
}
