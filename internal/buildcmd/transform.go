package buildcmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// injectNavigationEnhancements inserts two <head> elements into every rendered page:
//   - Cross-document view-transition CSS: eliminates the flash-of-unstyled-content on
//     page navigation by fading between pages instead of doing a hard repaint.
//   - Speculation Rules JSON: tells supporting browsers to prerender same-origin pages
//     the user is likely to visit (on hover, eagerness=moderate), making navigations
//     feel near-instant.
//
// Both features degrade silently in unsupported browsers, so no flag is provided.
func injectNavigationEnhancements(html string) string {
	const inject = `<style>@view-transition{navigation:auto}</style>` +
		"\n    " +
		`<script type="speculationrules">{"prerender":[{"where":{"href_matches":"/*"},"eagerness":"moderate"}]}</script>`
	return strings.Replace(html, "</head>", inject+headEndTag, 1)
}

const defaultTrackerCDNBase = "https://cdn.ffreis.com"

// injectTracker injects the versioned ffreis-tracker-sdk <script src=...> tag
// plus a Tracker.init(...) snippet before </head>. It is a no-op when the
// tracker is disabled or required config is missing.
//
// The init snippet runs on DOMContentLoaded so the script is loaded with defer
// without races against the rest of the page. Both siteId and endpoint are
// JSON-encoded to escape quotes safely.
func injectTracker(html string, opts buildOptions) string {
	if !opts.trackerEnabled {
		return html
	}
	if opts.trackerSDKVersion == "" || opts.trackerSiteID == "" || opts.trackerEndpoint == "" {
		return html
	}
	cdnBase := opts.trackerCDNBase
	if cdnBase == "" {
		cdnBase = defaultTrackerCDNBase
	}
	cdnBase = strings.TrimRight(cdnBase, "/")
	siteID := jsonQuote(opts.trackerSiteID)
	endpoint := jsonQuote(opts.trackerEndpoint)
	inject := fmt.Sprintf(
		`<script src="%s/tracker-sdk/v%s/tracker.min.js" defer></script>`+
			"\n    "+
			`<script>window.addEventListener('DOMContentLoaded',function(){if(window.Tracker)window.Tracker.init({siteId:%s,endpoint:%s});});</script>`,
		htmlEscape(cdnBase), htmlEscape(opts.trackerSDKVersion), siteID, endpoint,
	)
	return strings.Replace(html, "</head>", inject+headEndTag, 1)
}

// jsonQuote returns a JSON-quoted string literal safe to embed inline in a
// JavaScript object literal. json.Marshal escapes quotes, backslashes, and
// any control characters; it cannot fail for a plain string input.
func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// injectDevData injects window.__devBuild = <JSON> before </head> when the
// -dev-data flag is set. opts.devDataJSON must be pre-populated by
// buildDevDataPayload before any pages are rendered; this function is a
// no-op when devDataJSON is empty.
func injectDevData(html string, opts buildOptions) string {
	if opts.devDataJSON == "" {
		return html
	}
	inject := "<script>window.__devBuild=" + opts.devDataJSON + ";</script>"
	return strings.Replace(html, "</head>", inject+headEndTag, 1)
}

// perPageStylesheetRelPath returns the conventional per-page stylesheet path
// (css/pages/<pageName>.css) for pageName, or "" when pageName is empty.
// pageName is always compiler-internal (a loaded template's name, or one of
// the fixed "course"/"listing"/"post" content-type names, or a configured
// section name) — never raw user input — so a plain filepath.Join is safe
// here without readAsset's extra path-escape guarding.
func perPageStylesheetRelPath(pageName string) string {
	if pageName == "" {
		return ""
	}
	return "css/pages/" + pageName + ".css"
}

// injectPerPageStylesheet adds a <link rel="stylesheet"> for
// css/pages/<pageName>.css at the end of <head> — but ONLY when that file
// actually exists under assetsDir. A page/site with no per-page stylesheet
// sees zero change, so this is purely additive and needs no opt-in flag.
// Injected last (after any explicit <link> tags already in the template)
// so page-specific rules win the cascade over shared tokens/fonts/app/public
// stylesheets. Must run before transformStylesheets/inlineLocalAssets so the
// injected tag flows through the SAME existing inline/fingerprint pipeline
// as every other stylesheet link — no new CSS-handling code needed, this is
// purely "decide whether to add one more <link> tag before head closes".
// And it is skipped entirely when the template ALREADY links that stylesheet.
// A site may hand-roll the convention to control where in the cascade the sheet
// lands, and ffreis-urbs does exactly that: its head.gohtml links
// css/pages/<page>.css and then css/responsive.css deliberately last, because a
// media query adds no specificity, so a narrow-viewport override only wins if
// it comes later in source order. Appending a second copy after responsive.css
// silently defeated that — `.metric-grid` rendered four columns on a phone —
// and the page shipped the same stylesheet twice.
func injectPerPageStylesheet(html, assetsDir, pageName string) string {
	relPath := perPageStylesheetRelPath(pageName)
	if relPath == "" {
		return html
	}
	if _, err := os.Stat(filepath.Join(assetsDir, relPath)); err != nil {
		return html
	}
	if linksStylesheet(html, relPath) {
		return html
	}
	inject := `<link rel="stylesheet" href="/` + relPath + `">`
	return strings.Replace(html, "</head>", inject+headEndTag, 1)
}

