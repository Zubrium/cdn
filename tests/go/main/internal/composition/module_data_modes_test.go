package composition

import (
	"errors"
	"testing"

	"github.com/Zubrium/cdn/engines/content"
	"github.com/Zubrium/cdn/engines/forms"
	loader "github.com/Zubrium/cdn/engines/loader/features/files/application"
	"github.com/Zubrium/cdn/engines/router"
	"github.com/Zubrium/cdn/engines/website"
	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/main/internal/publication"
	"github.com/Zubrium/cdn/main/internal/retirement"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/workers/archive"
	"github.com/Zubrium/cdn/workers/media"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

func TestCDNModuleDataStorageDeclarations(t *testing.T) {
	descriptors := []contracts.RecordDescriptor{
		content.RecordDescriptor(), forms.RecordDescriptor(), loader.RecordDescriptor(),
		router.RecordDescriptor(), website.RecordDescriptor(), publication.ModuleDataDescriptor(),
		retirement.ModuleDataDescriptor(), archive.DataDescriptor(), media.DataDescriptor(),
	}
	for _, descriptor := range descriptors {
		if len(descriptor.Namespaces) == 0 {
			t.Errorf("%s has no namespaces", descriptor.OwnerID)
		}
		for _, namespace := range descriptor.Namespaces {
			if namespace.Mode != contracts.RecordStoragePersistent {
				t.Errorf("%s/%s must be persistent, got %q", descriptor.OwnerID, namespace.Name, namespace.Mode)
			}
		}
	}
}

func TestCDNRegistrationRejectsNonPersistentNamespaces(t *testing.T) {
	component := &coreComponent{runtime: &core.Runtime{}, dispatcher: &bus.Dispatcher{}}
	for _, mode := range []contracts.RecordStorageMode{"", contracts.RecordStorageEphemeral, "unknown"} {
		_, err := component.registerModuleData(contracts.RecordDescriptor{
			OwnerID: "engine.example", Namespaces: []contracts.RecordNamespace{{Name: "records", Mode: mode}},
		})
		if !errors.Is(err, errModuleDataScopeUnavailable) {
			t.Fatalf("mode %q: %v", mode, err)
		}
	}
}

func TestCDNRejectsEphemeralRecordRevisions(t *testing.T) {
	_, err := contractRecordResult(core.ModuleDataRecord{Revision: "e:0123456789abcdef0123456789abcdef:1"}, nil)
	if !errors.Is(err, contracts.ErrRecordUnavailable) {
		t.Fatalf("ephemeral revision: %v", err)
	}
	revision, err := core.PersistentModuleDataRevision(42)
	if err != nil {
		t.Fatal(err)
	}
	record, err := contractRecordResult(core.ModuleDataRecord{Revision: revision}, nil)
	if err != nil || record.Revision != 42 {
		t.Fatalf("persistent revision: %v, %v", record.Revision, err)
	}
	if _, err := core.PersistentModuleDataRevision(-1); err == nil {
		t.Fatal("negative revision accepted")
	}
}
