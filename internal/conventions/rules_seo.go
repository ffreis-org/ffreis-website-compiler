package conventions

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/ffreis-org/ffreis-seo-core/pkg/htmlscan"
)

// This file holds the rules that make the compiler opinionated about SEO and
// Core Web Vitals rather than merely present. Each one exists because its
// absence is silent: the page renders, the build is green, and the cost shows
// up weeks later in an index or a field-data percentile.
//
// Every rule here is opt-in per site via conventions.yaml, like every other
// rule in this package — see the package doc. Adding one cannot break a site
// that has not named it.

// --------------------------------------------------- canonical correctness

const ruleNameCanonicalSelfReferential = "canonical-self-referential"

var ruleCanonicalSelfReferential = Rule{
	Name:   ruleNameCanonicalSelfReferential,
	Domain: DomainOutput,
	Doc: "Every page's <link rel=\"canonical\"> is an absolute URL whose path is the page's " +
		"own path. seo-meta-present only checks that a canonical EXISTS, and a canonical " +
		"that exists but points elsewhere is strictly worse than none at all: it asks " +
		"search engines to drop this page in favour of another, and they comply. The " +
		"classic shape is every page canonicalising to the site root, which deindexes the " +
		"whole site while passing every presence check.",
	Selects: selectsHTML,
	ScanTree: func(rel, contents string, tree Tree) []Finding {
		tags := htmlscan.Tokenize(contents)
		href := htmlscan.LinkHref(tags, "canonical")
		if href == "" {
			// seo-meta-present owns the absence case; reporting it twice would
			// make one fix clear two findings and read as a flaky gate.
			return nil
		}
		if !strings.HasPrefix(href, "http://") && !strings.HasPrefix(href, "https://") {
			return []Finding{{
				Rule: ruleNameCanonicalSelfReferential, File: rel,
				Detail: fmt.Sprintf("canonical %q is not absolute — a canonical is resolved by "+
					"crawlers that did not necessarily fetch this page from this host, so a "+
					"relative value is ambiguous and is commonly ignored outright", href),
			}}
		}
		// The two paths are written against different roots: rel carries the
		// scanned output root ("dist/about/index.html"), while the canonical is
		// written against the live origin and carries the deployment's base
		// path instead ("https://example.com/en/about/"). Neither prefix is a
		// prefix of the other, so comparing them directly reports every page on
		// a prefixed deployment. Asking the tree -- which resolves relative to
		// the root -- for the page's own root-relative path removes one of the
		// two framings, leaving a comparison that is actually meaningful.
		self := rootRelativePageKey(pageRelToRoot(rel, tree))
		target := strings.Trim(canonicalPagePath(canonicalURLPath(href)), "/")
		if canonicalMatchesPage(self, target) {
			return nil
		}
		return []Finding{{
			Rule: ruleNameCanonicalSelfReferential, File: rel,
			Detail: fmt.Sprintf("canonical points at %q but this page is %q — this page is "+
				"asking to be dropped from the index in favour of that one",
				canonicalURLPath(href), "/"+target),
		}}
	},
}

// canonicalMatchesPage reports whether a canonical's path identifies the page
// it sits on.
//
// An empty target means the canonical is the bare site root, which only the
// output root's own index may claim. That case cannot go through samePage: the
// tail comparison would have to match against "/", which every path ends past.
// Getting this wrong in the permissive direction is the exact failure the rule
// exists to catch -- every page canonicalising to the root.
func canonicalMatchesPage(self, target string) bool {
	if self == "" {
		// The output root's own index. Its canonical is the site root, which on
		// a prefixed deployment is the base path alone -- one segment, never
		// more. "/en" passes, "/en/about" does not.
		return !strings.Contains(target, "/")
	}
	return target == self || strings.HasSuffix(target, "/"+self)
}

