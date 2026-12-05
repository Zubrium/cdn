package contracts

import "testing"

func TestIsPinnedDockerImageReference(t *testing.T) {
	validDigest := "sha256:" + "a1" + "b2" + "c3" + "d4" + "e5" + "f6" + "01" + "23" + "45" + "67" + "89" + "ab" + "cd" + "ef" + "01" + "23" + "45" + "67" + "89" + "ab" + "cd" + "ef" + "01" + "23" + "45" + "67" + "89" + "ab" + "cd" + "ef" + "01" + "23"
	for _, test := range []struct {
		name  string
		value string
		want  bool
	}{
		{name: "repository digest", value: "registry.example/worker@" + validDigest, want: true},
		{name: "local image ID", value: validDigest, want: true},
		{name: "mutable tag", value: "worker:latest", want: false},
		{name: "empty repository digest", value: "@" + validDigest, want: false},
		{name: "short digest", value: "sha256:abcd", want: false},
		{name: "non-hex digest", value: "sha256:" + string(make([]byte, 64)), want: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := IsPinnedDockerImageReference(test.value); got != test.want {
				t.Fatalf("IsPinnedDockerImageReference(%q) = %t, want %t", test.value, got, test.want)
			}
		})
	}
}
