package buildcmd

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ffreis-org/ffreis-seo-core/pkg/sitemap"

	"ffreis-website-compiler/internal/assetusage"
	"ffreis-website-compiler/internal/courses"
	"ffreis-website-compiler/internal/linkcheck"
	"ffreis-website-compiler/internal/listings"
	"ffreis-website-compiler/internal/outputtestcmd"
	"ffreis-website-compiler/internal/posts"
	"ffreis-website-compiler/internal/projects"
	"ffreis-website-compiler/internal/sitegen"
)

const (
	sitemapXML          = "sitemap.xml"
	fileManifestJSON    = "manifest.json"
	fileSiteWebmanifest = "site.webmanifest"
	wellKnownDir        = ".well-known"
	mimeTextCSS         = "text/css"
	extWoff2            = ".woff2"

	errFmtWriting = "writing %s: %w"

	// svgInlineSizeLimit is the maximum byte size for an SVG to be inlined as
	// <svg> in HTML. Larger SVGs stay external and are fingerprinted instead.
	svgInlineSizeLimit = 8 * 1024

	// defaultJSInlineThreshold is the default byte limit for inlining <script src>
	// files as <script> blocks. Files at or above this size stay external.
	defaultJSInlineThreshold = 8 * 1024

	// headEndTag is the closing </head> tag with a preceding newline, used as
	// the injection point for head-level transforms. Defined as a constant to
	// avoid duplicate string literals across multiple injection helpers.
	headEndTag = "\n</head>"
)

// Package-level regexes — compiled once, shared across all files in this package.
var (
	stylesheetTagRE = regexp.MustCompile(`(?is)<link\s+[^>]*rel=["']stylesheet["'][^>]*href=["']([^"']+)["'][^>]*>`)
	preloadTagRE    = regexp.MustCompile(`(?is)<link\s+[^>]*rel=["'][^"']*preload[^"']*["'][^>]*href=["']([^"']+)["'][^>]*>`)
	scriptTagRE     = regexp.MustCompile(`(?is)<script\s+[^>]*src=["']([^"']+)["'][^>]*>\s*</script>`)
	imgTagRE        = regexp.MustCompile(`(?is)<img\s+[^>]*src=["']([^"']+)["'][^>]*>`)

	// videoTagRE and videoPosterTagRE match the src and poster attributes of
	// <video> independently (a single <video> tag can carry both), each
	// rewritten via its own replaceTagWith pass so neither attribute's
	// rewrite clobbers the other.
	videoTagRE       = regexp.MustCompile(`(?is)<video\s+[^>]*src=["']([^"']+)["'][^>]*>`)
	videoPosterTagRE = regexp.MustCompile(`(?is)<video\s+[^>]*poster=["']([^"']+)["'][^>]*>`)
	// sourceTagRE matches a <source src="..."> child of <video>/<audio>/<picture>.
	sourceTagRE = regexp.MustCompile(`(?is)<source\s+[^>]*src=["']([^"']+)["'][^>]*>`)

	iconTagRE     = regexp.MustCompile(`(?is)<link\s+[^>]*rel=["'][^"']*icon[^"']*["'][^>]*href=["']([^"']+)["'][^>]*>`)
	manifestTagRE = regexp.MustCompile(`(?is)<link\s+[^>]*rel=["']manifest["'][^>]*href=["']([^"']+)["'][^>]*>`)
	styleTagRE    = regexp.MustCompile(`(?is)<style([^>]*)>(.*?)</style>`)
	cssURLRE      = regexp.MustCompile(`url\(\s*['"]?([^'"\)]+)['"]?\s*\)`)
	cssImportRE   = regexp.MustCompile(`(?is)@import\s+(?:url\(\s*)?['"]?([^'"\)\s;]+)['"]?\s*\)?([^;]*);`)
	xmlProcInstRE = regexp.MustCompile(`(?i)<\?xml\b[^?]*\?>`)
	svgRootTagRE  = regexp.MustCompile(`(?i)<svg\b[^>]*>`)

	// CSS minification regexes used by minifyCSS.
	cssPreservedCommentRE = regexp.MustCompile(`/\*![\s\S]*?\*/`)
	cssBlockCommentRE     = regexp.MustCompile(`/\*[\s\S]*?\*/`)
	cssDQStringRE         = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	cssSQStringRE         = regexp.MustCompile(`'(?:[^'\\]|\\.)*'`)
	cssWhitespaceRE       = regexp.MustCompile(`\s+`)
	cssAroundStructRE     = regexp.MustCompile(`\s*([{};:,])\s*`)
	// cssCombinatorBeforeIsWhereRE matches the single space (left by
	// cssWhitespaceRE's collapse) that sits between a combinator and a
	// following :is(/:where( pseudo-class function, e.g. ":root :is(...)" or
	// ".foo > :is(...)". cssAroundStructRE cannot tell this whitespace apart
	// from formatting space around a declaration colon (`color : red`), so
	// without protecting it first, it strips the space and turns a
	// descendant selector into a compound one that can never match.
	cssCombinatorBeforeIsWhereRE = regexp.MustCompile(` :(?:is|where)\(`)

	// headEndRE matches </head> for position-based CSS loading split.
	headEndRE = regexp.MustCompile(`(?i)</head>`)

	// scriptDeferOrAsyncRE detects a bare boolean `defer`/`async` attribute
	// (getTagAttr can't: it only matches `attr="value"` shapes) preceded by
	// whitespace so it can't false-match "defer"/"async" appearing inside a
	// quoted attribute value (e.g. a src like "/defer/x.js" is not preceded
	// by whitespace at that position).
	scriptDeferOrAsyncRE = regexp.MustCompile(`(?i)\s(?:defer|async)\b`)

	// whitespaceOnlyLineRE matches a line consisting only of spaces and tabs,
	// without consuming its newline — so replacing with "" empties the line
	// rather than deleting it, keeping every other line's number intact.
	whitespaceOnlyLineRE = regexp.MustCompile(`(?m)^[ \t]+$`)

	// baseHrefTagRE extracts the href value from a <base href="..."> tag.
	baseHrefTagRE = regexp.MustCompile(`(?is)<base\s+[^>]*href=["']([^"']+)["'][^>]*>`)

	// metaCharsetTagRE matches the document's encoding declaration in either
	// spelling the HTML spec allows: <meta charset="utf-8"> and the legacy
	// <meta http-equiv="Content-Type" content="text/html; charset=utf-8">.
	// Used to keep head injections from preceding it.
	metaCharsetTagRE = regexp.MustCompile(`(?is)<meta\s+[^>]*charset[^>]*>`)

	// Regexes for validateRenderedPageStructure.
	titleTagRE        = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	h1TagRE           = regexp.MustCompile(`(?is)<h1[^>]*>(.*?)</h1>`)
	metaDescriptionRE = regexp.MustCompile(`(?is)<meta\s+[^>]*name=["']description["'][^>]*content=["']([^"']*)["'][^>]*>|<meta\s+[^>]*content=["']([^"']*)["'][^>]*name=["']description["'][^>]*>`)
	htmlTagsRE        = regexp.MustCompile(`<[^>]+>`)
)

