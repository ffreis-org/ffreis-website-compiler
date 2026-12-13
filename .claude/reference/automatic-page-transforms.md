## Automatic page transforms (`transformPage` in `internal/buildcmd/buildcmd.go`)

Every page produced by `build` / `build-static` passes through `transformPage`, which
applies these transforms in order:

### CSS/JS delivery: the coherent model

Every local CSS or JS reference ends up delivered one of three ways. Which one applies
is decided **per reference**, by **where it sits in the rendered page**, not by any
per-file configuration:

| Delivery                                | How a reference gets here                                                                                                                                                                            | Cacheable across pages?                     | Extra HTTP request?                           |
| --------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------- | --------------------------------------------- |
| **Inlined** (`<style>`/`<script>` body) | CSS in `<head>` (always); CSS in `<body>` with `-inline-body-css`; JS under `-js-inline-threshold` (or `-js-shared-inline-threshold` for multi-page scripts); anything at all under `-inline-assets` | No — duplicated into every page's HTML      | No                                            |
| **Deferred external**                   | `<link rel=stylesheet>` in `<body>`, default (no `-inline-body-css`)                                                                                                                                 | Yes                                         | Yes, but non-blocking (`media="print"` trick) |
| **Fingerprinted external**              | JS at/above the inline threshold; any CSS/JS left external by the rules above                                                                                                                        | Yes, long-term (`Cache-Control: immutable`) | Yes                                           |

Two independent flags change the _boundary_, not the mechanism: `-inline-assets` moves
**everything** (CSS, JS, images, icons) to the inlined column regardless of position —
see "Full inlining" below, a wholly separate code path from the position-based one.
`-inline-body-css` only moves body CSS from deferred-external to inlined; it never
touches JS.

**Per-page CSS pruning (`-prune-unused-css-per-page`, `internal/buildcmd/cssprune.go`)
is an orthogonal layer that runs on any CSS about to be inlined as a `<style>` block** —
head CSS always, plus body CSS too when `-inline-body-css` is set, but never the
deferred-external or fingerprinted-external paths (nothing to prune in a file that stays
external and shared), and not currently the `-inline-assets` full-inline path — see the
limitation noted under "Full inlining" below. Before a stylesheet is wrapped in
`<style>`, every selector is checked
against the tokens (class/id names) actually reachable from that one page: its own
rendered HTML, any inline `<script>` body, and any local `<script src>` file it
references (so classes assembled client-side in JS template literals still count as
"used"). A selector with no matching token on this page is dropped. This is what makes
each page's inlined CSS scoped to _that page_ instead of carrying the whole site's
stylesheet — see `-css-safelist` below for the escape hatch when a class is added by
something the scanner can't see (e.g. a third-party script, or markup built from a
string concatenation the scanner doesn't recognize).

- **`-css-safelist <path>`** (default: `src/data/css-safelist.yaml` if present) — selector
  patterns (supports a single trailing `*` wildcard) that always survive pruning
  regardless of token matching. Use for classes a site knows are added dynamically in a
  way the JS/HTML scanner can't trace.

### 1. Position-based CSS loading

Document position signals loading priority — mirroring the JS-at-end convention:

- **`<link rel="stylesheet">` in `<head>`** → inlined as a `<style>` block (critical path).
  Zero HTTP requests; page is fully styled from the first byte. Inlined CSS is **minified**
  (comments stripped, whitespace collapsed, `/*! preserved */` bang-comments kept). Local
  `@import` rules are **flattened recursively** — imported CSS is inlined verbatim with its
  own `url()` refs resolved; external `@import` (CDN fonts) are left untouched. `url()` refs
  (fonts, backgrounds) are rewritten to root-relative paths (`/fonts/file.woff2`) so they
  stay external and benefit from fingerprinting and long-lived caching.

- **`<link rel="stylesheet">` in `<body>`** → kept external, transformed to the deferred
  pattern:
  ```html
  <link
    rel="stylesheet"
    href="component.a1b2c3d4.css"
    media="print"
    onload="this.media='all'"
  />
  <noscript><link rel="stylesheet" href="component.a1b2c3d4.css" /></noscript>
  ```
  `media="print"` allows the browser to fetch without blocking rendering; `onload` applies
  the styles once ready. The `<noscript>` fallback handles JS-disabled environments. The
  href is fingerprinted by the next step.

