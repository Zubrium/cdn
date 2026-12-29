package application

import "testing"

func TestPageTemplateShellSnapshot(t *testing.T) {
	t.Run("TEMPLATE-SHELL-001", func(t *testing.T) {
		TestPageTemplateConfigurationV1KeepsAnIndependentValidatedDocumentShell(t)
		TestPageTemplateDigestChangesWhenOnlyTheShellSnapshotChanges(t)
	})
}
