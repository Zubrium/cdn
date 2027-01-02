module github.com/Zubrium/cdn/engines/content

go 1.26.4

require (
	github.com/Zubrium/cdn/pkg v0.0.0
	golang.org/x/text v0.43.0
)

require github.com/google/uuid v1.6.0 // indirect

replace (
	github.com/Zubrium/cdn/engines/forms v0.0.0 => ../forms
	github.com/Zubrium/cdn/engines/loader v0.0.0 => ../loader
	github.com/Zubrium/cdn/engines/router v0.0.0 => ../router
	github.com/Zubrium/cdn/engines/website v0.0.0 => ../website
	github.com/Zubrium/cdn/main v0.0.0 => ../../main
	github.com/Zubrium/cdn/pkg v0.0.0 => ../../pkg
	github.com/Zubrium/cdn/presentation/router v0.0.0 => ../../presentation/router
	github.com/Zubrium/cdn/workers/archive v0.0.0 => ../../workers/archive
	github.com/Zubrium/cdn/workers/media v0.0.0 => ../../workers/media
	github.com/Zubrium/cdn/workers/prerender v0.0.0 => ../../workers/prerender
)