// linksStylesheet reports whether the page already references relPath in a
// stylesheet link, in any of the spellings a template may legitimately use:
// root-absolute ("/css/pages/x.css"), document-relative ("css/pages/x.css") or
// explicitly same-directory ("./css/pages/x.css"), with either quote style.
func linksStylesheet(html, relPath string) bool {
	for _, tag := range anyLinkTagRE.FindAllString(html, -1) {
		// rel is read by name rather than captured positionally: attribute order
		// is the template author's choice, and a regex that assumed one order
		// would miss the other and inject a duplicate anyway.
		if !strings.Contains(strings.ToLower(getTagAttr(tag, "rel")), "stylesheet") {
			continue
		}
		href := strings.TrimSpace(getTagAttr(tag, "href"))
		href = strings.SplitN(href, "?", 2)[0]
		href = strings.TrimPrefix(href, "./")
		href = strings.TrimPrefix(href, "/")
		if href == relPath {
			return true
		}
	}
	return false
}

// anyLinkTagRE matches any <link> start tag; the rel value decides what it is.
var anyLinkTagRE = regexp.MustCompile(`(?is)<link\s+[^>]*>`)

func transformPage(html string, opts buildOptions, assetsDir, pageName string, flatPageSlugs map[string]bool, mirrorer *externalAssetMirrorer) (string, map[string]string, error) {
	html = injectPerPageStylesheet(html, assetsDir, pageName)
	html = injectNavigationEnhancements(html)
	html = injectTracker(html, opts)
	html = injectDevData(html, opts)

	// Authored `<a href="login.html">` becomes `/en/login`: pages are emitted as
	// `<name>/index.html`, so the flat file an href names does not exist. Runs
	// here, before any asset handling, for two reasons: it must see the hrefs
	// exactly as the template and site data wrote them, and it must not see
	// fingerprinted asset URLs (it only matches <a>/<area>/<form>, so it would
	// skip them anyway — ordering makes that structural rather than incidental).
	// `flatPageSlugs` is nil for callers (listing/course/post/paginated pages)
	// that can never target a `fragment: true` page — a nil map's lookups are
	// simply always false, so this is the right default, not a shortcut around
	// one. See cleanurlhrefs.go.
	html = normaliseCleanURLHrefs(html, opts.basePath, flatPageSlugs)

	if opts.inlineAssets {
		// Full asset inlining (CSS + JS + images). Converts url() to data URIs so the
		// page is fully self-contained. Does not fingerprint (data URIs need no cache key).
		updated, err := inlineLocalAssets(html, assetsDir)
		if err != nil {
			return "", nil, fmt.Errorf("inlining assets: %w", err)
		}
		html = updated
	} else {
		updated, err := applyPositionBasedTransforms(html, opts, assetsDir)
		if err != nil {
			return "", nil, err
		}
		html = updated
	}

	// Hoist any external @import (e.g. a Google Fonts stylesheet) left inside
	// an inlined <style> block out into a real <link rel="stylesheet"> plus a
	// preconnect hint. Runs after both the -inline-assets and the default
	// branch above, since either can produce a <style> block containing one
	// (flattenCSSImports always leaves an external @import verbatim — see
	// expandCSSImport in inlining.go).
	hoistedHTML, err := hoistExternalCSSImports(html)
	if err != nil {
		return "", nil, fmt.Errorf("hoisting external CSS imports: %w", err)
	}
	html = hoistedHTML

	// Base-path-normalise root-absolute NAVIGATIONAL hrefs (<a>, <area>, <form
	// action>). The compiler prefixes the links it generates and every asset
	// reference, but an href typed into site data was passed through verbatim —
	// so on a /en deployment a data-authored "/blog/" shipped a link that 302s
	// to the language root, and the link checker skipped exactly those as
	// "another deployment's concern", leaving the build green. See
	// authoredhrefs.go for the measured production evidence.
	//
	// Runs before fingerprintLocalAssets, and deliberately touches no asset
	// attribute: fingerprinting prepends basePath to those itself, and doing it
	// twice yields "/en/en/...".
	html = normaliseAuthoredHrefs(html, opts.basePath, opts.siblingBasePaths)

	// Default lazy-loading: any <img> not already carrying a loading attribute
	// gets loading="lazy" so the browser defers fetching/decoding it until it's
	// near the viewport. Above-the-fold images opt out by setting
	// loading="eager" explicitly in the template — the same attribute
	// processLQIPImages below reads to decide which images get a blur-up
	// placeholder — so eager images are left untouched here. Runs after SVG
	// inlining (inside applyPositionBasedTransforms above) so icons already
	// converted to inline <svg> are correctly skipped, and before LQIP so it
	// still sees the loading="eager" it depends on. Unconditional (no flag),
	// like injectCachedScriptPreloads: always beneficial, never load-order
	// breaking.
	lazyHTML, err := injectDefaultLazyLoading(html)
	if err != nil {
		return "", nil, fmt.Errorf("injecting default lazy loading: %w", err)
	}
	html = lazyHTML

	// Now that the page's LCP candidate is marked, hint it in <head>. Must
	// follow injectDefaultLazyLoading: on most pages the fetchpriority="high"
	// it keys on is added there, not by the template, and running earlier saw
	// only the author-marked minority — measured, three artwork pages and two
	// service pages silently got no hint.
	if opts.lcpImagePreload {
		html = injectLCPImagePreload(html)
	}

	// LQIP: generate blurry thumbnails for above-fold images and swap to full on
	// load. Tuned by the -lqip-* flags (see lqip.go); opts.lqip.enabled is
	// honoured inside processLQIPImages, so -lqip=false needs no branch here.
	lqipHTML, err := processLQIPImages(html, assetsDir, opts.lqip)
	if err != nil {
		return "", nil, fmt.Errorf("processing LQIP images: %w", err)
	}
	html = lqipHTML

	// Responsive srcset (opt-in, -generate-srcset): resized lossy WebP
	// candidates for local raster images wide enough to benefit. No-op when
	// opts.srcsetGen is nil (the flag was never set) — see srcset.go. Runs
	// after LQIP so an LQIP-processed image (src already a data URI) is
	// correctly skipped, same as raster inlining below; and before raster
	// inlining, which itself skips any tag this step already gave a srcset.
	srcsetHTML, err := generateResponsiveSrcset(html, opts.srcsetGen, assetsDir, opts.basePath)
	if err != nil {
		return "", nil, fmt.Errorf("generating responsive srcset: %w", err)
	}
	html = srcsetHTML

	// Inline small raster images as base64 data URIs. Runs after LQIP so that
	// LQIP-processed images (whose src is already a data URI) are correctly skipped.
	if opts.rasterInlineThreshold > 0 {
		inlinedHTML, err := inlineSmallLocalRasterImages(html, assetsDir, opts.rasterInlineThreshold)
		if err != nil {
			return "", nil, fmt.Errorf("inlining small raster images: %w", err)
		}
		html = inlinedHTML
	}

	// Fingerprint all remaining external local asset references so CloudFront
	// can serve them with immutable (1-year) cache headers. basePath is
	// prepended to root-absolute refs so they resolve correctly when the site
	// is deployed under a path prefix (e.g. petlook /en, /pt, /jp).
	fingerprintedHTML, toCopy, err := fingerprintLocalAssets(html, assetsDir, opts.basePath)
	if err != nil {
		return "", nil, fmt.Errorf("fingerprinting assets: %w", err)
	}
	html = fingerprintedHTML

	if mirrorer != nil {
		updated, err := mirrorer.rewriteHTML(html)
		if err != nil {
			return "", nil, fmt.Errorf("mirroring external assets: %w", err)
		}
		html = updated
	}

	return html, toCopy, nil
}

