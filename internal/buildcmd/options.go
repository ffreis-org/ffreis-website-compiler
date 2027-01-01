package buildcmd

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"ffreis-website-compiler/internal/cmdutil"
)

// Content source values for -content-source.
const (
	contentSourceProd = "prod"
	contentSourceMock = "mock"
)

type buildOptions struct {
	websiteRoot    string
	assetsDir      string
	templatesDir   string
	sitemapConfig  string
	sitemapBaseURL string
	siteDataSource string
	outDir         string
	postsDir       string
	projectsFile   string
	coursesFile    string
	listingsFile   string
	// contentSource is "prod" (default) or "mock". When "prod", the build fails
	// if any content path contains /mock/ — prevents mock data reaching prod by
	// accident. Set to "mock" explicitly to opt in to dev content.
	contentSource string
	// allowBlanketRobotsDisallow opts out of checkRobotsTxtSafety's guard
	// against a committed robots.txt that disallows all crawlers on a non-mock
	// (real content) build. False by default: such a robots.txt fails the
	// build instead of silently shipping to prod.
	allowBlanketRobotsDisallow bool
	itemsPerPage               int
	copyAssets                 bool
	inlineAssets               bool
	jsInlineThreshold          int
	jsSharedInlineThreshold    int             // -1 = disabled; use jsInlineThreshold for all scripts
	sharedScripts              map[string]bool // populated at runtime by collectSharedScripts
	embedFonts                 bool
	inlineBodyCSS              bool
	// cssPrune, when enabled, drops CSS rules from an inlined <head> stylesheet
	// whose selectors don't match anything in that specific page's rendered
	// HTML — so a page carries only the CSS it actually needs instead of a
	// shared stylesheet's full contents. See cssprune.go. Off by default:
	// this changes page output, so sites opt in deliberately.
	cssPrune cssPruneOptions
	// cssSafelistPath is the resolved path to the safelist YAML file (flag
	// override or the <website-root>/src/data/css-safelist.yaml default).
	// Loaded into cssPrune.safelist by loadCSSSafelist in prepareBuild, once
	// resolveBuildPaths has determined the data dir.
	cssSafelistPath string
	// assetsIgnore lists glob patterns (path.Match syntax, matched against a
	// local CSS/JS file's path relative to assetsDir — e.g. "js/examples/*.js")
	// that validateAssetUsage exempts from its unused-asset check: files the
	// site genuinely keeps for a reason other than a page loading them (type
	// declarations, example/test scripts a different tool runs), which would
	// otherwise fail the build just for sitting in assetsDir unreferenced.
	assetsIgnore []string
	// passthroughFiles lists extra paths (relative to assetsDir, files or
	// directories) copied verbatim into the output alongside the hardcoded
	// well-known list (favicon.ico, robots.txt, sitemap.xml, llms.txt,
	// humans.txt, ld/, .well-known/) — e.g. a static demo page that isn't a
	// compiler-rendered template and has no other way to reach the output.
	passthroughFiles      []string
	rasterInlineThreshold int
	// includeDrafts publishes entries marked `draft: true`. Off by default --
	// the whole point of the flag is that the safe state needs no argument,
	// so a forgotten flag withholds a draft rather than publishing one.
	includeDrafts bool
	// generateSrcset, when true, generates resized lossy WebP variants
	// (srcsetWidths, plus the source image's own width as an uncapped top
	// rung) for local raster <img> tags wide enough to benefit, and injects
	// srcset/sizes attributes — see srcset.go. Off by default: an existing
	// site's build output is byte-for-byte unchanged until this is set.
	//
	// Requires the cwebp CLI (system package "webp") on PATH — see
	// -cwebp-bin — because no pure-Go encoder produces lossy WebP today;
	// golang.org/x/image/webp (already a dependency, used by lqip.go) is
	// decode-only. This is the compiler's first build-time dependency on an
	// external binary; see .claude/reference/automatic-page-transforms.md.
	generateSrcset bool
	srcsetWidths   []int // ascending, validated in parseBuildOptions
	srcsetQuality  int   // cwebp -q value, 0-100
	srcsetSizes    string
	cwebpBin       string
	// srcsetGen is populated by prepareBuild from the fields above (nil when
	// generateSrcset is false) and carries the cross-page dedup cache so the
	// same source image is only ever encoded once per build — see srcset.go.
	// Mirrors sharedScripts below: a field populated at runtime rather than
	// directly by flag parsing, read by transformPage via opts.
	srcsetGen *srcsetGenerator

	// lcpImagePreload controls injectLCPImagePreload. On by default; a site
	// turns it off when it hand-authors its own image hints, or when a build
	// is being compared against a frozen markup reference that predates the
	// transform (vanessa-sogari-website's design-parity gate does exactly
	// that -- a delivery hint counted as a skeleton node would read as design
	// drift and fail a floor that only ratchets up).
	lcpImagePreload bool
	// lqip configures the blur-up placeholder pass (lqip.go): whether it runs
	// at all, the placeholder's pixel width, its JPEG quality, the CSS blur
	// and fade applied while the real image loads, and the colour transparent
	// source pixels are flattened onto. Defaults come from
	// defaultLQIPOptions(); the -lqip-* flags override each field.
	lqip                 lqipOptions
	siblingBasePaths     []string
	runtimePrefixes      []string
	mirrorExternalAssets bool
	mirroredAssetsDir    string
	enableSanity         bool
	strictContract       bool
	runOutputTests       bool
	outputTestManifest   string
	// disabledSections lists content sections (see sectionTable in sections.go
	// for the current set) to hide: their pages, nav/footer entries, home-page
	// blocks, and sitemap URLs are omitted. Injected into siteData as
	// sections.<name>: false AFTER contract validation, so it needs no contract
	// entry and cannot dangle.
	disabledSections []string
	// recaptchaSiteKey overrides the recaptcha_site_key site-data value for this
	// build — e.g. a dev deployment using Google's always-passing test key while
	// the data repo carries the production key. Written into siteData AFTER
	// contract validation, so it needs no contract entry and cannot trip the
	// strict site-data layer merge, which rejects the same scalar being defined
	// by two layers. Empty (the default) leaves the data-repo value in place.
	recaptchaSiteKey string
	// basePath mirrors site_data["base_path"] (e.g. "/en") and is populated by
	// the build command after siteData is loaded. It is prepended to absolute
	// asset references emitted by fingerprintLocalAssets so they remain
	// reachable when the site is deployed under a path prefix.
	basePath string
	// Tracker SDK injection. When trackerEnabled is true the compiler injects a
	// <script> tag pointing at cdn.ffreis.com plus a Tracker.init(...) snippet
	// before </head> on every rendered page. Sourced from per-site inventory.
	trackerEnabled    bool
	trackerSDKVersion string
	trackerSiteID     string
	trackerEndpoint   string
	trackerCDNBase    string // override (mostly for tests); empty uses cdn.ffreis.com
	// devData enables injection of window.__devBuild before </head> on every
	// rendered page. devDataJSON holds the pre-serialised JSON payload built from
	// siteData + content after loading; it is populated by buildDevDataPayload and
	// stored here so transformPage can inject it without re-reading siteData.
	devData     bool
	devDataJSON string
}

