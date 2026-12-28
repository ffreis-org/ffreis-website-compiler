package buildcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ── injectLangSwitcherHrefs ─────────────────────────────────────────────────

// The switcher anchor as ffreis-website's, flemming-website's and
// petlook-website's header templates render it: class="lang-flag" first,
// then a static root href that this transform rewrites to the parallel page
// in the sibling language.
func switcherHTML(hrefs ...string) string {
	var sb strings.Builder
	for _, href := range hrefs {
		sb.WriteString(`<a class="lang-flag" href="` + href + `">flag</a>`)
	}
	return sb.String()
}

// switcherHTMLHreflang renders the switcher anchor the way
// vanessa-sogari-website's nav.gohtml actually does, and has since its first
// import: href first, then a non-empty hreflang attribute, and NO
// class="lang-flag" at all. This is the real shape of the historical bug —
// injectLangSwitcherHrefs must recognize it by hreflang alone.
func switcherHTMLHreflang(hrefs ...string) string {
	var sb strings.Builder
	for _, href := range hrefs {
		sb.WriteString(`<a href="` + href + `" hreflang="pt" lang="pt">flag</a>`)
	}
	return sb.String()
}

func TestInjectLangSwitcherHrefs_PointsAtTheParallelPageInTheSiblingLanguage(t *testing.T) {
	got := injectLangSwitcherHrefs(switcherHTML("/pt/"), hreflangSite(), "about")

	if !strings.Contains(got, `href="/pt/sobre/"`) {
		t.Errorf("got %q, want the PT slug from slug_map", got)
	}
}

func TestInjectLangSwitcherHrefs_FallsBackToThePageNameWithoutASlugMapEntry(t *testing.T) {
	got := injectLangSwitcherHrefs(switcherHTML("/pt/"), hreflangSite(), "pricing")

	if !strings.Contains(got, `href="/pt/pricing/"`) {
		t.Errorf("got %q, want the untranslated page name", got)
	}
}

// The active flag is the page you are already on; rewriting it would send a
// reader in a circle.
func TestInjectLangSwitcherHrefs_LeavesTheActiveLanguageAlone(t *testing.T) {
	got := injectLangSwitcherHrefs(switcherHTML("/pt/", "/en/"), hreflangSite(), "about")

	if !strings.Contains(got, `href="/en/"`) {
		t.Errorf("the active EN link was rewritten; got %q", got)
	}
}

func TestInjectLangSwitcherHrefs_IndexPointsAtTheLanguageRoot(t *testing.T) {
	got := injectLangSwitcherHrefs(switcherHTML("/pt/"), hreflangSite(), "index")

	if !strings.Contains(got, `href="/pt/"`) {
		t.Errorf("got %q, want the bare language root for the index page", got)
	}
	if strings.Contains(got, "/pt/index") {
		t.Errorf("got %q, want no index segment", got)
	}
}