// applyPositionBasedTransforms is the default asset transform path (used when
// -inline-assets is not set). It applies:
//   - Position-based CSS loading: head CSS inlined as <style>, body CSS deferred.
//   - SVG icon inlining for icons below svgInlineSizeLimit.
//   - JS inlining for scripts below opts.jsInlineThreshold (when > 0).
func applyPositionBasedTransforms(html string, opts buildOptions, assetsDir string) (string, error) {
	// Position-based CSS: head CSS → <style> (critical), body CSS → deferred external
	// (or inlined when -inline-body-css is set).
	updated, err := transformStylesheets(html, assetsDir, opts.embedFonts, opts.inlineBodyCSS, opts.cssPrune)
	if err != nil {
		return "", fmt.Errorf("transforming stylesheets: %w", err)
	}
	html = updated

	// Inline small SVGs as <svg> elements to eliminate per-icon HTTP requests.
	updated, err = inlineLocalSVGs(html, assetsDir)
	if err != nil {
		return "", fmt.Errorf("inlining SVGs: %w", err)
	}
	html = updated

	// Inline scripts below the size threshold to eliminate per-script HTTP requests.
	// Scripts referenced by more than one page use jsSharedInlineThreshold (when >= 0)
	// as their effective limit so they can be cached externally instead of inlined.
	if opts.jsInlineThreshold > 0 {
		updated, err = inlineSmallLocalScripts(html, assetsDir,
			opts.jsInlineThreshold, opts.jsSharedInlineThreshold, opts.sharedScripts)
		if err != nil {
			return "", fmt.Errorf("inlining small scripts: %w", err)
		}
		html = updated
	}
	// Defer every remaining local <script src> tag so the browser can keep
	// parsing/painting instead of blocking on each script's fetch in turn.
	updated, err = injectScriptDefer(html)
	if err != nil {
		return "", fmt.Errorf("deferring scripts: %w", err)
	}
	html = updated

	// Inject <link rel="preload" as="script"> hints for any local scripts that were NOT
	// inlined (i.e. they will be fingerprinted and served as separate cached files).
	// Preloads let the browser start fetching these scripts at HTML parse time instead
	// of waiting to encounter the <script> tag later in the body.
	html = injectCachedScriptPreloads(html)

	// Last, after every injection that can leave one behind.
	html = blankIndentedLines(html)
	return html, nil
}