**Convention for template authors:** place a stylesheet `<link>` in `<head>` if it affects
above-fold content (layout, header, typography). Place it in `<body>` if it can wait —
widgets below the fold, form validation, cookie banners, etc. No attribute or naming change
needed; position alone is the signal.

`<link media="screen and (...)">` in `<head>` are inlined as matching `<style media="...">`
blocks so responsive CSS continues to behave correctly.

When `-inline-assets` is set, full inlining (including data-URI fonts) is used for both
head and body instead, bypassing this step — see "Full inlining" below.

**Fragment pages (`pages.<name>.fragment: true`, `internal/sitegen/sitegen.go`):** a
fragment page's template defines `{{define "<pageName>"}}` directly instead of using the
shared layout, so its rendered output has no `<head>`/`</head>` at all. `transformStylesheets`
treats a document with no `</head>` as **entirely head content** — so every stylesheet
`<link>` a fragment page references (wherever it appears in its own markup) is inlined and
pruned exactly like normal head CSS, never deferred. A fragment page is therefore always
fully self-contained CSS-wise; there is no body-CSS behavior to opt into for it.

**Optional flags:**

- **`-embed-fonts`** (default off): embeds font files (`woff2`/`woff`/`ttf`/`otf`/`eot`)
  referenced by `url()` in inlined CSS as base64 data URIs, eliminating font files from
  dist. Increases HTML size by ~1.37× per font file. Appropriate for single-page sites or
  intranet deployments; avoid for multi-page sites where font caching is beneficial.

- **`-inline-body-css`** (default off): inlines body `<link rel=stylesheet>` as `<style>`
  blocks instead of the deferred external pattern. Eliminates all CSS files from dist but
  prevents cross-page CSS cache reuse. Both `-embed-fonts` and `-inline-body-css` apply to
  body CSS when used together.

### 2. Navigation enhancement injection (progressive enhancement)

Two `<head>` elements are injected before `</head>` by `injectNavigationEnhancements`:

- **Cross-document view transitions** (`<style>@view-transition{navigation:auto}</style>`)
  — fades between pages instead of a hard repaint on same-origin navigation.
  Chrome 126+/Edge 126+; silently ignored elsewhere.

- **Speculation Rules** (`<script type="speculationrules">…</script>`)
  — prerenders same-origin pages on hover (`eagerness: "moderate"`), making navigation
  near-instant. Chrome 121+; silently ignored elsewhere.

These run on top of CSS inlining and serve as a progressive enhancement layer. They are
secondary to CSS inlining: even without them, FOUC is already eliminated by the inline CSS.

### 3. SVG icon inlining (`buildcmd.go` — `inlineLocalSVGs`)

For every `<img src="local.svg">` referencing a local SVG file smaller than 8 KB:

- Replaces the `<img>` tag with the full `<svg>` XML content inline.
- Strips the `<?xml ...?>` processing instruction (invalid in HTML5).
- Merges the `<img>`'s `class` attribute into the `<svg>` root element's `class`.
- Non-empty `alt` → `aria-label="..."` + `role="img"` on `<svg>`.
  Empty `alt` → `aria-hidden="true"` (decorative icon).
- Copies `width`/`height` from `<img>` to `<svg>` when the SVG root lacks them.
- SVGs ≥ 8 KB are skipped and fingerprinted as external files instead.

Benefits: eliminates one HTTP request per icon, enables CSS styling of SVG internals
(fill, stroke), and removes small icon files from S3 output entirely. Runs in the
normal build pipeline only (skipped when `-inline-assets` is set, where
`inlineLocalImages` already handles SVGs as data URIs).

### 4. JS size-threshold inlining with cross-page sharing awareness (`buildcmd.go` — `inlineSmallLocalScripts`, `collectSharedScripts`)

For every `<script src="...">` referencing a local file below the threshold:

- Replaces the tag with an inline `<script>` block containing the file's content.
- `type="module"` scripts are always skipped (module scoping/`import` semantics break
  when inlined).
- Files at or above the threshold stay external and are fingerprinted.

**Flags:**

- **`-js-inline-threshold`** (default 8192 bytes; set 0 to disable) — applies to all scripts,
  or only to single-page scripts when `-js-shared-inline-threshold` is also set.
- **`-js-shared-inline-threshold`** (default -1 = disabled) — when set to a value ≥ 0,
  scripts that appear on **more than one rendered page** use this (lower) threshold instead
  of `-js-inline-threshold`. Set to 0 to never inline shared scripts (cache all of them).
  Set to 8192 to inline small shared utilities but cache larger shared scripts like ask.js.

