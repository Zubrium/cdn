package prerender

import (
	"strings"
	"testing"
)

func TestTreeDocumentRejectsInjectedMarkup(t *testing.T) {
	input := renderInput{TreeVersion: 1, Bootstrap: map[string]any{"placements": []any{}},
		BootstrapScript: "/page/assets/hydrate.mjs", BootstrapIntegrity: "sha256-example",
		ContentPolicy: "default-src 'none'", StyleIntegrity: map[string]string{}}
	valid := `<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="default-src 'none'"></head><body><script type="application/json" id="website-bootstrap">{"placements":[]}</script><script type="module" src="/page/assets/hydrate.mjs" integrity="sha256-example"></script></body></html>`
	if !validTreeDocument(valid, input) {
		t.Fatal("valid document rejected")
	}
	for _, injection := range []string{
		`<script>alert(1)</script>`, `<img onerror="alert(1)">`,
		`<a href="javascript:alert(1)">x</a>`, `<iframe src="/x"></iframe>`,
		`<meta http-equiv="refresh" content="0">`,
	} {
		if validTreeDocument(strings.Replace(valid, "</body>", injection+"</body>", 1), input) {
			t.Fatalf("accepted %s", injection)
		}
	}
}
