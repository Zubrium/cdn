package contracts

import (
	"errors"
	"testing"
)

func TestAdminGroupAssignmentPreservesExplicitDeny(t *testing.T) {
	subject := AuthorizationSubject{SessionToken: "test-session"}
	denied := AccessLevelDenied
	request := AdminSetGroupAccessRequest{Subject: subject, PrincipalID: "principal", Group: "features", Level: &denied}
	operation := AdminSetGroupAccessOperation()
	if err := operation.Validate(request); err != nil {
		t.Errorf("explicit deny assignment was rejected: %v", err)
	}
	invalid := AccessLevelWrite + 1
	request.Level = &invalid
	if err := operation.Validate(request); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("unknown access level returned %v", err)
	}
	request.Level = nil
	if err := operation.Validate(request); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("missing access level returned %v", err)
	}
	t.Run("principal creation without grants", func(t *testing.T) {
		create := AdminCreatePrincipalOperation()
		if err := create.Validate(AdminCreatePrincipalRequest{Subject: subject, Input: CreatePrincipalInput{Name: "new user"}}); err != nil {
			t.Errorf("creating a principal without access grants failed: %v", err)
		}
	})
}
