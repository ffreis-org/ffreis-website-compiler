package buildcmd

import (
	"strings"
	"testing"
)

const lcpHead = `<html><head><meta charset="utf-8"><style>body{color:red}</style></head><body>`

func TestInjectLCPImagePreload_HintsTheHighPriorityImage(t *testing.T) {
	html := lcpHead + `<img src="/images/hero.abc123.webp" fetchpriority="high" alt="x"></body></html>`
	got := injectLCPImagePreload(html)
	want := `<link rel="preload" as="image" href="/images/hero.abc123.webp" fetchpriority="high">`
	if !strings.Contains(got, want) {
		t.Fatalf("expected %s in output, got:\n%s", want, got)
	}
}

// The position is the reason this transform exists: a hint behind the inlined
// stylesheet saves almost nothing. See injectLCPImagePreload's comment.
func TestInjectLCPImagePreload_LandsBeforeTheInlinedStylesheet(t *testing.T) {
	html := lcpHead + `<img src="/images/hero.webp" fetchpriority="high" alt="x"></body></html>`
	got := injectLCPImagePreload(html)
	preload := strings.Index(got, `rel="preload" as="image"`)
	style := strings.Index(got, "<style>")
	if preload < 0 || style < 0 {
		t.Fatalf("missing marker: preload=%d style=%d in:\n%s", preload, style, got)
	}
	if preload > style {
		t.Errorf("preload hint at %d must precede the inlined <style> at %d", preload, style)
	}
}

func TestInjectLCPImagePreload_StaysAfterBaseHref(t *testing.T) {
	html := `<html><head>
<base href="https://example.com/pt/">
<style>body{color:red}</style></head><body><img src="/i/h.webp" fetchpriority="high" alt="x"></body></html>`
	got := injectLCPImagePreload(html)
	base := strings.Index(got, "<base ")
	preload := strings.Index(got, `rel="preload" as="image"`)
	if preload < base {
		t.Errorf("preload at %d must follow <base> at %d so it resolves the same way", preload, base)
	}
}

// LQIP leaves the placeholder in src and the real bitmap in data-src. The real
// bitmap is precisely the fetch worth hinting.
func TestInjectLCPImagePreload_PrefersDataSrcOverALQIPPlaceholder(t *testing.T) {
	html := lcpHead + `<img src="data:image/jpeg;base64,AAAA" data-src="/images/real.webp" class="lqip-pending" fetchpriority="high" alt=""></body></html>`
	got := injectLCPImagePreload(html)
	if !strings.Contains(got, `href="/images/real.webp"`) {
		t.Errorf("expected the data-src bitmap hinted, got:\n%s", got)
	}
	if strings.Contains(got, `href="data:`) {
		t.Errorf("must not hint the inline placeholder, got:\n%s", got)
	}
}

func TestInjectLCPImagePreload_SkipsWhatCannotBenefit(t *testing.T) {
	for _, tc := range []struct {
		name, img, why string
	}{
		{
			name: "no high-priority image",
			img:  `<img src="/i/a.webp" loading="lazy" alt="">`,
			why:  "nothing on the page is an LCP candidate",
		},
		{
			name: "srcset present",
			img:  `<img src="/i/a.webp" srcset="/i/a-480.webp 480w" fetchpriority="high" alt="">`,
			why:  "a plain href hint can fetch a second, unused candidate",
		},
		{
			name: "external origin",
			img:  `<img src="https://cdn.example.com/a.webp" fetchpriority="high" alt="">`,
			why:  "cross-origin wants a preconnect, not a preload",
		},
		{
			name: "inlined raster with no data-src",
			img:  `<img src="data:image/png;base64,AAAA" fetchpriority="high" alt="">`,
			why:  "the bytes are already in the document",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			html := lcpHead + tc.img + `</body></html>`
			if got := injectLCPImagePreload(html); got != html {
				t.Errorf("expected no hint (%s), got:\n%s", tc.why, got)
			}
		})
	}
}

func TestInjectLCPImagePreload_DoesNotDuplicateAnExistingHint(t *testing.T) {
	html := `<html><head><link rel="preload" as="image" href="/i/h.webp">` +
		`</head><body><img src="/i/h.webp" fetchpriority="high" alt=""></body></html>`
	if got := injectLCPImagePreload(html); got != html {
		t.Errorf("expected the author's hint left alone, got:\n%s", got)
	}
}

func TestInjectLCPImagePreload_NoHeadIsLeftAlone(t *testing.T) {
	html := `<div><img src="/i/h.webp" fetchpriority="high" alt=""></div>`
	if got := injectLCPImagePreload(html); got != html {
		t.Errorf("fragment page must pass through unchanged, got:\n%s", got)
	}
}

// The first high-priority image wins; a later one is a page-authoring mistake
// the lcp-image-not-lazy gate reports, not something to hint twice.
func TestInjectLCPImagePreload_HintsOnlyTheFirstCandidate(t *testing.T) {
	html := lcpHead + `<img src="/i/one.webp" fetchpriority="high" alt="">` +
		`<img src="/i/two.webp" fetchpriority="high" alt=""></body></html>`
	got := injectLCPImagePreload(html)
	if !strings.Contains(got, `href="/i/one.webp"`) {
		t.Errorf("expected the first candidate hinted, got:\n%s", got)
	}
	if strings.Contains(got, `href="/i/two.webp"`) {
		t.Errorf("expected only one hint, got:\n%s", got)
	}
}

func TestInjectLCPImagePreload_StaysAfterMetaCharset(t *testing.T) {
	html := `<html><head><meta charset="utf-8"><title>X</title></head>` +
		`<body><img src="/i/h.webp" fetchpriority="high" alt=""></body></html>`
	got := injectLCPImagePreload(html)
	charset := strings.Index(got, "<meta charset")
	preload := strings.Index(got, `rel="preload" as="image"`)
	if charset < 0 || preload < 0 {
		t.Fatalf("missing marker: charset=%d preload=%d in:\n%s", charset, preload, got)
	}
	if preload < charset {
		t.Errorf("preload at %d must not precede the charset declaration at %d", preload, charset)
	}
}

func TestInjectLCPImagePreload_StaysAfterLegacyContentTypeCharset(t *testing.T) {
	html := `<html><head><meta http-equiv="Content-Type" content="text/html; charset=utf-8"><title>X</title></head>` +
		`<body><img src="/i/h.webp" fetchpriority="high" alt=""></body></html>`
	got := injectLCPImagePreload(html)
	if strings.Index(got, `rel="preload" as="image"`) < strings.Index(got, "http-equiv") {
		t.Errorf("preload must follow the legacy charset declaration, got:\n%s", got)
	}
}
