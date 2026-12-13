package buildcmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// Every value this package interpolates into emitted markup falls into one of
// two classes, and they need different treatment:
//
//   - never was HTML (a flag value, a URL out of a CSS @import) -> htmlEscape
//   - read back OUT of HTML by getTagAttr, entities still encoded ->
//     escapeAttrQuotes, because htmlEscape would double-encode the entities
//
// Each test below pins one site that had the wrong one, or none at all. In
// every case a neighbouring value in the same expression WAS escaped, which is
// what made the omissions findable.

func TestInjectTracker_EscapesCDNBaseAndVersion(t *testing.T) {
	got := injectTracker(`<head></head>`, buildOptions{
		trackerEnabled:    true,
		trackerSDKVersion: `1"><script>alert(1)</script>`,
		trackerSiteID:     "s",
		trackerEndpoint:   "https://e.test",
		trackerCDNBase:    `https://cdn.test/x"onload="alert(2)`,
	})
	if strings.Contains(got, `"onload="`) {
		t.Errorf("cdnBase broke out of the src attribute: %s", got)
	}
	if strings.Contains(got, `"><script>alert(1)`) {
		t.Errorf("trackerSDKVersion broke out of the src attribute: %s", got)
	}
	// siteID and endpoint were already safe via jsonQuote; keep them so.
	if !strings.Contains(got, `siteId:"s"`) {
		t.Errorf("siteId lost its jsonQuote treatment: %s", got)
	}
}

func TestHoistExternalCSSImports_EscapesTheImportedURL(t *testing.T) {
	html := `<head><style>@import url("https://f.test/c.css?a=1&b=2");</style></head>`
	got, err := hoistExternalCSSImports(html)
	if err != nil {
		t.Fatalf("hoistExternalCSSImports: %v", err)
	}
	// A bare & in an href is invalid HTML; the hoisted link must encode it,
	// exactly as the media attribute beside it already did.
	if strings.Contains(got, `a=1&b=2`) {
		t.Errorf("imported URL emitted with an unencoded ampersand: %s", got)
	}
	if !strings.Contains(got, `a=1&amp;b=2`) {
		t.Errorf("expected the href to carry an encoded ampersand: %s", got)
	}
}

func TestHoistExternalCSSImports_QuoteInURLCannotBreakOut(t *testing.T) {
	html := `<head><style>@import url(https://f.test/c.css" onerror="alert(1));</style></head>`
	got, err := hoistExternalCSSImports(html)
	if err != nil {
		t.Fatalf("hoistExternalCSSImports: %v", err)
	}
	if strings.Contains(got, `" onerror="`) {
		t.Errorf("a quote in the @import URL broke out of the href: %s", got)
	}
}

// getTagAttr returns the attribute's SOURCE text, entities intact, so these
// must be quote-escaped and not re-encoded. Running htmlEscape over them turns
// `Brand &amp; Co` into `Brand &amp;amp; Co` and the page renders the entity.
func TestEscapeAttrQuotes_DoesNotDoubleEncodeEntities(t *testing.T) {
	if got := escapeAttrQuotes(`Brand &amp; Co`); got != `Brand &amp; Co` {
		t.Errorf("entities were re-encoded: %q", got)
	}
	if got := escapeAttrQuotes(`a"b`); got != `a&quot;b` {
		t.Errorf("quote not neutralised: %q", got)
	}
}

func TestSVGFromImgTag_QuoteInClassCannotBreakOut(t *testing.T) {
	got := svgFromImgTag(`<img src="x.svg" class='a" onload="alert(1)' width='2" x="y'>`,
		[]byte(smallSVGNoXML))
	if strings.Contains(got, `" onload="`) || strings.Contains(got, `" x="y`) {
		t.Errorf("an img attribute broke out of the svg root: %s", got)
	}
}

// The dev-data payload is interpolated raw into a <script> body. That is safe
// ONLY because encoding/json escapes <, > and U+2028/U+2029 by default --
// switching to json.NewEncoder with SetEscapeHTML(false), which is an easy
// "optimisation" to reach for, would make a `</script>` in any string value
// terminate the element and inject the rest as markup.
func TestDevDataPayload_JSONEscapingPreventsScriptBreakout(t *testing.T) {
	b, err := json.Marshal(map[string]any{
		"title": `evil </script><img src=x onerror=alert(1)>`,
		"sep":   "line sep",
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	payload := string(b)
	for _, bad := range []string{"</script>", "<img", " "} {
		if strings.Contains(payload, bad) {
			t.Fatalf("payload contains a literal %q, so it can escape the script element: %s", bad, payload)
		}
	}

	out := injectDevData(`<head></head>`, buildOptions{devDataJSON: payload})
	// Exactly one closing script tag: the one injectDevData wrote itself.
	if n := strings.Count(out, "</script>"); n != 1 {
		t.Errorf("expected 1 closing script tag, got %d: %s", n, out)
	}
}
