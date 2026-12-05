package contracts

import "regexp"

var pinnedDockerImageReference = regexp.MustCompile(`^([^@[:space:]]+@)?sha256:[a-f0-9]{64}$`)

// IsPinnedDockerImageReference accepts either a canonical repository digest
// or an immutable local Docker image ID. Mutable tags are never accepted.
func IsPinnedDockerImageReference(reference string) bool {
	return pinnedDockerImageReference.MatchString(reference)
}