// optionalContent holds the blog posts, projects, and courses loaded from
// optional input flags, plus the page templates needed to render them.
type optionalContent struct {
	posts           []posts.Post
	projects        []projects.Project
	courses         []courses.Course
	listings        []map[string]any
	postTemplate    *sitegen.PageTemplate
	blogTemplate    *sitegen.PageTemplate
	courseTemplate  *sitegen.PageTemplate // the internal "course" landing template
	listingTemplate *sitegen.PageTemplate // the internal "listing" detail template
}

func Run(args []string, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}

	opts, assetsDir, templatesDir, mirrorer, err := prepareBuild(args, logger)
	if err != nil {
		return err
	}

	pages, siteDataResult, _, err := loadAndValidateSiteInputs(logger, opts, templatesDir)
	if err != nil {
		return err
	}

	// Cache base_path on opts so downstream transforms (e.g. fingerprintLocalAssets)
	// can prepend it to root-absolute asset references for deployments served under
	// a path prefix like "/en".
	opts.basePath, _ = siteDataResult.Data["base_path"].(string)

	// Load optional content (posts, projects, courses) and inject into site data.
	// This runs after contract validation so compiler-managed injected data does
	// not need contract entries.
	content, err := loadOptionalContent(opts, siteDataResult.Data)
	if err != nil {
		return err
	}

	// Build dev-data JSON payload once from siteData + content so transformPage
	// can inject it without accessing siteData directly.
	opts.devDataJSON = buildDevDataPayload(opts, siteDataResult.Data, content)

	// Save references to templates needed for paginated page generation,
	// before filterInternalPages removes them.
	findPaginationTemplates(pages, content)

	// Render all pages (including internal ones) so their CSS/JS assets are
	// seen as "used" by the asset validator. Internal pages are filtered out
	// from disk output and sitemap after validation.
	renderedPages, err := sitegen.RenderPages(pages, siteDataResult.Data)
	if err != nil {
		return err
	}
	if err := validateAssetUsage(logger, opts, assetsDir, renderedPages); err != nil {
		return err
	}

	// Cross-page sharing analysis: identify which JS files appear on more than one page.
	// These are candidates for caching rather than per-page inlining when
	// -js-shared-inline-threshold is set. Runs after rendering so the full set of
	// script references (including those injected by partials and the base layout) is visible.
	if opts.jsSharedInlineThreshold >= 0 {
		opts.sharedScripts = collectSharedScripts(renderedPages)
	}

	pages = filterInternalPages(pages, siteDataResult.Data)

	// Opt-in fragment output: pages marked pages.<name>.fragment: true are not
	// written as standalone documents — they are collected into one
	// <template>-per-page bundle after the link check below. A site that marks
	// no page returns pages unchanged, so nothing downstream sees a difference.
	pages, fragmentPages := splitFragmentPages(pages, siteDataResult.Data)

	if err := writePages(logger, opts, pages, assetsDir, siteDataResult.Data, renderedPages, mirrorer); err != nil {
		return err
	}

	extraSitemapURLs, err := writeAllPaginatedContent(logger, opts, pages, content, siteDataResult.Data, assetsDir, mirrorer)
	if err != nil {
		return err
	}

	// Validate that every internal <a href> link in the compiled output points
	// to a page that was actually generated. This catches broken navigation links
	// (the main cause of "access denied" in production) before S3 promotion.
	// siblingBasePaths lists other deployments sharing the same bucket (e.g. "/en",
	// "/jp") so cross-deployment links in the language switcher are not false-positives.
	// Merge explicitly declared siblings (from -sibling-base-paths flag) with
	// any auto-detected ones from ui.nav.lang_links in the site data.
	siblingBasePaths := append(opts.siblingBasePaths, resolveSiblingBasePaths(siteDataResult.Data)...)
	// runtimePrefixes names paths the deployment serves from a non-static
	// origin (an API behind the same distribution), for which no file is ever
	// compiled. Declared in site data so the site that owns the links owns the
	// exemption, and mergeable from the flag for a caller that knows better.
	runtimePrefixes := append(opts.runtimePrefixes, resolveRuntimePrefixes(siteDataResult.Data)...)
	// opts.passthroughFiles is the same list -passthrough-files copied
	// verbatim into opts.outDir, so a template that links to one with a real
	// <a href> (a downloadable PDF, say) does not fail here despite the file
	// genuinely existing — see internal/linkcheck's doc comment for why
	// collectReachable alone can't already know this.
	if err := linkcheck.ValidateAndReport(opts.outDir, opts.basePath, siblingBasePaths, runtimePrefixes, opts.passthroughFiles); err != nil {
		return fmt.Errorf("link validation: %w", err)
	}
	logger.Info("internal link check passed", "out_dir", opts.outDir)

	// Written after the link check on purpose: a fragment's links are
	// client-side routes (e.g. href="#/orders") resolved by the consuming app
	// at view time, not static pages this build emits, so a static link checker
	// cannot validate them.
	if err := maybeWriteFragmentBundle(logger, fragmentBuildInput{
		opts:         opts,
		assetsDir:    assetsDir,
		siteData:     siteDataResult.Data,
		pages:        fragmentPages,
		regularPages: pages,
	}); err != nil {
		return err
	}

	if err := maybeGenerateSitemap(logger, opts, templatesDir, pages, extraSitemapURLs, siteDataResult.Data); err != nil {
		return err
	}
	if opts.runOutputTests {
		args := []string{"-website-root", opts.websiteRoot, "-out", opts.outDir}
		if opts.outputTestManifest != "" {
			args = append(args, "-manifest", opts.outputTestManifest)
		}
		if err := outputtestcmd.Run(args, logger); err != nil {
			return fmt.Errorf("testing compiled output: %w", err)
		}
	}

	logger.Info("build completed", "out_dir", opts.outDir)
	return nil
}