// disableSectionsHelpText builds the -disable-sections flag's usage string
// from sectionNames() so the list of valid section names can never drift from
// what pageSection/sectionForPath (sections.go) actually recognize.
func disableSectionsHelpText() string {
	return fmt.Sprintf(
		"comma-separated content sections to hide entirely (%s): drops their pages, nav/footer links, home-page blocks and sitemap entries",
		strings.Join(sectionNames(), ","),
	)
}

func parseBuildOptions(args []string) (buildOptions, error) {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)

	var opts buildOptions
	var assetsDirFlag string
	var siteDirFlag string
	var templatesDirFlag string

	fs.StringVar(&opts.websiteRoot, "website-root", ".", "website project root; expects <website-root>/src/{assets,templates} (legacy fallback: <website-root>/{site,templates})")
	fs.StringVar(&assetsDirFlag, "assets-dir", "", "path to source assets folder (defaults to <website-root>/src/assets, then <website-root>/site)")
	fs.StringVar(&siteDirFlag, "site-dir", "", "legacy alias for -assets-dir")
	fs.StringVar(&templatesDirFlag, "templates-dir", "", "path to templates root folder (defaults to <website-root>/src/templates, then <website-root>/templates)")
	fs.StringVar(&opts.sitemapConfig, "sitemap-config", "", "optional path to sitemap YAML config; defaults to <website-root>/sitemap.yaml if present")
	fs.StringVar(&opts.sitemapBaseURL, "sitemap-base-url", "", "optional base URL for automatic sitemap.xml generation when no sitemap config file is found")
	fs.StringVar(&opts.siteDataSource, "site-data", "", "optional site data source override; supports file/URL sources or a directory containing YAML layers")
	fs.StringVar(&opts.outDir, "out", "dist", "output directory for generated static site")
	fs.BoolVar(&opts.copyAssets, "copy-assets", true, "copy static assets from assets dir into output")
	fs.BoolVar(&opts.inlineAssets, "inline-assets", false, "inline local css/js/images into each html for self-contained pages")
	fs.IntVar(&opts.jsInlineThreshold, "js-inline-threshold", defaultJSInlineThreshold, "inline local <script src> files smaller than this many bytes as <script> blocks; 0 to disable")
	fs.IntVar(&opts.jsSharedInlineThreshold, "js-shared-inline-threshold", -1, "for JS files referenced by more than one page, only inline if smaller than this many bytes; -1 to disable (all JS uses -js-inline-threshold regardless of page count)")
	fs.BoolVar(&opts.embedFonts, "embed-fonts", false, "embed font files (woff2/woff/ttf/otf/eot) as base64 data URIs in inlined CSS; eliminates font files from dist but increases HTML size")
	fs.BoolVar(&opts.inlineBodyCSS, "inline-body-css", false, "inline body <link rel=stylesheet> as <style> blocks instead of deferred external links; eliminates CSS files from dist but prevents cross-page CSS cache reuse")
	fs.BoolVar(&opts.cssPrune.enabled, "prune-unused-css-per-page", false, "drop CSS rules from an inlined <head> stylesheet whose selectors don't match anything in that page's rendered HTML, so each page's inline <style> carries only what it needs; see -css-safelist for classes/attributes a client script adds after load, which must be declared there or their rules will be pruned")
	var cssSafelistFlag string
	fs.StringVar(&cssSafelistFlag, "css-safelist", "", "path to a YAML file listing selector substrings (class/attribute patterns a client script toggles after load, e.g. .active, [hidden]) that -prune-unused-css-per-page always keeps regardless of static HTML presence; defaults to <website-root>/src/data/css-safelist.yaml if present")
	fs.IntVar(&opts.rasterInlineThreshold, "raster-inline-threshold", 0, "inline local raster <img> files smaller than this many bytes as base64 data URIs; 0 to disable; skips LQIP-processed images and SVGs")
	fs.BoolVar(&opts.includeDrafts, "include-drafts", false, "publish posts, projects and courses marked `draft: true` in their own data; off by default, so a draft stays unpublished without anyone remembering a flag. Drafts are filtered at load time, so a withheld entry reaches no surface at all -- no detail page, listing entry, home carousel slot, RSS item, sitemap URL, or copied image tree")
	fs.BoolVar(&opts.generateSrcset, "generate-srcset", false, "generate resized lossy WebP srcset candidates for local raster <img> tags wide enough to benefit (see -srcset-widths), and inject srcset/sizes attributes; each candidate gets the same content-hash fingerprint+copy treatment as every other local asset. REQUIRES the cwebp CLI (system package \"webp\") on PATH -- see -cwebp-bin; the build fails fast with an actionable error if it is missing. Off by default: existing build output is unchanged until this is set")
	var srcsetWidthsFlag string
	fs.StringVar(&srcsetWidthsFlag, "srcset-widths", "480,960", "comma-separated ascending pixel widths for -generate-srcset candidates, narrowest first; the source image's own intrinsic width is always added as an uncapped top rung, and a configured width >= that intrinsic width is dropped (never upscaled). Only used when -generate-srcset is set")
	fs.IntVar(&opts.srcsetQuality, "srcset-quality", 80, "cwebp -q value (0-100) for -generate-srcset candidates. Only used when -generate-srcset is set")
	fs.StringVar(&opts.srcsetSizes, "srcset-sizes", "100vw", "sizes attribute value written on every <img> -generate-srcset adds a srcset to; this compiler has no page-layout information, so one site-wide value is the opt-in's extent of art-direction. An <img> whose template already wrote a sizes attribute keeps it unchanged. Only used when -generate-srcset is set")
	fs.StringVar(&opts.cwebpBin, "cwebp-bin", "cwebp", "name or path of the cwebp binary used to encode -generate-srcset candidates. Only used when -generate-srcset is set")
	fs.BoolVar(&opts.lcpImagePreload, "lcp-image-preload", true, "inject a <link rel=\"preload\" as=\"image\"> at the top of <head> for the page's fetchpriority=\"high\" image, so the preload scanner finds it without parsing the inlined stylesheet first; -lcp-image-preload=false to opt out")

	// LQIP (blur-up placeholders for loading="eager" images). On by default —
	// these flags tune it, and -lqip=false is the opt-out. The defaults are
	// the same constants defaultLQIPOptions() reads, so the two cannot drift.
	fs.BoolVar(&opts.lqip.enabled, "lqip", true, "generate a tiny blurred placeholder for each local loading=\"eager\" raster image and swap in the full image once it loads; -lqip=false ships the real src directly, which a site whose CSS sizes an image from its intrinsic dimensions may need (a placeholder's intrinsic size is the placeholder's)")
	fs.IntVar(&opts.lqip.width, "lqip-width", defaultLQIPWidth, fmt.Sprintf("width in pixels of the inlined blur-up placeholder (height follows the source's aspect ratio; a narrower source is never upscaled). Bigger is a better preview and more base64 in every page that shows the image; max %d", maxLQIPWidth))
	fs.IntVar(&opts.lqip.quality, "lqip-quality", defaultLQIPQuality, "JPEG quality (1-100) of the inlined blur-up placeholder; low on purpose, since the result is blurred before anyone sees it")
	fs.Float64Var(&opts.lqip.blur, "lqip-blur", defaultLQIPBlur, "CSS blur radius in px applied to the placeholder while the real image loads; 0 ships a visibly pixelated preview instead")
	fs.IntVar(&opts.lqip.fadeMS, "lqip-fade-ms", defaultLQIPFadeMS, "milliseconds the placeholder's blur takes to clear once the full image has loaded; 0 clears it instantly")
	var lqipMatteFlag string
	fs.StringVar(&lqipMatteFlag, "lqip-matte", defaultLQIPMatte, "hex colour (#rgb or #rrggbb) that transparent source pixels are flattened onto, since JPEG has no alpha channel; default white suits a light page ground, a dark-ground site should pass its own background")
	var siblingBasePathsFlag string
	fs.StringVar(&siblingBasePathsFlag, "sibling-base-paths", "", "comma-separated URL prefixes of sibling deployments sharing the same CloudFront distribution (e.g. 'en,jp'); links under these prefixes are skipped by the internal link checker")
	var runtimePrefixesFlag string
	fs.StringVar(&runtimePrefixesFlag, "runtime-prefixes", "", "comma-separated URL prefixes served by a non-static origin behind the same hostname (e.g. '/api/'); links under these prefixes are skipped by the internal link checker because no file is ever compiled for them. Merged with any declared in site data under runtime_prefixes. A bare '/' is rejected")
	var disableSectionsFlag string
	fs.StringVar(&disableSectionsFlag, "disable-sections", "", disableSectionsHelpText())
	var enableSectionsFlag string
	fs.StringVar(&enableSectionsFlag, "enable-sections", "", "comma-separated content sections to turn ON for this build, overriding their declared default in <website-root>/flags/flags.json. Requires that registry to declare section_<name> gates: without declared gates sections are already on by default and this flag would be meaningless, so passing it is an error rather than a silent no-op. -disable-sections wins on conflict")
	fs.StringVar(&opts.recaptchaSiteKey, "recaptcha-site-key", "", "override the recaptcha_site_key value coming from site data (e.g. Google's always-passing test key on a dev build while the data repo holds the production key); injected after contract validation, so it needs no contract entry and cannot conflict with the strict site-data layer merge; empty leaves the site-data value in place")
	var assetsIgnoreFlag string
	fs.StringVar(&assetsIgnoreFlag, "assets-ignore", "", "comma-separated glob patterns (path.Match syntax, relative to the assets dir — e.g. 'js/examples/*.js,js/ports/*.js') exempting local css/js files from the unused-asset check: files kept for a reason other than a page loading them (type declarations, scripts a different tool runs)")
	var passthroughFilesFlag string
	fs.StringVar(&passthroughFilesFlag, "passthrough-files", "", "comma-separated extra paths (relative to the assets dir, files or directories) copied verbatim into the output alongside the built-in well-known list (favicon.ico, robots.txt, sitemap.xml, llms.txt, humans.txt, ld/, .well-known/) — e.g. a static demo page that isn't a compiler-rendered template")
	fs.BoolVar(&opts.mirrorExternalAssets, "mirror-external-assets", false, "download external css/js/image/font assets into output and rewrite references to local copies")
	fs.StringVar(&opts.mirroredAssetsDir, "mirrored-assets-dir", "external", "subdirectory inside output for mirrored external assets")
	fs.BoolVar(&opts.enableSanity, "sanity", true, "fail the build if generic sanity checks fail (site contract + invariants + asset reachability)")
	fs.BoolVar(&opts.strictContract, "strict-contract", true, "fail if any allowed contract path is not referenced by any template (disable for local dev with in-progress templates)")
	fs.BoolVar(&opts.runOutputTests, "run-output-tests", false, "run the website-owned compiled-output manifest after a successful build")
	fs.StringVar(&opts.outputTestManifest, "output-test-manifest", "", "website-owned output test manifest; defaults to tests/output.yaml under website-root when -run-output-tests is set")
	fs.StringVar(&opts.postsDir, "posts-dir", "", "path to blog posts directory (posts/<slug>/index.md layout); enables Markdown blog post generation and RSS feed when set")
	fs.StringVar(&opts.projectsFile, "projects-file", "", "path to projects.yaml (ffreis-projects repo); enables /projects/ paginated page generation when set")
	fs.StringVar(&opts.coursesFile, "courses-file", "", "path to courses.yaml (ffreis-courses repo); enables /courses/ paginated page generation when set")
	fs.StringVar(&opts.listingsFile, "listings-file", "", "path to a listings YAML file (shaped as a top-level \"listings:\" key); enables /listings/<id>/ detail-page generation when set")
	fs.StringVar(&opts.contentSource, "content-source", contentSourceProd, `content source: "prod" (default) or "mock". When "prod", any content path containing /mock/ is a fatal error so mock data cannot reach production by accident.`)
	fs.BoolVar(&opts.allowBlanketRobotsDisallow, "allow-blanket-robots-disallow", false, "allow a committed robots.txt that disallows all crawlers under User-agent: * even on a non-mock (real content) build; without this flag, such a robots.txt fails the build so a dev-only block cannot silently ship to prod")
	fs.IntVar(&opts.itemsPerPage, "items-per-page", 12, "number of items per paginated page for projects, courses, and blog")

	fs.BoolVar(&opts.trackerEnabled, "tracker-enabled", false, "inject the ffreis-tracker-sdk script tag + Tracker.init(...) before </head>; requires -tracker-sdk-version, -tracker-site-id, -tracker-endpoint")
	fs.StringVar(&opts.trackerSDKVersion, "tracker-sdk-version", "", "semver of the SDK to load from the CDN (e.g. 1.0.0); pinned per site in inventory.yaml")
	fs.StringVar(&opts.trackerSiteID, "tracker-site-id", "", "site identifier passed to Tracker.init (e.g. ffreis, petlook)")
	fs.StringVar(&opts.trackerEndpoint, "tracker-endpoint", "", "ingestion endpoint passed to Tracker.init (e.g. https://events.example.com)")
	fs.StringVar(&opts.trackerCDNBase, "tracker-cdn-base", "", "override the CDN base URL for the SDK script (defaults to https://cdn.ffreis.com)")
	fs.BoolVar(&opts.devData, "dev-data", false, "inject window.__devBuild JSON before </head> on every page; for dev.ffreis.com only — never pass on prod builds")

	// -clean-urls is accepted and ignored, not deleted outright. Extension-free
	// output is unconditional now, but ffreis-website-deployer passes this flag
	// UNCONDITIONALLY (deploy.yml, hardcoded — not read from inventory), so simply
	// removing it would fail every deploy with "flag provided but not defined" the
	// moment any site pinned this version. Dropping it from the deployer instead
	// is worse: an older pinned compiler defaults to FLAT output without it, so
	// that change silently reshapes the URLs of every site still on v1.x.
	//
	// Accepting it costs nothing and removes the alternative anyway: there is no
	// value of this flag that produces flat output. `-clean-urls=false` is a hard
	// error rather than a silent no-op, because it is the one spelling that asks
	// for the behaviour that no longer exists, and answering it with silence is
	// how a caller ends up believing it got what it asked for.
	//
	// Remove this flag once the deployer stops passing it AND no inventory entry
	// pins a compiler older than this release.
	cleanURLsCompat := fs.Bool("clean-urls", true,
		"deprecated and ignored: extension-free URLs are unconditional. Accepted so existing callers keep working; -clean-urls=false is rejected")

	if err := fs.Parse(args); err != nil {
		return buildOptions{}, err
	}

	if !*cleanURLsCompat {
		return buildOptions{}, fmt.Errorf("-clean-urls=false is no longer supported: " +
			"every page but the index is emitted as <name>/index.html and served extension-free. " +
			"Remove the flag; authored .html hrefs are rewritten automatically")
	}

	if err := assertNoMockContent(opts.contentSource,
		opts.postsDir, opts.projectsFile, opts.coursesFile, opts.listingsFile); err != nil {
		return buildOptions{}, err
	}

	if opts.generateSrcset {
		widths, err := parseSrcsetWidths(srcsetWidthsFlag)
		if err != nil {
			return buildOptions{}, err
		}
		if len(widths) == 0 {
			return buildOptions{}, fmt.Errorf("-srcset-widths: at least one width is required when -generate-srcset is set")
		}
		opts.srcsetWidths = widths
		if opts.srcsetQuality < 0 || opts.srcsetQuality > 100 {
			return buildOptions{}, fmt.Errorf("-srcset-quality: must be between 0 and 100, got %d", opts.srcsetQuality)
		}
		if strings.TrimSpace(opts.cwebpBin) == "" {
			return buildOptions{}, fmt.Errorf("-cwebp-bin: must not be empty")
		}
	}

	matte, err := parseHexRGB(lqipMatteFlag)
	if err != nil {
		return buildOptions{}, fmt.Errorf("-lqip-matte: %w", err)
	}
	opts.lqip.matte = matte
	if err := opts.lqip.validate(); err != nil {
		return buildOptions{}, err
	}

	if assetsDirFlag == "" && siteDirFlag != "" {
		assetsDirFlag = siteDirFlag
	}
	opts.assetsDir = assetsDirFlag
	opts.templatesDir = templatesDirFlag
	opts.cssSafelistPath = cssSafelistFlag

	opts.siblingBasePaths = splitCommaList(siblingBasePathsFlag)
	opts.runtimePrefixes = splitCommaList(runtimePrefixesFlag)
	// Section gating resolves against the site's flag registry when that
	// registry declares section_<name> gates. The difference between the modes
	// is the entire point of the gates: with none declared, absent
	// configuration means "publish everything"; with them, absent
	// configuration means each section's declared default, which for a
	// not-ready section is off. A registry carrying only adapter/value flags
	// has adopted nothing here and keeps the legacy behaviour. See
	// sectiongates.go.
	disabledSections, err := resolveSectionGates(
		findFlagRegistry(opts.websiteRoot),
		splitCommaList(enableSectionsFlag),
		splitCommaList(disableSectionsFlag),
	)
	if err != nil {
		return buildOptions{}, err
	}
	opts.disabledSections = disabledSections
	opts.assetsIgnore = splitCommaList(assetsIgnoreFlag)
	opts.passthroughFiles = splitCommaList(passthroughFilesFlag)

	return opts, nil
}

