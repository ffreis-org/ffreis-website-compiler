// Package versioncmd implements the `version` subcommand: it prints the
// compiler's build version and, with --json, a machine-readable capability
// manifest. The manifest exists so consumer CI (this compiler's site repos)
// can feature-detect what a specific compiler build supports — e.g. does it
// accept -content-source=dev, does it honour the per-page CSS convention —
// instead of grepping compiler source for strings that happen to indicate a
// feature today but are fragile to internal refactors (renamed packages, moved
// functions, reworded comments all break a source grep without changing
// behavior at all).
//
// The concrete failure this prevents: a site adopting the css/pages/<page>.css
// convention built green against a compiler ref that predated it and shipped
// every page unstyled, because nothing let the site assert the capability it
// depended on.
package versioncmd

import (
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"

	"ffreis-website-compiler/internal/buildcmd"
	"ffreis-website-compiler/internal/conventions"
	"ffreis-website-compiler/internal/sitegen"
)

// Version is the compiler's semver build version. It is deliberately left
// empty in source rather than set to a plausible-looking string: this
// package cannot know the real release version at edit time, and a
// hand-typed value would silently drift the moment an actual release is
// cut. A release build sets it via:
//
//	-ldflags "-X ffreis-website-compiler/internal/versioncmd.Version=<semver>"
//
// where <semver> comes from the git tag release-please cuts for this repo
// (see .release-please-config.json / .release-please-manifest.json). The
// Makefile's `install` target wires this up automatically from `git
// describe`. When Version is left unset (e.g. a plain `go run`), resolvedVersion
// falls back to the Go toolchain's own VCS-derived pseudo-version instead —
// see resolvedVersion for why -buildvcs=true matters for that path.
var Version string

// resolvedVersion returns Version if a release build set it via -ldflags,
// otherwise falls back to the module pseudo-version the Go toolchain
// computes from VCS info (e.g. "v0.0.0-20260904114111-88ea00041a6d+dirty"),
// which is accurate to the exact commit that was built. That fallback
// requires the build to have been invoked with -buildvcs=true: it is the
// default for `go build`/`go install`, but `go run` needs it passed
// explicitly, which is why every `version --json` call site in this repo's
// own Makefile and in consumer CI passes it. Falls back to "0.0.0-dev" only
// when neither is available, e.g. containers/Dockerfile.cli builds outside a
// git checkout (it copies go.mod/cmd/internal, not .git).
//
// Known gap: Go's own -buildvcs stamping can report a stale commit when built
// from a linked git worktree rather than a plain checkout — `git describe`
// itself stays correct there, which is exactly why the Makefile's VERSION uses
// `git describe` for -ldflags instead of relying on this fallback. A plain
// actions/checkout in CI, or a normal (non -worktree) local clone, is
// unaffected.
func resolvedVersion() string {
	if Version != "" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "0.0.0-dev"
}

// Manifest is the machine-readable shape emitted by `version --json`. Every
// field beyond Version is sourced from a real, current registry in this
// codebase (buildcmd.SectionNames, sitegen.TemplateFunctionNames, and the
// commands/capabilities lists below, each tied by comment to the
// internal/cli/cli.go switch or internal/buildcmd/options.go flag it
// mirrors) rather than being invented or hand-guessed.
type Manifest struct {
	// Version is the compiler build's version — see the Version var and
	// resolvedVersion.
	Version string `json:"version"`
	// Commands lists every top-level CLI verb internal/cli/cli.go dispatches
	// to (canonical names only, not aliases like "compile"/"web").
	Commands []string `json:"commands"`
	// Capabilities lists build features a consumer CI script might need to
	// feature-detect before passing a flag or relying on a behavior existing
	// in a given compiler build. See internal/buildcmd/options.go for the
	// flags these correspond to.
	Capabilities []string `json:"capabilities"`
	// ConventionRules lists the rule names validate-conventions knows, derived
	// from the rule registry rather than hand-maintained. A site's
	// conventions.yaml naming a rule this build does not have is already a loud
	// config error, so this is not needed to avoid a silent failure — it is here
	// so a fleet-wide audit can ask "which sites could adopt rule X" from the
	// manifest alone, without building each ref and parsing -list output.
	ConventionRules []string `json:"convention_rules"`
	// Sections lists the content sections the -disable-sections flag
	// currently recognizes (buildcmd.SectionNames()).
	Sections []string `json:"sections"`
	// TemplateFunctions lists the Go template helper functions available to
	// page templates (sitegen.TemplateFunctionNames()) — e.g. "required",
	// "dig", "trimSuffix". A website's templates can only use a helper if
	// it appears here for the compiler build in use.
	TemplateFunctions []string `json:"template_functions"`
}