// blankIndentedLines empties lines that contain nothing but spaces and tabs.
//
// A Go template action on its own indented line ("  {{if .X}}\n") leaves the
// indentation and the newline behind when the action renders nothing, so the
// generated page carries whitespace-only lines the template author never wrote
// — `grep -rE '^[ \t]+$' src/templates/` finds zero in the sites that get them.
// html-validate's no-trailing-whitespace flags every one, and because the
// source line is in a template that looks clean, there is nothing a site author
// can fix. ffreis-editify carried 27 such errors across 9 generated pages, every
// remaining markup error it had.
//
// Only all-whitespace lines are touched, never trailing whitespace after real
// content: inside <pre> or <textarea> that would be a visible change, whereas a
// whitespace-only line renders identically empty either way.
func blankIndentedLines(html string) string {
	if !whitespaceOnlyLineRE.MatchString(html) {
		return html
	}
	return whitespaceOnlyLineRE.ReplaceAllString(html, "")
}

// injectScriptDefer adds `defer` to every local <script src="..."> tag that
// doesn't already declare `defer`, `async`, or `type="module"` (a module
// script is deferred by the HTML spec already). A script tag the template
// author already marked defer/async keeps whatever they chose.
//
// defer lets the browser continue parsing the rest of the document instead
// of blocking on each script's fetch in turn, while defer's own spec
// guarantee — deferred scripts execute in document order, after parsing
// completes but before DOMContentLoaded — keeps every script's relative
// execution order identical to today's synchronous load. That's the same
// "strictly faster, never a behavior change" shape as
// injectCachedScriptPreloads/injectDefaultLazyLoading, so — like them —
// this is unconditional, no flag.
//
// Scoped to local scripts only, matching inlineSmallLocalScripts/
// injectCachedScriptPreloads: an externally-hosted script may have an
// author-intended synchronous-load reason (e.g. a polyfill gating what
// runs after it) that this compiler has no visibility into.
func injectScriptDefer(html string) (string, error) {
	return replaceTagWith(html, scriptTagRE, func(tag string, refs []string) (string, error) {
		src := refs[1]
		if isExternalRef(src) {
			return tag, nil
		}
		if strings.EqualFold(getTagAttr(tag, "type"), "module") {
			return tag, nil
		}
		if scriptDeferOrAsyncRE.MatchString(tag) {
			return tag, nil
		}
		// tag is the whole "<script ...src=...>...</script>" span --
		// scriptTagRE requires an immediately-following close tag with no
		// body — so addOrReplaceAttr's generic "insert before the tag's
		// last >" would land on </script>'s '>' instead of the opening
		// tag's, producing invalid markup like "</script defer>".
		// Insert right after the OPENING tag's own '>' (the first one)
		// explicitly instead.
		idx := strings.Index(tag, ">")
		if idx == -1 {
			return tag, nil
		}
		// Bare `defer`, not `defer="defer"`. Both are valid HTML, but the
		// value form is the XHTML spelling and html-validate's default
		// attribute-boolean-style ("omit") rejects it — so every consumer
		// running the fleet's own markup gate sees one error per deferred
		// script in output this compiler generated. Measured on ffreis-editify:
		// 8 of its 35 html-validate errors were exactly this.
		return tag[:idx] + ` defer` + tag[idx:], nil
	})
}