// splitCommaList splits a comma-separated flag value into a trimmed,
// empty-entry-free slice — shared by every flag that accepts a
// comma-separated list (sibling base paths, disabled sections, assets-ignore
// globs, passthrough files). Returns nil for an empty or all-empty input, so
// an unset flag leaves the corresponding buildOptions field at its zero value.
func splitCommaList(s string) []string {
	var result []string
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			result = append(result, item)
		}
	}
	return result
}

// parseSrcsetWidths parses -srcset-widths into a strictly ascending slice of
// positive pixel widths. Ascending is enforced (rather than sorted
// silently) because a descending or repeated entry is almost certainly a
// typo, and candidateWidths (srcset.go) relies on ascending order to append
// the source image's own width as the final, uncapped rung without a
// separate dedup pass.
func parseSrcsetWidths(s string) ([]int, error) {
	var widths []int
	for _, part := range splitCommaList(s) {
		w, err := strconv.Atoi(part)
		if err != nil {
			return nil, fmt.Errorf("-srcset-widths: %q is not an integer", part)
		}
		if w <= 0 {
			return nil, fmt.Errorf("-srcset-widths: %d is not a positive pixel width", w)
		}
		if len(widths) > 0 && w <= widths[len(widths)-1] {
			return nil, fmt.Errorf("-srcset-widths: widths must be strictly ascending (%d after %d)", w, widths[len(widths)-1])
		}
		widths = append(widths, w)
	}
	return widths, nil
}

