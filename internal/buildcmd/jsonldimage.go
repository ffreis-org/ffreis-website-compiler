package buildcmd

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// jsonLDScriptRE matches a JSON-LD <script type="application/ld+json">...</script>
// block, capturing its opening tag, JSON body, and closing tag separately so
// only the body is ever rewritten.
var jsonLDScriptRE = regexp.MustCompile(`(?is)(<script\s+type=["']application/ld\+json["']\s*>)(.*?)(</script\s*>)`)

// fingerprintJSONLDImages rewrites a JSON-LD block's top-level "image" field
// (when present and a local reference) to its content-hashed, absolute URL,
// mirroring how fingerprintAuthoredSocialImages (socialimage.go) already
// handles a template-authored og:image/twitter:image <meta> tag. Returns the
// copy instructions so the file actually reaches the output, same contract as
// every other fingerprint* pass in this package.
//
// WHY THIS EXISTS: fingerprintLocalAssets (fingerprint.go) only rewrites
// <img src>/<link href>/<script src>/CSS url() -- it never looks inside a
// <script> tag's own text, so a template that writes a raw asset path into
// its own JSON-LD "image" property ships a dead link no other gate catches
// (linkcheck only validates <a href>; the asset-ref convention scan has the
// same blind spot -- see its own doc comment). Before this, every case-page
// and artwork-page JSON-LD block in this fleet's sites simply omitted
// "image" rather than ship a broken one, which is itself a missed-rich-
// -result opportunity Google's structured-data docs call out "image" for.
//
// The template authors a plain site-relative path, or one already prefixed
// with base_url (same two shapes injectSocialImage/
// fingerprintAuthoredSocialImages accept for og:image) -- this pass resolves
// and copies the real file, then rewrites the JSON-LD text to the hashed,
// absolute URL.
//
// Deliberately surgical rather than a full decode-reencode of the block: only
// the "image" value's own JSON string literal is replaced, so hand-authored
// description/name text (including non-ASCII, e.g. Portuguese copy) is never
// re-serialized and risks no incidental reformatting or re-escaping.
//
// Only a top-level "image" key holding a plain string is handled -- this
// fleet's own JSON-LD never nests one, and schema.org's ImageObject form
// (image as an object/array) is out of scope until a caller actually needs
// it. A block with no "image" key, a non-string "image", an external or
// data: URI image, or invalid/non-object JSON is left completely unchanged.
// A LOCAL image reference that cannot be fingerprinted (resolve fails, or the
// literal cannot be located back in the raw text for the surgical replace) IS
// a build error rather than a silent no-op: Google's rich-results validator
// can reject a CreativeWork/VisualArtwork block entirely over a dead image
// URL, which is exactly the failure mode this pass exists to prevent -- so a
// page that cannot ship a working "image" must fail the build loudly, the
// same way a missing passthrough-files target already does, not ship broken
// structured data behind a green build.
func fingerprintJSONLDImages(html string, siteData map[string]any, assetsDir, basePath string) (string, map[string]string, error) {
	baseURL, _ := siteData["base_url"].(string)
	baseURL = strings.TrimRight(baseURL, "/")
	normalizedBase := strings.TrimRight(basePath, "/")

	fp := &assetFingerprinter{
		assetsDir:      assetsDir,
		normalizedBase: normalizedBase,
		hashCache:      make(map[string]string),
		toCopy:         make(map[string]string),
	}

	var firstErr error
	out := jsonLDScriptRE.ReplaceAllStringFunc(html, func(block string) string {
		if firstErr != nil {
			return block
		}
		rewritten, err := rewriteJSONLDImageBlock(block, fp, baseURL, normalizedBase)
		if err != nil {
			firstErr = err
			return block
		}
		return rewritten
	})
	if firstErr != nil {
		return "", nil, fmt.Errorf("fingerprinting JSON-LD image: %w", firstErr)
	}
	if len(fp.toCopy) == 0 {
		// Keep this function's no-op contract identical to injectSocialImage's:
		// a nil map, not an empty one, when there was nothing to rewrite.
		return out, nil, nil
	}
	return out, fp.toCopy, nil
}

// rewriteJSONLDImageBlock resolves and rewrites one matched JSON-LD script
// block's "image" field, or returns it unchanged when there is nothing local
// to fingerprint. Split out of fingerprintJSONLDImages so each early return
// is a plain early return rather than a closure "set err, return block"
// repeated at every guard.
func rewriteJSONLDImageBlock(block string, fp *assetFingerprinter, baseURL, normalizedBase string) (string, error) {
	parts := jsonLDScriptRE.FindStringSubmatch(block)
	if parts == nil {
		return block, nil
	}
	openTag, body, closeTag := parts[1], parts[2], parts[3]

	var doc map[string]any
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		return block, nil // not valid JSON (or not an object) -- not ours to touch
	}
	rawImage, hasImage := doc["image"]
	if !hasImage {
		return block, nil
	}
	ref, ok := rawImage.(string)
	if !ok || ref == "" {
		return block, nil
	}

	wasAbsolute := false
	if baseURL != "" && strings.HasPrefix(ref, baseURL) {
		ref = strings.TrimPrefix(ref, baseURL)
		wasAbsolute = true
	} else if isExternalRef(ref) || isDataURI(ref) {
		return block, nil // a different origin's image, or a data URI: not ours
	}
	// base_path is already baked into an authored absolute URL, and fp.resolve
	// prepends it again for root-absolute refs, so strip it first or the
	// result double-prefixes to /en/en/... (same fix as fingerprintAuthoredSocialImages).
	if normalizedBase != "" && strings.HasPrefix(ref, normalizedBase+"/") {
		ref = strings.TrimPrefix(ref, normalizedBase)
	}
	if ref == "" {
		return block, nil
	}

	hashed, err := fp.resolve(ref)
	if err != nil {
		return block, err
	}
	if hashed == ref {
		return block, nil // asset not found on disk -- leave the tag untouched
	}

	newRef := hashed
	if wasAbsolute {
		newRef = baseURL + hashed
	}

	oldLiteral, err := json.Marshal(rawImage)
	if err != nil {
		return block, fmt.Errorf("re-encoding JSON-LD image value: %w", err)
	}
	newLiteral, err := json.Marshal(newRef)
	if err != nil {
		return block, fmt.Errorf("re-encoding JSON-LD image value: %w", err)
	}
	newBody := strings.Replace(body, string(oldLiteral), string(newLiteral), 1)
	if newBody == body {
		// The literal didn't appear verbatim (unexpected quoting/whitespace) --
		// fail loudly rather than silently ship the original, un-fingerprinted
		// (dead) URL behind a green build.
		return block, fmt.Errorf("could not locate JSON-LD \"image\" value %s in script body to rewrite", oldLiteral)
	}
	return openTag + newBody + closeTag, nil
}