// prepareBuild parses flags, resolves paths, validates directories, and
// initialises the optional asset mirrorer. Extracted from Run to keep Run's
// cognitive complexity within the allowed threshold.
func prepareBuild(args []string, logger *slog.Logger) (opts buildOptions, assetsDir, templatesDir string, mirrorer *externalAssetMirrorer, err error) {
	opts, err = parseBuildOptions(args)
	if err != nil {
		return
	}

	// Resolved and validated here (fails the build fast, before any page is
	// rendered) rather than lazily on first use inside transformPage — the
	// same "fail fast on a missing external tool" shape as
	// maybeRunSanityDirChecks resolving python3/ruby via exec.LookPath.
	opts.srcsetGen = newSrcsetGenerator(opts)
	if opts.srcsetGen != nil {
		if checkErr := opts.srcsetGen.checkAvailable(); checkErr != nil {
			err = checkErr
			return
		}
	}

	assetsDir, templatesDir, err = resolveBuildPaths(opts)
	if err != nil {
		return
	}

	if opts.cssPrune.enabled {
		safelistPath := resolveCSSSafelistPath(opts.cssSafelistPath, templatesDir)
		opts.cssPrune.safelist, err = loadCSSSafelist(safelistPath)
		if err != nil {
			return
		}
	}

	logBuildStart(logger, opts, assetsDir, templatesDir)

	if err = validateBuildDirs(assetsDir, templatesDir); err != nil {
		return
	}
	if err = ensureOutDir(opts.outDir); err != nil {
		return
	}
	if err = maybeCopyAssets(opts, assetsDir); err != nil {
		return
	}

	mirrorer, err = maybeInitMirrorer(opts)
	return
}

// loadOptionalContent loads blog posts, projects, and courses from the paths
// specified in opts, injecting the data into siteData for template rendering.
func loadOptionalContent(opts buildOptions, siteData map[string]any) (*optionalContent, error) {
	content := &optionalContent{}

	// Inject section flags AFTER contract validation (this function runs post-
	// validation), so sections.<name> needs no contract entry and cannot dangle.
	// Templates + filterInternalPages + the sitemap read these via sectionEnabled.
	injectSectionFlags(siteData, opts.disabledSections)

	// Same post-validation window, same reason: -recaptcha-site-key replaces the
	// merged recaptcha_site_key scalar, which the strict layer merge would reject
	// if it were expressed as an extra site-data layer instead.
	injectRecaptchaSiteKey(siteData, opts.recaptchaSiteKey)

	// A disabled section (sections.<name>: false) loads no content, so no
	// listing/detail pages, RSS, or home carousel are produced for it. Combined
	// with filterInternalPages dropping its base page, the section is fully absent.
	if opts.postsDir != "" && sectionEnabled(siteData, "blog") {
		loaded, err := posts.LoadPostsDir(opts.postsDir)
		if err != nil {
			return nil, fmt.Errorf("loading blog posts: %w", err)
		}
		// Filter BEFORE copying media and before any injection: a draft must
		// leave no trace on any surface, and its images are a surface -- a
		// copied image tree is fetchable and indexable on its own.
		if !opts.includeDrafts {
			loaded = posts.WithoutDrafts(loaded)
		}
		if err := posts.CopyPostMedia(loaded, opts.outDir); err != nil {
			return nil, fmt.Errorf("copying post media: %w", err)
		}
		content.posts = loaded
		injectPostsBlogList(siteData, loaded, opts.itemsPerPage)
	}

	if opts.projectsFile != "" && sectionEnabled(siteData, "projects") {
		loaded, err := projects.LoadProjectsFile(opts.projectsFile)
		if err != nil {
			return nil, fmt.Errorf("loading projects: %w", err)
		}
		if !opts.includeDrafts {
			loaded = projects.WithoutDrafts(loaded)
		}
		content.projects = loaded
		injectProjectsHomeCarousel(siteData, loaded, opts.itemsPerPage, opts.basePath)
	}

	if opts.coursesFile != "" && sectionEnabled(siteData, "courses") {
		loaded, err := courses.LoadCoursesFile(opts.coursesFile)
		if err != nil {
			return nil, fmt.Errorf("loading courses: %w", err)
		}
		if !opts.includeDrafts {
			loaded = courses.WithoutDrafts(loaded)
		}
		content.courses = loaded
		injectCoursesHomeCarousel(siteData, loaded, opts.itemsPerPage)
	}

	if opts.listingsFile != "" && sectionEnabled(siteData, "listings") {
		loaded, err := listings.LoadListingsFile(opts.listingsFile)
		if err != nil {
			return nil, fmt.Errorf("loading listings: %w", err)
		}
		content.listings = loaded
		injectListingsData(siteData, loaded)
	}

	pruneDisabledSectionData(siteData, opts.disabledSections)

	return content, nil
}