// injectCachedScriptPreloads injects a <link rel="preload" as="script" href="..."> hint
// before </head> for every local <script src="..."> tag that survived the inline step
// (i.e. will be served as a separate cached file). Preloads that are already present and
// external script URLs are skipped. The injected hrefs are local paths so they will be
// fingerprinted by the subsequent fingerprintLocalAssets step, resulting in the same
// content-hash as the script tag itself — the browser's preload cache hit fires exactly
// when the deferred script tag is encountered.
func injectCachedScriptPreloads(html string) string {
	// Collect all remaining local <script src> hrefs.
	var preloads []string
	seen := map[string]bool{}
	scriptTagRE.ReplaceAllStringFunc(html, func(tag string) string {
		m := scriptTagRE.FindStringSubmatch(tag)
		if m == nil {
			return tag
		}
		src := m[1]
		if isExternalRef(src) || seen[src] {
			return tag
		}
		seen[src] = true
		preloads = append(preloads, src)
		return tag
	})
	if len(preloads) == 0 {
		return html
	}

	// Collect hrefs already declared as preloads in the document so we don't duplicate.
	existingPreloads := map[string]bool{}
	preloadTagRE.ReplaceAllStringFunc(html, func(tag string) string {
		m := preloadTagRE.FindStringSubmatch(tag)
		if m != nil {
			existingPreloads[m[1]] = true
		}
		return tag
	})

	// Build the injection block.
	var sb strings.Builder
	for _, src := range preloads {
		if existingPreloads[src] {
			continue
		}
		sb.WriteString(`<link rel="preload" as="script" href="`)
		sb.WriteString(src)
		sb.WriteString("\">\n    ")
	}
	inject := strings.TrimRight(sb.String(), "\n ")
	if inject == "" {
		return html
	}
	return headEndRE.ReplaceAllString(html, inject+headEndTag)
}

// injectLCPImagePreload inserts a <link rel="preload" as="image"> for the
// page's Largest-Contentful-Paint candidate — the <img> carrying
// fetchpriority="high", whether addPriorityHints put it there or an author did.
//
// It goes at the TOP of <head>, not before </head> like every other injection
// in this file, and the position is the whole point. A preload hint is only
// worth what it saves, and what it saves is the distance between where the
// browser's preload scanner can first see the image URL and where the <img>
// itself sits in the byte stream. On a page whose CSS this compiler has
// inlined, that distance is most of the document. Measured on a built artwork
// page of this fleet: 95,693 bytes total, of which 60,362 are one inlined
// <style> starting at byte 2,908; </head> closes at 63,753 and the LCP <img>
// is at 72,063. Injected before </head> the hint would land at 63,753 and buy
// ~8KB. Injected after <head> opens it lands at ~900 and buys ~71KB — about
// 355ms on the 1.6Mbps link this fleet's lightbox regressions were measured on.
//
// Three cases are deliberately skipped rather than guessed at:
//
//   - A srcset on the image. The browser then picks a candidate this hint
//     cannot name, so a plain href preload can fetch a SECOND bitmap that is
//     never used. Matching it would need imagesrcset/imagesizes; until the
//     asset pipeline can discover srcset candidates at all (it fingerprints
//     and copies `src` only) there is nothing to match, so no hint is emitted.
//   - An external URL, consistent with injectCachedScriptPreloads: a
//     cross-origin preload needs its own connection, which a preconnect —
//     already emitted for font origins — serves better.
//   - A data: URI with no data-src beside it, i.e. an image inlined by
//     -raster-inline-threshold. It is already in the document; preloading the
//     same bytes a second time is pure waste.
//
// The LQIP case is NOT skipped: there src holds the blur placeholder and
// data-src the real bitmap, which is exactly the fetch worth starting early.
//
// Runs before fingerprintLocalAssets and before processLQIPImages: the href
// copied out of the tag is the plain local path, which the fingerprint step
// then rewrites to the same content hash as the <img> itself (it rewrites
// rel="preload" hrefs — see fingerprint.go), so the hint hits exactly the
// cache entry the <img> will. Same contract as injectCachedScriptPreloads.
// Running ahead of LQIP also means src still holds the real bitmap rather than
// the placeholder; the data-src branch below is for markup that defers by hand.
func injectLCPImagePreload(html string) string {
	href := lcpImagePreloadHref(html)
	if href == "" {
		return html
	}
	for _, m := range preloadTagRE.FindAllStringSubmatch(html, -1) {
		if m[1] == href {
			return html // already hinted, by an author or an earlier pass
		}
	}
	loc := headOpenTagRE.FindStringIndex(html)
	if loc == nil {
		return html // no <head> (e.g. a fragment page); nothing to anchor to
	}
	at := loc[1]
	// Stay after any <base href>, which injectBaseHref puts immediately after
	// <head> opens. Today's hrefs are root-relative and so unaffected by it,
	// but a <base> that preceded the hint tomorrow would silently change what
	// the hint resolves to, and the ordering costs nothing to get right.
	if b := baseHrefTagRE.FindStringIndex(html); b != nil && b[0] >= at && b[1] < len(html) {
		at = b[1]
	}
	// And after <meta charset>, which has to stay inside the document's first
	// 1024 bytes and is conventionally the first thing in <head> so the parser
	// never has to restart on an encoding it guessed wrong. The hint is pure
	// ASCII and so could not itself trigger that, but "nothing precedes the
	// charset" is the rule worth keeping intact rather than the exception
	// worth arguing. Costs the hint a few dozen bytes out of ~72,000.
	if c := metaCharsetTagRE.FindStringIndex(html); c != nil && c[0] >= at && c[1] < len(html) {
		at = c[1]
	}
	// htmlEscape even though href cannot currently contain a quote:
	// lcpImagePreloadHref only ever returns getTagAttr output, and that
	// regex captures ([^"']+), excluding both quote characters. CodeQL
	// flags the raw concatenation as critical regardless, and it is right
	// to: the safety lives in a regex two files away, so any future change
	// to how the src is extracted would silently turn this into attribute
	// injection. Escaping is a no-op for every value reachable today.
	tag := `<link rel="preload" as="image" href="` + htmlEscape(href) + `" fetchpriority="high">`
	return html[:at] + "\n    " + tag + html[at:]
}

