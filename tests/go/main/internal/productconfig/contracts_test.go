package productconfig

import (
	"encoding/json"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

func TestResourceDescriptors(t *testing.T) {
	constructors := []func() (core.ConfigurationDescriptor, error){
		(&Forms{}).Descriptor, (&Locales{}).Descriptor, (&ContentModel{}).Descriptor, PageDescriptor, SnapshotDescriptor, RouteDescriptor, FeatureDescriptor,
	}
	seen := map[string]bool{}
	for _, makeDescriptor := range constructors {
		d, err := makeDescriptor()
		if err != nil || len(d.JSONSchema) == 0 || len(d.Outputs) == 0 || seen[d.Type] {
			t.Fatalf("%+v %v", d, err)
		}
		seen[d.Type] = true
	}
}
func TestRouteRequiresCanonicalTargetAndDisposition(t *testing.T) {
	target := contracts.Target{Kind: contracts.TargetCoreFile, FileID: "5dc48f3e-df35-4f97-ae86-d73063fa2571", Disposition: "inline"}
	raw, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := canonicalJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	v := map[string]any{"path": "/file", "match": contracts.MatchExact, "target_json": canonical}
	if _, ok := routeInput(v); !ok {
		t.Fatalf("valid target rejected: %s", canonical)
	}
	target.Disposition = ""
	raw, _ = json.Marshal(target)
	v["target_json"], _ = canonicalJSON(raw)
	if _, ok := routeInput(v); ok {
		t.Fatal("missing disposition accepted")
	}
	v["target_json"] = canonical
	v["match"] = contracts.MatchPrefix
	if _, ok := routeInput(v); ok {
		t.Fatal("prefix core-file accepted")
	}
}
func TestSnapshotRequiresExplicitPinsAndCanonicalDesign(t *testing.T) {
	theme := designtokens.EmptyTheme()
	design, _ := json.Marshal(theme)
	designJSON, _ := canonicalJSON(design)
	cfg := featuretree.PageConfig{FormatVersion: featuretree.PageFormatVersion, Tree: featuretree.Tree{Placements: []featuretree.Placement{}}}
	cfg.Page.ID = "page"
	cfg.Page.Name = "Home"
	v := map[string]any{"page_id": "page", "parent_id": "parent", "parent_revision": float64(1), "name": "Home",
		"tree": treeValue(cfg), "metadata_json": "{}", "design_json": designJSON, "detach_from_template": false}
	if _, ok := snapshotInput(v); !ok {
		t.Fatal("valid snapshot rejected")
	}
	v["parent_revision"] = float64(0)
	if _, ok := snapshotInput(v); ok {
		t.Fatal("missing parent revision accepted")
	}
	v["parent_revision"] = float64(1)
	v["design_json"] = `{"formatVersion":1}`
	if _, ok := snapshotInput(v); ok {
		t.Fatal("old theme accepted")
	}
}
