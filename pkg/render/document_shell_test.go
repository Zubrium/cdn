package render

import (
	"strings"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
)

func TestRenderPageUsesVisualShellAndPreservesOrderedHeadNodes(t *testing.T) {
	view := validView(t)
	view.Title = `A <b>safe title</b>`
	view.Shell = documentshell.DocumentShell{
		FormatVersion: documentshell.FormatVersion,
		Head: []documentshell.HeadNode{
			{Kind: documentshell.HeadMeta, Name: "theme-color", Content: `#123456&"`},
			{Kind: documentshell.HeadSEO},
		},
		Body: []documentshell.BodyNode{
			{Kind: documentshell.BodyElement, Tag: "header", Attributes: map[string]string{"class": "site-header"}, Children: []documentshell.BodyNode{{Kind: documentshell.BodyText, Text: `<Brand & Co>`}}},
			{Kind: documentshell.BodyElement, Tag: "main", Children: []documentshell.BodyNode{{Kind: documentshell.BodyMainPlacements}}},
			{Kind: documentshell.BodyOutsidePlacements},
			{Kind: documentshell.BodyElement, Tag: "footer", Children: []documentshell.BodyNode{{Kind: documentshell.BodyText, Text: "Site footer"}}},
		},
	}
	output, err := RenderPage(view)
	if err != nil {
		t.Fatalf("RenderPage: %v", err)
	}
	document := string(output)
	meta := strings.Index(document, `<meta name="theme-color" content="#123456&amp;&#34;">`)
	title := strings.Index(document, `<title>A &lt;b&gt;safe title&lt;/b&gt;</title>`)
	if meta < 0 || title < 0 || meta > title {
		t.Fatalf("shell head order or contextual escaping is wrong: %s", document)
	}
	for _, fragment := range []string{`<header class="site-header">&lt;Brand &amp; Co&gt;</header>`, `<main id="` + MainElementID + `">`, `data-placement-id="hero"`, `<footer>Site footer</footer>`} {
		if !strings.Contains(document, fragment) {
			t.Errorf("rendered document missing %q", fragment)
		}
	}
	if strings.Count(document, `<main`) != 1 || strings.Count(document, `data-placement-id="hero"`) != 1 {
		t.Fatalf("system placement structure was duplicated: %s", document)
	}
}

func TestRenderPageRequiresVerifiedShellAssetAndUsesRouteScopedPath(t *testing.T) {
	view := validView(t)
	fileID := "123e4567-e89b-42d3-a456-426614174000"
	view.ArtifactBase = "/products/"
	view.Shell.Head = append(view.Shell.Head, documentshell.HeadNode{Kind: documentshell.HeadStylesheet, FileID: fileID})
	view.ShellAssets = map[string]DocumentAsset{fileID: {
		Path: "assets/shell.abcdef.css", MediaType: "text/css", Integrity: "sha256-abcdefghijklmnopqrstuvwxyz1234567890",
	}}
	output, err := RenderPage(view)
	if err != nil {
		t.Fatalf("RenderPage with verified asset: %v", err)
	}
	if !strings.Contains(string(output), `href="/products/assets/shell.abcdef.css"`) || !strings.Contains(string(output), `integrity="sha256-abcdefghijklmnopqrstuvwxyz1234567890"`) {
		t.Fatalf("shell asset was not emitted with route path and integrity: %s", output)
	}
	delete(view.ShellAssets, fileID)
	if _, err := RenderPage(view); err == nil {
		t.Fatal("RenderPage accepted a shell asset without a verified artifact mapping")
	}
}

func TestRenderPageRejectsInvalidShellBeforeWritingOutput(t *testing.T) {
	view := validView(t)
	view.Shell.Body[0].Children = []documentshell.BodyNode{{Kind: documentshell.BodyElement, Tag: "a", Attributes: map[string]string{"href": "javascript:alert(1)"}}}
	var output strings.Builder
	err := RenderPageTo(&output, view)
	if err == nil {
		t.Fatal("RenderPageTo accepted unsafe shell tree")
	}
	if output.Len() != 0 {
		t.Fatalf("invalid shell wrote %d bytes", output.Len())
	}
}
