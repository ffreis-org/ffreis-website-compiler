package conventions

import (
	"strings"
	"testing"
)

// The consumer every site in this fleet actually ships: read the key out of the
// meta tag, and short-circuit to an empty token when it is missing. The
// short-circuit is the whole problem -- it is why the failure is silent.
const recaptchaConsumerJS = `
function getRecaptchaToken() {
  var m = document.querySelector('meta[name="recaptcha-site-key"]');
  var siteKey = m ? m.content : '';
  if (!siteKey || typeof grecaptcha === 'undefined') return Promise.resolve('');
  return grecaptcha.execute(siteKey, { action: 'ask' });
}
`

func recaptchaPage(head, body string) string {
	return `<!doctype html><html lang="en"><head><title>T</title>` + head +
		`</head><body>` + body + `</body></html>`
}

const metaWithRealKey = `<meta name="recaptcha-site-key" content="6Lc-REAL-KEY">`

// ── a page that consumes and HAS a key is the normal case ──────────────────

func TestRecaptchaGate_ConsumerWithKeyPasses(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameRecaptchaKeyWhenConsumed, map[string]string{
		"dist/index.html": recaptchaPage(metaWithRealKey+`<script src="/js/ask.js" defer></script>`, "<h1>A</h1>"),
		"dist/js/ask.js":  recaptchaConsumerJS,
	}))
}

// ── the three ways it ships unprotected ────────────────────────────────────

// vanessa-sogari's shape: the template suppressed the tag entirely.
func TestRecaptchaGate_ConsumerWithNoMetaTagIsReported(t *testing.T) {
	got := builtSite(t, ruleNameRecaptchaKeyWhenConsumed, map[string]string{
		"dist/index.html": recaptchaPage(`<script src="/js/ask.js" defer></script>`, "<h1>A</h1>"),
		"dist/js/ask.js":  recaptchaConsumerJS,
	})
	f := wantOneFinding(t, got, "no <meta")
	if !strings.Contains(f.Detail, "ask.js") {
		t.Errorf("finding should name the consuming script, got: %s", f.Detail)
	}
}

// ffreis-website's shape: head.gohtml emits the tag unconditionally, so absent
// site data ships content="" rather than no tag. A data-level check sees a key
// and passes; this one does not.
func TestRecaptchaGate_EmptyKeyIsReported(t *testing.T) {
	got := builtSite(t, ruleNameRecaptchaKeyWhenConsumed, map[string]string{
		"dist/index.html": recaptchaPage(`<meta name="recaptcha-site-key" content="">`+
			`<script src="/js/ask.js" defer></script>`, "<h1>A</h1>"),
		"dist/js/ask.js": recaptchaConsumerJS,
	})
	wantOneFinding(t, got, "EMPTY")
}

func TestRecaptchaGate_PlaceholderKeyIsReported(t *testing.T) {
	for _, v := range []string{"PLACEHOLDER", "PLACEHOLDER-replace-me", "placeholder-key"} {
		t.Run(v, func(t *testing.T) {
			got := builtSite(t, ruleNameRecaptchaKeyWhenConsumed, map[string]string{
				"dist/index.html": recaptchaPage(`<meta name="recaptcha-site-key" content="`+v+`">`+
					`<script src="/js/ask.js" defer></script>`, "<h1>A</h1>"),
				"dist/js/ask.js": recaptchaConsumerJS,
			})
			if len(got) != 1 {
				t.Fatalf("expected %q to be rejected as a placeholder, got %v", v, got)
			}
		})
	}
}

// ── what counts as consuming ───────────────────────────────────────────────

func TestRecaptchaGate_GoogleAPIJSAloneCountsAsConsuming(t *testing.T) {
	got := builtSite(t, ruleNameRecaptchaKeyWhenConsumed, map[string]string{
		"dist/index.html": recaptchaPage(
			`<script src="https://www.google.com/recaptcha/api.js?render=" async defer></script>`,
			"<h1>A</h1>"),
	})
	wantOneFinding(t, got, "api.js")
}

func TestRecaptchaGate_InlineScriptCountsAsConsuming(t *testing.T) {
	got := builtSite(t, ruleNameRecaptchaKeyWhenConsumed, map[string]string{
		"dist/index.html": recaptchaPage(`<script>`+recaptchaConsumerJS+`</script>`, "<h1>A</h1>"),
	})
	wantOneFinding(t, got, "inline <script>")
}

// ── what does NOT count, so the gate stays usable fleet-wide ───────────────

// Most pages on a site ship no reCAPTCHA consumer at all and must not be
// dragged in: a rule that fires on every page of every site gets disabled.
func TestRecaptchaGate_PageWithNoConsumerIsNotReported(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameRecaptchaKeyWhenConsumed, map[string]string{
		"dist/index.html":      recaptchaPage("", "<h1>A</h1>"),
		"dist/js/analytics.js": `console.log("no captcha here");`,
		// A second page that DOES consume, with a key, so the rule still
		// matches files and is not reported as "enabled but scanned nothing".
		"dist/contact/index.html": recaptchaPage(metaWithRealKey+`<script src="/js/ask.js"></script>`, "<h1>C</h1>"),
		"dist/js/ask.js":          recaptchaConsumerJS,
	}))
}

// An unresolvable script is resolvable-asset-refs' finding, not this rule's --
// otherwise one broken path produces two findings and fixing it clears both,
// which reads as a flaky gate.
func TestRecaptchaGate_UnresolvableScriptIsNotTreatedAsAConsumer(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameRecaptchaKeyWhenConsumed, map[string]string{
		"dist/index.html": recaptchaPage(`<script src="/js/missing.js"></script>`, "<h1>A</h1>"),
		// Keeps the rule from matching zero files.
		"dist/contact/index.html": recaptchaPage(metaWithRealKey+`<script src="/js/ask.js"></script>`, "<h1>C</h1>"),
		"dist/js/ask.js":          recaptchaConsumerJS,
	}))
}

// The -recaptcha-site-key flag injects post-validation, so by the time output
// exists the page carries whatever the environment supplied. A real key from
// the flag is a real key; a placeholder from the flag is still a placeholder.
func TestRecaptchaGate_FlagSuppliedKeyIsJudgedOnItsValue(t *testing.T) {
	wantNoFindings(t, builtSite(t, ruleNameRecaptchaKeyWhenConsumed, map[string]string{
		"dist/index.html": recaptchaPage(
			`<meta name="recaptcha-site-key" content="6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKhI">`+
				`<script src="/js/ask.js"></script>`, "<h1>A</h1>"),
		"dist/js/ask.js": recaptchaConsumerJS,
	}))
}
