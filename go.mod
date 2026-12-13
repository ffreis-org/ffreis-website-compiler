module ffreis-website-compiler

go 1.25.8

toolchain go1.26.12

require gopkg.in/yaml.v3 v3.0.1

require (
	// The fleet's shared SEO engine. internal/outputcheck, internal/sitemap and
	// the HTML tokenizer internal/conventions used (former
	// internal/conventions/htmlscan.go) were extracted into that repo and
	// generalized; this adopts them back rather than keeping two copies.
	//
	// It is PUBLIC as of 2026-12-13. It was private, and this comment used to
	// say CI must set GOPRIVATE and a git credential before any go command
	// reaching it -- that wiring existed in all 12 workflows here and is now
	// removed. A public module resolved through the public proxy is also
	// verified against the checksum database, which GOPRIVATE had been
	// switching off for this path.
	github.com/ffreis-org/ffreis-seo-core v0.1.0
	github.com/yuin/goldmark v1.8.2
	github.com/yuin/goldmark-meta v1.1.0
	golang.org/x/image v0.45.0
)

require gopkg.in/yaml.v2 v2.3.0 // indirect