// rootRelativePageKey reduces a root-relative file path to the page it serves.
//
// canonicalPagePath strips a "/index.html" suffix, which covers every nested
// page but not the root's own "index.html" -- there is no slash to strip, so it
// comes back as "index" and compares equal to nothing. The root page's key is
// the empty string, the same shape canonicalMatchesPage expects for "this is
// the site root".
func rootRelativePageKey(rootRel string) string {
	key := canonicalPagePath(rootRel)
	if key == "index" {
		return ""
	}
	return key
}

// pageRelToRoot returns rel's path relative to the scanned root.
//
// rel is website-root-relative and so carries the scan root's own prefix, but
// Tree resolves from the scan root. The prefix that has to be dropped is
// therefore discoverable by asking: the first suffix of rel the tree confirms
// exists is the page's own root-relative path.
//
// Probed with a leading slash deliberately. Tree resolves a root-absolute path
// from the scan root, but a RELATIVE one against the directory of the file
// being scanned -- so `Exists("about/index.html")` while scanning
// dist/about/index.html asks about dist/about/about/index.html and is always
// false, which would silently defeat this whole function.
//
// Falling back to rel unchanged is the conservative answer: it can only make
// the comparison stricter, never report a correct canonical as wrong... which
// is exactly what the unprefixed probe did before this comment existed.
func pageRelToRoot(rel string, tree Tree) string {
	parts := strings.Split(rel, "/")
	for i := range parts {
		candidate := strings.Join(parts[i:], "/")
		if tree.Exists("/" + candidate) {
			return candidate
		}
	}
	return rel
}

// canonicalURLPath returns the path component of an absolute URL, without
// parsing it: net/url would accept and normalise shapes this rule wants to
// report, and the scheme prefix is already known to be present.
func canonicalURLPath(absolute string) string {
	rest := absolute
	for _, scheme := range []string{"https://", "http://"} {
		rest = strings.TrimPrefix(rest, scheme)
	}
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	if i := strings.Index(rest, "/"); i >= 0 {
		return rest[i:]
	}
	return "/"
}

// ------------------------------------------------------- CLS: image sizing

const ruleNameImageDimensions = "image-dimensions-present"

// imgStyleAspect matches an inline aspect-ratio declaration, the one other way
// an <img> can reserve its own space before the file arrives.
var imgStyleAspect = regexp.MustCompile(`(?i)aspect-ratio\s*:`)

var ruleImageDimensions = Rule{
	Name:   ruleNameImageDimensions,
	Domain: DomainOutput,
	Doc: "Every <img> declares both width and height (or an aspect-ratio), so the browser " +
		"can reserve its box before the bytes arrive. Without them the image occupies zero " +
		"height until it decodes and then shoves everything below it down the page — this " +
		"is the single largest contributor to Cumulative Layout Shift, and it is invisible " +
		"on a fast local connection. An SVG is exempt: it carries its own viewBox.",
	Selects: selectsHTML,
	Scan: func(rel, contents string) []Finding {
		var findings []Finding
		for _, t := range htmlscan.Tokenize(contents) {
			if t.Name != "img" || t.Closing {
				continue
			}
			src := t.AttrValue("src")
			if strings.HasSuffix(strings.ToLower(src), ".svg") || strings.HasPrefix(src, "data:image/svg") {
				continue
			}
			if imgStyleAspect.MatchString(t.AttrValue("style")) {
				continue
			}
			hasW := hasPositiveDimension(t, "width")
			hasH := hasPositiveDimension(t, "height")
			if hasW && hasH {
				continue
			}
			missing := "width and height"
			switch {
			case hasW && !hasH:
				missing = "height"
			case hasH && !hasW:
				missing = "width"
			}
			findings = append(findings, Finding{
				Rule: ruleNameImageDimensions, File: rel, Line: t.Line,
				Detail: fmt.Sprintf("<img src=%q> has no %s — the browser cannot reserve its box, "+
					"so everything below it shifts when the image decodes", src, missing),
			})
		}
		return findings
	},
}

// hasPositiveDimension reports a width/height attribute actually usable for
// reserving space. `width="100%"` and `width="0"` are both present and both
// useless for that, so presence alone is not the test.
func hasPositiveDimension(t htmlscan.Tag, name string) bool {
	raw := strings.TrimSpace(t.AttrValue(name))
	if raw == "" {
		return false
	}
	n, err := strconv.Atoi(raw)
	return err == nil && n > 0
}

