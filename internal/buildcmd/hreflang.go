package buildcmd

import (
	"fmt"
	"regexp"
	"strings"

	"ffreis-website-compiler/internal/sitegen"
)

type langVariant struct {
	hreflang string
	path     string
}

// injectHreflangAlternates inserts <link rel="alternate" hreflang="..."> tags
// into the page's <head> for every entry in language_variants from site data.
//
// It also emits an x-default link pointing to the language_default variant.
// If language_variants is absent or empty, the page is returned unchanged.
//
// The alternate URLs are constructed as:
//
//	base_url + variant.path + "/" + slug + "/"
//
// Where slug is looked up from lang_links[].slug_map for that hreflang (falls
// back to pageName). For the index page the page segment is omitted.
func injectHreflangAlternates(html string, siteData map[string]any, pageName string) string {
	baseURL, _ := siteData["base_url"].(string)
	if baseURL == "" {
		return html
	}
	baseURL = strings.TrimRight(baseURL, "/")

	variants, defaultHreflang := extractLangVariants(siteData)
	if len(variants) == 0 {
		return html
	}

	slugMaps := buildLangLinksSlugMap(siteData)
	htmlLang, _ := siteData["html_lang"].(string)
	currentSlug := resolvePageSlug(siteData, pageName)

	var links strings.Builder
	for _, v := range variants {
		slug := variantSlug(v.hreflang, htmlLang, currentSlug, slugMaps, pageName)
		fmt.Fprintf(&links, `<link rel="alternate" hreflang="%s" href="%s">`,
			v.hreflang, buildAlternateURL(baseURL, v.path, slug))
		links.WriteByte('\n')
	}
	if defaultHreflang != "" {
		appendXDefaultLink(xDefaultLinkContext{
			sb:              &links,
			variants:        variants,
			defaultHreflang: defaultHreflang,
			htmlLang:        htmlLang,
			currentSlug:     currentSlug,
			slugMaps:        slugMaps,
			pageName:        pageName,
			baseURL:         baseURL,
		})
	}

	return strings.Replace(html, "</head>", links.String()+"</head>", 1)
}

// variantSlug returns the page slug for the given hreflang. When the variant
// is the current page language it returns the already-resolved currentSlug;
// otherwise it looks up the slug in the slug maps.
func variantSlug(hreflang, htmlLang, currentSlug string, slugMaps map[string]map[string]string, pageName string) string {
	if hreflang == htmlLang {
		return currentSlug
	}
	return resolveSlugForLang(slugMaps, hreflang, pageName)
}

// xDefaultLinkContext carries the context needed to emit an x-default hreflang
// link, replacing a parameter list that would otherwise exceed the max allowed.
type xDefaultLinkContext struct {
	sb              *strings.Builder
	variants        []langVariant
	defaultHreflang string
	htmlLang        string
	currentSlug     string
	slugMaps        map[string]map[string]string
	pageName        string
	baseURL         string
}

// appendXDefaultLink writes an x-default hreflang link to ctx.sb for the
// default language variant, if one exists in ctx.variants.
func appendXDefaultLink(ctx xDefaultLinkContext) {
	for _, v := range ctx.variants {
		if v.hreflang != ctx.defaultHreflang {
			continue
		}
		slug := variantSlug(v.hreflang, ctx.htmlLang, ctx.currentSlug, ctx.slugMaps, ctx.pageName)
		fmt.Fprintf(ctx.sb, `<link rel="alternate" hreflang="x-default" href="%s">`,
			buildAlternateURL(ctx.baseURL, v.path, slug))
		ctx.sb.WriteByte('\n')
		break
	}
}

// extractLangLinks returns the ui.nav.lang_links entries from site data, or
// nil if the site does not configure a language switcher at all. Shared by
// injectLangSwitcherHrefs, buildLangLinksSlugMap and
// langSwitcherFeatureInPlay so all three agree on what "configured" means.
func extractLangLinks(siteData map[string]any) []any {
	ui, _ := siteData["ui"].(map[string]any)
	nav, _ := ui["nav"].(map[string]any)
	langLinks, _ := nav["lang_links"].([]any)
	return langLinks
}

// langSwitcherFeatureInPlay reports whether this site actually configures a
// language switcher: ui.nav.lang_links in site data is a non-empty list. A
// single-language site, or any site not using this feature, has none —
// validateLangSwitcherCoverage (see below) must never fire for it.
func langSwitcherFeatureInPlay(siteData map[string]any) bool {
	return len(extractLangLinks(siteData)) > 0
}

