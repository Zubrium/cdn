module github.com/Zubrium/cdn/core

go 1.26.4

require (
	ariga.io/atlas v1.3.0
	github.com/aws/aws-sdk-go-v2 v1.36.3
	github.com/aws/aws-sdk-go-v2/config v1.29.9
	github.com/aws/aws-sdk-go-v2/credentials v1.17.62
	github.com/aws/aws-sdk-go-v2/service/s3 v1.78.1
	github.com/aws/smithy-go v1.22.2
	github.com/google/uuid v1.6.0
	github.com/jackc/pgx/v5 v5.7.2
)

require (
	github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream v1.6.10 // indirect
	github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.16.30 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.3.34 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.6.34 // indirect
	github.com/aws/aws-sdk-go-v2/internal/ini v1.8.3 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.3.34 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.12.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/checksum v1.6.2 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.12.15 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/s3shared v1.18.15 // indirect
	github.com/aws/aws-sdk-go-v2/service/sso v1.25.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssooidc v1.29.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/sts v1.33.17 // indirect
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.2 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	golang.org/x/crypto v0.58.0 // indirect
	golang.org/x/sync v0.24.0 // indirect
	golang.org/x/sys v0.49.0 // indirect
	golang.org/x/text v0.43.0 // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
	modernc.org/sqlite v1.64.0 // indirect
)

replace (
	github.com/Zubrium/cdn/engines/content v0.0.0 => ../engines/content
	github.com/Zubrium/cdn/engines/forms v0.0.0 => ../engines/forms
	github.com/Zubrium/cdn/engines/loader v0.0.0 => ../engines/loader
	github.com/Zubrium/cdn/engines/router v0.0.0 => ../engines/router
	github.com/Zubrium/cdn/engines/website v0.0.0 => ../engines/website
	github.com/Zubrium/cdn/main v0.0.0 => ../main
	github.com/Zubrium/cdn/pkg v0.0.0 => ../pkg
	github.com/Zubrium/cdn/presentation/admin/base v0.0.0 => ../presentation/admin/base
	github.com/Zubrium/cdn/presentation/admin/content v0.0.0 => ../presentation/admin/content
	github.com/Zubrium/cdn/presentation/admin/forms v0.0.0 => ../presentation/admin/forms
	github.com/Zubrium/cdn/presentation/admin/router v0.0.0 => ../presentation/admin/router
	github.com/Zubrium/cdn/presentation/adminui v0.0.0 => ../presentation/admin/ui
	github.com/Zubrium/cdn/presentation/fileapi v0.0.0 => ../presentation/admin/files
	github.com/Zubrium/cdn/presentation/router v0.0.0 => ../presentation/router
	github.com/Zubrium/cdn/presentation/sitesapi v0.0.0 => ../presentation/admin/sites
	github.com/Zubrium/cdn/workers/archive v0.0.0 => ../workers/archive
	github.com/Zubrium/cdn/workers/media v0.0.0 => ../workers/media
	github.com/Zubrium/cdn/workers/prerender v0.0.0 => ../workers/prerender
)
