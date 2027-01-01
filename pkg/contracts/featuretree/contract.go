// Package featuretree contains the pinned, HTML-independent page composition contract.
package featuretree

import "encoding/json"

type RenderMode string

const (
	Prerender RenderMode = "prerender"
	Client    RenderMode = "client"
)

type Pin struct {
	Key     string `json:"key"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

// Slot describes the children accepted by a feature version.
type Slot struct {
	ID      string   `json:"id"`
	Accepts []string `json:"accepts"`
	Min     int      `json:"min"`
	Max     int      `json:"max"`
}

// Capabilities are read from the verified manifest, never from a page request.
type Capabilities struct {
	UI           bool         `json:"ui"`
	Document     bool         `json:"document"`
	Modes        []RenderMode `json:"modes"`
	Slots        []Slot       `json:"slots"`
	LibraryAPI   string       `json:"library_api,omitempty"`
	Exports      []string     `json:"exports"`
	Dependencies []Dependency `json:"dependencies,omitempty"`
}

type Dependency struct {
	Key        string `json:"key"`
	Range      string `json:"range"`
	APIVersion string `json:"api_version"`
}

type LibraryPin struct {
	Key        string `json:"key"`
	Version    string `json:"version"`
	Digest     string `json:"digest"`
	APIVersion string `json:"api_version"`
}

type Policy struct {
	InsertSlots   []string `json:"insert_slots"`
	ArgumentPaths []string `json:"argument_paths"`
	BindingPaths  []string `json:"binding_paths"`
}

type Placement struct {
	ID        string          `json:"id"`
	ParentID  string          `json:"parent_id"`
	Slot      string          `json:"slot"`
	Feature   Pin             `json:"feature"`
	Mode      RenderMode      `json:"mode"`
	Arguments json.RawMessage `json:"arguments"`
	Bindings  json.RawMessage `json:"bindings"`
	Policy    Policy          `json:"policy"`
}

// Tree order defines sibling order. Parents precede children.
type Tree struct {
	Placements []Placement `json:"placements"`
}

type ParentPin struct {
	PageID     string `json:"page_id"`
	SnapshotID string `json:"snapshot_id"`
	Revision   int64  `json:"revision"`
}

// Insert adds a locally owned placement before a sibling, or at the end of its slot.
type Insert struct {
	Placement Placement `json:"placement"`
	BeforeID  string    `json:"before_id,omitempty"`
}

type Override struct {
	PlacementID string          `json:"placement_id"`
	Area        string          `json:"area"`
	Path        string          `json:"path"`
	Value       json.RawMessage `json:"value"`
}

type Edits struct {
	Inserts   []Insert   `json:"inserts"`
	Overrides []Override `json:"overrides"`
}

type Inheritance struct {
	Parent ParentPin `json:"parent"`
	Edits  Edits     `json:"edits"`
}

// PageConfig is the immutable structural payload of a single Website page.
// The effective tree is checked against the pinned parent and edits on save.
type PageConfig struct {
	FormatVersion int `json:"format_version"`
	Page          struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"page"`
	Tree           Tree         `json:"tree"`
	Inheritance    *Inheritance `json:"inheritance,omitempty"`
	DependencyLock []LibraryPin `json:"dependency_lock"`
}

const (
	PageFormatVersion = 4
	MaxPlacements     = 2048
	MaxDepth          = 32
)
