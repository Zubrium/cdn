package shopmanifest

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestManifest(t *testing.T) {
	f := Feature{Key: "ui.button", Version: "1.2.3", Asset: "button.zip", SHA256: strings.Repeat("a", 64)}
	assets := []Asset{{ID: 1, Name: "feature-shop.json"}, {ID: 2, Name: "button.zip"}}
	encode := func(m Manifest) []byte { b, _ := json.Marshal(m); return b }
	valid := Manifest{Format: 1, Features: []Feature{f}}
	if _, err := Decode(encode(valid), assets, 4096); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"duplicate JSON":  []byte(`{"format":1,"format":1,"features":[]}`),
		"unknown":         []byte(`{"format":1,"features":[],"extra":true}`),
		"trailing":        append(encode(valid), []byte("{}")...),
		"duplicate":       encode(Manifest{Format: 1, Features: []Feature{f, f}}),
		"invalid version": encode(Manifest{Format: 1, Features: []Feature{{Key: f.Key, Version: "01.0.0", Asset: f.Asset, SHA256: f.SHA256}}}),
		"missing asset":   encode(Manifest{Format: 1, Features: []Feature{{Key: f.Key, Version: f.Version, Asset: "other.zip", SHA256: f.SHA256}}}),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(data, assets, 4096); err == nil {
				t.Fatal("accepted invalid manifest")
			}
		})
	}
	if _, err := Decode(encode(valid), append(assets, assets[0]), 4096); err == nil {
		t.Fatal("ambiguous manifest")
	}
	if _, err := Decode(encode(valid), assets, 1); err == nil {
		t.Fatal("unbounded manifest")
	}
}
func TestSemverOrder(t *testing.T) {
	versions := []string{"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "2.0.0"}
	for i := 1; i < len(versions); i++ {
		c, err := Compare(versions[i-1], versions[i])
		if err != nil || c >= 0 {
			t.Fatalf("%s %s: %d %v", versions[i-1], versions[i], c, err)
		}
	}
	if c, _ := Compare("1.0.0+a", "1.0.0+b"); c != 0 {
		t.Fatal(c)
	}
	for _, v := range []string{"1", "1.0", "01.0.0", "1.0.0-01", "1.0.0-", "1.0.0+a..b"} {
		if ValidVersion(v) {
			t.Fatal(v)
		}
	}
}

func TestRepositoryNames(t *testing.T) {
	for _, name := range []string{".github", "widget", "widget.v2"} {
		if !ValidRepository(name) {
			t.Errorf("rejected %q", name)
		}
	}
	for _, name := range []string{".", "..", "owner/repo", "a%2fb", ""} {
		if ValidRepository(name) {
			t.Errorf("accepted %q", name)
		}
	}
}