// findPaginationTemplates records the "post" and "blog" page templates from
// pages into content so they are available for paginated page generation after
// filterInternalPages removes them from the slice.
func findPaginationTemplates(pages []sitegen.PageTemplate, content *optionalContent) {
	for i := range pages {
		switch pages[i].Name {
		case "post":
			tmp := pages[i]
			content.postTemplate = &tmp
		case "blog":
			tmp := pages[i]
			content.blogTemplate = &tmp
		case "course":
			tmp := pages[i]
			content.courseTemplate = &tmp
		case "listing":
			tmp := pages[i]
			content.listingTemplate = &tmp
		}
	}
}

// writeAllPaginatedContent writes individual post pages, the RSS feed, and
// paginated listing pages for blog, projects, and courses. Returns the extra
// sitemap URL items produced by the paginated listings.
func writeAllPaginatedContent(
	logger *slog.Logger,
	opts buildOptions,
	pages []sitegen.PageTemplate,
	content *optionalContent,
	siteData map[string]any,
	assetsDir string,
	mirrorer *externalAssetMirrorer,
) ([]sitemap.URLItem, error) {
	var extraSitemapURLs []sitemap.URLItem

	if err := maybeWritePostContent(logger, opts, content, siteData, assetsDir, mirrorer); err != nil {
		return nil, err
	}

	courseLandingURLs, err := maybeWriteCourseLandingPages(logger, opts, content, siteData, assetsDir, mirrorer)
	if err != nil {
		return nil, err
	}
	extraSitemapURLs = append(extraSitemapURLs, courseLandingURLs...)

	listingDetailURLs, err := maybeWriteListingDetailPages(logger, opts, content, siteData, assetsDir, mirrorer)
	if err != nil {
		return nil, err
	}
	extraSitemapURLs = append(extraSitemapURLs, listingDetailURLs...)

	blogURLs, err := maybeWriteBlogListings(logger, opts, content, siteData, assetsDir, mirrorer)
	if err != nil {
		return nil, err
	}
	extraSitemapURLs = append(extraSitemapURLs, blogURLs...)

	projectURLs, err := maybeWriteProjectListings(logger, opts, pages, content, siteData, assetsDir, mirrorer)
	if err != nil {
		return nil, err
	}
	extraSitemapURLs = append(extraSitemapURLs, projectURLs...)

	courseURLs, err := maybeWriteCourseListings(logger, opts, pages, content, siteData, assetsDir, mirrorer)
	if err != nil {
		return nil, err
	}
	extraSitemapURLs = append(extraSitemapURLs, courseURLs...)

	return extraSitemapURLs, nil
}

// maybeWritePostContent writes individual blog post pages and the RSS feed
// when a post template and loaded posts are available.
func maybeWritePostContent(logger *slog.Logger, opts buildOptions, content *optionalContent, siteData map[string]any, assetsDir string, mirrorer *externalAssetMirrorer) error {
	if content.postTemplate == nil || len(content.posts) == 0 {
		return nil
	}
	if err := ValidatePostLangs(logger, content.posts, siteData); err != nil {
		return fmt.Errorf("validating post languages: %w", err)
	}
	if err := writePostPages(logger, opts, *content.postTemplate, content.posts, siteData, assetsDir, mirrorer); err != nil {
		return fmt.Errorf("writing post pages: %w", err)
	}
	if err := writeRSSFeed(opts.outDir, siteData, content.posts); err != nil {
		return fmt.Errorf("writing rss feed: %w", err)
	}
	return nil
}

// maybeWriteBlogListings generates paginated /blog/ listing pages when a blog
// template and loaded posts are available.
func maybeWriteBlogListings(logger *slog.Logger, opts buildOptions, content *optionalContent, siteData map[string]any, assetsDir string, mirrorer *externalAssetMirrorer) ([]sitemap.URLItem, error) {
	if content.blogTemplate == nil || len(content.posts) == 0 {
		return nil, nil
	}
	urls, err := writeBlogPaginatedPages(logger, opts, *content.blogTemplate, content.posts, siteData, assetsDir, mirrorer)
	if err != nil {
		return nil, fmt.Errorf("writing blog listing pages: %w", err)
	}
	return urls, nil
}

// maybeWriteProjectListings generates paginated /projects/ listing pages when
// projects were loaded and a projects page template exists.
func maybeWriteProjectListings(logger *slog.Logger, opts buildOptions, pages []sitegen.PageTemplate, content *optionalContent, siteData map[string]any, assetsDir string, mirrorer *externalAssetMirrorer) ([]sitemap.URLItem, error) {
	if len(content.projects) == 0 {
		return nil, nil
	}
	tpl := findTemplate(pages, "projects")
	if tpl == nil {
		return nil, nil
	}
	urls, err := writeProjectPages(logger, opts, *tpl, content.projects, siteData, assetsDir, mirrorer)
	if err != nil {
		return nil, fmt.Errorf("writing projects pages: %w", err)
	}
	return urls, nil
}

// maybeWriteCourseListings generates paginated /courses/ listing pages when
// courses were loaded and a courses page template exists.
func maybeWriteCourseListings(logger *slog.Logger, opts buildOptions, pages []sitegen.PageTemplate, content *optionalContent, siteData map[string]any, assetsDir string, mirrorer *externalAssetMirrorer) ([]sitemap.URLItem, error) {
	if len(content.courses) == 0 {
		return nil, nil
	}
	tpl := findTemplate(pages, "courses")
	if tpl == nil {
		return nil, nil
	}
	urls, err := writeCoursePages(logger, opts, *tpl, content.courses, siteData, assetsDir, mirrorer)
	if err != nil {
		return nil, fmt.Errorf("writing courses pages: %w", err)
	}
	return urls, nil
}