**Cross-page analysis pre-pass (`collectSharedScripts`):** After all regular pages are
rendered (before `writePages`), `collectSharedScripts` scans every rendered HTML string with
`scriptTagRE` and counts how many pages reference each local script. Scripts with a count > 1
are placed in `buildOptions.sharedScripts`. Post pages and paginated pages inherit the same
base layout, so the regular-page analysis correctly identifies shared scripts for all outputs.

**Why this matters:** A script on every page (e.g. an ask-widget JS) benefits from CloudFront
caching — one request per browser session shared across all pages. A script on one page
benefits from inlining — no extra HTTP request, no cross-page caching opportunity lost.
The default (`-1`) preserves the original behaviour: threshold applies uniformly.

**`defer` semantics when inlining:** Inlined scripts lose the `defer` attribute and run
synchronously. Scripts inlined in `<head>` must handle early execution (via `DOMContentLoaded`
or similar); scripts inlined in `<body>` are safe since the preceding DOM is already parsed.

Runs after CSS transforms and SVG inlining, before LQIP and fingerprinting. Since
`assetusage.Validate()` runs on pre-transform HTML, the original `<script src>` tags are
still present at validation time — no change needed to asset validation.

### 4a. Script preload injection (`transform.go` — `injectCachedScriptPreloads`)

Runs immediately after the JS inlining step. For every local `<script src="...">` that
survived inlining (will be served as a separate cached file), injects a
`<link rel="preload" as="script" href="...">` before `</head>`. The fingerprinting step
then rewrites both the preload hint and the script tag to the same content-hashed filename,
so the browser's preload cache fires exactly when the deferred script is encountered —
typically 100-300 ms earlier on cold page loads. External CDN scripts and already-present
preloads are skipped. This runs unconditionally (no flag); it is always beneficial when
external local scripts exist.

### 4b. Default lazy-loading for non-eager images (`transform.go` — `injectDefaultLazyLoading`)

Runs after SVG inlining (so icons already converted to inline `<svg>` are
correctly skipped) and before LQIP. Adds `loading="lazy"` to every `<img>`
that doesn't already declare a `loading` attribute. Templates opt an image
out of the default (typically above-the-fold content, and a prerequisite for
LQIP below) by setting `loading="eager"` explicitly; an image with any
existing `loading` value (`eager`, `lazy`, or otherwise) is left untouched.
Runs unconditionally (no flag) — like script preload injection, this is
always beneficial and never load-order breaking.

**The page's first `<img>` is exempt** (capability `lcp-image-priority`). It
gets `fetchpriority="high"` and `decoding="async"`, and **no** `loading`
attribute at all. Lazy-loading it was this transform's own anti-pattern: the
first image is the typical Largest-Contentful-Paint candidate, and
`loading="lazy"` means the browser does not request it until layout has run, so
the default made the one image that should have been prioritised the one that
measured slowest. ffreis-editify, which declares `loading=` in no template at
all, shipped `loading="lazy"` on its hero purely because of this default.

No `loading` value is written for it on purpose: absent is eager to every
browser, while writing `loading="eager"` would opt the image into LQIP
placeholder generation below — a separate behaviour change. An authored
`loading="lazy"` on the first image is still respected here; the
`lcp-image-not-lazy` convention gate reports it, so the decision is made in
review rather than by a transform.

### 4c. LCP image preload (`transform.go` — `injectLCPImagePreload`)

Unconditional. The `<img>` marked `fetchpriority="high"` by 4b (or by an
author) also gets a `<link rel="preload" as="image" href="..."
fetchpriority="high">`.

