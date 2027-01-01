//go:build devfixtures

package devfixtures

import (
	"context"
	"errors"
	"testing"

	content "github.com/Zubrium/cdn/engines/content/presentation"
	forms "github.com/Zubrium/cdn/engines/forms/presentation"
	website "github.com/Zubrium/cdn/engines/website/presentation"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
	core "github.com/Zubrium/core/v3/presentation"
)

type fakeCore struct{ access map[string]core.AccessLevel }

func (f fakeCore) Identity() core.IdentityCapability { return fakeCore{access: f.access} }
func (f fakeCore) Sessions() core.SessionCapability  { return fakeCore{access: f.access} }
func (f fakeCore) GroupAuthorization() core.GroupAuthorizationCapability {
	return f
}
func (fakeCore) Authenticate(context.Context, string) (core.Session, core.Principal, error) {
	return core.Session{}, core.Principal{ID: "principal"}, nil
}
func (fakeCore) CurrentPrincipal(context.Context, core.Session) (core.Principal, error) {
	return core.Principal{ID: "principal"}, nil
}
func (fakeCore) CreateSession(_ context.Context, _ string, mode core.SessionMode) (core.CreatedSession, error) {
	if mode != core.SessionPersistent {
		return core.CreatedSession{}, errors.New("fixture requires persistent session")
	}
	return core.CreatedSession{Token: "ss_fixture"}, nil
}
func (fakeCore) AuthenticateSession(context.Context, string) (core.Session, core.Principal, error) {
	return core.Session{}, core.Principal{ID: "principal"}, nil
}
func (fakeCore) RevokeSession(context.Context, string) error { return nil }
func (f fakeCore) RequireGroupLevel(_ context.Context, _ core.Session, groups []string, level core.AccessLevel) error {
	for _, group := range groups {
		if f.access[group] < level {
			return core.ErrForbidden
		}
	}
	return nil
}

func configuredGroups() map[string]core.AccessLevel {
	return map[string]core.AccessLevel{
		"features": core.AccessLevelRead, "content": core.AccessLevelRead,
		forms.SchemaAccessGroup: core.AccessLevelRead, forms.SubmissionAccessGroup: core.AccessLevelRead,
	}
}