func writePages(logger *slog.Logger, opts buildOptions, pages []sitegen.PageTemplate, assetsDir string, siteData map[string]any, renderedPages map[string]string, mirrorer *externalAssetMirrorer) error {
	allToCopy := make(map[string]string) // hashedRelPath → originalRelPath

	// Slugs of every page resolvePageTarget keeps at its flat `<slug>.html`
	// rather than promoting to `<slug>/index.html` -- a `fragment: true`
	// page, by that function's own condition. normaliseCleanURLHrefs needs
	// this to know an href pointing at one of THESE slugs is not stale: the
	// target really is still served with its .html extension, so stripping
	// it (correct for every directory-index page) would point the link at
	// a URL nothing serves. See cleanurlhrefs.go.
	flatPageSlugs := make(map[string]bool, len(pages))
	for _, p := range pages {
		if sitegen.IsPageFragment(siteData, p.Name) {
			flatPageSlugs[resolvePageSlug(siteData, p.Name)] = true
		}
	}

	for _, page := range pages {
		slug := resolvePageSlug(siteData, page.Name)
		isFragment := sitegen.IsPageFragment(siteData, page.Name)
		target, err := resolvePageTarget(opts.outDir, slug, isFragment)
		if err != nil {
			return err
		}
		// Runs on the pre-transform HTML so it still sees <img> tags that
		// applyPositionBasedTransforms is about to inline into <svg> (icons
		// under svgInlineSizeLimit lose their <img> tag entirely).
		validateImageAltText(logger, page.Name, renderedPages[page.Name])
		htmlOut, pageCopy, err := transformPage(renderedPages[page.Name], opts, assetsDir, page.Name, flatPageSlugs, mirrorer)
		if err != nil {
			return fmt.Errorf("transforming %s: %w", target, err)
		}
		// A directory-index page sits one level deeper than the flat file it
		// replaced, so relative asset URLs would resolve into the page's own
		// directory. <base href> restores the old resolution; injected before the
		// validator below, which it satisfies by construction.
		//
		// A `fragment: true` page is skipped instead: most have no <head> at
		// all (injectBaseHref's own guard already handles those), but an
		// admin-console page has a REAL <head> while still being kept flat by
		// resolvePageTarget above — injectBaseHref's guard cannot see that,
		// so it would inject a base href for a directory this page is never
		// served at. A flat file needs none: its relative references already
		// resolve correctly, exactly as they did before clean URLs existed.
		if !isFragment {
			htmlOut = injectBaseHref(htmlOut, opts.basePath, slug)
		}

		if err := validatePageBaseHref(htmlOut, opts.basePath, slug, page.Name); err != nil {
			return err
		}
		if err := validateRenderedPageStructure(page.Name, htmlOut); err != nil {
			return err
		}
		htmlOut, socialImageCopy, err := injectSocialImage(htmlOut, siteData, assetsDir, opts.basePath)
		if err != nil {
			return fmt.Errorf("injecting social image for %s: %w", target, err)
		}
		htmlOut, jsonLDImageCopy, err := fingerprintJSONLDImages(htmlOut, siteData, assetsDir, opts.basePath)
		if err != nil {
			return fmt.Errorf("fingerprinting JSON-LD image for %s: %w", target, err)
		}
		htmlOut = injectHreflangAlternates(htmlOut, siteData, page.Name)
		htmlOut = injectLangSwitcherHrefs(htmlOut, siteData, page.Name)
		if err := validateLangSwitcherCoverage(htmlOut, siteData, page.Name); err != nil {
			return err
		}
		for k, v := range pageCopy {
			allToCopy[k] = v
		}
		for k, v := range socialImageCopy {
			allToCopy[k] = v
		}
		for k, v := range jsonLDImageCopy {
			allToCopy[k] = v
		}
		if err := os.WriteFile(target, []byte(htmlOut), 0o644); err != nil { //nolint:gosec
			return fmt.Errorf(errFmtWriting, target, err)
		}
		logger.Info("generated page", "page", page.Name, "target", target)
		fmt.Fprintln(os.Stdout, target)
	}

	// Manifest icons are fingerprinted here (rather than in maybeCopyAssets,
	// which runs before siteData/basePath are known) so the rewrite can prepend
	// basePath to root-absolute icon refs exactly like fingerprintLocalAssets
	// does for HTML, and so the resulting toCopy entries are covered by the same
	// writeHashedAssets pass below. Gated the same way maybeCopyAssets is: no
	// static assets at all means no manifest processing either.
	if opts.copyAssets && !opts.inlineAssets {
		if err := writeManifestFiles(assetsDir, opts.outDir, opts.basePath, allToCopy, logger); err != nil {
			return fmt.Errorf("writing manifest files: %w", err)
		}
	}

	return writeHashedAssets(opts.outDir, assetsDir, allToCopy)
}