func TestInjectLangSwitcherHrefs_LeavesHTMLUnchangedWhenThereIsNothingToRewrite(t *testing.T) {
	html := switcherHTML("/pt/")

	for _, tc := range []struct {
		name     string
		siteData map[string]any
	}{
		{"no ui section", map[string]any{}},
		{"no nav section", map[string]any{"ui": map[string]any{}}},
		{"no lang_links", map[string]any{"ui": map[string]any{"nav": map[string]any{}}}},
		{"lang_links is not a list", map[string]any{"ui": map[string]any{"nav": map[string]any{"lang_links": "pt"}}}},
		{"entry has an empty href", map[string]any{"ui": map[string]any{"nav": map[string]any{
			"lang_links": []any{map[string]any{"lang": "pt", "href": ""}},
		}}}},
		{"entry is not a map", map[string]any{"ui": map[string]any{"nav": map[string]any{
			"lang_links": []any{"pt"},
		}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := injectLangSwitcherHrefs(html, tc.siteData, "about"); got != html {
				t.Errorf("html was modified; want it untouched:\n%s", got)
			}
		})
	}
}

// An ordinary content link to the same href (e.g. a footer link to the PT
// home) carries neither class="lang-flag" nor an hreflang attribute, and
// must not be rewritten just because its href happens to match.
func TestInjectLangSwitcherHrefs_LeavesAnOrdinaryLinkToTheSameHrefAlone(t *testing.T) {
	html := `<a href="/pt/">ordinary link</a>` + switcherHTML("/pt/")

	got := injectLangSwitcherHrefs(html, hreflangSite(), "about")

	if !strings.Contains(got, `<a href="/pt/">ordinary link</a>`) {
		t.Errorf("an ordinary link to the same href was rewritten; got %q", got)
	}
	if !strings.Contains(got, `class="lang-flag" href="/pt/sobre/"`) {
		t.Errorf("the lang-flag anchor was not rewritten; got %q", got)
	}
}

// This is the real, historical shape: vanessa-sogari-website's switcher
// anchor has never carried class="lang-flag", only href followed by a
// non-empty hreflang attribute. The rewrite must recognize this anchor by
// hreflang alone — no template change required to fix the site.
func TestInjectLangSwitcherHrefs_RecognizesAnAnchorByHreflangAloneWithNoClass(t *testing.T) {
	got := injectLangSwitcherHrefs(switcherHTMLHreflang("/pt/"), hreflangSite(), "about")

	if !strings.Contains(got, `href="/pt/sobre/" hreflang="pt" lang="pt"`) {
		t.Errorf("got %q, want the hreflang-only anchor rewritten to the PT slug", got)
	}
}

// Attribute order varies for real across the fleet: ffreis-website-style
// templates write class before href; vanessa-sogari-website writes href
// before hreflang. The matching logic inspects the whole opening tag, not
// an assumed fixed order, so either order must work.
func TestInjectLangSwitcherHrefs_MatchesRegardlessOfAttributeOrder(t *testing.T) {
	got := injectLangSwitcherHrefs(`<a href="/pt/" class="lang-flag">flag</a>`, hreflangSite(), "about")

	if !strings.Contains(got, `href="/pt/sobre/" class="lang-flag"`) {
		t.Errorf("got %q, want the href rewritten even with href before class", got)
	}
}

// An hreflang="" attribute present but empty is not a real signal — an
// anchor with no class and an empty hreflang must be left alone, the same
// as the plain ordinary-link case above.
func TestInjectLangSwitcherHrefs_LeavesAnAnchorWithEmptyHreflangAlone(t *testing.T) {
	html := `<a href="/pt/" hreflang="">flag</a>`

	got := injectLangSwitcherHrefs(html, hreflangSite(), "about")

	if got != html {
		t.Errorf("an anchor with an empty hreflang attribute was rewritten; got %q", got)
	}
}

// ── validateLangSwitcherCoverage ────────────────────────────────────────────

// A page whose markup already carries class="lang-flag" on its non-active
// anchor (ffreis-website's / flemming-website's / petlook-website's shape)
// passes.
func TestValidateLangSwitcherCoverage_PassesWhenAnAnchorCarriesTheLangFlagClass(t *testing.T) {
	html := switcherHTML("/pt/sobre/")

	if err := validateLangSwitcherCoverage(html, hreflangSite(), "about"); err != nil {
		t.Errorf("got %v, want no error", err)
	}
}

// vanessa-sogari-website's real shape: no class="lang-flag" anywhere, but
// the anchor carries a non-empty hreflang attribute. This must count as
// coverage too — hreflang alone is enough for injectLangSwitcherHrefs to
// have rewritten it.
func TestValidateLangSwitcherCoverage_PassesWhenAnAnchorCarriesHreflangAloneWithNoClass(t *testing.T) {
	html := switcherHTMLHreflang("/pt/sobre/")

	if err := validateLangSwitcherCoverage(html, hreflangSite(), "about"); err != nil {
		t.Errorf("got %v, want no error — hreflang alone is a valid signal", err)
	}
}

// A class="lang-flag" on the active <span> alone is NOT coverage: the active
// entry is never rewritten (see injectLangSwitcherHrefs's own active skip),
// and a <span> cannot carry an href in the first place. Coverage means some
// <a> exists that the rewrite can actually act on — scanning only <a> tags
// is deliberate, not an oversight.
func TestValidateLangSwitcherCoverage_FailsWhenOnlyASpanCarriesTheClassAndNoAnchorExists(t *testing.T) {
	html := `<span class="lang-flag lang-flag-active">flag</span>`

	if err := validateLangSwitcherCoverage(html, hreflangSite(), "about"); err == nil {
		t.Error("expected an error; there is no <a> at all for the rewrite to act on")
	}
}

// This is the exact historical bug: lang_links is genuinely configured (real
// slug maps, real hrefs) but the template's switcher anchor carries neither
// class="lang-flag" NOR an hreflang attribute — an aria-current span and a
// plain anchor, matching no recognized signal at all.
func TestValidateLangSwitcherCoverage_FailsWhenLangLinksIsConfiguredButNoAnchorIsRecognized(t *testing.T) {
	html := `<span aria-current="true">BR</span><a href="/en/">US</a>`

	err := validateLangSwitcherCoverage(html, hreflangSite(), "about")
	if err == nil {
		t.Fatal("expected an error when lang_links is configured but no recognizable anchor exists")
	}
	if !strings.Contains(err.Error(), "language switcher not wired") {
		t.Errorf("err = %v, want it to name the missing wiring", err)
	}
	if !strings.Contains(err.Error(), `"about"`) {
		t.Errorf("err = %v, want it to name the page", err)
	}
}

// A `fragment: true` page is exempt even though it is unrecognizable, because
// it is SUPPOSED to be: a fragment carries no <html>/<head>/<body> shell and no
// header/footer partials, so the site's nav -- and with it the switcher -- is
// rendered by the host app that mounts it, not by this build.
//
// The real case is ffreis-forma's 11 admin-console pages. They render an
// admin-only sidebar nav with no switcher in it, and the admin console is not
// localized at all (its content file has no per-language overlay), so there is
// nothing for a switcher on those pages to point at. Before this exemption the
// whole build failed on them, naming whichever fragment sorted first.
func TestValidateLangSwitcherCoverage_SkipsAFragmentPage(t *testing.T) {
	// Markup with no recognizable switcher anchor whatsoever -- the exact
	// input the non-fragment case above treats as a hard failure.
	html := `<section class="admin-panel"><a href="admin-orders.html">Orders</a></section>`

	site := hreflangSite()
	site["pages"] = map[string]any{
		"admin-collections": map[string]any{"fragment": true},
	}

	if err := validateLangSwitcherCoverage(html, site, "admin-collections"); err != nil {
		t.Errorf("got %v, want no error — a fragment has no chrome to carry a switcher", err)
	}
}

// The exemption is keyed strictly on `fragment: true`, not on "this page looks
// chrome-less". A normal page declared in the same pages map still fails, so
// the skip above cannot be read as a blanket opt-out.
func TestValidateLangSwitcherCoverage_StillFailsForANonFragmentPageInTheSamePagesMap(t *testing.T) {
	html := `<section class="admin-panel"><a href="admin-orders.html">Orders</a></section>`

	site := hreflangSite()
	site["pages"] = map[string]any{
		"admin-collections": map[string]any{"fragment": true},
		"about":             map[string]any{"fragment": false},
	}

	if err := validateLangSwitcherCoverage(html, site, "about"); err == nil {
		t.Fatal("expected an error: `about` is not a fragment, so it must still be covered")
	}
}

// A near-miss class name (e.g. a typo, or an unrelated class that happens to
// share the prefix) must not be mistaken for real coverage, and nor must an
// hreflang attribute that is present but empty.
func TestValidateLangSwitcherCoverage_FailsOnNearMissSignals(t *testing.T) {
	for _, tc := range []struct {
		name string
		html string
	}{
		{"near-miss class name", `<a class="lang-flags" href="/en/">US</a>`},
		{"empty hreflang attribute", `<a href="/en/" hreflang="">US</a>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateLangSwitcherCoverage(tc.html, hreflangSite(), "about"); err == nil {
				t.Errorf("expected an error; %q is not a real signal", tc.name)
			}
		})
	}
}

// Every other case the compiler ships: no ui section, no nav section, no
// lang_links, or lang_links present but empty. None of these mean the site
// configures a language switcher, so the check must never fire no matter
// what the markup looks like.
func TestValidateLangSwitcherCoverage_PassesWhenLangLinksIsNotConfiguredRegardlessOfMarkup(t *testing.T) {
	html := `<span aria-current="true">BR</span><a href="/en/">US</a>` // no recognized signal anywhere

	for _, tc := range []struct {
		name     string
		siteData map[string]any
	}{
		{"no site data at all", map[string]any{}},
		{"no ui section", map[string]any{}},
		{"no nav section", map[string]any{"ui": map[string]any{}}},
		{"no lang_links key", map[string]any{"ui": map[string]any{"nav": map[string]any{}}}},
		{"lang_links is not a list", map[string]any{"ui": map[string]any{"nav": map[string]any{"lang_links": "pt"}}}},
		{"lang_links is an empty list", map[string]any{"ui": map[string]any{"nav": map[string]any{"lang_links": []any{}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateLangSwitcherCoverage(html, tc.siteData, "about"); err != nil {
				t.Errorf("got %v, want no error — this site does not configure lang_links", err)
			}
		})
	}
}

// End-to-end through the real pipeline: render with injectLangSwitcherHrefs
// first (as buildcmd.go does), then validate the result. Confirms the two
// functions actually agree on what counts, not just that each passes its own
// fixtures in isolation — for both recognized signals.
func TestValidateLangSwitcherCoverage_AgreesWithInjectLangSwitcherHrefsOnWhatIsConfigured(t *testing.T) {
	t.Run("with the lang-flag class, the real pipeline passes", func(t *testing.T) {
		html := injectLangSwitcherHrefs(switcherHTML("/pt/"), hreflangSite(), "about")
		if err := validateLangSwitcherCoverage(html, hreflangSite(), "about"); err != nil {
			t.Errorf("got %v, want no error", err)
		}
	})

	t.Run("with hreflang alone, the real pipeline also passes", func(t *testing.T) {
		html := injectLangSwitcherHrefs(switcherHTMLHreflang("/pt/"), hreflangSite(), "about")
		if err := validateLangSwitcherCoverage(html, hreflangSite(), "about"); err != nil {
			t.Errorf("got %v, want no error", err)
		}
	})

	t.Run("with neither signal, the real pipeline fails loudly", func(t *testing.T) {
		html := `<span aria-current="true">BR</span><a href="/en/">US</a>`
		html = injectLangSwitcherHrefs(html, hreflangSite(), "about") // no-op: nothing is recognized
		if err := validateLangSwitcherCoverage(html, hreflangSite(), "about"); err == nil {
			t.Error("expected an error; injectLangSwitcherHrefs had nothing to rewrite")
		}
	})
}

// ── writeRedirectStub ───────────────────────────────────────────────────────

func TestWriteRedirectStub_WritesAllThreeRedirectMechanisms(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "en", "blog", "only-in-pt")
	target := "https://example.com/pt/blog/so-em-pt/"

	if err := writeRedirectStub(outDir, target); err != nil {
		t.Fatalf("writeRedirectStub: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatalf("reading stub: %v", err)
	}
	html := string(raw)

	for _, want := range []string{
		`<link rel="canonical" href="` + target + `">`,
		`<meta http-equiv="refresh" content="0;url=` + target + `">`,
		`window.location.replace("` + target + `")`,
		`<a href="` + target + `">`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("stub missing %q; got:\n%s", want, html)
		}
	}
}

// The stub exists so a URL resolves at all — it must create the whole path.
func TestWriteRedirectStub_CreatesMissingParentDirectories(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "deeply", "nested", "path")

	if err := writeRedirectStub(outDir, "https://example.com/"); err != nil {
		t.Fatalf("writeRedirectStub: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "index.html")); err != nil {
		t.Fatalf("stub not written: %v", err)
	}
}

// A canonical pointing at the stub itself would tell search engines to index
// the redirect page rather than the real content.
func TestWriteRedirectStub_CanonicalPointsAtTheTargetNotTheStub(t *testing.T) {
	outDir := t.TempDir()
	target := "https://example.com/pt/real/"

	if err := writeRedirectStub(outDir, target); err != nil {
		t.Fatalf("writeRedirectStub: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatalf("reading stub: %v", err)
	}
	if !strings.Contains(string(raw), `rel="canonical" href="`+target+`"`) {
		t.Errorf("canonical does not point at the target:\n%s", raw)
	}
}

func TestWriteRedirectStub_ErrorsWhenTheDirectoryCannotBeCreated(t *testing.T) {
	// A file where a directory needs to be makes MkdirAll fail.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	err := writeRedirectStub(filepath.Join(blocker, "child"), "https://example.com/")
	if err == nil {
		t.Fatal("expected an error when the stub directory cannot be created")
	}
	if !strings.Contains(err.Error(), "creating redirect stub dir") {
		t.Errorf("err = %v, want it to name what it was trying to do", err)
	}
}