// lcpImagePreloadHref returns the URL to preload for the page's LCP image
// candidate, or "" when no hint should be emitted. See injectLCPImagePreload
// for why each case is excluded.
func lcpImagePreloadHref(html string) string {
	for _, tag := range imgTagRE.FindAllString(html, -1) {
		if !strings.EqualFold(getTagAttr(tag, "fetchpriority"), "high") {
			continue
		}
		if getTagAttr(tag, "srcset") != "" {
			return ""
		}
		href := getTagAttr(tag, "src")
		if isDataURI(href) {
			href = getTagAttr(tag, "data-src")
		}
		if href == "" || isDataURI(href) || isExternalRef(href) {
			return ""
		}
		return href
	}
	return ""
}

// transformStylesheets applies position-based CSS loading: stylesheet links in <head>
// are inlined (critical path, zero-latency), while links in <body> are kept external
// and given the media="print" onload deferred-loading pattern (non-blocking).
//
// This mirrors the JS-at-end convention: document position signals loading priority.
// Templates that want a stylesheet deferred simply place its <link> in the body.
// If </head> is absent the entire document is treated as head (all CSS inlined).
func transformStylesheets(doc, assetsDir string, embedFonts, inlineBodyCSS bool, prune cssPruneOptions) (string, error) {
	loc := headEndRE.FindStringIndex(doc)
	if loc == nil {
		return inlineLocalStylesheetsPreserveURLs(doc, doc, assetsDir, embedFonts, prune)
	}
	head, err := inlineLocalStylesheetsPreserveURLs(doc[:loc[0]], doc, assetsDir, embedFonts, prune)
	if err != nil {
		return "", err
	}
	var tail string
	if inlineBodyCSS {
		tail, err = inlineLocalStylesheetsPreserveURLs(doc[loc[0]:], doc, assetsDir, embedFonts, prune)
	} else {
		tail, err = deferLocalStylesheets(doc[loc[0]:], assetsDir)
	}
	if err != nil {
		return "", err
	}
	return head + tail, nil
}

// deferLocalStylesheets rewrites local <link rel="stylesheet"> tags found in the
// document body to use the media="print" onload deferred-loading pattern, which
// fetches the CSS without blocking rendering. A <noscript> fallback is appended after
// each transformed tag for environments where JavaScript is unavailable.
// External stylesheet URLs are left unchanged.
func deferLocalStylesheets(doc, assetsDir string) (string, error) {
	return replaceTagWith(doc, stylesheetTagRE, func(tag string, refs []string) (string, error) {
		href := refs[1]
		if isExternalRef(href) {
			return tag, nil
		}
		// Verify the asset exists; skip if not found.
		if _, _, err := readAsset(assetsDir, href); err != nil {
			return tag, nil
		}
		deferred := addOrReplaceAttr(tag, "media", "print")
		deferred = addOrReplaceAttr(deferred, "onload", "this.media='all'")
		noscript := `<noscript>` + tag + `</noscript>`
		return deferred + "\n" + noscript, nil
	})
}