// anchorTagRE matches one complete <a ...> opening tag, attributes included,
// so a tag's full attribute set can be inspected regardless of the order
// those attributes appear in — real templates across the fleet disagree on
// this order. ffreis-website, flemming-website and petlook-website all
// write `<a class="lang-flag" href="...">`; vanessa-sogari-website writes
// `<a href="..." hreflang="...">` (class comes first on three sites, href
// comes first on the fourth).
var anchorTagRE = regexp.MustCompile(`<a\b[^>]*>`)

// nonEmptyHreflangAttrRE matches a non-empty hreflang="..." attribute.
var nonEmptyHreflangAttrRE = regexp.MustCompile(`hreflang="[^"]+"`)

// isLangSwitcherAnchor reports whether the full text of an <a> opening tag
// identifies it as a language-switcher link eligible for the per-page href
// rewrite below: either the fleet's conventional class="lang-flag"
// (ffreis-website, flemming-website, petlook-website), or a non-empty
// hreflang attribute (vanessa-sogari-website, which carries hreflang on this
// anchor but was never given the class).
//
// hreflang is the standards-based signal
// (https://developer.mozilla.org/en-US/docs/Web/HTML/Reference/Attributes/hreflang)
// a cross-language link is already supposed to carry for SEO regardless of
// this feature, which is exactly why preferring it over an invented class
// lets vanessa-sogari-website's existing markup work unmodified. The class
// check stays so the three sites already keying off it never regress.
func isLangSwitcherAnchor(tag string) bool {
	return strings.Contains(tag, `class="lang-flag"`) || nonEmptyHreflangAttrRE.MatchString(tag)
}

// injectLangSwitcherHrefs replaces the static root href on each non-active
// language-switcher anchor (see isLangSwitcherAnchor) with a per-page href
// pointing to the parallel page in the sibling language. It reads slug_map
// from each lang_links entry to translate the page key to the sibling
// language's slug.
func injectLangSwitcherHrefs(html string, siteData map[string]any, pageName string) string {
	for _, item := range extractLangLinks(siteData) {
		link, _ := item.(map[string]any)
		if active, _ := link["active"].(bool); active {
			continue
		}
		oldHref, _ := link["href"].(string)
		if oldHref == "" {
			continue
		}
		siblingSlug := pageName
		if slugMap, _ := link["slug_map"].(map[string]any); slugMap != nil {
			if s, _ := slugMap[pageName].(string); s != "" {
				siblingSlug = s
			}
		}
		base := strings.TrimRight(oldHref, "/")
		var newHref string
		if pageName == "index" {
			newHref = base + "/"
		} else {
			newHref = base + "/" + siblingSlug + "/"
		}

		oldHrefAttr := `href="` + oldHref + `"`
		hrefAttrRE := regexp.MustCompile(`href="` + regexp.QuoteMeta(oldHref) + `"`)
		newHrefAttr := `href="` + newHref + `"`
		html = anchorTagRE.ReplaceAllStringFunc(html, func(tag string) string {
			// An ordinary content link may legitimately point at the same
			// href as the switcher (e.g. a footer link to the PT home) —
			// only rewrite a tag that is BOTH pointed at this exact href AND
			// recognizable as the switcher's own anchor.
			if !strings.Contains(tag, oldHrefAttr) || !isLangSwitcherAnchor(tag) {
				return tag
			}
			return hrefAttrRE.ReplaceAllString(tag, newHrefAttr)
		})
	}
	return html
}