// commands mirrors the subcommand set internal/cli/cli.go's Run switch
// dispatches to (excluding the "help"/"-h"/"--help" pseudo-command and
// aliases). Kept as an explicit list rather than introspected: cli.go
// imports this package to wire up "version" itself, so the reverse import
// would cycle. Update this list whenever a case is added to or removed from
// that switch.
var commands = []string{
	"build",
	"check-lang-parity",
	"export-site-data",
	"serve",
	"test-output",
	"validate-assets",
	"validate-conventions",
	"validate-css",
	"validate-sanity",
	"validate-site-data",
	"version",
}

// capabilities lists build features exposed by internal/buildcmd/options.go's
// current flag set, plus the site-data and asset-layout conventions a site
// author opts into in templates rather than on the command line.
//
// Inclusion criterion: a capability belongs here when a consumer could
// reasonably build against a compiler ref that lacks it and get a GREEN build
// with wrong output. That is why the recently-added conventions below are
// listed even though they are unconditional rather than flag-gated — they are
// precisely the ones whose silent absence on an older ref has already shipped
// broken pages. Long-standing unconditional transforms that predate every live
// consumer pin (LQIP, SVG inlining, fingerprinting) are deliberately not
// enumerated; adding them would invite drift without answering any real
// feature-detection question.
//
//   - asset-inlining: -inline-assets, -js-inline-threshold,
//     -js-shared-inline-threshold, -embed-fonts, -inline-body-css,
//     -raster-inline-threshold
//   - blog-posts: -posts-dir (Markdown blog post generation + RSS feed)
//   - clean-urls: -clean-urls
//   - content-source-dev: -content-source=dev (dev.ffreis.com-style builds
//     against real content paths; implies -allow-blanket-robots-disallow)
//   - content-source-mock: -content-source=mock (exempts /mock/ content
//     paths from the anti-leak guard)
//   - courses-pagination: -courses-file
//   - dev-data-injection: -dev-data (window.__devBuild; content-source!=prod only)
//   - external-asset-mirroring: -mirror-external-assets, -mirrored-assets-dir
//   - external-css-import-hoisting: external @import rules hoisted out of
//     inlined CSS into <link> tags with preconnect hints (transform.go's
//     hoistExternalCSSImports)
//   - fragment-pages: pages.<name>.fragment site-data key — emits the page's
//     body markup only, for a consumer that injects it client-side
//   - internal-pages: pages.<name>.internal site-data key — a template
//     rendered for validation but never written to disk (detail-page
//     templates that need a .Current* record)
//   - listings-detail-pages: -listings-file (/listings/<id>/ detail pages)
//   - output-tests: -run-output-tests, -output-test-manifest, the
//     test-output command
//   - passthrough-files: -passthrough-files (extra paths copied verbatim
//     into the output alongside the built-in well-known list)
//   - per-page-css: the css/pages/<pageName>.css convention, auto-linked into
//     that page only, including symlink-aliased files shared between pages
//   - per-page-css-pruning: -prune-unused-css-per-page, -css-safelist
//   - projects-pagination: -projects-file
//   - recaptcha-site-key-override: -recaptcha-site-key (replaces the
//     recaptcha_site_key site-data scalar per environment, injected after
//     contract validation)
//   - robots-safety-guard: -allow-blanket-robots-disallow /
//     checkRobotsTxtSafety's blanket-Disallow guard
//   - sanity-checks: -sanity, the validate-sanity command
//   - script-defer: local <script src> tags given defer automatically
//     (transform.go's injectScriptDefer)
//   - section-registry: -disable-sections, backed by buildcmd.SectionNames()
//     (see the Sections manifest field for the current names)
//   - sibling-base-paths: -sibling-base-paths
//   - sitemap-default-on: automatic sitemap.xml generation via
//     -sitemap-base-url / site data base_url fallback, with no sitemap
//     config file required
//   - srcset-generation: -generate-srcset (+ -srcset-widths, -srcset-quality,
//     -srcset-sizes, -cwebp-bin) — resizes local raster images into lossy
//     WebP candidates and injects a srcset/sizes pair. REQUIRES the cwebp
//     CLI on PATH: this is the compiler's first build-time dependency on an
//     external binary (no pure-Go encoder produces lossy WebP), so this
//     capability is exactly what a consumer CI should check for before
//     passing the flag to a compiler ref that may predate both the feature
//     and the toolchain requirement it brings.
//   - strict-contract: -strict-contract
//   - tracker-sdk-injection: -tracker-enabled (+ -tracker-sdk-version,
//     -tracker-site-id, -tracker-endpoint, -tracker-cdn-base)
var capabilities = []string{
	"asset-inlining",
	// A consumer that deletes its hand-written convention tests and relies on
	// `validate-conventions` instead would, against a compiler without it, get a
	// GREEN build enforcing nothing at all.
	"conventions-gates",
	"blog-posts",
	"clean-urls",
	"content-source-dev",
	"content-source-mock",
	"courses-pagination",
	"dev-data-injection",
	"external-asset-mirroring",
	"external-css-import-hoisting",
	"fragment-pages",
	"internal-pages",
	// A committed sitemap.xml whose <loc> entries ignore the build's base path
	// now FAILS the build. Against a ref without this check the same site builds
	// green and ships a sitemap pointing at URLs the deployment does not serve —
	// wrong output, no error, which is this list's inclusion criterion.
	"sitemap-base-path-check",
	// Before this, the default lazy-loading transform lazied EVERY unmarked
	// <img>, the page's first one included. A site built against a ref without
	// it gets a green build whose Largest Contentful Paint waits on a request
	// the browser could have started immediately — wrong output, no error.
	"lcp-image-priority",
	// And the <link rel="preload" as="image"> that goes with it, at the TOP of
	// <head>. Same criterion as its sibling above, and the same magnitude: with
	// CSS inlined, the <img> is tens of kilobytes past </head>, so a ref without
	// this builds green and still discovers its own LCP image last.
	"lcp-image-preload",
	"listings-detail-pages",
	// The -lqip-* flags (width, quality, blur, fade, matte, and -lqip=false
	// itself). A site passing one to a ref that predates them gets a loud
	// "flag provided but not defined" rather than wrong output, so this entry
	// is here to be asserted BEFORE the flag is added to a deploy, the same
	// reason "passthrough-files" is.
	"lqip-tuning",
	"output-tests",
	"passthrough-files",
	"per-page-css",
	"per-page-css-pruning",
	"projects-pagination",
	"recaptcha-site-key-override",
	"robots-safety-guard",
	"sanity-checks",
	"script-defer",
	"section-registry",
	"sibling-base-paths",
	"sitemap-default-on",
	"srcset-generation",
	"strict-contract",
	"tracker-sdk-injection",
}

// NewManifest builds the current capability manifest.
func NewManifest() Manifest {
	return Manifest{
		Version:           resolvedVersion(),
		Commands:          commands,
		Capabilities:      capabilities,
		ConventionRules:   conventions.RuleNames(),
		Sections:          buildcmd.SectionNames(),
		TemplateFunctions: sitegen.TemplateFunctionNames(),
	}
}

// Run implements the `version` subcommand: prints the build version, or with
// --json the full machine-readable capability manifest.
func Run(args []string, _ *slog.Logger) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "print the full capability manifest (version, commands, capabilities, sections, template_functions) as JSON instead of just the version string")
	if err := fs.Parse(args); err != nil {
		return err
	}

	manifest := NewManifest()

	if !*jsonOut {
		fmt.Println(manifest.Version)
		return nil
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(manifest)
}
