package composition

import (
	"testing"

	"github.com/Zubrium/cdn/engines/content/presentation"
)

func TestContentBuildProjectionPreservesPinnedRecordsAndSelections(t *testing.T) {
	publication := presentation.PublishedContent{
		SnapshotID: "01938f7a-68af-7c20-a51d-78b6ca125399",
		Locale:     "en-US", ContentRevision: 17,
		Records: []presentation.Record{{
			ID: "record-1", TranslationID: "translation-1", Locale: "en-US",
			EntityID: "article", SortOrder: 3, Values: map[string]any{"title": "Pinned title"},
		}},
		Selections: []presentation.Selection{{
			PageID: "01938f7a-68af-7c20-a51d-78b6ca125399", PlacementID: "placement-1",
			InputKey: "articles", Mode: "ids", RecordIDs: []string{"record-1"},
		}},
	}

	result, err := contentBuildProjectionResponse(publication)
	if err != nil {
		t.Fatal(err)
	}
	if result.PublicationRevision != publication.ContentRevision || result.SelectionDigest == "" {
		t.Fatalf("publication identity was lost: %+v", result)
	}
	if len(result.Records) != 1 || result.Records[0].Values["title"] != "Pinned title" {
		t.Fatalf("published records were not carried through the build bridge: %+v", result.Records)
	}
	if len(result.Selections) != 1 || result.Selections[0].PageID != publication.Selections[0].PageID ||
		result.Selections[0].RecordIDs[0] != "record-1" {
		t.Fatalf("page-scoped published selections were not carried through the build bridge: %+v", result.Selections)
	}
}