// inlineLocalSVGs replaces <img src="*.svg"> tags that reference small local
// SVG files with the SVG XML content inline, eliminating the HTTP request for
// the icon. SVGs >= svgInlineSizeLimit are left for normal fingerprinting.
//
// Runs in the default build pipeline after CSS transforms and before LQIP and
// fingerprinting, so that inlined SVGs are not double-processed. Skipped in
// -inline-assets mode where inlineLocalImages already handles SVGs as data URIs.
func inlineLocalSVGs(doc, assetsDir string) (string, error) {
	return replaceTagWith(doc, imgTagRE, func(tag string, refs []string) (string, error) {
		src := refs[1]
		if isExternalRef(src) {
			return tag, nil
		}
		if strings.ToLower(path.Ext(strings.SplitN(src, "?", 2)[0])) != ".svg" {
			return tag, nil
		}
		data, _, err := readAsset(assetsDir, src)
		if err != nil || len(data) >= svgInlineSizeLimit {
			return tag, nil // not found or too large: leave for fingerprinting
		}
		return svgFromImgTag(tag, data), nil
	})
}

// injectDefaultLazyLoading adds loading="lazy" to every <img> that doesn't
// already declare a loading attribute (eager, lazy, or otherwise) — see the
// call site in transformPage for why this runs unconditionally and where it
// sits relative to SVG inlining and LQIP.
//
// The page's FIRST image is deliberately exempt, and instead gets
// fetchpriority="high" and decoding="async". Lazy-loading it was this
// transform's own anti-pattern: the first image is the Largest Contentful Paint
// candidate on a typical page, and loading="lazy" means the browser will not
// even request it until layout has run — so the default turned the one image
// that should have been prioritised into the one that measured slowest. The
// `lcp-image-not-lazy` convention gate catches the hand-written case this
// cannot: an explicit loading="lazy" in a template, which is respected here
// rather than silently overridden.
//
// No loading attribute is written for the first image. Absent means eager to
// every browser, and writing loading="eager" would opt it into LQIP
// placeholder generation (lqip.go keys off exactly that value) — a separate
// behaviour change that has nothing to do with priority.
func injectDefaultLazyLoading(html string) (string, error) {
	first := true
	return replaceTagWith(html, imgTagRE, func(tag string, _ []string) (string, error) {
		isFirst := first
		first = false

		explicit := getTagAttr(tag, "loading")
		if isFirst {
			if strings.EqualFold(explicit, "lazy") {
				return tag, nil // hand-written: respected here, reported by the gate
			}
			return addPriorityHints(tag), nil
		}
		if explicit != "" {
			return tag, nil // explicit loading attribute present — respect it
		}
		return addOrReplaceAttr(tag, "loading", "lazy"), nil
	})
}

// addPriorityHints marks an image as the one to fetch first. Both attributes
// are only added when absent, so an author who set them keeps their values.
func addPriorityHints(tag string) string {
	if getTagAttr(tag, "fetchpriority") == "" {
		tag = addOrReplaceAttr(tag, "fetchpriority", "high")
	}
	if getTagAttr(tag, "decoding") == "" {
		tag = addOrReplaceAttr(tag, "decoding", "async")
	}
	return tag
}

// svgFromImgTag prepares raw SVG bytes for inline HTML embedding:
//   - strips the <?xml ...?> processing instruction (invalid in HTML5)
//   - merges the img's class attribute into the <svg> root element's class
//   - converts a non-empty alt to aria-label + role="img" on <svg>;
//     an empty alt becomes aria-hidden="true" (decorative icon)
//   - copies width/height from the img when the <svg> root lacks them
func svgFromImgTag(imgTag string, svgData []byte) string {
	svg := strings.TrimSpace(xmlProcInstRE.ReplaceAllString(string(svgData), ""))

	loc := svgRootTagRE.FindStringIndex(svg)
	if loc == nil {
		return svg
	}

	root := svg[loc[0]:loc[1]]
	extra := ""

	imgClass := getTagAttr(imgTag, "class")
	imgAlt := getTagAttr(imgTag, "alt")
	imgWidth := getTagAttr(imgTag, "width")
	imgHeight := getTagAttr(imgTag, "height")

	if imgClass != "" {
		if existing := getTagAttr(root, "class"); existing != "" {
			root = strings.Replace(root, `class="`+existing+`"`, `class="`+escapeAttrQuotes(imgClass)+` `+existing+`"`, 1)
		} else {
			extra += ` class="` + escapeAttrQuotes(imgClass) + `"`
		}
	}
	if imgAlt != "" {
		// imgAlt is the raw attribute value extracted from HTML — already entity-encoded
		// by the template engine. Only escape " to avoid breaking the aria-label delimiter.
		extra += ` aria-label="` + escapeAttrQuotes(imgAlt) + `" role="img"`
	} else if getTagAttr(root, "aria-hidden") == "" {
		extra += ` aria-hidden="true"`
	}
	if imgWidth != "" && getTagAttr(root, "width") == "" {
		extra += ` width="` + escapeAttrQuotes(imgWidth) + `"`
	}
	if imgHeight != "" && getTagAttr(root, "height") == "" {
		extra += ` height="` + escapeAttrQuotes(imgHeight) + `"`
	}

	if extra != "" {
		if strings.HasSuffix(root, "/>") {
			root = root[:len(root)-2] + extra + "/>"
		} else {
			root = root[:len(root)-1] + extra + ">"
		}
	}

	return svg[:loc[0]] + root + svg[loc[1]:]
}

