package conventions

import (
	"fmt"
	"path"
	"strings"

	"github.com/ffreis-org/ffreis-seo-core/pkg/htmlscan"
)

const ruleNameRecaptchaKeyWhenConsumed = "recaptcha-key-required-when-consumed"

// recaptchaMetaName is the meta tag every consumer in this fleet reads the key
// from: `document.querySelector('meta[name="recaptcha-site-key"]')`.
const recaptchaMetaName = "recaptcha-site-key"

// recaptchaConsumerMarkers are the strings that mean a script intends to use
// reCAPTCHA. Either is sufficient: the meta-name string is how the key is
// looked up, and `grecaptcha` is the API object every call goes through.
var recaptchaConsumerMarkers = []string{recaptchaMetaName, "grecaptcha"}

// recaptchaAPIHost identifies Google's api.js, whose presence on a page is an
// independent declaration that the page means to run reCAPTCHA.
const recaptchaAPIHost = "www.google.com/recaptcha/"

// placeholderKeyPrefix marks a key that was committed to unblock something and
// was never replaced. It is not a real key, and a page carrying one is exactly
// as unprotected as one carrying none.
const placeholderKeyPrefix = "PLACEHOLDER"

var ruleRecaptchaKeyWhenConsumed = Rule{
	Name:   ruleNameRecaptchaKeyWhenConsumed,
	Domain: DomainOutput,
	Doc: "A page that ships a reCAPTCHA consumer also ships a usable key. If any script " +
		"the page loads reads <meta name=\"recaptcha-site-key\"> or calls grecaptcha, or the " +
		"page loads Google's api.js, then that meta tag must be present with a non-empty, " +
		"non-PLACEHOLDER value. Every consumer in this fleet fails OPEN on a missing key -- " +
		"`if (!siteKey || typeof grecaptcha === 'undefined') return Promise.resolve('')` -- so " +
		"the request goes out with no token, the verifying Lambda treats an absent token as " +
		"\"skip the check\", and the page returns a clean 200 with nothing in the console and " +
		"nothing in the build log. The protection is simply gone, and only this gate says so. " +
		"Note this DIVERGES from the site-data contract on purpose: -recaptcha-site-key is " +
		"injected after contract validation, so it cannot satisfy a `required` entry, but it " +
		"CAN satisfy this rule -- because by then the page really does ship a usable key, " +
		"which is the only thing a visitor's browser cares about. A placeholder passed that " +
		"way still fails.",
	Selects: selectsHTML,
	ScanTree: func(rel, contents string, tree Tree) []Finding {
		why := recaptchaConsumptionReason(contents, tree)
		if why == "" {
			return nil
		}

		tags := htmlscan.Tokenize(contents)
		key, present := recaptchaKeyFromMeta(tags)
		switch {
		case !present:
			return []Finding{{
				Rule: ruleNameRecaptchaKeyWhenConsumed, File: rel,
				Detail: fmt.Sprintf("%s, but this page has no <meta name=%q> at all -- the "+
					"consumer resolves an empty key and silently sends no token",
					why, recaptchaMetaName),
			}}
		case strings.TrimSpace(key) == "":
			return []Finding{{
				Rule: ruleNameRecaptchaKeyWhenConsumed, File: rel,
				Detail: fmt.Sprintf("%s, and <meta name=%q> is present but EMPTY -- a template "+
					"that emits the tag unconditionally from absent site data produces exactly "+
					"this, and it protects nothing", why, recaptchaMetaName),
			}}
		case strings.HasPrefix(strings.ToUpper(strings.TrimSpace(key)), placeholderKeyPrefix):
			return []Finding{{
				Rule: ruleNameRecaptchaKeyWhenConsumed, File: rel,
				Detail: fmt.Sprintf("%s, and <meta name=%q> still carries the placeholder %q -- "+
					"a placeholder key is as unprotected as no key, and survives precisely "+
					"because nothing rejects it", why, recaptchaMetaName, key),
			}}
		}
		return nil
	},
}

// recaptchaConsumptionReason reports why this page counts as a reCAPTCHA
// consumer, or "" when it does not. The reason is returned rather than a bool
// so the finding can name the evidence instead of asserting it.
//
// Deliberately checks the SHIPPED OUTPUT rather than the merged site data. A
// data-level check passes whenever the key exists but a template suppresses
// the tag -- which is one of the two mechanisms that left vanessa-sogari
// unprotected for weeks -- and it also misses the opposite shape, where the
// template emits the tag unconditionally and an absent key ships `content=""`.
// The artifact is the only place both are visible.
func recaptchaConsumptionReason(contents string, tree Tree) string {
	tags := htmlscan.Tokenize(contents)

	for i, t := range tags {
		if t.Closing || t.Name != "script" {
			continue
		}
		if src := t.AttrValue("src"); src != "" {
			if strings.Contains(src, recaptchaAPIHost) {
				return "this page loads Google's reCAPTCHA api.js"
			}
			if name, ok := localScriptConsumesRecaptcha(tree, src); ok {
				return fmt.Sprintf("%s reads the reCAPTCHA key", name)
			}
			continue
		}
		// Inline script: the body is the consumer.
		if body, _, ok := rawTextBody(contents, tags, i); ok && containsAny(body, recaptchaConsumerMarkers) {
			return "an inline <script> on this page reads the reCAPTCHA key"
		}
	}
	return ""
}

// localScriptConsumesRecaptcha reads a page-local script out of the output tree
// and reports whether it consumes reCAPTCHA. A script that cannot be resolved
// is not treated as a consumer: resolvable-asset-refs owns missing references,
// and guessing here would turn one broken path into two findings.
func localScriptConsumesRecaptcha(tree Tree, src string) (string, bool) {
	if isExternalHref(src) {
		return "", false
	}
	body, ok := tree.ReadFile(src)
	if !ok {
		// Same fallback assetRefResolves uses: a root-absolute reference may
		// carry a deployment base path the scanned tree does not have.
		if !strings.HasPrefix(src, "/") {
			return "", false
		}
		segs := strings.Split(strings.TrimPrefix(path.Clean(src), "/"), "/")
		for i := 1; i < len(segs); i++ {
			if body, ok = tree.ReadFile("/" + strings.Join(segs[i:], "/")); ok {
				break
			}
		}
		if !ok {
			return "", false
		}
	}
	if !containsAny(body, recaptchaConsumerMarkers) {
		return "", false
	}
	return path.Base(src), true
}

// recaptchaKeyFromMeta returns the key and whether the tag exists at all. The
// two are distinct: an absent tag and an empty one fail for different reasons
// and want different fixes.
func recaptchaKeyFromMeta(tags []htmlscan.Tag) (key string, present bool) {
	for _, t := range tags {
		if t.Closing || t.Name != "meta" {
			continue
		}
		if strings.EqualFold(t.AttrValue("name"), recaptchaMetaName) {
			return t.AttrValue("content"), true
		}
	}
	return "", false
}

func containsAny(haystack string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}