**It is injected at the top of `<head>`, not before `</head>` like every other
injection in `transformPage`, and that is the entire point.** A preload is
worth the distance between where the preload scanner can first see the URL and
where the `<img>` actually sits in the byte stream. With CSS inlined (section

1. that distance is most of the document. Measured on a built artwork page of
   `vanessa-sogari-website`: 95,693 bytes total, 60,362 of them one inlined
   `<style>` opening at byte 2,908; `</head>` at 63,753; the LCP `<img>` at
   72,063. Appended before `</head>` the hint lands at 63,753 and saves ~8KB.
   Placed after `<head>` opens it lands at ~900 and saves ~71KB — roughly 355ms
   on a 1.6Mbps link.

It stays after `<meta charset>` and after any `<base href>` injected by
`injectBaseHref` — the charset must remain the first thing in `<head>`, and a
`<base>` preceding the hint would change what the hint resolves to. Both cost
a few dozen bytes out of ~72,000.

Four cases emit nothing rather than guess:

| Case                            | Why                                                                                                                                                                                                                                                                  |
| ------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| no `fetchpriority="high"` image | the page has no LCP candidate to hint                                                                                                                                                                                                                                |
| the image carries `srcset`      | the browser picks a candidate the hint cannot name, so a plain `href` preload can fetch a **second**, unused bitmap. Matching needs `imagesrcset`/`imagesizes`, and the asset pipeline cannot yet discover srcset candidates (it fingerprints and copies `src` only) |
| external origin                 | cross-origin wants the preconnect section 1 already emits, not a preload on a fresh connection                                                                                                                                                                       |
| `data:` URI with no `data-src`  | raster-inlined by section 6; the bytes are already in the document                                                                                                                                                                                                   |

The LQIP case is deliberately **not** skipped: `src` holds the placeholder and
`data-src` the real bitmap, which is exactly the fetch worth starting early.

Runs immediately after 4b, because on most pages `fetchpriority="high"` is
added _there_ rather than by the template — placed earlier it saw only the
author-marked minority and silently skipped five of this site's thirteen
pages. It therefore runs before fingerprinting: the plain local href it copies
is rewritten to the `<img>`'s own content hash by section 7, which rewrites
`rel="preload"` hrefs. Same contract as 4a.

### 5. LQIP — blur-up placeholders for above-fold images (`lqip.go`)

On by default; **`-lqip=false`** is the opt-out, and the `-lqip-*` flags below tune it.

For every `<img loading="eager" src="local.file">` (raster only — SVGs skipped):

- Decodes the image and scales it to **`-lqip-width`** px wide (default 20) by
  averaging each destination pixel's whole source block, encoding the result as a
  **`-lqip-quality`** JPEG (default 20).
- Replaces `src` with the base64 data URI (shows the blurry thumbnail immediately),
  moves the original path to `data-src`.
- Adds `class="lqip-pending"`, and injects the one rule that styles it:
  `filter: blur(<-lqip-blur>px); transition: filter <-lqip-fade-ms>ms ease`
  (defaults 8px / 300ms). Set both to 0 and no `<style>` is injected at all.
- Injects one `<style>` block and one `<script>` block per page: the script swaps in
  the full image (from `data-src`) when it loads, removing the blur class.

Three things about this are decisions rather than details:

- **The placeholder's height is rounded, not truncated.** A 1600×1110 source at
  width 20 is 13.875 px tall; flooring it to 13 gave the placeholder an aspect
  ratio 6.7% off the real image, so the picture visibly changed shape as it
  sharpened. (Vanessa, 2026-12-08, on vanessasogari.com's artwork lightbox.)
- **Transparency is flattened onto `-lqip-matte`** (default `#ffffff`). JPEG has
  no alpha channel, so a cut-out PNG/WebP has to land on some colour, and the
  straight premultiplied copy this used to do made transparent mean _black_ — a
  black slab in the placeholder for a cut-out on a light page. A dark-ground
  site should pass its own background colour.
- **Keying on `loading="eager"` is not configurable**, because the injected
  script starts every placeholder's real fetch immediately: a placeholder on a
  `loading="lazy"` image would defeat the deferral that attribute asks for. Opt
  an image in by marking it eager; opt the site out with `-lqip=false`.

A site whose CSS sizes an image with `inline-size: auto` (or `width: auto`) is
the one case that needs care: `auto` resolves against the **loaded bitmap**, so
for as long as the placeholder is the bitmap, that element is 20 px wide. Pin the
axis for `.lqip-pending`, or turn the pass off.

Requires `golang.org/x/image/webp` for WebP decode. JPEG and PNG use stdlib.
Runs before fingerprinting so `data-src` gets fingerprinted to the hashed filename.

### 5a. Responsive `srcset` generation (opt-in; `srcset.go` — `generateResponsiveSrcset`)

Optional; controlled by **`-generate-srcset`** (default off — existing build output is
byte-for-byte unchanged until a site sets this). For every local raster `<img src="...">`
wide enough to benefit:

- Reads the image's intrinsic width (`mediameta.ImageDimensions` — a cheap header read, no
  full decode).
- Works out which configured rungs it supports: every width in **`-srcset-widths`**
  (default `480,960`, ascending, comma-separated) strictly narrower than the source image,
  plus the source image's own width as an **uncapped top rung** (never upscaled). An image
  narrower than the second-smallest usable rung (fewer than two real candidates) is left
  untouched entirely — not a responsive image, just one redundant re-encode.
- Generates each rung by shelling out to the **`cwebp` CLI** — `cwebp -quiet -q
  <-srcset-quality, default 80> -resize <width> 0 <source> -o <output>` — producing a lossy
  WebP at that width with the aspect ratio preserved. The same source image is only ever
  encoded once per build even when referenced by multiple pages (an in-memory, per-build
  cache keyed by source path + width).
- Each generated candidate goes through the **same content-hash fingerprint+copy treatment**
  every other local asset gets (`fingerprint.go`'s `assetContentHash` / `insertHashInPath`):
  `images/portrait.jpg` at 480w becomes `images/portrait-480w.<hash>.webp`, written directly
  to the output directory. This is the gap the feature exists to close: before it, even a
  hand-authored `srcset` had its candidate files never copied into `dist/` (404s) and never
  fingerprinted — see any consuming site's `img.gohtml`-style partial for the comment
  documenting this from the template author's side, and `internal/conventions/
  rules_assetrefs.go`'s `resolvable-asset-refs` rule, which already inspected `srcset` for
  exactly this failure mode before this feature generated one.
- Adds the computed `srcset` to the tag, plus a `sizes` attribute (**`-srcset-sizes`**,
  default `100vw`) **only if the tag doesn't already have one** — this compiler has no
  page-layout information, so a single site-wide value is the opt-in's entire extent of
  art-direction. An `<img>` that already carries a `srcset` (hand-authored, or produced by
  an earlier call over the same markup) is never overwritten.

**Requires the `cwebp` CLI (system package `webp`) on `PATH`** — override its name/path
with **`-cwebp-bin`**. This is the compiler's first build-time dependency on an external
binary: no pure-Go encoder produces *lossy* WebP today — `golang.org/x/image/webp` (already
a dependency, used by LQIP above) is decode-only, and the pure-Go WebP *write* paths that
exist are lossless VP8L only, which is typically **larger** than a lossy source on
photographic/painterly content. `prepareBuild` resolves `cwebp` via `exec.LookPath` and
fails the build immediately, with an actionable error naming the missing binary and the
install command, if `-generate-srcset` is set and it isn't found — never partway through
page rendering, and never a panic. `containers/Dockerfile.cli`'s runtime image installs the
`webp` package so the published container can run this capability once a site opts in.

Skips mirror the rest of this pipeline's graceful-degradation precedent (an unsupported
image here never fails the build, it just leaves that one `<img>` alone): external refs,
data URIs (an LQIP- or raster-inline-processed image — runs after LQIP so an LQIP
placeholder's data-URI `src` is correctly skipped), SVGs, an already-`srcset`'d tag, an
asset that doesn't exist, and anything that fails to decode as a supported raster format.

### 6. Small raster image inlining (`buildcmd.go` — `inlineSmallLocalRasterImages`)

Optional; controlled by **`-raster-inline-threshold`** (default 0 = disabled).

For every `<img src="...">` whose src is a local raster file smaller than the threshold:

- Replaces `src` with a base64 data URI (same mechanism as `-inline-assets` images).
- Skips images whose `src` is already a data URI (i.e., LQIP-processed images).
- Skips SVG files (handled by `inlineLocalSVGs` above).
- Skips any tag that already carries a `srcset` (generated by 5a above, or hand-authored):
  a browser honouring `srcset` never falls back to `src`, so inlining it too would only add
  dead bytes to the page.
- Runs **after** LQIP so the `isDataURI` guard correctly excludes LQIP placeholders.

Trade-off: inlined images cannot be cached separately from the HTML page. Appropriate for
tiny icons (< 4 KB) that change with every deploy. Large images should stay external.

### 7. Asset fingerprinting (`fingerprint.go`)

Rewrites all local asset references to content-hashed filenames:
`portrait.webp` → `portrait.a1b2c3d4.webp` (SHA-256 of file, first 8 hex chars).

The packer (`ffreis-website-packer`) assigns `Cache-Control: immutable` (1 year) to
files whose names match `[._-][a-f0-9]{8,}[._-]`, so fingerprinted assets are
automatically cached long-term. Fingerprinting covers: `<img src>`, `<img data-src>`
(LQIP), `<link rel="preload" href>`, `<link rel="icon" href>` (also matches
`apple-touch-icon`), `<link rel="manifest" href>`, `<script src>`, and
`url()` inside inline `<style>` blocks. Data URIs and external URLs are left unchanged.

Only fingerprinted copies are written to the output directory. Originals (css/, fonts/,
images/, js/) are **not** copied to dist — only `ld/` (JSON-LD), `.well-known/` (e.g.
`security.txt`), and root discovery files (`favicon.ico`, `robots.txt`, `llms.txt`,
`humans.txt`) are copied wholesale, if present in `src/assets/`. This prevents dead
unreferenced files from accumulating in S3.

`manifest.json` and `site.webmanifest` are handled differently from the other
discovery files: they are **not** copied wholesale, because their `icons[].src`
entries name other local assets that must stay in sync with those assets'
fingerprinted filenames (`writeManifestFiles` in `assets.go`, called from
`writePages` once `basePath` is known). Each file (if present) is parsed as
JSON, every `icons[].src` is fingerprinted via the same mechanism as HTML
references (`fingerprintManifestIcons` in `fingerprint.go`), the referenced
icon files are copied to their hashed paths alongside the page-referenced
assets, and the rewritten JSON — unchanged if there is no `icons` key — is
written to dist. A manifest with no icons, an empty icons array, or invalid
JSON is left as-is rather than failing the build.

A local CSS/JS file under `src/assets/` must be reachable from at least one rendered
page (directly, or transitively via `@import`/`import`/`export from`) or the build fails
with an unused-asset error (`internal/assetusage`). Two flags narrow this check:

- **`-assets-ignore <glob,glob,...>`** (comma-separated `path.Match` globs, relative to
  the assets dir) — exempts matching paths (e.g. `js/examples/*.js`) from the unused-asset
  check entirely. Does not exempt a path that is referenced but missing — that still
  fails as a broken link, never silently ignored.
- **`-passthrough-files <path,path,...>`** (comma-separated, relative to the assets dir,
  each a file or directory) — copies the extra paths verbatim to dist, the same way the
  hardcoded well-known files (`favicon.ico`, `robots.txt`, ...) are. For files that
  aren't reachable through the template pipeline at all (e.g. a legacy static demo page,
  or a downloadable PDF only ever linked via `<a href>`) rather than merely exempt from
  the usage check. The same list is also passed to `internal/linkcheck`, so a template
  that links to one of these paths with a real `<a href>` is not reported as a broken
  link — `collectReachable` only ever indexes generated `*.html` pages, so without this
  a passthrough file you actually link to would fail the build despite existing.
  Unlike the hardcoded well-known files, which are skipped when absent, **a declared
  passthrough path that does not exist fails the build** (all missing entries are
  reported at once, naming the assets dir they were resolved against). That strictness
  is what makes the link-check exemption safe to grant by declaration: were a missing
  path dropped silently, a typo would skip the copy _and_ exempt the `<a href>`, shipping
  a dead download that neither gate caught.

### 8. External asset mirroring (flag: `-mirror-external-assets`)

Optional; downloads external CSS/JS/images and rewrites URLs to local copies.
Also processes `url()` references inside inline `<style>` blocks via `styleBlockRE`.

### Full inlining (flag: `-inline-assets`, `internal/buildcmd/inlining.go` — `inlineLocalAssets`)

An alternate pipeline, not an addition to the one above: when set, `transformPage` calls
`inlineLocalAssets` instead of `applyPositionBasedTransforms` (step 1 through 4a never
run). Inlines, regardless of document position: stylesheets (`inlineLocalStylesheets`,
data-URI `url()` refs including fonts), scripts (`inlineLocalScripts`), icons
(`inlineLocalIcons`), and images (`inlineLocalImages`) — producing a single
self-contained HTML file with zero other local HTTP requests. Appropriate for
single-page embeds or offline/intranet delivery where cross-page caching has no value.

**Known limitation:** `-prune-unused-css-per-page` is not applied on this path —
`inlineLocalStylesheets` inlines each stylesheet's full content with no token-matching
step. A site built with both flags together still gets the unpruned, full stylesheet
inlined. Fragment pages (above) are unaffected by this since they go through the
position-based pipeline (`-inline-assets` is a separate, whole-page flag, not something
a fragment page opts into on its own).
