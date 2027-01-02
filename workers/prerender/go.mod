module github.com/Zubrium/cdn/workers/prerender

go 1.26.4

require github.com/Zubrium/cdn/pkg v0.0.0

require (
	github.com/google/uuid v1.6.0 // indirect
	golang.org/x/net v0.61.0
)

replace (
	github.com/Zubrium/cdn/engines/content v0.0.0 => ../../engines/content
	github.com/Zubrium/cdn/engines/forms v0.0.0 => ../../engines/forms
	github.com/Zubrium/cdn/engines/loader v0.0.0 => ../../engines/loader
	github.com/Zubrium/cdn/engines/router v0.0.0 => ../../engines/router
	github.com/Zubrium/cdn/engines/website v0.0.0 => ../../engines/website
	github.com/Zubrium/cdn/main v0.0.0 => ../../main
	github.com/Zubrium/cdn/pkg v0.0.0 => ../../pkg
	github.com/Zubrium/cdn/presentation/router v0.0.0 => ../../presentation/router
	github.com/Zubrium/cdn/workers/archive v0.0.0 => ../archive
	github.com/Zubrium/cdn/workers/media v0.0.0 => ../media
)