// ------------------------------------------------- render-blocking webfonts

const ruleNameFontDisplayDeclared = "font-display-declared"

var fontFaceBlock = regexp.MustCompile(`(?is)@font-face\s*\{[^}]*\}`)

var ruleFontDisplayDeclared = Rule{
	Name:   ruleNameFontDisplayDeclared,
	Domain: DomainOutput,
	Doc: "Every @font-face declares font-display. The default is `auto`, which most browsers " +
		"treat as `block`: text styled with that face is INVISIBLE for up to three seconds " +
		"while the font downloads. font-family-declared checks that a family is set at all; " +
		"this checks that waiting for it does not blank the page. `swap` or `optional` are " +
		"the usual answers.",
	Selects: func(rel string) bool {
		return strings.HasSuffix(rel, ".css") || selectsHTML(rel)
	},
	Scan: func(rel, contents string) []Finding {
		var findings []Finding
		for _, block := range fontFaceBlock.FindAllString(contents, -1) {
			if strings.Contains(strings.ToLower(block), "font-display") {
				continue
			}
			family := "an @font-face"
			if m := regexp.MustCompile(`(?i)font-family\s*:\s*([^;}]+)`).FindStringSubmatch(block); m != nil {
				family = strings.TrimSpace(m[1])
			}
			findings = append(findings, Finding{
				Rule: ruleNameFontDisplayDeclared, File: rel,
				Line: 1 + strings.Count(contents[:strings.Index(contents, block)], "\n"),
				Detail: fmt.Sprintf("%s declares no font-display — text in this face stays invisible "+
					"while the font loads; add font-display: swap (or optional)", family),
			})
		}
		return findings
	},
}

// -------------------------------------------------------------- heading order

const ruleNameHeadingOrder = "heading-order"

var ruleHeadingOrder = Rule{
	Name:   ruleNameHeadingOrder,
	Domain: DomainOutput,
	Doc: "Every page has exactly one <h1> and skips no heading level. The heading sequence " +
		"is the document outline a screen reader navigates by and the structure a crawler " +
		"reads the page's topic from; a jump from h1 to h3 announces a missing section, and " +
		"two h1s announce two documents. Styling is not a reason to pick a level — that is " +
		"what CSS is for.",
	Selects: selectsHTML,
	Scan: func(rel, contents string) []Finding {
		var findings []Finding
		var h1Lines []int
		previous := 0
		for _, t := range htmlscan.Tokenize(contents) {
			if t.Closing || len(t.Name) != 2 || t.Name[0] != 'h' || t.Name[1] < '1' || t.Name[1] > '6' {
				continue
			}
			level := int(t.Name[1] - '0')
			if level == 1 {
				h1Lines = append(h1Lines, t.Line)
			}
			if previous != 0 && level > previous+1 {
				findings = append(findings, Finding{
					Rule: ruleNameHeadingOrder, File: rel, Line: t.Line,
					Detail: fmt.Sprintf("<h%d> follows <h%d>, skipping %d level(s) — the outline "+
						"reads as a section that was never opened", level, previous, level-previous-1),
				})
			}
			previous = level
		}
		switch len(h1Lines) {
		case 1:
		case 0:
			findings = append(findings, Finding{
				Rule: ruleNameHeadingOrder, File: rel,
				Detail: "no <h1> — the page has no stated topic, so search results and " +
					"assistive technology both fall back to the <title> alone",
			})
		default:
			findings = append(findings, Finding{
				Rule: ruleNameHeadingOrder, File: rel, Line: h1Lines[1],
				Detail: fmt.Sprintf("%d <h1> elements (lines %v) — a page is one document and "+
					"has one topic; the others belong at h2", len(h1Lines), h1Lines),
			})
		}
		return findings
	},
}

// ---------------------------------------------------- accidental deindexing

const ruleNameIndexable = "meta-robots-indexable"

