package conventions

import (
	"strings"
	"testing"
)

// headPage builds a page with a controllable <head>, since every rule here
// except image-dimensions and heading-order reads head metadata.
func headPage(head, body string) string {
	return `<!doctype html><html lang="en"><head><title>T</title>` + head +
		`</head><body>` + body + `</body></html>`
}

// ───────────────────────────── canonical-self-referential

func TestCanonicalSelfReferential_MatchingCanonicalPasses(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameCanonicalSelfReferential, map[string]string{
		"dist/about/index.html": headPage(`<link rel="canonical" href="https://example.com/about/">`, "<h1>A</h1>"),
	}))
}

// The shape that costs a site its whole index: every page canonicalising to
// the root. seo-meta-present reports this as a clean pass.
func TestCanonicalSelfReferential_PointingElsewhereIsReported(t *testing.T) {
	got := builtSite(t, ruleNameCanonicalSelfReferential, map[string]string{
		"dist/about/index.html": headPage(`<link rel="canonical" href="https://example.com/">`, "<h1>A</h1>"),
	})
	wantOneFinding(t, got, "asking to be dropped from the index")
}

func TestCanonicalSelfReferential_RelativeCanonicalIsReported(t *testing.T) {
	got := builtSite(t, ruleNameCanonicalSelfReferential, map[string]string{
		"dist/about/index.html": headPage(`<link rel="canonical" href="/about/">`, "<h1>A</h1>"),
	})
	wantOneFinding(t, got, "not absolute")
}

// Query strings and fragments are not part of the page's identity here.
func TestCanonicalSelfReferential_IgnoresQueryAndFragment(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameCanonicalSelfReferential, map[string]string{
		"dist/about/index.html": headPage(`<link rel="canonical" href="https://example.com/about/?utm=x#top">`, "<h1>A</h1>"),
	}))
}

// A missing canonical belongs to seo-meta-present. Reporting it here too would
// make one fix clear two findings, which reads as a flaky gate.
func TestCanonicalSelfReferential_AbsenceIsLeftToSEOMetaPresent(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameCanonicalSelfReferential, map[string]string{
		"dist/about/index.html": headPage("", "<h1>A</h1>"),
	}))
}

func TestCanonicalSelfReferential_RootPageMatchesTheBareHost(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameCanonicalSelfReferential, map[string]string{
		"dist/index.html": headPage(`<link rel="canonical" href="https://example.com/">`, "<h1>A</h1>"),
	}))
}

// ───────────────────────────── image-dimensions-present

func TestImageDimensions_BothPresentPasses(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameImageDimensions, map[string]string{
		"dist/index.html": page(`<img src="/img/a.webp" width="800" height="600" alt="a">`),
	}))
}

func TestImageDimensions_MissingHeightIsReported(t *testing.T) {
	got := builtSite(t, ruleNameImageDimensions, map[string]string{
		"dist/index.html": page(`<img src="/img/a.webp" width="800" alt="a">`),
	})
	f := wantOneFinding(t, got, "has no height")
	if f.Line == 0 {
		t.Error("finding should carry the line of the offending <img>")
	}
}

func TestImageDimensions_MissingBothIsReported(t *testing.T) {
	got := builtSite(t, ruleNameImageDimensions, map[string]string{
		"dist/index.html": page(`<img src="/img/a.webp" alt="a">`),
	})
	wantOneFinding(t, got, "has no width and height")
}

// `width="100%"` and `width="0"` are present and useless for reserving space,
// which is why presence alone is not the test.
func TestImageDimensions_NonPositiveDimensionsDoNotCount(t *testing.T) {
	for _, attrs := range []string{
		`width="100%" height="100%"`,
		`width="0" height="0"`,
		`width="auto" height="auto"`,
	} {
		t.Run(attrs, func(t *testing.T) {
			got := builtSite(t, ruleNameImageDimensions, map[string]string{
				"dist/index.html": page(`<img src="/img/a.webp" ` + attrs + ` alt="a">`),
			})
			if len(got) != 1 {
				t.Fatalf("expected %s to be reported as unusable, got %v", attrs, got)
			}
		})
	}
}

// An SVG carries its own viewBox, so it reserves space without the attributes.
func TestImageDimensions_SVGIsExempt(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameImageDimensions, map[string]string{
		"dist/index.html": page(`<img src="/img/logo.svg" alt="logo">`),
	}))
}

