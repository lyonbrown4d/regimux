package prefetch

import (
	"strings"

	collectionlist "github.com/arcgolabs/collectionx/list"
	"github.com/lyonbrown4d/regimux/internal/ecosystem"
	"golang.org/x/mod/module"
)

func parseGoSum(source Source, opts ParseOptions) (*collectionlist.List[Artifact], error) {
	alias, err := aliasFor(opts, ecosystem.Go)
	if err != nil {
		return nil, err
	}
	artifacts := collectionlist.NewList[Artifact]()
	lineNo := 0
	for line := range strings.SplitSeq(string(source.Body), "\n") {
		lineNo++
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		if !strings.HasPrefix(fields[2], "h1:") {
			continue
		}
		path, err := module.EscapePath(fields[0])
		if err != nil {
			continue
		}
		reference, ok := goSumReference(fields[1])
		if !ok {
			continue
		}
		artifacts.Add(withDefaults(Artifact{
			Ecosystem: ecosystem.Go,
			Alias:     alias,
			Artifact:  path,
			Reference: reference,
			Line:      lineNo,
		}, source, opts))
	}
	return dedupeArtifacts(artifacts), nil
}

func goSumReference(value string) (string, bool) {
	version, isMod := strings.CutSuffix(value, "/go.mod")
	escaped, err := module.EscapeVersion(version)
	if err != nil {
		return "", false
	}
	if isMod {
		return "@v/" + escaped + ".mod", true
	}
	return "@v/" + escaped + ".zip", true
}
