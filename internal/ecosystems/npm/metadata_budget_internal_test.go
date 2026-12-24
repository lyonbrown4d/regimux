package npm

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/lyonbrown4d/regimux/internal/jsonbudget"
)

func TestRewriteMetadataChecksStructureBeforeDecodingUnrelatedFields(t *testing.T) {
	body := []byte(`{"versions":{},"extra":` + strings.Repeat("[", npmMetadataMaxNestingDepth) +
		`null` + strings.Repeat("]", npmMetadataMaxNestingDepth) + `}`)
	if _, _, err := rewriteMetadata(body, "", "", ""); !errors.Is(err, jsonbudget.ErrLimit) {
		t.Fatalf("rewrite with over-budget unrelated field error = %v", err)
	}
}

func TestRewriteMetadataRejectsInvalidUTF8BeforeDecoding(t *testing.T) {
	body := []byte("{\"versions\":{},\"extra\":\"\xff\"}")
	if _, _, err := rewriteMetadata(body, "", "", ""); !errors.Is(err, jsonbudget.ErrInvalidJSON) {
		t.Fatalf("rewrite with invalid UTF-8 error = %v", err)
	}
}

func TestRewriteMetadataBudgetsApplyToIndividualVersions(t *testing.T) {
	versions := make([]string, 2600)
	extra := strings.Repeat("0,", 400) + "0"
	for version := range versions {
		versions[version] = fmt.Sprintf(`"%d":{"extra":[%s]}`, version, extra)
	}
	input := `{"versions":{` + strings.Join(versions, ",") + `},"dist-tags":{"latest":"2599"}}`
	if err := checkNPMMetadataShape([]byte(input), npmMetadataMaxStructureMarkers); !errors.Is(err, jsonbudget.ErrLimit) {
		t.Fatalf("aggregate fixture should exceed the previous marker limit: %v", err)
	}
	got, changed, err := rewriteMetadata([]byte(input), "", "", "")
	if err != nil || changed || string(got) != input {
		t.Fatalf("rewrite with many small versions: length=%d changed=%t error=%v", len(got), changed, err)
	}

	largeVersion := `{"versions":{"1.0.0":{"extra":[` + strings.Repeat("0,", npmMetadataMaxStructureMarkers) + `0]}}}`
	if _, _, err := rewriteMetadata([]byte(largeVersion), "", "", ""); !errors.Is(err, jsonbudget.ErrLimit) {
		t.Fatalf("one over-budget version error = %v", err)
	}
}