var ruleIndexable = Rule{
	Name:   ruleNameIndexable,
	Domain: DomainOutput,
	Doc: "No built page carries a noindex directive. A noindex left behind from a staging " +
		"build removes the page from search entirely, and nothing about the rendered page " +
		"looks wrong — it is the single cheapest way to lose all organic traffic to a page " +
		"and the slowest to notice. A page that genuinely must not be indexed belongs " +
		"behind a disabled section or robots.txt, both of which are visible in the build.",
	Selects: func(rel string) bool {
		// An error page is noindex by definition and never accidentally so --
		// exempting it keeps the rule about the failure it exists to catch.
		// Every OTHER intentionally-unindexed page (a gated area, an HTML
		// sitemap) goes through conventions.yaml's exception mechanism, which
		// requires a written reason. That is the difference worth preserving:
		// universal, or this site's decision.
		return selectsHTML(rel) && !isErrorPage(rel)
	},
	Scan: func(rel, contents string) []Finding {
		tags := htmlscan.Tokenize(contents)
		for _, name := range []string{"robots", "googlebot"} {
			directives := strings.ToLower(htmlscan.MetaContent(tags, "name", name))
			if directives == "" {
				continue
			}
			for _, d := range strings.Split(directives, ",") {
				switch strings.TrimSpace(d) {
				case "noindex", "none":
					return []Finding{{
						Rule: ruleNameIndexable, File: rel,
						Detail: fmt.Sprintf("<meta name=%q content=%q> keeps this page out of "+
							"search results entirely", name, directives),
					}}
				}
			}
		}
		return nil
	},
}

// errorPageNames are the status-code pages every site in the fleet emits.
var errorPageNames = []string{"404", "500"}

// isErrorPage reports whether a built path is one of the status-code pages,
// in either shape the compiler emits them ("404.html" or "404/index.html").
func isErrorPage(rel string) bool {
	key := canonicalPagePath(rel)
	for _, name := range errorPageNames {
		if key == name || strings.HasSuffix(key, "/"+name) {
			return true
		}
	}
	return false
}

// ------------------------------------------------ social preview completeness

const ruleNameSocialPreviewComplete = "social-preview-complete"

// requiredOpenGraph lists the properties a link unfurl needs beyond the image
// that social-preview-image already covers.
var requiredOpenGraph = []struct{ property, why string }{
	{"og:title", "the card falls back to the <title>, which is written for a search result and usually ends in the site name"},
	{"og:description", "the card shows no text at all on most platforms, not the meta description"},
	{"og:url", "the card links to whatever URL was pasted, including tracking parameters, so shares of the same page do not aggregate"},
	{"og:type", "consumers default to `website`, which suppresses article metadata such as the published date"},
}

var ruleSocialPreviewComplete = Rule{
	Name:   ruleNameSocialPreviewComplete,
	Domain: DomainOutput,
	Doc: "Every page declares og:title, og:description, og:url and og:type, plus " +
		"twitter:card. social-preview-image covers only og:image, which is enough to get a " +
		"picture and nothing else: the title silently falls back to the <title> tag and the " +
		"description to nothing. These are also the tags every link preview in a chat app, " +
		"a CMS embed and a search engine's rich result reads.",
	Selects: selectsHTML,
	Scan: func(rel, contents string) []Finding {
		tags := htmlscan.Tokenize(contents)
		var findings []Finding
		for _, want := range requiredOpenGraph {
			if htmlscan.MetaContentAny(tags, want.property) != "" {
				continue
			}
			findings = append(findings, Finding{
				Rule: ruleNameSocialPreviewComplete, File: rel,
				Detail: fmt.Sprintf("no %s — without it %s", want.property, want.why),
			})
		}
		if htmlscan.MetaContent(tags, "name", "twitter:card") == "" {
			findings = append(findings, Finding{
				Rule: ruleNameSocialPreviewComplete, File: rel,
				Detail: "no twitter:card — the Open Graph tags alone render as a small " +
					"thumbnail beside the text rather than a full-width card",
			})
		}
		return findings
	},
}