func TestImageDimensions_InlineAspectRatioIsAccepted(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameImageDimensions, map[string]string{
		"dist/index.html": page(`<img src="/img/a.webp" style="aspect-ratio: 4 / 3" alt="a">`),
	}))
}

// ───────────────────────────── font-display-declared

func TestFontDisplay_DeclaredPasses(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameFontDisplayDeclared, map[string]string{
		"dist/css/f.css": `@font-face{font-family:"Inter";src:url(i.woff2);font-display:swap}`,
	}))
}

func TestFontDisplay_MissingIsReportedWithTheFamily(t *testing.T) {
	got := builtSite(t, ruleNameFontDisplayDeclared, map[string]string{
		"dist/css/f.css": `@font-face{font-family:"Inter";src:url(i.woff2)}`,
	})
	wantOneFinding(t, got, `"Inter"`)
}

func TestFontDisplay_FindsItInsideAnInlinedStyleBlock(t *testing.T) {
	got := builtSite(t, ruleNameFontDisplayDeclared, map[string]string{
		"dist/index.html": headPage(
			`<style>@font-face{font-family:"Inter";src:url(i.woff2)}</style>`, "<h1>A</h1>"),
	})
	wantOneFinding(t, got, "font-display")
}

func TestFontDisplay_NoFontFaceIsNotAFinding(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameFontDisplayDeclared, map[string]string{
		"dist/css/f.css": `body{font-family:system-ui}`,
	}))
}

// ───────────────────────────── heading-order

func TestHeadingOrder_WellFormedOutlinePasses(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameHeadingOrder, map[string]string{
		"dist/index.html": page(`<h1>A</h1><h2>B</h2><h3>C</h3><h2>D</h2>`),
	}))
}

func TestHeadingOrder_SkippedLevelIsReported(t *testing.T) {
	got := builtSite(t, ruleNameHeadingOrder, map[string]string{
		"dist/index.html": page(`<h1>A</h1><h3>C</h3>`),
	})
	wantOneFinding(t, got, "skipping 1 level")
}

func TestHeadingOrder_MissingH1IsReported(t *testing.T) {
	got := builtSite(t, ruleNameHeadingOrder, map[string]string{
		"dist/index.html": page(`<h2>B</h2><h3>C</h3>`),
	})
	wantOneFinding(t, got, "no <h1>")
}

func TestHeadingOrder_SecondH1IsReported(t *testing.T) {
	got := builtSite(t, ruleNameHeadingOrder, map[string]string{
		"dist/index.html": page(`<h1>A</h1><h2>B</h2><h1>Second</h1>`),
	})
	wantOneFinding(t, got, "2 <h1> elements")
}

// Going back up any number of levels closes sections; only going DOWN by more
// than one opens a section that was never declared.
func TestHeadingOrder_ReturningToAShallowerLevelIsFine(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameHeadingOrder, map[string]string{
		"dist/index.html": page(`<h1>A</h1><h2>B</h2><h3>C</h3><h4>D</h4><h2>E</h2>`),
	}))
}

// ───────────────────────────── meta-robots-indexable

func TestIndexable_NoRobotsMetaPasses(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameIndexable, map[string]string{
		"dist/index.html": headPage("", "<h1>A</h1>"),
	}))
}

func TestIndexable_IndexFollowPasses(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameIndexable, map[string]string{
		"dist/index.html": headPage(`<meta name="robots" content="index, follow">`, "<h1>A</h1>"),
	}))
}

func TestIndexable_NoindexIsReported(t *testing.T) {
	for _, content := range []string{"noindex", "noindex, follow", "NOINDEX", "none", "follow,noindex"} {
		t.Run(content, func(t *testing.T) {
			got := builtSite(t, ruleNameIndexable, map[string]string{
				"dist/index.html": headPage(`<meta name="robots" content="`+content+`">`, "<h1>A</h1>"),
			})
			if len(got) != 1 {
				t.Fatalf("expected %q to be reported, got %v", content, got)
			}
		})
	}
}

// googlebot overrides robots for Google specifically, so it is the same risk.
func TestIndexable_GooglebotNoindexIsReported(t *testing.T) {
	got := builtSite(t, ruleNameIndexable, map[string]string{
		"dist/index.html": headPage(`<meta name="googlebot" content="noindex">`, "<h1>A</h1>"),
	})
	wantOneFinding(t, got, "googlebot")
}