// googleFontsCSSOrigin is special-cased in hoistExternalCSSImports: Google's
// own documented recommendation is to preconnect to fonts.googleapis.com (the
// CSS) AND fonts.gstatic.com (the font files that CSS response references),
// not just the host the @import itself names. Specific and verifiable enough
// to hardcode; a general CDN-to-related-host table is not attempted here.
const (
	googleFontsCSSOrigin  = "https://fonts.googleapis.com"
	googleFontsFileOrigin = "https://fonts.gstatic.com"
)

// hoistExternalCSSImports finds @import url("https://...") statements left
// inside an inlined <style> block — flattenCSSImports always leaves an
// external @import verbatim (see expandCSSImport in inlining.go), since the
// compiler has no local file to expand it from — and hoists each into a real
// <link rel="stylesheet"> immediately before that <style> block, plus a
// <link rel="preconnect"> for its origin.
//
// An @import nested inside a <style> block still carries @import's inherent
// "this stylesheet isn't ready until the import resolves" semantics, and is
// less reliably/early discovered by a browser's preload scanner than an
// explicit sibling <link> — the same reason every web-performance guide
// recommends <link> over @import, regardless of whether the importing
// stylesheet is itself inline or external. Hoisting changes nothing about
// what loads or how the page looks, only when the browser can start
// fetching it — like injectCachedScriptPreloads/injectDefaultLazyLoading,
// this is unconditional, no flag: strictly faster, never a behavior change.
//
// The hoisted <link> is inserted immediately before the <style> block it
// came from (not collected and dropped at the end of <head>) so cascade
// order is preserved exactly: @import rules apply before the rest of that
// stylesheet, same as a preceding sibling <link> would. Each distinct
// import URL is hoisted once per page even if it's repeated across multiple
// <style> blocks (e.g. separately inlined head and body CSS both importing
// the same font).
func hoistExternalCSSImports(html string) (string, error) {
	seenImport := map[string]bool{}
	seenOrigin := map[string]bool{}

	return replaceTagWith(html, styleTagRE, func(_ string, refs []string) (string, error) {
		attrs, content := refs[1], refs[2]

		var prefix strings.Builder
		newContent := cssImportRE.ReplaceAllStringFunc(content, func(stmt string) string {
			m := cssImportRE.FindStringSubmatch(stmt)
			if m == nil {
				return stmt
			}
			ref := strings.TrimSpace(m[1])
			if !isExternalRef(ref) {
				return stmt // local @import: flattenCSSImports already expanded it
			}
			// @import's optional trailing media query ("@import url(...)
			// print;") must carry over as the hoisted <link>'s media
			// attribute — dropping it would silently make a conditional
			// import unconditional.
			media := strings.TrimSpace(m[2])
			if seenImport[ref] {
				return "" // already hoisted elsewhere on this page
			}
			seenImport[ref] = true

			origin := originOf(ref)
			if !seenOrigin[origin] {
				seenOrigin[origin] = true
				prefix.WriteString(`<link rel="preconnect" href="` + htmlEscape(origin) + `">` + "\n    ")
				if origin == googleFontsCSSOrigin && !seenOrigin[googleFontsFileOrigin] {
					seenOrigin[googleFontsFileOrigin] = true
					prefix.WriteString(`<link rel="preconnect" href="` + googleFontsFileOrigin + `" crossorigin>` + "\n    ") //nolint:lll // a package constant, not input
				}
			}
			mediaAttr := ""
			if media != "" {
				mediaAttr = ` media="` + htmlEscape(media) + `"`
			}
			prefix.WriteString(`<link rel="stylesheet" href="` + htmlEscape(ref) + `"` + mediaAttr + `>` + "\n    ")
			return ""
		})

		return prefix.String() + "<style" + attrs + ">" + newContent + "</style>", nil
	})
}

// originOf returns rawURL's scheme://host, or rawURL itself if it doesn't
// parse as an absolute URL (defensive only — isExternalRef already confirmed
// an http(s):// or scheme-relative prefix before this is ever called).
func originOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return rawURL
	}
	return u.Scheme + "://" + u.Host
}
