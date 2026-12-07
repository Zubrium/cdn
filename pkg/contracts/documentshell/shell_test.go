package documentshell

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStandardShellIsExplicitlyValidAndStable(t *testing.T) {
	shell := Standard()
	if err := Validate(shell); err != nil {
		t.Fatalf("Validate(Standard()): %v", err)
	}
	first, err := Digest(shell)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(shell)
	if err != nil {
		t.Fatal(err)
	}
	var decoded DocumentShell
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	second, err := Digest(decoded)
	if err != nil || second != first {
		t.Fatalf("round-trip digest = %q, %v; want %q", second, err, first)
	}
}

func TestValidateAcceptsTypedVisualShell(t *testing.T) {
	shell := DocumentShell{
		FormatVersion: 1,
		Head: []HeadNode{
			{Kind: HeadSEO},
			{Kind: HeadMeta, Name: "theme-color", Content: "#123456"},
			{Kind: HeadStylesheet, FileID: "123e4567-e89b-42d3-a456-426614174000"},
		},
		Body: []BodyNode{
			{Kind: BodyElement, Tag: "header", Children: []BodyNode{{Kind: BodyText, Text: "Site"}}},
			{Kind: BodyElement, Tag: "main", Attributes: map[string]string{"class": "content"}, Children: []BodyNode{{Kind: BodyMainPlacements}}},
			{Kind: BodyOutsidePlacements},
			{Kind: BodyElement, Tag: "footer", Children: []BodyNode{{Kind: BodyText, Text: "Contact"}}},
		},
	}
	if err := Validate(shell); err != nil {
		t.Fatalf("Validate(custom shell): %v", err)
	}
}

func TestValidateRejectsMissingAndDuplicateSystemMarkers(t *testing.T) {
	standard := Standard()
	withoutSEO := standard
	withoutSEO.Head = []HeadNode{{Kind: HeadMeta, Name: "theme-color", Content: "#fff"}}
	if err := Validate(withoutSEO); err == nil || !strings.Contains(err.Error(), "seo") {
		t.Fatalf("missing SEO marker error = %v", err)
	}
	duplicateSEO := standard
	duplicateSEO.Head = append(append([]HeadNode(nil), standard.Head...), HeadNode{Kind: HeadSEO})
	if err := Validate(duplicateSEO); err == nil || !strings.Contains(err.Error(), "seo") {
		t.Fatalf("duplicate SEO marker error = %v", err)
	}
	duplicateMain := standard
	duplicateMain.Body = append(append([]BodyNode(nil), standard.Body...), BodyNode{Kind: BodyElement, Tag: "div", Children: []BodyNode{{Kind: BodyMainPlacements}}})
	if err := Validate(duplicateMain); err == nil || !strings.Contains(err.Error(), "placement") {
		t.Fatalf("duplicate placement marker error = %v", err)
	}
}

func TestValidateRejectsExecutableMarkupUnsafeAttributesAndExternalAssets(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*DocumentShell)
	}{
		{name: "script element", mutate: func(shell *DocumentShell) { shell.Body[0] = BodyNode{Kind: BodyElement, Tag: "script"} }},
		{name: "event attribute", mutate: func(shell *DocumentShell) { shell.Body[0].Attributes = map[string]string{"onclick": "run()"} }},
		{name: "unsafe link", mutate: func(shell *DocumentShell) {
			shell.Body[0].Children = []BodyNode{{Kind: BodyElement, Tag: "a", Attributes: map[string]string{"href": "javascript:alert(1)"}}}
		}},
		{name: "unresolved script asset", mutate: func(shell *DocumentShell) { shell.Head = append(shell.Head, HeadNode{Kind: HeadScript}) }},
		{name: "inline style", mutate: func(shell *DocumentShell) { shell.Body[0].Attributes = map[string]string{"style": "display:none"} }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			shell := Standard()
			test.mutate(&shell)
			if err := Validate(shell); err == nil {
				t.Fatal("Validate() accepted unsafe markup")
			}
		})
	}
}

func TestValidateEnforcesDepthNodeAndPayloadLimits(t *testing.T) {
	deep := Standard()
	node := BodyNode{Kind: BodyText, Text: "end"}
	for range MaxDepth + 1 {
		node = BodyNode{Kind: BodyElement, Tag: "div", Children: []BodyNode{node}}
	}
	deep.Body = []BodyNode{{Kind: BodyElement, Tag: "main", Children: []BodyNode{{Kind: BodyMainPlacements}}}, node, {Kind: BodyOutsidePlacements}}
	if err := Validate(deep); err == nil || !strings.Contains(err.Error(), "depth") {
		t.Fatalf("deep tree error = %v", err)
	}

	tooMany := Standard()
	tooMany.Body = []BodyNode{{Kind: BodyElement, Tag: "main", Children: []BodyNode{{Kind: BodyMainPlacements}}}, {Kind: BodyOutsidePlacements}}
	for range MaxNodes {
		tooMany.Body = append(tooMany.Body, BodyNode{Kind: BodyText, Text: "x"})
	}
	if err := Validate(tooMany); err == nil || !strings.Contains(err.Error(), "node") {
		t.Fatalf("oversized tree error = %v", err)
	}

	oversized := Standard()
	oversized.Body[0].Children = []BodyNode{{Kind: BodyText, Text: strings.Repeat("x", MaxPayloadBytes)}}
	if err := Validate(oversized); err == nil || !strings.Contains(err.Error(), "size") {
		t.Fatalf("oversized payload error = %v", err)
	}
}
