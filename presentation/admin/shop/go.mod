module github.com/Zubrium/cdn/presentation/admin/shop

go 1.26.4

require (
 github.com/Zubrium/cdn/pkg v0.0.0
 github.com/Zubrium/cdn/presentation/httpauth v0.0.0
)
replace github.com/Zubrium/cdn/pkg v0.0.0 => ../../../pkg
replace github.com/Zubrium/cdn/presentation/httpauth v0.0.0 => ../../httpauth