// nofollow suppresses link equity, not indexing -- out of this rule's scope.
func TestIndexable_NofollowAloneIsNotAFinding(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameIndexable, map[string]string{
		"dist/index.html": headPage(`<meta name="robots" content="nofollow">`, "<h1>A</h1>"),
	}))
}

// ───────────────────────────── social-preview-complete

const completeOG = `<meta property="og:title" content="T">` +
	`<meta property="og:description" content="D">` +
	`<meta property="og:url" content="https://example.com/">` +
	`<meta property="og:type" content="website">` +
	`<meta name="twitter:card" content="summary_large_image">`

func TestSocialPreviewComplete_FullSetPasses(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameSocialPreviewComplete, map[string]string{
		"dist/index.html": headPage(completeOG, "<h1>A</h1>"),
	}))
}

func TestSocialPreviewComplete_EachMissingTagIsReportedSeparately(t *testing.T) {
	got := builtSite(t, ruleNameSocialPreviewComplete, map[string]string{
		"dist/index.html": headPage("", "<h1>A</h1>"),
	})
	if len(got) != 5 {
		t.Fatalf("expected one finding per missing tag (4 og + twitter:card), got %d: %v", len(got), got)
	}
	joined := ""
	for _, f := range got {
		joined += f.Detail + "\n"
	}
	for _, want := range []string{"og:title", "og:description", "og:url", "og:type", "twitter:card"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no finding mentions %s", want)
		}
	}
}

// og:* is conventionally set with `property`, but `name` is widely accepted
// and some generators emit it, so both must satisfy the rule.
func TestSocialPreviewComplete_AcceptsNameAsWellAsProperty(t *testing.T) {
	head := `<meta name="og:title" content="T">` +
		`<meta name="og:description" content="D">` +
		`<meta name="og:url" content="https://example.com/">` +
		`<meta name="og:type" content="website">` +
		`<meta name="twitter:card" content="summary">`
	wantNoFindings(t, builtSite(t, ruleNameSocialPreviewComplete, map[string]string{
		"dist/index.html": headPage(head, "<h1>A</h1>"),
	}))
}

// Error pages are noindex by definition; flagging them would make the rule
// unusable on every site in the fleet at once.
func TestIndexable_ErrorPagesAreExempt(t *testing.T) {
	for _, p := range []string{"dist/404/index.html", "dist/500/index.html", "dist/404.html"} {
		t.Run(p, func(t *testing.T) {
			// A real page has to be in the tree too: this package treats a rule
			// that matched no files as an error, so a fixture containing only
			// exempt files would fail for that reason instead of this one.
			wantNoFindings(t, builtSite(t, ruleNameIndexable, map[string]string{
				p:                 headPage(`<meta name="robots" content="noindex, follow">`, "<h1>Not found</h1>"),
				"dist/index.html": headPage("", "<h1>Home</h1>"),
			}))
		})
	}
}

// The regression that made this rule report every page on a prefixed
// deployment: the canonical carries the base path ("/en/about/") and the built
// tree does not ("dist/about/index.html"), so a direct comparison fails on
// pages that are perfectly correct.
func TestCanonicalSelfReferential_BasePathInTheCanonicalIsNotADrift(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameCanonicalSelfReferential, map[string]string{
		"dist/about/index.html": headPage(`<link rel="canonical" href="https://example.com/en/about/">`, "<h1>A</h1>"),
		"dist/index.html":       headPage(`<link rel="canonical" href="https://example.com/en/">`, "<h1>H</h1>"),
	}))
}

// ...but a base path must not become a licence to point anywhere.
func TestCanonicalSelfReferential_WrongPageUnderABasePathIsStillReported(t *testing.T) {
	got := builtSite(t, ruleNameCanonicalSelfReferential, map[string]string{
		"dist/about/index.html": headPage(`<link rel="canonical" href="https://example.com/en/contact/">`, "<h1>A</h1>"),
	})
	wantOneFinding(t, got, "asking to be dropped")
}

// The root-canonicalising shape, on a prefixed deployment.
func TestCanonicalSelfReferential_RootCanonicalOnASubpageIsReported(t *testing.T) {
	got := builtSite(t, ruleNameCanonicalSelfReferential, map[string]string{
		"dist/about/index.html": headPage(`<link rel="canonical" href="https://example.com/en/">`, "<h1>A</h1>"),
	})
	wantOneFinding(t, got, "asking to be dropped")
}
