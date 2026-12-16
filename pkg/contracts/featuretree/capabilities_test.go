package featuretree_test

import (
	"errors"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

func TestCapabilities(t *testing.T) {
	ui := featuretree.Capabilities{UI: true, Document: true,
		Modes:   []featuretree.RenderMode{featuretree.Prerender},
		Slots:   []featuretree.Slot{{ID: "body", Accepts: []string{"article"}, Min: 0, Max: 10}},
		Exports: []string{}}
	library := featuretree.Capabilities{Modes: []featuretree.RenderMode{}, Slots: []featuretree.Slot{},
		LibraryAPI: "1.0.0", Exports: []string{"createButton"}}
	for name, value := range map[string]featuretree.Capabilities{"document": ui, "library": library} {
		t.Run(name, func(t *testing.T) {
			if err := featuretree.ValidateCapabilities(&value); err != nil {
				t.Fatal(err)
			}
		})
	}
	for name, change := range map[string]func(*featuretree.Capabilities){
		"missing modes":        func(c *featuretree.Capabilities) { c.Modes = nil },
		"document client only": func(c *featuretree.Capabilities) { c.Modes = []featuretree.RenderMode{featuretree.Client} },
		"duplicate modes": func(c *featuretree.Capabilities) {
			c.Modes = []featuretree.RenderMode{featuretree.Prerender, featuretree.Prerender}
		},
		"empty accepts":       func(c *featuretree.Capabilities) { c.Slots = []featuretree.Slot{{ID: "body", Max: 1}} },
		"library with UI":     func(c *featuretree.Capabilities) { c.UI = false },
		"missing API version": func(c *featuretree.Capabilities) { c.Exports = []string{"button"} },
	} {
		t.Run(name, func(t *testing.T) {
			value := ui
			change(&value)
			if err := featuretree.ValidateCapabilities(&value); !errors.Is(err, featuretree.ErrCapabilities) {
				t.Fatalf("got %v", err)
			}
		})
	}
}
