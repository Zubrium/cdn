package application

import (
	"encoding/json"
	"testing"
)

func TestDomainIndependentMetadataRejectsDomainAndCanonicalURLFields(t *testing.T) {
	cases := []string{
		`{"formatVersion":1,"siteName":"Site","canonicalDomain":"https://old.example.test"}`,
		`{"formatVersion":1,"siteName":"Site","pages":{"home":{"canonical_origin":"https://old.example.test"}}}`,
		`{"formatVersion":1,"siteName":"Site","publicDomain":"old.example.test"}`,
	}
	for _, raw := range cases {
		if validDomainIndependentMetadata(json.RawMessage(raw)) {
			t.Errorf("domain-bound metadata accepted: %s", raw)
		}
	}
}

func TestDomainIndependentMetadataAcceptsSEOWithoutDomainFields(t *testing.T) {
	if !validDomainIndependentMetadata(json.RawMessage(`{"formatVersion":1,"siteName":"Site","language":"ru","noIndex":false,"pages":{"home":{"siteName":"Home","description":"Welcome"}},"template_source":{"id":"template-1"}}`)) {
		t.Fatal("host-independent SEO metadata was rejected")
	}
}