// validateLangSwitcherCoverage catches a site that configures a language
// switcher (ui.nav.lang_links in site data) but whose rendered markup has no
// <a> that injectLangSwitcherHrefs (above) recognizes at all — neither
// class="lang-flag" nor a non-empty hreflang attribute on any anchor.
// Without one of those two signals, the switcher silently falls back to the
// sibling language's root on every single page, even though the site has
// real lang_links data and correctly computed per-page hreflang alternates:
// nothing else about the build signals that the markup never opted in to the
// mechanism.
//
// This only checks that a qualifying anchor exists somewhere in the
// rendered page — not that injectLangSwitcherHrefs rewrote the href to the
// "right" value. That logic is already covered by this file's own unit
// tests (see langswitcher_test.go); this check's job is strictly to catch a
// page whose markup never wired up the mechanism at all, a markup-authoring
// mistake rather than a bug in the rewrite itself.
//
// Call this after injectLangSwitcherHrefs has run, so the check sees the
// final, already-rewritten markup.
//
// Reuses the exact same "is this feature in play" determination as
// injectLangSwitcherHrefs itself (via langSwitcherFeatureInPlay / the shared
// extractLangLinks), and the exact same isLangSwitcherAnchor used to decide
// what qualifies, so a single-language site, or any site not using this
// feature at all, never trips it, and this check can never disagree with
// what the rewrite itself just did.
func validateLangSwitcherCoverage(html string, siteData map[string]any, pageName string) error {
	if !langSwitcherFeatureInPlay(siteData) {
		return nil
	}
	// A `fragment: true` page is exempt. A fragment carries no <html>/<head>/
	// <body> shell and no header/footer partials (see
	// sitegen.FragmentContentBlocks) -- it is mounted inside a consuming app's
	// own document, so the site's nav, and with it the language switcher, is
	// rendered by the HOST, not here. Requiring switcher markup in a fragment
	// asks it to duplicate chrome it exists specifically not to have.
	//
	// This is the same exemption injectBaseHref already gets in writePages for
	// the same underlying reason: an admin-console page is a real page with a
	// real <head> that resolvePageTarget nonetheless keeps flat, so neither
	// "has a <head>" nor "is directory-indexed" identifies it -- only
	// IsPageFragment does.
	//
	// Checked here rather than at the call site so this function stays
	// self-contained and unit-testable, consistent with how it already decides
	// for itself whether the feature is in play at all.
	if sitegen.IsPageFragment(siteData, pageName) {
		return nil
	}
	for _, tag := range anchorTagRE.FindAllString(html, -1) {
		if isLangSwitcherAnchor(tag) {
			return nil
		}
	}
	return fmt.Errorf(
		`language switcher not wired: this site configures lang_links but %q's rendered markup has no <a> that injectLangSwitcherHrefs recognizes as a language-switcher link — it needs either class="lang-flag" on the anchor (see ffreis-website's nav.gohtml) or a non-empty hreflang attribute (see vanessa-sogari-website's, e.g. <a href="..." hreflang="pt">); without one of these the switcher silently falls back to the sibling language's root on every page`,
		pageName,
	)
}

func buildAlternateURL(baseURL, langPath, slug string) string {
	if slug == "index" {
		return baseURL + langPath + "/"
	}
	return baseURL + langPath + "/" + slug + "/"
}

// buildLangLinksSlugMap builds a lookup table hreflang → (pageName → slug)
// from the ui.nav.lang_links entries in site data.
func buildLangLinksSlugMap(siteData map[string]any) map[string]map[string]string {
	result := make(map[string]map[string]string)
	for _, item := range extractLangLinks(siteData) {
		link, _ := item.(map[string]any)
		lang, _ := link["lang"].(string)
		if lang == "" {
			continue
		}
		slugMapRaw, _ := link["slug_map"].(map[string]any)
		if len(slugMapRaw) == 0 {
			continue
		}
		m := make(map[string]string, len(slugMapRaw))
		for k, v := range slugMapRaw {
			if s, _ := v.(string); s != "" {
				m[k] = s
			}
		}
		result[lang] = m
	}
	return result
}

// resolveSlugForLang looks up the slug for pageName in the given hreflang's
// slug_map, falling back to pageName when absent.
func resolveSlugForLang(slugMaps map[string]map[string]string, hreflang, pageName string) string {
	if m, ok := slugMaps[hreflang]; ok {
		if s, ok := m[pageName]; ok && s != "" {
			return s
		}
	}
	return pageName
}

func extractLangVariants(siteData map[string]any) ([]langVariant, string) {
	raw, ok := siteData["language_variants"]
	if !ok {
		return nil, ""
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, ""
	}

	// language_default is a URL prefix code ("en", "pt") — convert to hreflang
	// after building the variants list so we can match by path prefix.
	defaultPrefix, _ := siteData["language_default"].(string)

	var variants []langVariant
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		hreflang, _ := m["hreflang"].(string)
		path, _ := m["path"].(string)
		if hreflang == "" || path == "" {
			continue
		}
		variants = append(variants, langVariant{hreflang: hreflang, path: path})
	}

	// Find the hreflang code for the default language by matching URL prefix.
	defaultHreflang := ""
	for _, v := range variants {
		if strings.TrimPrefix(v.path, "/") == defaultPrefix {
			defaultHreflang = v.hreflang
			break
		}
	}

	return variants, defaultHreflang
}
