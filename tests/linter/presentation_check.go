package main

import "strings"

func isPresentationModule(modulePath string) bool {
	return strings.Contains(modulePath, "/presentation/") && !strings.HasPrefix(modulePath, "github.com/Zubrium/cdn/core/")
}