func TestFixtureReadsRequireCurrentDirectGroupAccess(t *testing.T) {
	authority := fakeCore{access: configuredGroups()}
	fixtures, err := New(authority, Config{ConfiguredGroups: configuredGroups()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := fixtures.Website.Authenticate(context.Background(), "valid")
	if err != nil {
		t.Fatal(err)
	}
	page, err := fixtures.Website.ListSnapshots(ctx, syntheticPageID, "", 20)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != syntheticSnapshotID || page.Items[0].PageID != syntheticPageID {
		t.Fatalf("read fixture page snapshots: page=%+v err=%v", page, err)
	}
	shell, err := fixtures.Website.GetDocumentShell(ctx)
	if err != nil {
		t.Fatalf("read fixture document shell: %v", err)
	}
	shellDigest, err := documentshell.Digest(documentshell.Standard())
	if err != nil || documentshell.Validate(shell.Configuration) != nil || shell.DraftRevision != 0 ||
		shell.PublishedRevision != 0 || shell.DraftDigest != shellDigest || shell.PublishedDigest != shellDigest {
		t.Fatalf("document shell fixture is not the validated revision-zero standard: shell=%+v err=%v", shell, err)
	}
	model, err := fixtures.Website.GetContentModel(ctx)
	if err != nil || !model.VerifyDigest() {
		t.Fatalf("read fixture content model: model=%+v err=%v", model, err)
	}
	shell, err := fixtures.Website.GetDocumentShell(ctx)
	wantShellDigest, digestErr := documentshell.Digest(documentshell.Standard())
	if err != nil || digestErr != nil || shell.DraftRevision != 0 || shell.PublishedRevision != 0 ||
		shell.DraftDigest != wantShellDigest || shell.PublishedDigest != wantShellDigest {
		t.Fatalf("read standard document shell fixture: shell=%+v digest_error=%v err=%v", shell, digestErr, err)
	}
	pageProjection, err := fixtures.Website.GetPagePlacementProjection(ctx, syntheticPageID, syntheticSnapshotID)
	if err != nil || pageProjection.PageID != syntheticPageID || !pageProjection.VerifyDigest() {
		t.Fatalf("read fixture page placement projection: projection=%+v err=%v", pageProjection, err)
	}
	projections := content.Projections{
		ContentModel: content.ContentModelProjection{Version: model.Version, ModelRevision: model.ModelRevision, Digest: model.Digest, DataModel: model.DataModel},
		Page: content.PagePlacementProjection{Version: pageProjection.Version, PageSnapshotID: pageProjection.PageSnapshotID, PageID: pageProjection.PageID,
			Revision: pageProjection.Revision, State: pageProjection.State, Placements: []content.Placement{}},
	}
	projections.Page.Digest, err = projections.Page.ComputeDigest()
	if err != nil {
		t.Fatalf("compute fixture Content page projection digest: %v", err)
	}
	workspace, err := fixtures.Content.GetWorkspace(ctx, projections)
	if err != nil || workspace.PageSnapshotID != syntheticSnapshotID || workspace.ModelDigest != model.Digest {
		t.Fatalf("read fixture content workspace: workspace=%+v err=%v", workspace, err)
	}

	denied, err := New(fakeCore{access: map[string]core.AccessLevel{}}, Config{ConfiguredGroups: configuredGroups()})
	if err != nil {
		t.Fatal(err)
	}
	deniedCtx, err := denied.Forms.Authenticate(context.Background(), "valid")
	if err != nil {
		t.Fatal(err)
	}
	deniedWebsiteCtx, err := denied.Website.Authenticate(context.Background(), "valid")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := denied.Website.GetDocumentShell(deniedWebsiteCtx); !errors.Is(err, website.ErrForbidden) {
		t.Fatalf("document shell fixture bypassed Website read access: %v", err)
	}
	if _, err := denied.Forms.ListSchemas(deniedCtx, "", 20); !errors.Is(err, forms.ErrForbidden) {
		t.Fatalf("missing group access was not denied: %v", err)
	}
}

func TestSnapshotDesignSystemFixtureRequiresWriteAccessAndReturnsCurrentTheme(t *testing.T) {
	configured := configuredGroups()
	configured["features"] = core.AccessLevelWrite
	fixtures, err := New(fakeCore{access: configured}, Config{ConfiguredGroups: configured})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := fixtures.Website.Authenticate(context.Background(), "valid")
	if err != nil {
		t.Fatal(err)
	}
	result, err := fixtures.Website.GetSnapshotDesignSystem(ctx, syntheticSnapshotID)
	if err != nil {
		t.Fatalf("get synthetic snapshot design system: %v", err)
	}
	if result.Snapshot.ID != syntheticSnapshotID || result.DesignSystem.FormatVersion != 1 ||
		result.DesignSystem.Groups == nil || result.DesignSystem.BaseTokens == nil ||
		result.DesignSystem.FeatureValues == nil || result.DesignSystem.Breakpoints == nil ||
		result.DesignSystem.Fonts == nil || result.FeatureTokens == nil {
		t.Fatalf("design system fixture is not a complete current response: %+v", result)
	}
	if _, err := fixtures.Website.GetSnapshotDesignSystem(ctx, "missing-snapshot"); !errors.Is(err, website.ErrNotFound) {
		t.Fatalf("unknown snapshot did not return not found: %v", err)
	}

	readOnly := configuredGroups()
	readFixtures, err := New(fakeCore{access: readOnly}, Config{ConfiguredGroups: readOnly})
	if err != nil {
		t.Fatal(err)
	}
	readCtx, err := readFixtures.Website.Authenticate(context.Background(), "valid")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readFixtures.Website.GetSnapshotDesignSystem(readCtx, syntheticSnapshotID); !errors.Is(err, website.ErrForbidden) {
		t.Fatalf("design system fixture bypassed write access: %v", err)
	}
}

func TestFixtureWritesNeverClaimPersistence(t *testing.T) {
	groups := configuredGroups()
	groups["features"] = core.AccessLevelWrite
	groups["content"] = core.AccessLevelWrite
	groups[forms.SchemaAccessGroup] = core.AccessLevelWrite
	groups[forms.SubmissionAccessGroup] = core.AccessLevelWrite
	fixtures, err := New(fakeCore{access: groups}, Config{ConfiguredGroups: groups})
	if err != nil {
		t.Fatal(err)
	}
	websiteContext, err := fixtures.Website.AuthenticateSession(context.Background(), "session")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixtures.Website.SaveContentModel(websiteContext, website.SaveContentModelRequest{ExpectedRevision: 1, DataModel: []byte(`{"synthetic":"request"}`)}); !errors.Is(err, website.ErrUnavailable) {
		t.Fatalf("Website fixture reported a successful model write: %v", err)
	}
	if _, err := fixtures.Website.CreateSnapshot(websiteContext, website.CreateSnapshotRequest{PageID: syntheticPageID, Name: "request body"}); !errors.Is(err, website.ErrUnavailable) {
		t.Fatalf("Website fixture reported a successful write: %v", err)
	}
	if _, err := fixtures.Website.AuthorizeDocumentShellRetry(websiteContext, 0, 0); err != nil {
		t.Fatalf("current shell retry revision pair was rejected: %v", err)
	}
	if _, err := fixtures.Website.AuthorizeDocumentShellRetry(websiteContext, 1, 0); !errors.Is(err, website.ErrConflict) {
		t.Fatalf("stale shell retry revision was accepted: %v", err)
	}
	if _, err := fixtures.Website.SaveDocumentShell(websiteContext, website.SaveDocumentShellRequest{Configuration: documentshell.Standard()}); !errors.Is(err, website.ErrUnavailable) {
		t.Fatalf("Website fixture reported a successful shell save: %v", err)
	}
	if _, err := fixtures.Website.PublishDocumentShell(websiteContext, website.PublishDocumentShellRequest{}); !errors.Is(err, website.ErrUnavailable) {
		t.Fatalf("Website fixture reported a successful shell publication: %v", err)
	}

	contentContext, err := fixtures.Content.Authenticate(context.Background(), "valid")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixtures.Content.SaveWorkspaceDraft(contentContext, content.Projections{}, content.SaveWorkspaceDraftRequest{Records: []content.RecordInput{{ClientKey: "request", EntityID: "request-entity", Values: map[string]any{"title": "not persisted"}}}}); !errors.Is(err, content.ErrUnavailable) {
		t.Fatalf("Content fixture reported a successful write: %v", err)
	}
	if _, err := fixtures.Content.SavePageSelections(contentContext, content.Projections{}, content.SavePageSelectionsRequest{}); !errors.Is(err, content.ErrUnavailable) {
		t.Fatalf("Content fixture reported a successful page-selection write: %v", err)
	}
	formsContext, err := fixtures.Forms.Authenticate(context.Background(), "valid")
	if err != nil {
		t.Fatal(err)
	}
	if err := fixtures.Forms.DeleteSubmission(formsContext, forms.DeleteSubmissionRequest{}); !errors.Is(err, forms.ErrUnavailable) {
		t.Fatalf("Forms fixture reported a successful write: %v", err)
	}
}

func TestFixtureConstructionRequiresConfiguredGroups(t *testing.T) {
	if _, err := New(fakeCore{access: configuredGroups()}, Config{ConfiguredGroups: map[string]core.AccessLevel{"features": core.AccessLevelRead}}); err == nil {
		t.Fatal("fixture runtime started with missing configured access groups")
	}
}