func writeHashedAssets(outDir, assetsDir string, assets map[string]string) error {
	for hashedRel, origRel := range assets {
		src := filepath.Join(assetsDir, filepath.FromSlash(origRel))
		dst := filepath.Join(outDir, filepath.FromSlash(hashedRel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("creating dir for %s: %w", hashedRel, err)
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return fmt.Errorf("reading %s for hashed copy: %w", origRel, err)
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil { //nolint:gosec
			return fmt.Errorf("writing hashed asset %s: %w", hashedRel, err)
		}
	}
	return nil
}

// resolvePageTarget returns the file a page is written to. Every page except the
// index becomes `<name>/index.html`, so it is served extension-free.
//
// This used to be conditional on a -clean-urls flag defaulting to OFF, which made
// flat `<name>.html` output the compiler's default while the deployer passed the
// flag for every site — so a local `make build` and the deployed artefact had
// different URL shapes, and one site carried a permanent `clean_urls: false`
// opt-out. There is now no alternative to remove the divergence from: see
// cleanurlhrefs.go for the transform that made the flat form unnecessary, and the
// `no-html-extension-urls` convention rule that keeps it from coming back.
//
// The index page stays at `<dir>/index.html` because that IS its extension-free
// form — the directory is the URL.
//
// A FRAGMENT page also stays flat, and that exception is load-bearing rather
// than cosmetic. A fragment (`pages.<name>.fragment: true`) is not a navigable
// page: it is an HTML snippet fetched by the site's own JS at a literal URL —
// ffreis-forma's account pages carry
// `data-signed-in-fragment="fragment-account-billing.html"` and `fetch()` that
// string. Moving it to `fragment-account-billing/index.html` 404s the fetch,
// silently, with no link for linkcheck to catch because the URL lives in a JS
// attribute. Nothing about a fragment benefits from an extension-free URL: it is
// never in the address bar, never in a sitemap, and never crawled.
func resolvePageTarget(outDir, pageName string, isFragment bool) (string, error) {
	if pageName == "index" || isFragment {
		return filepath.Join(outDir, pageName+".html"), nil
	}
	dir := filepath.Join(outDir, pageName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("creating directory for %s: %w", pageName, err)
	}
	return filepath.Join(dir, "index.html"), nil
}

// validatePageBaseHref checks that the <base href> in the rendered HTML matches
// the URL where the page will actually be served. A mismatch — typically caused
// by a template using .PageName instead of pageSlug — breaks anchor links and
// relative navigations on pages whose slug differs from the internal page key
// (e.g. the EN "contato" page served at /en/contact/).
func validatePageBaseHref(html, basePath, slug, pageName string) error {
	m := baseHrefTagRE.FindStringSubmatch(html)
	if m == nil {
		return nil // no <base href>; nothing to validate
	}
	got := strings.TrimRight(m[1], "/")
	var want string
	if slug == "index" {
		want = basePath + "/"
		if m[1] == want {
			return nil
		}
	} else {
		want = basePath + "/" + slug
	}
	if got != strings.TrimRight(want, "/") {
		return fmt.Errorf(
			"page %q: <base href=%q> but page is served at %q — template must use pageSlug, not .PageName",
			pageName, m[1], want,
		)
	}
	return nil
}

// validateRenderedPageStructure catches a class of silent data-missing bugs:
// templates that use bare {{dig}} for content fields get an empty string when
// the data key is absent, and the build succeeds with invisible broken content.
// This check fails the build when the resulting HTML has empty structural
// elements that must always carry content.
//
// What it checks (defence-in-depth; templates should use {{required (dig ...)}}
// as the first line of defence):
//   - <title> must be non-empty
//   - <h1> must be non-empty
//   - <meta name="description"> must have a non-empty content attribute
func validateRenderedPageStructure(pageName, html string) error {
	var errs []string

	if m := titleTagRE.FindStringSubmatch(html); m != nil {
		if strings.TrimSpace(htmlTagsRE.ReplaceAllString(m[1], "")) == "" {
			errs = append(errs, "<title> is empty")
		}
	}

	if m := h1TagRE.FindStringSubmatch(html); m != nil {
		if strings.TrimSpace(htmlTagsRE.ReplaceAllString(m[1], "")) == "" {
			errs = append(errs, "<h1> is empty")
		}
	}

	if m := metaDescriptionRE.FindStringSubmatch(html); m != nil {
		content := m[1]
		if content == "" {
			content = m[2]
		}
		if strings.TrimSpace(content) == "" {
			errs = append(errs, `<meta name="description"> content is empty`)
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf(
			"page %q has empty structural content (%s) — replace bare {{dig}} calls with {{required (dig ...) \"...\"}} for non-optional fields",
			pageName, strings.Join(errs, "; "),
		)
	}
	return nil
}

// findTemplate returns a pointer to the first PageTemplate with the given name,
// or nil if not found.
func findTemplate(pages []sitegen.PageTemplate, name string) *sitegen.PageTemplate {
	for i := range pages {
		if pages[i].Name == name {
			return &pages[i]
		}
	}
	return nil
}

func maybeGenerateSitemap(logger *slog.Logger, opts buildOptions, templatesDir string, pages []sitegen.PageTemplate, extraURLs []sitemap.URLItem, siteData map[string]any) error {
	sitemapConfigPath, err := resolveSitemapConfigPath(opts.websiteRoot, opts.sitemapConfig)
	if err != nil {
		return err
	}

	if sitemapConfigPath != "" {
		if err := generateSitemapFromConfig(sitemapConfigPath, opts.websiteRoot, opts.outDir, extraURLs, siteData); err != nil {
			return err
		}
		logger.Info("generated sitemap from config", "config_path", sitemapConfigPath, "target", filepath.Join(opts.outDir, sitemapXML))
		fmt.Fprintln(os.Stdout, filepath.Join(opts.outDir, sitemapXML))
		return nil
	}

	baseURL := strings.TrimSpace(opts.sitemapBaseURL)
	if baseURL == "" {
		return nil
	}
	if err := generateSitemapFromPages(baseURL, templatesDir, pages, opts.outDir, extraURLs); err != nil {
		return err
	}
	logger.Info("generated sitemap from pages", "base_url", baseURL, "target", filepath.Join(opts.outDir, sitemapXML))
	fmt.Fprintln(os.Stdout, filepath.Join(opts.outDir, sitemapXML))
	return nil
}

func resolveSitemapConfigPath(websiteRoot, flagPath string) (string, error) {
	if strings.TrimSpace(flagPath) != "" {
		if _, err := os.Stat(flagPath); err != nil {
			return "", fmt.Errorf("sitemap config not found: %s (%w)", flagPath, err)
		}
		return flagPath, nil
	}

	defaultPath := filepath.Join(websiteRoot, "sitemap.yaml")
	if _, err := os.Stat(defaultPath); err == nil {
		return defaultPath, nil
	}

	return "", nil
}

// validateAssetUsage checks that every local CSS/JS asset is referenced by a
// rendered page. Disabling a section legitimately orphans its assets (e.g.
// carousel.js once every carousel is hidden), so when sections are disabled an
// unused asset is downgraded to a warning — but a missing reference (a genuinely
// broken asset link) still fails the build.
func validateAssetUsage(logger *slog.Logger, opts buildOptions, assetsDir string, renderedPages map[string]string) error {
	result, err := assetusage.Validate(assetsDir, renderedPages)
	if err == nil {
		return nil
	}

	if len(opts.assetsIgnore) > 0 {
		var ignoredCSS, ignoredJS []string
		result.UnusedCSS, ignoredCSS = partitionIgnoredAssets(result.UnusedCSS, opts.assetsIgnore)
		result.UnusedJS, ignoredJS = partitionIgnoredAssets(result.UnusedJS, opts.assetsIgnore)
		for _, a := range append(ignoredCSS, ignoredJS...) {
			logger.Info("unused asset exempted by -assets-ignore", "asset", a)
		}
	}
	if len(result.UnusedCSS) == 0 && len(result.UnusedJS) == 0 && len(result.MissingRef) == 0 {
		return nil
	}

	if len(opts.disabledSections) > 0 && len(result.MissingRef) == 0 {
		for _, a := range append(result.UnusedCSS, result.UnusedJS...) {
			logger.Warn("unused asset tolerated because a content section is disabled", "asset", a)
		}
		return nil
	}
	return fmt.Errorf("validating local css/js asset usage: %w", assetusage.FormatIssues(result))
}

// partitionIgnoredAssets splits relPaths into (kept, ignored) by matching
// each against patterns — glob syntax (path.Match), e.g. "js/examples/*.js".
// A malformed pattern matches nothing rather than erroring, since this runs
// after Validate has already decided the build would otherwise fail; a typo
// in -assets-ignore should surface as "still unused", not a crash.
func partitionIgnoredAssets(relPaths, patterns []string) (kept, ignored []string) {
	for _, p := range relPaths {
		matched := false
		for _, pattern := range patterns {
			if ok, _ := path.Match(pattern, p); ok {
				matched = true
				break
			}
		}
		if matched {
			ignored = append(ignored, p)
		} else {
			kept = append(kept, p)
		}
	}
	return kept, ignored
}

// injectSectionFlags writes sections.<name>: false into siteData for each
// disabled section. Called after contract validation so the flag needs no
// contract entry; sectionEnabled and the templates read it back.
func injectSectionFlags(siteData map[string]any, disabled []string) {
	if len(disabled) == 0 {
		return
	}
	sections := make(map[string]any, len(disabled))
	for _, name := range disabled {
		sections[name] = false
	}
	siteData["sections"] = sections
}

// injectRecaptchaSiteKey overwrites siteData["recaptcha_site_key"] with key so a
// deployment can supply its own reCAPTCHA site key — Google's always-passing test
// key on dev, say — instead of the one its data repo carries. An empty key is a
// no-op, leaving the site-data value in place.
//
// Like injectSectionFlags this runs after contract validation, and that is what
// makes the override possible at all: the site-data layer merge is strict (see
// mergeIntoStrict in internal/sitegen/site_data_layers.go), so the same scalar
// defined by two layers is a hard build error and an override cannot be another
// layer file. Writing it post-validation also means the key needs no contract
// entry of its own when the site data declares none.
func injectRecaptchaSiteKey(siteData map[string]any, key string) {
	if key == "" {
		return
	}
	siteData["recaptcha_site_key"] = key
}

// pruneDisabledSectionData removes references to disabled sections from the site
// data that templates render unconditionally: the nav/footer list, the human
// sitemap page's link + post lists, and each disabled section's table-declared
// prune hook (e.g. the home page's blog/courses blocks, which gate on data
// presence). Runs after section flags are injected — i.e. after contract
// validation — so the tracer still sees the full data. Together with
// filterInternalPages (drops the pages) and filterDisabledSectionURLs
// (sitemap.xml) this ensures a disabled section leaves no reachable link, so the
// internal link checker stays green.
func pruneDisabledSectionData(siteData map[string]any, disabled []string) {
	if len(disabled) == 0 {
		return
	}
	off := make(map[string]bool, len(disabled))
	for _, s := range disabled {
		off[s] = true
	}
	// nav + footer both range over siteData["nav"].
	siteData["nav"] = filterLinksBySection(siteData["nav"], off)
	if pages, ok := siteData["pages"].(map[string]any); ok {
		if sm, ok := pages["sitemap"].(map[string]any); ok {
			sm["links"] = filterLinksBySection(sm["links"], off)
		}
	}
	for _, s := range sectionTable {
		if off[s.name] && s.prune != nil {
			s.prune(siteData)
		}
	}
}

// filterLinksBySection drops list entries whose "href" points at a disabled section.
func filterLinksBySection(v any, off map[string]bool) any {
	items, ok := v.([]any)
	if !ok {
		return v
	}
	result := make([]any, 0, len(items))
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			if href, ok := m["href"].(string); ok {
				if sec := sectionForPath(href); sec != "" && off[sec] {
					continue
				}
			}
		}
		result = append(result, it)
	}
	return result
}

// filterDisabledSectionURLs drops static sitemap entries belonging to a disabled
// content section so a disabled section leaves no trace in sitemap.xml.
func filterDisabledSectionURLs(urls []sitemap.URLItem, siteData map[string]any) []sitemap.URLItem {
	result := urls[:0:0]
	for _, u := range urls {
		if sec := sectionForPath(u.Path); sec != "" && !sectionEnabled(siteData, sec) {
			continue
		}
		result = append(result, u)
	}
	return result
}

func generateSitemapFromConfig(configPath, websiteRoot, outDir string, extraURLs []sitemap.URLItem, siteData map[string]any) error {
	cfg, err := sitemap.LoadConfig(configPath)
	if err != nil {
		return err
	}
	cfg.URLs = filterDisabledSectionURLs(cfg.URLs, siteData)
	cfg.URLs = append(cfg.URLs, extraURLs...)

	xmlBytes, err := sitemap.GenerateXML(cfg, websiteRoot)
	if err != nil {
		return err
	}

	targetPath := filepath.Join(outDir, sitemapXML)
	if err := os.WriteFile(targetPath, xmlBytes, 0o644); err != nil { //nolint:gosec
		return fmt.Errorf(errFmtWriting, sitemapXML, err)
	}
	return nil
}

func generateSitemapFromPages(baseURL, templatesDir string, pages []sitegen.PageTemplate, outDir string, extraURLs []sitemap.URLItem) error {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return fmt.Errorf("sitemap base URL cannot be empty")
	}

	urls := make([]sitemap.URLItem, 0, len(pages)+len(extraURLs))
	for _, page := range pages {
		// Extension-free, matching resolvePageTarget. A sitemap advertising the
		// .html form would hand crawlers the URL the CDN 301s away from, which
		// spends the site's crawl budget on redirects.
		path := "/" + page.Name
		if page.Name == "index" {
			path = "/"
		}

		item := sitemap.URLItem{Path: path}
		pageTemplatePath := filepath.Join(templatesDir, "pages", page.Name+".gohtml")
		if info, err := os.Stat(pageTemplatePath); err == nil {
			item.Lastmod = info.ModTime().In(time.UTC).Format("2006-01-02")
		}
		urls = append(urls, item)
	}
	urls = append(urls, extraURLs...)

	cfg := sitemap.Config{
		BaseURL: strings.TrimRight(baseURL, "/"),
		URLs:    urls,
	}

	xmlBytes, err := sitemap.GenerateXML(cfg, "")
	if err != nil {
		return err
	}

	targetPath := filepath.Join(outDir, sitemapXML)
	if err := os.WriteFile(targetPath, xmlBytes, 0o644); err != nil { //nolint:gosec
		return fmt.Errorf(errFmtWriting, sitemapXML, err)
	}

	return nil
}

