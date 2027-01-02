//go:build cdn_shard_layout_inventory

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	content "github.com/Zubrium/cdn/engines/content"
	forms "github.com/Zubrium/cdn/engines/forms"
	loader "github.com/Zubrium/cdn/engines/loader/features/files/application"
	router "github.com/Zubrium/cdn/engines/router"
	shop "github.com/Zubrium/cdn/engines/shop"
	website "github.com/Zubrium/cdn/engines/website"
	"github.com/Zubrium/cdn/main/internal/productconfig"
	"github.com/Zubrium/cdn/main/internal/publication"
	"github.com/Zubrium/cdn/main/internal/retirement"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/workers/archive"
	"github.com/Zubrium/cdn/workers/media"
)

type qaNamespace struct {
	Module    string `json:"module"`
	Namespace string `json:"namespace"`
}

func TestQAShardLayoutInventory(t *testing.T) {
	descriptors := []contracts.RecordDescriptor{productconfig.RecordDescriptor(), content.RecordDescriptor(), forms.RecordDescriptor(), loader.RecordDescriptor(), router.RecordDescriptor(), shop.RecordDescriptor(), website.RecordDescriptor(), publication.ModuleDataDescriptor(), retirement.ModuleDataDescriptor(), archive.DataDescriptor(), media.DataDescriptor()}
	var got []qaNamespace
	for _, d := range descriptors {
		for _, ns := range d.Namespaces {
			got = append(got, qaNamespace{d.OwnerID, ns.Name})
		}
	}
	sort.Slice(got, func(i, j int) bool {
		if got[i].Module == got[j].Module {
			return got[i].Namespace < got[j].Namespace
		}
		return got[i].Module < got[j].Module
	})
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("QA_INVENTORY=%s", raw)
	file, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "qa", "shard-namespaces.json"))
	if err != nil {
		t.Fatal(err)
	}
	var expected []qaNamespace
	if err = json.Unmarshal(file, &expected); err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(expected)
	if err != nil || string(raw) != string(want) {
		t.Fatalf("QA inventory differs from compiled descriptors")
	}
}
