module ffreis-website-compiler

go 1.25.8

toolchain go1.26.12

require gopkg.in/yaml.v3 v3.0.1

require (
	// PRIVATE ffreis-org module. internal/outputcheck, internal/sitemap and the
	// HTML tokenizer internal/conventions used (former internal/conventions/
	// htmlscan.go) were extracted into this repo and generalized; this adopts
	// those back rather than keeping two copies. CI must set GOPRIVATE and a
	// git credential before any `go build`/`go test`/`go vet` that reaches
	// this module -- see devops-go-ci.yml's goprivate wiring for the pattern,
	// mirrored from ffreis-seo-lambdas-go.
	github.com/ffreis-org/ffreis-seo-core v0.1.0
	github.com/yuin/goldmark v1.8.2
	github.com/yuin/goldmark-meta v1.1.0
	golang.org/x/image v0.45.0
)

require gopkg.in/yaml.v2 v2.3.0 // indirect