// collectSharedScripts scans every rendered page for local <script src="..."> references
// and returns the set of asset paths (without leading "/") that appear on more than one page.
// These scripts benefit from being cached externally rather than inlined into every HTML file.
func collectSharedScripts(renderedPages map[string]string) map[string]bool {
	// Count PAGES, not references. A script tagged twice on one page is still
	// used by one page, and inlining it there is correct -- counting
	// references would mark it shared and push it out to a separately-fetched
	// cached file for no benefit.
	usageCount := make(map[string]int, 16)
	for _, html := range renderedPages {
		seenOnPage := make(map[string]bool, 8)
		for _, m := range scriptTagRE.FindAllStringSubmatch(html, -1) {
			src := m[1]
			if isExternalRef(src) {
				continue
			}
			path := strings.TrimPrefix(src, "/")
			if seenOnPage[path] {
				continue
			}
			seenOnPage[path] = true
			usageCount[path]++
		}
	}
	shared := make(map[string]bool, len(usageCount))
	for path, n := range usageCount {
		if n > 1 {
			shared[path] = true
		}
	}
	return shared
}

// devBuildPayload is the shape of window.__devBuild injected by -dev-data.
type devBuildPayload struct {
	ContentSource string         `json:"contentSource"`
	ContentLangs  []string       `json:"contentLangs"`
	Posts         []devItemEntry `json:"posts"`
	Courses       []devItemEntry `json:"courses"`
	Projects      []devItemEntry `json:"projects"`
	Listings      []devItemEntry `json:"listings"`
}