func resolveBuildPaths(opts buildOptions) (assetsDir string, templatesDir string, err error) {
	assetsDir = opts.assetsDir
	templatesDir = opts.templatesDir
	if assetsDir != "" && templatesDir != "" {
		return assetsDir, templatesDir, nil
	}

	resolvedAssetsDir, resolvedTemplatesDir, err := cmdutil.ResolveWebsitePaths(opts.websiteRoot)
	if err != nil {
		return "", "", err
	}

	if assetsDir == "" {
		assetsDir = resolvedAssetsDir
	}
	if templatesDir == "" {
		templatesDir = resolvedTemplatesDir
	}

	return assetsDir, templatesDir, nil
}

func logBuildStart(logger *slog.Logger, opts buildOptions, assetsDir, templatesDir string) {
	logger.Info(
		"starting website build",
		"website_root", opts.websiteRoot,
		"assets_dir", assetsDir,
		"templates_dir", templatesDir,
		"out_dir", opts.outDir,
		"copy_assets", opts.copyAssets,
		"inline_assets", opts.inlineAssets,
		"mirror_external_assets", opts.mirrorExternalAssets,
		"mirrored_assets_dir", opts.mirroredAssetsDir,
	)
}

func validateBuildDirs(assetsDir, templatesDir string) error {
	if _, err := os.Stat(assetsDir); err != nil {
		return fmt.Errorf("assets directory not found: %s (%w)", assetsDir, err)
	}
	if _, err := os.Stat(templatesDir); err != nil {
		return fmt.Errorf("templates directory not found: %s (%w)", templatesDir, err)
	}
	return nil
}

func ensureOutDir(outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("creating output directory: %w", err)
	}
	return nil
}

func maybeCopyAssets(opts buildOptions, assetsDir string) error {
	if !opts.copyAssets || opts.inlineAssets {
		return nil
	}
	if err := checkRobotsTxtSafety(assetsDir, opts); err != nil {
		return err
	}
	if err := checkSitemapBasePath(assetsDir, opts); err != nil {
		return err
	}
	if err := copyStaticAssets(assetsDir, opts.outDir, opts.passthroughFiles); err != nil {
		return fmt.Errorf("copying assets: %w", err)
	}
	return nil
}

func maybeInitMirrorer(opts buildOptions) (*externalAssetMirrorer, error) {
	if !opts.mirrorExternalAssets {
		return nil, nil
	}
	// External url() refs inside inline <style> blocks are handled by mirrorer.rewriteHTML,
	// which runs per-page in transformPage. No pre-pass over copied CSS files is needed
	// because css/ originals are no longer copied to the output directory.
	return newExternalAssetMirrorer(opts.outDir, opts.mirroredAssetsDir), nil
}
