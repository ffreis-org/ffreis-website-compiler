package buildcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ── writeManifestFiles ──────────────────────────────────────────────────────

// TestWriteManifestFiles_FixesTheHashedCopyAPageActuallyLinksTo reproduces the
// real-world failure: a page's <link rel="manifest" href="..."> is fingerprinted
// during HTML rendering, which hashes the manifest's PRE-rewrite bytes (it has
// to run before basePath/siteData are known, so icons[].src is still raw at
// that point) and registers that hash in toCopy — simulated here by seeding
// toCopy with the entry fingerprintLocalAssets would have produced. If
// writeManifestFiles only wrote its rewritten content to the bare, unhashed
// path, the caller's later writeHashedAssets pass would still copy the STALE
// raw bytes over the hashed path from disk — the one real pages link to —
// undoing the fix exactly as it shipped in
// ffreis-vanessa-sogari-infra/vanessa-sogari-website's site.webmanifest.
func TestWriteManifestFiles_FixesTheHashedCopyAPageActuallyLinksTo(t *testing.T) {
	srcDir := newFingerprintDir(t, map[string]string{
		"favicon.svg":      "svgdata",
		"site.webmanifest": `{"icons":[{"src":"/favicon.svg","sizes":"any","type":"image/svg+xml"}]}`,
	})
	dstDir := t.TempDir()

	rawManifest, err := os.ReadFile(filepath.Join(srcDir, "site.webmanifest"))
	if err != nil {
		t.Fatal(err)
	}
	staleHash := assetContentHash(rawManifest)
	stalePath := "site." + staleHash + ".webmanifest"

	// What fingerprintLocalAssets would have registered for <link
	// rel="manifest" href="/site.webmanifest">, BEFORE icons[].src is touched.
	toCopy := map[string]string{stalePath: "site.webmanifest"}

	if err := writeManifestFiles(srcDir, dstDir, "", toCopy, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// writeManifestFiles must have claimed and resolved the stale entry itself
	// — nothing should remain for writeHashedAssets to (re)copy raw bytes over.
	if _, stillPending := toCopy[stalePath]; stillPending {
		t.Fatalf("expected writeManifestFiles to remove the stale toCopy entry for %q, it is still pending", stalePath)
	}

	got, err := os.ReadFile(filepath.Join(dstDir, stalePath))
	if err != nil {
		t.Fatalf("expected %s to exist in dist, got: %v", stalePath, err)
	}
	if string(got) == string(rawManifest) {
		t.Fatalf("the hashed manifest a page actually links to still has the UNREWRITTEN icon src: %s", got)
	}

	iconHash := assetContentHash([]byte("svgdata"))
	wantIconSrc := "/favicon." + iconHash + ".svg"
	if !strings.Contains(string(got), wantIconSrc) {
		t.Errorf("expected rewritten icon src %q in the hashed manifest, got: %s", wantIconSrc, got)
	}

	// The bare, unhashed copy (today's only other consumer: direct inspection,
	// nothing links to it) must carry the same fix, not just the hashed one.
	bare, err := os.ReadFile(filepath.Join(dstDir, "site.webmanifest"))
	if err != nil {
		t.Fatalf("expected bare site.webmanifest to exist in dist, got: %v", err)
	}
	if string(bare) != string(got) {
		t.Errorf("expected the bare and hashed manifest copies to match, got bare=%s hashed=%s", bare, got)
	}
}

func TestWriteManifestFiles_NoMatchingToCopyEntryIsUntouched(t *testing.T) {
	srcDir := newFingerprintDir(t, map[string]string{
		"manifest.json": `{"name":"App"}`,
	})
	dstDir := t.TempDir()
	toCopy := map[string]string{"unrelated.abc12345.css": "css/unrelated.css"}

	if err := writeManifestFiles(srcDir, dstDir, "", toCopy, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(toCopy) != 1 {
		t.Errorf("expected the unrelated toCopy entry to survive untouched, got %v", toCopy)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "manifest.json")); err != nil {
		t.Errorf("expected manifest.json written to dist: %v", err)
	}
}