// devItemEntry carries the title/slug and declared language codes for one
// content item so the dev panel's dynamic tab can filter without a rebuild.
type devItemEntry struct {
	ID    string   `json:"id"`    // slug for posts, title for courses/projects
	Langs []string `json:"langs"` // nil → available in all content languages
}

// buildDevDataPayload serialises the current build's content-source metadata
// and per-item language declarations into a JSON string for window.__devBuild.
// Returns "" when -dev-data is not set.
func buildDevDataPayload(opts buildOptions, siteData map[string]any, content *optionalContent) string {
	if !opts.devData {
		return ""
	}

	// Read content_languages from siteData (set by Phase 4).
	var contentLangs []string
	if cl, ok := siteData["content_languages"].([]any); ok {
		for _, v := range cl {
			if s, ok := v.(string); ok {
				contentLangs = append(contentLangs, s)
			}
		}
	}

	payload := devBuildPayload{
		ContentSource: opts.contentSource,
		ContentLangs:  contentLangs,
	}

	// Each field below mirrors a table-declared section (sections.go) and is
	// only populated while sectionEnabled agrees that section is on, so the
	// dev payload never advertises content a disabled section has hidden
	// everywhere else in the build (pages, sitemap, nav) — even if content.*
	// were ever populated ahead of a section being toggled off.
	if sectionEnabled(siteData, "blog") {
		payload.Posts = make([]devItemEntry, 0, len(content.posts))
		for _, p := range content.posts {
			payload.Posts = append(payload.Posts, devItemEntry{ID: p.Meta.Slug, Langs: p.Meta.AvailableLanguages})
		}
	}
	if sectionEnabled(siteData, "courses") {
		payload.Courses = make([]devItemEntry, 0, len(content.courses))
		for _, c := range content.courses {
			payload.Courses = append(payload.Courses, devItemEntry{ID: c.Title, Langs: c.SupportedLanguages})
		}
	}
	if sectionEnabled(siteData, "projects") {
		payload.Projects = make([]devItemEntry, 0, len(content.projects))
		for _, p := range content.projects {
			payload.Projects = append(payload.Projects, devItemEntry{ID: p.Title, Langs: nil})
		}
	}
	if sectionEnabled(siteData, "listings") {
		payload.Listings = make([]devItemEntry, 0, len(content.listings))
		for _, l := range content.listings {
			payload.Listings = append(payload.Listings, devItemEntry{ID: listings.ID(l), Langs: nil})
		}
	}

	b, err := json.Marshal(payload)
	if err != nil {
		// json.Marshal cannot fail for these types; return empty to skip injection.
		return ""
	}
	return string(b)
}
