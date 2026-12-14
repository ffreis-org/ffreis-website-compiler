package buildcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestAsset(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write test asset: %v", err)
	}
}

func TestFingerprintJSONLDImages_NoOpWithoutImageKey(t *testing.T) {
	dir := t.TempDir()
	html := `<script type="application/ld+json">{"@context":"https://schema.org","name":"Filos"}</script>`

	got, toCopy, err := fingerprintJSONLDImages(html, map[string]any{"base_url": "https://example.com"}, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != html {
		t.Fatalf("expected unchanged html with no \"image\" key, got %q", got)
	}
	if toCopy != nil {
		t.Fatalf("expected nil toCopy with no \"image\" key, got %v", toCopy)
	}
}

func TestFingerprintJSONLDImages_RewritesRootRelativeImage(t *testing.T) {
	dir := t.TempDir()
	writeTestAsset(t, filepath.Join(dir, "images", "filos-hero.webp"), "fake webp bytes")

	siteData := map[string]any{"base_url": "https://vanessasogari.com"}
	html := `<script type="application/ld+json">{"@context":"https://schema.org","@type":"CreativeWork","name":"Filos","image":"https://vanessasogari.com/images/filos-hero.webp"}</script>`

	got, toCopy, err := fingerprintJSONLDImages(html, siteData, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, `"image":"https://vanessasogari.com/images/filos-hero.webp"`) {
		t.Errorf("image literal was left un-fingerprinted: %s", got)
	}
	if !strings.Contains(got, `"image":"https://vanessasogari.com/images/filos-hero.`) {
		t.Errorf("expected a rewritten absolute same-origin image URL, got: %s", got)
	}
	// Every other field and the surrounding tag must survive byte-for-byte.
	if !strings.Contains(got, `"name":"Filos"`) || !strings.HasPrefix(got, `<script type="application/ld+json">`) {
		t.Errorf("surgical rewrite must not disturb the rest of the block, got: %s", got)
	}
	if len(toCopy) != 1 {
		t.Fatalf("expected exactly one asset to copy, got %d: %v", len(toCopy), toCopy)
	}
	for hashed, orig := range toCopy {
		if orig != "images/filos-hero.webp" {
			t.Errorf("copy source = %q, want images/filos-hero.webp", orig)
		}
		if !strings.Contains(got, hashed) {
			t.Errorf("expected rewritten output to reference the fingerprinted path %q", hashed)
		}
	}
}

func TestFingerprintJSONLDImages_BasePathNotDoublePrefixed(t *testing.T) {
	dir := t.TempDir()
	writeTestAsset(t, filepath.Join(dir, "images", "hortensias.webp"), "fake webp bytes")

	siteData := map[string]any{"base_url": "https://vanessasogari.com"}
	html := `<script type="application/ld+json">{"image":"https://vanessasogari.com/en/images/hortensias.webp"}</script>`

	got, _, err := fingerprintJSONLDImages(html, siteData, dir, "/en")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, "/en/en/") {
		t.Errorf("base path was prepended twice: %s", got)
	}
	if !strings.Contains(got, "https://vanessasogari.com/en/images/hortensias.") {
		t.Errorf("expected one base-path prefix preserved in the absolute URL, got: %s", got)
	}
}

func TestFingerprintJSONLDImages_LeavesExternalImageAlone(t *testing.T) {
	dir := t.TempDir()
	siteData := map[string]any{"base_url": "https://vanessasogari.com"}
	html := `<script type="application/ld+json">{"image":"https://cdn.other.com/promo.png"}</script>`

	got, toCopy, err := fingerprintJSONLDImages(html, siteData, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != html {
		t.Errorf("externally hosted image must be left unchanged, got: %s", got)
	}
	if toCopy != nil {
		t.Errorf("externally hosted image must not be registered for copying, got %v", toCopy)
	}
}

func TestFingerprintJSONLDImages_LeavesMissingFileAlone(t *testing.T) {
	dir := t.TempDir() // the referenced file does not exist
	siteData := map[string]any{"base_url": "https://vanessasogari.com"}
	html := `<script type="application/ld+json">{"image":"https://vanessasogari.com/images/absent.webp"}</script>`

	got, toCopy, err := fingerprintJSONLDImages(html, siteData, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != html {
		t.Errorf("a reference to a missing file should be left as-is, got: %s", got)
	}
	if toCopy != nil {
		t.Errorf("nothing to copy for a missing file, got %v", toCopy)
	}
}

func TestFingerprintJSONLDImages_LeavesDataURIAlone(t *testing.T) {
	dir := t.TempDir()
	siteData := map[string]any{"base_url": "https://vanessasogari.com"}
	html := `<script type="application/ld+json">{"image":"data:image/png;base64,AAAA"}</script>`

	got, toCopy, err := fingerprintJSONLDImages(html, siteData, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != html {
		t.Errorf("a data: URI image must be left unchanged, got: %s", got)
	}
	if toCopy != nil {
		t.Errorf("a data: URI image must not be registered for copying, got %v", toCopy)
	}
}

func TestFingerprintJSONLDImages_IgnoresNonStringImage(t *testing.T) {
	dir := t.TempDir()
	siteData := map[string]any{"base_url": "https://vanessasogari.com"}
	// schema.org's ImageObject form -- out of scope, must not crash or corrupt.
	html := `<script type="application/ld+json">{"image":{"@type":"ImageObject","url":"https://vanessasogari.com/images/foo.webp"}}</script>`

	got, toCopy, err := fingerprintJSONLDImages(html, siteData, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != html {
		t.Errorf("a non-string \"image\" value must be left unchanged, got: %s", got)
	}
	if toCopy != nil {
		t.Errorf("a non-string \"image\" value must not be registered for copying, got %v", toCopy)
	}
}

func TestFingerprintJSONLDImages_RewritesEachBlockOnItsOwnPage(t *testing.T) {
	dir := t.TempDir()
	writeTestAsset(t, filepath.Join(dir, "images", "a.webp"), "a")
	writeTestAsset(t, filepath.Join(dir, "images", "b.webp"), "b")

	siteData := map[string]any{"base_url": "https://vanessasogari.com"}
	html := `<html><head>` +
		`<script type="application/ld+json">{"image":"https://vanessasogari.com/images/a.webp"}</script>` +
		`<script type="application/ld+json">{"image":"https://vanessasogari.com/images/b.webp"}</script>` +
		`</head></html>`

	got, toCopy, err := fingerprintJSONLDImages(html, siteData, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(toCopy) != 2 {
		t.Fatalf("expected both images registered for copying, got %v", toCopy)
	}
	if strings.Contains(got, "/images/a.webp\"") || strings.Contains(got, "/images/b.webp\"") {
		t.Errorf("expected both blocks rewritten to hashed paths, got: %s", got)
	}
}
