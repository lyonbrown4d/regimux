package maven_test

import (
	"context"
	"encoding/xml"
	"slices"
	"testing"

	"github.com/lyonbrown4d/regimux/internal/config"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/maven"
)

func TestMavenGroupUsesMavenVersionOrdering(t *testing.T) {
	ctx := context.Background()
	first := metadataServer(
		t,
		"<metadata><versioning><versions><version>1.9</version><version>1.0-rc1</version></versions></versioning></metadata>",
	)
	second := metadataServer(
		t,
		"<metadata><versioning><versions><version>1.10</version><version>1.0</version></versions></versioning></metadata>",
	)
	t.Cleanup(first.Close)
	t.Cleanup(second.Close)

	service, _, _ := newTestServiceWithStores(
		ctx,
		t,
		map[string]config.DependencyUpstreamConfig{
			"first":  {Registry: first.URL},
			"second": {Registry: second.URL},
		},
		config.MavenGroupsConfig{
			"public": {Members: []string{"first", "second"}},
		},
	)
	response, err := service.GetGroup(ctx, maven.Request{
		Alias: "public",
		Tail:  "com/acme/demo/maven-metadata.xml",
	})
	requireNoError(t, "ordered metadata get", err)

	var document struct {
		Versions []string `xml:"versioning>versions>version"`
	}
	if err := xml.Unmarshal([]byte(responseBody(t, response)), &document); err != nil {
		t.Fatalf("decode ordered metadata: %v", err)
	}
	want := []string{"1.0-rc1", "1.0", "1.9", "1.10"}
	if !slices.Equal(document.Versions, want) {
		t.Fatalf("versions = %v, want %v", document.Versions, want)
	}
}

func TestMavenGroupPreservesVersionSpellingsAndTies(t *testing.T) {
	for _, test := range []struct {
		name             string
		firstVersioning  string
		secondVersioning string
		wantLatest       string
		wantRelease      string
	}{
		{
			name: "dotted revision beats hyphenated revision from earlier member",
			firstVersioning: "<latest>1.0-1</latest><release>1.0-1</release>" +
				"<versions><version>1.0-1</version></versions>",
			secondVersioning: "<latest>1.0.1</latest><release>1.0.1</release>" +
				"<versions><version>1.0.1-FINAL</version><version>1.0.1</version>" +
				"<version>01.0.1</version></versions>",
			wantLatest:  "1.0.1",
			wantRelease: "1.0.1",
		},
		{
			name: "equal maxima keep the first latest and release candidates",
			firstVersioning: "<latest>1.0.1-FINAL</latest><release>1.0.1</release>" +
				"<versions><version>1.0.1-FINAL</version></versions>",
			secondVersioning: "<latest>01.0.1</latest><release>01.0.1</release>" +
				"<versions><version>01.0.1</version><version>1.0-1</version>" +
				"<version>1.0.1</version><version>1.0.1-FINAL</version></versions>",
			wantLatest:  "1.0.1-FINAL",
			wantRelease: "1.0.1",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			const prefix = "<metadata><versioning>"
			const suffix = "</versioning></metadata>"
			first := metadataServer(t, prefix+test.firstVersioning+suffix)
			second := metadataServer(t, prefix+test.secondVersioning+suffix)
			t.Cleanup(first.Close)
			t.Cleanup(second.Close)

			service, _, _ := newTestServiceWithStores(ctx, t,
				map[string]config.DependencyUpstreamConfig{
					"first":  {Registry: first.URL},
					"second": {Registry: second.URL},
				},
				config.MavenGroupsConfig{
					"public": {Members: []string{"first", "second"}},
				},
			)
			response, err := service.GetGroup(ctx, maven.Request{
				Alias: "public",
				Tail:  "com/acme/demo/maven-metadata.xml",
			})
			requireNoError(t, "ordered metadata get", err)

			var document struct {
				Latest   string   `xml:"versioning>latest"`
				Release  string   `xml:"versioning>release"`
				Versions []string `xml:"versioning>versions>version"`
			}
			if err := xml.Unmarshal([]byte(responseBody(t, response)), &document); err != nil {
				t.Fatalf("decode ordered metadata: %v", err)
			}
			want := []string{"1.0-1", "01.0.1", "1.0.1", "1.0.1-FINAL"}
			if !slices.Equal(document.Versions, want) {
				t.Errorf("versions = %v, want %v", document.Versions, want)
			}
			if document.Latest != test.wantLatest || document.Release != test.wantRelease {
				t.Errorf("latest = %q, release = %q, want %q and %q",
					document.Latest, document.Release, test.wantLatest, test.wantRelease)
			}
		})
	}
}
