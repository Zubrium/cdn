// Package featurehost embeds the shared static-lifecycle JavaScript host.
package featurehost

import _ "embed"

//go:embed runtime.mjs
var source string

func Source() string { return source }
