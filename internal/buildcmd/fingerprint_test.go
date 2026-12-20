package buildcmd

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ffreis-website-compiler/internal/testutil"
)

// ── assetContentHash ──────────────────────────────────────────────────────────

func TestAssetContentHash_Is8HexChars(t *testing.T) {
	hash := assetContentHash([]byte("hello"))
	if len(hash) != 8 {
		t.Fatalf("expected 8-char hash, got %d: %q", len(hash), hash)
	}
	for _, c := range hash {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			t.Fatalf("expected lowercase hex, got %q", hash)
		}
	}
}

func TestAssetContentHash_Deterministic(t *testing.T) {
	data := []byte("some css content")
	h1 := assetContentHash(data)
	h2 := assetContentHash(data)
	if h1 != h2 {
		t.Fatal("expected same input to produce same hash")
	}
}

func TestAssetContentHash_DifferentContentDifferentHash(t *testing.T) {
	if assetContentHash([]byte("aaa")) == assetContentHash([]byte("bbb")) {
		t.Fatal("expected different content to produce different hashes")
	}
}

func TestAssetContentHash_EmptyInput(t *testing.T) {
	// Must not panic and must produce a valid 8-char hash.
	hash := assetContentHash([]byte{})
	if len(hash) != 8 {
		t.Fatalf("expected 8 chars for empty input, got %q", hash)
	}
}

// ── insertHashInPath ──────────────────────────────────────────────────────────

func TestInsertHashInPath_SingleExtension(t *testing.T) {
	got := insertHashInPath("portrait.webp", "a1b2c3d4")
	if got != "portrait.a1b2c3d4.webp" {
		t.Fatalf("got %q", got)
	}
}

func TestInsertHashInPath_PreservesDirectory(t *testing.T) {
	got := insertHashInPath("fonts/inter.woff2", "deadbeef")
	if got != "fonts/inter.deadbeef.woff2" {
		t.Fatalf("got %q", got)
	}
}

func TestInsertHashInPath_DoubleExtension(t *testing.T) {
	// Only the last extension is preserved; e.g. "file.min.js"
	got := insertHashInPath("file.min.js", "12345678")
	if got != "file.min.12345678.js" {
		t.Fatalf("got %q", got)
	}
}

func TestInsertHashInPath_NoExtension(t *testing.T) {
	// No extension → hash appended with no trailing dot
	got := insertHashInPath("favicon", "abcd1234")
	if got != "favicon.abcd1234" {
		t.Fatalf("got %q", got)
	}
}

// ── isDataURI ─────────────────────────────────────────────────────────────────

func TestIsDataURI_TrueForDataPrefix(t *testing.T) {
	cases := []string{
		"data:image/png;base64,abc",
		"data:font/woff2;base64,xyz",
		"DATA:text/css,body{}",
		"  data:image/jpeg;base64,", // leading space
	}
	for _, c := range cases {
		if !isDataURI(c) {
			t.Errorf("expected isDataURI=true for %q", c)
		}
	}
}

func TestIsDataURI_FalseForNonData(t *testing.T) {
	cases := []string{"", "/fonts/x.woff2", "https://example.com", "./rel.png"}
	for _, c := range cases {
		if isDataURI(c) {
			t.Errorf("expected isDataURI=false for %q", c)
		}
	}
}

// ── isExternalRef ─────────────────────────────────────────────────────────────

func TestIsExternalRef(t *testing.T) {
	external := []string{
		"http://example.com/x.css",
		"https://cdn.example.com/lib.js",
		"//example.com/font.woff2",
		"HTTP://UPPER.CASE/",
		"  https://leading-space.com/",
	}
	for _, r := range external {
		if !isExternalRef(r) {
			t.Errorf("expected isExternalRef=true for %q", r)
		}
	}

	local := []string{
		"",
		"/css/main.css",
		"css/main.css",
		"./relative.css",
		"../up.css",
		"data:text/css,body{}",
	}
	for _, r := range local {
		if isExternalRef(r) {
			t.Errorf("expected isExternalRef=false for %q", r)
		}
	}
}

// ── isSVGPath ─────────────────────────────────────────────────────────────────

func TestIsSVGPath(t *testing.T) {
	yes := []string{"/images/logo.svg", "icon.SVG", "/a/b/c.svg", "relative.svg"}
	for _, p := range yes {
		if !isSVGPath(p) {
			t.Errorf("expected isSVGPath=true for %q", p)
		}
	}
	no := []string{"/images/photo.png", "script.js", "data:image/svg+xml,", ""}
	for _, p := range no {
		if isSVGPath(p) {
			t.Errorf("expected isSVGPath=false for %q", p)
		}
	}
}

// ── isFontRef ─────────────────────────────────────────────────────────────────

func TestIsFontRef(t *testing.T) {
	yes := []string{
		"fonts/inter.woff2", "/fonts/roboto.woff", "font.ttf",
		"path/regular.otf", "old.eot", "FONT.WOFF2",
	}
	for _, r := range yes {
		if !isFontRef(r) {
			t.Errorf("expected isFontRef=true for %q", r)
		}
	}
	no := []string{"/css/main.css", "script.js", "image.png", "", "font.txt"}
	for _, r := range no {
		if isFontRef(r) {
			t.Errorf("expected isFontRef=false for %q", r)
		}
	}
}

// ── fingerprintLocalAssets ────────────────────────────────────────────────────

func newFingerprintDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		testutil.MustMkdirAll(t, filepath.Dir(p))
		testutil.WriteFiles(t, map[string]string{p: content})
	}
	return dir
}

func TestFingerprintLocalAssets_FingerprintsImgSrc(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{
		"images/logo.png": "pngdata",
	})
	html := `<html><body><img src="/images/logo.png" alt="logo"></body></html>`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, `src="/images/logo.png"`) {
		t.Error("expected original src replaced with hashed version")
	}
	if !strings.Contains(got, "logo.") {
		t.Error("expected fingerprinted filename in output")
	}
	if len(toCopy) == 0 {
		t.Error("expected toCopy to contain the hashed asset")
	}
	// The hash must be consistent with assetContentHash of the file content.
	want := assetContentHash([]byte("pngdata"))
	if !strings.Contains(got, want) {
		t.Errorf("expected hash %q in output, got: %s", want, got)
	}
}

func TestFingerprintLocalAssets_SameAssetTwiceHashedOnce(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{
		"images/logo.png": "pngdata",
	})
	html := `<html><body>
		<img src="/images/logo.png" alt="a">
		<img src="/images/logo.png" alt="b">
	</body></html>`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(toCopy) != 1 {
		t.Errorf("expected 1 entry in toCopy for deduplicated asset, got %d", len(toCopy))
	}
	// Both img tags should use the same hashed path.
	hash := assetContentHash([]byte("pngdata"))
	if strings.Count(got, hash) != 2 {
		t.Errorf("expected hash %q to appear twice (one per img), got: %s", hash, got)
	}
}

func TestFingerprintLocalAssets_SkipsExternalRefs(t *testing.T) {
	dir := t.TempDir()
	html := `<html><body><img src="https://cdn.example.com/logo.png"></body></html>`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, "cdn.example.com") {
		t.Error("expected external URL left unchanged")
	}
	if len(toCopy) != 0 {
		t.Errorf("expected empty toCopy for external-only page, got %v", toCopy)
	}
}

func TestFingerprintLocalAssets_SkipsDataURIs(t *testing.T) {
	dir := t.TempDir()
	html := `<html><body><img src="data:image/png;base64,abc=" alt="x"></body></html>`
	got, _, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, "data:image/png;base64,abc=") {
		t.Error("expected data URI src left unchanged")
	}
}

func TestFingerprintLocalAssets_FingerprintsDataSrc(t *testing.T) {
	// data-src is written by LQIP; the full-res image must also be fingerprinted.
	dir := newFingerprintDir(t, map[string]string{"images/photo.webp": "webpdata"})
	html := `<img class="lqip-pending" src="data:image/jpeg;base64,blurry" data-src="/images/photo.webp">`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, `data-src="/images/photo.webp"`) {
		t.Error("expected data-src fingerprinted")
	}
	hash := assetContentHash([]byte("webpdata"))
	if !strings.Contains(got, hash) {
		t.Errorf("expected hash %q in data-src, got: %s", hash, got)
	}
	if len(toCopy) != 1 {
		t.Errorf("expected 1 toCopy entry, got %d", len(toCopy))
	}
}

func TestFingerprintLocalAssets_FingerprintsScriptSrc(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{"js/analytics.js": "console.log(1);"})
	html := `<html><head></head><body><script src="/js/analytics.js"></script></body></html>`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, `src="/js/analytics.js"`) {
		t.Error("expected script src fingerprinted")
	}
	if len(toCopy) != 1 {
		t.Errorf("expected 1 toCopy entry, got %d", len(toCopy))
	}
}

func TestFingerprintLocalAssets_FingerprintsVideoSrcAndPoster(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{
		"video/clip.mp4":  "mp4data",
		"video/frame.jpg": "jpgdata",
	})
	html := `<html><body><video controls autoplay src="/video/clip.mp4" poster="/video/frame.jpg" class="x"></video></body></html>`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, `src="/video/clip.mp4"`) {
		t.Error("expected video src fingerprinted")
	}
	if strings.Contains(got, `poster="/video/frame.jpg"`) {
		t.Error("expected video poster fingerprinted")
	}
	srcHash := assetContentHash([]byte("mp4data"))
	posterHash := assetContentHash([]byte("jpgdata"))
	if !strings.Contains(got, srcHash) {
		t.Errorf("expected src hash %q in output, got: %s", srcHash, got)
	}
	if !strings.Contains(got, posterHash) {
		t.Errorf("expected poster hash %q in output, got: %s", posterHash, got)
	}
	// Attributes unrelated to src/poster must survive both rewrite passes.
	if !strings.Contains(got, "controls") || !strings.Contains(got, "autoplay") || !strings.Contains(got, `class="x"`) {
		t.Errorf("expected unrelated video attributes preserved, got: %s", got)
	}
	if len(toCopy) != 2 {
		t.Errorf("expected 2 toCopy entries (src + poster), got %d: %v", len(toCopy), toCopy)
	}
}

func TestFingerprintLocalAssets_FingerprintsSourceSrcInsideVideo(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{"video/clip.mp4": "mp4data"})
	html := `<html><body><video><source src="/video/clip.mp4" type="video/mp4"></video></body></html>`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, `src="/video/clip.mp4"`) {
		t.Error("expected <source> src fingerprinted")
	}
	hash := assetContentHash([]byte("mp4data"))
	if !strings.Contains(got, hash) {
		t.Errorf("expected hash %q in output, got: %s", hash, got)
	}
	if !strings.Contains(got, `type="video/mp4"`) {
		t.Errorf("expected unrelated source attributes preserved, got: %s", got)
	}
	if len(toCopy) != 1 {
		t.Errorf("expected 1 toCopy entry, got %d: %v", len(toCopy), toCopy)
	}
}

func TestFingerprintLocalAssets_VideoWithNoSrcAttributeLeftToSourceChildren(t *testing.T) {
	// A <video> with no src attribute (relying entirely on <source> children)
	// must not be matched by videoTagRE — mirrors imgTagRE's behavior for an
	// <img> with no src.
	dir := newFingerprintDir(t, map[string]string{"video/clip.webm": "webmdata"})
	html := `<html><body><video poster="/video/missing-poster.jpg"><source src="/video/clip.webm" type="video/webm"></video></body></html>`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// poster still fingerprinted (missing asset: left as-is) and source still fingerprinted.
	if !strings.Contains(got, `poster="/video/missing-poster.jpg"`) {
		t.Error("expected missing poster asset left unchanged")
	}
	hash := assetContentHash([]byte("webmdata"))
	if !strings.Contains(got, hash) {
		t.Errorf("expected source hash %q in output, got: %s", hash, got)
	}
	if len(toCopy) != 1 {
		t.Errorf("expected 1 toCopy entry (source only; poster asset missing), got %d: %v", len(toCopy), toCopy)
	}
}

func TestFingerprintLocalAssets_FingerprintsIconHref(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{"favicon.ico": "ico"})
	html := `<html><head><link rel="icon" href="/favicon.ico"></head></html>`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, `href="/favicon.ico"`) {
		t.Error("expected icon href fingerprinted")
	}
	if len(toCopy) != 1 {
		t.Errorf("expected 1 toCopy entry, got %d", len(toCopy))
	}
}

func TestFingerprintLocalAssets_FingerprintsManifestHref(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{"manifest.json": `{"name":"app"}`})
	html := `<html><head><link rel="manifest" href="/manifest.json"></head></html>`
	got, _, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, `href="/manifest.json"`) {
		t.Error("expected manifest href fingerprinted")
	}
}

func TestFingerprintLocalAssets_FingerprintsPreloadHref(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{"fonts/inter.woff2": "woff2data"})
	html := `<link rel="preload" href="/fonts/inter.woff2" as="font" crossorigin>`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, `href="/fonts/inter.woff2"`) {
		t.Error("expected preload href fingerprinted")
	}
	if len(toCopy) != 1 {
		t.Errorf("expected 1 toCopy entry, got %d", len(toCopy))
	}
}

func TestFingerprintLocalAssets_FingerprintsCSSURLInStyleBlock(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{"fonts/inter.woff2": "fontbytes"})
	html := `<html><head><style>@font-face{src:url("/fonts/inter.woff2")}</style></head></html>`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, `"/fonts/inter.woff2"`) {
		t.Error("expected url() inside <style> fingerprinted")
	}
	if len(toCopy) != 1 {
		t.Errorf("expected 1 toCopy entry, got %d", len(toCopy))
	}
	hash := assetContentHash([]byte("fontbytes"))
	if !strings.Contains(got, hash) {
		t.Errorf("expected hash %q in style block, got: %s", hash, got)
	}
}

func TestFingerprintLocalAssets_MissingAssetLeftAsIs(t *testing.T) {
	dir := t.TempDir()
	html := `<img src="/images/ghost.png">`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, `src="/images/ghost.png"`) {
		t.Error("expected missing asset left unchanged")
	}
	if len(toCopy) != 0 {
		t.Errorf("expected empty toCopy for missing asset, got %v", toCopy)
	}
}

func TestFingerprintLocalAssets_ToCopyMapsHashedToOriginal(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{"css/main.css": "body{}"})
	// Reference via a <style>-less path — use script src to exercise toCopy.
	html := `<script src="/css/main.css"></script>`
	_, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(toCopy) != 1 {
		t.Fatalf("expected 1 toCopy entry, got %d", len(toCopy))
	}
	for hashed, original := range toCopy {
		if original != "css/main.css" {
			t.Errorf("expected original=css/main.css, got %q", original)
		}
		hash := assetContentHash([]byte("body{}"))
		if !strings.Contains(hashed, hash) {
			t.Errorf("expected hash %q in hashed path %q", hash, hashed)
		}
	}
}

func TestFingerprintLocalAssets_RootRelativePreservesLeadingSlash(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{"images/logo.png": "p"})
	html := `<img src="/images/logo.png">`
	got, _, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Fingerprinted path must still start with /.
	if !strings.Contains(got, `src="/images/logo.`) {
		t.Errorf("expected root-relative fingerprinted path, got: %s", got)
	}
}

func TestFingerprintLocalAssets_BasePathPrependedToAbsoluteRefs(t *testing.T) {
	// Deployments served under a path prefix (e.g. petlook.app/en) must have
	// their root-absolute asset refs rewritten to include the prefix, otherwise
	// the browser requests them at the wrong path and they 404 (silently for
	// fonts, which then fall back to a system font).
	dir := newFingerprintDir(t, map[string]string{"fonts/inter.woff2": "fontbytes"})
	html := `<html><head><style>@font-face{src:url("/fonts/inter.woff2")}</style></head>` +
		`<body><img src="/fonts/inter.woff2"></body></html>`
	got, toCopy, err := fingerprintLocalAssets(html, dir, "/en")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	hash := assetContentHash([]byte("fontbytes"))
	// Both the <style> url() and the <img src> must be prefixed with /en/.
	wantSubstr := "/en/fonts/inter." + hash + ".woff2"
	if !strings.Contains(got, wantSubstr) {
		t.Errorf("expected %q in output, got: %s", wantSubstr, got)
	}
	// The toCopy map keys are the on-disk paths (unprefixed) so the packer
	// copies fonts/inter.HASH.woff2 — base_path is a URL concept, not a fs path.
	if len(toCopy) != 1 {
		t.Fatalf("expected 1 toCopy entry, got %d: %v", len(toCopy), toCopy)
	}
	for hashed := range toCopy {
		if strings.HasPrefix(hashed, "en/") || strings.HasPrefix(hashed, "/en/") {
			t.Errorf("toCopy key must not include base_path; got %q", hashed)
		}
	}
}

func TestFingerprintLocalAssets_BasePathWithTrailingSlashNormalized(t *testing.T) {
	// Defensive: site_data["base_path"] is "/en" by convention but the
	// rewriter must tolerate a trailing slash without double-slashing the URL.
	dir := newFingerprintDir(t, map[string]string{"images/logo.png": "p"})
	html := `<img src="/images/logo.png">`
	got, _, err := fingerprintLocalAssets(html, dir, "/en/")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, "/en//images/") {
		t.Errorf("expected trailing slash on base_path to be normalized, got: %s", got)
	}
	if !strings.Contains(got, `src="/en/images/logo.`) {
		t.Errorf("expected /en/images/logo.<hash>.png, got: %s", got)
	}
}

func TestFingerprintLocalAssets_EmptyBasePathBehavesAsRoot(t *testing.T) {
	// Empty base_path means root deployment; absolute refs stay /X (no prefix).
	dir := newFingerprintDir(t, map[string]string{"images/logo.png": "p"})
	html := `<img src="/images/logo.png">`
	got, _, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, `src="/images/logo.`) {
		t.Errorf("expected root-absolute fingerprinted path, got: %s", got)
	}
	// Must not have any double-slash artifact.
	if strings.Contains(got, "//images/") {
		t.Errorf("empty base_path must not produce //, got: %s", got)
	}
}

// ── readAsset security ────────────────────────────────────────────────────────

func TestReadAsset_PathTraversalRejected(t *testing.T) {
	dir := t.TempDir()
	// Create a file outside the asset root.
	secretPath := filepath.Join(filepath.Dir(dir), "secret.txt")
	if err := os.WriteFile(secretPath, []byte("secret"), 0o644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	_, _, err := readAsset(dir, "../secret.txt")
	if err == nil {
		t.Fatal("expected error for path traversal, got nil")
	}
}

func TestReadAsset_AbsoluteLeadingSlashNormalized(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{"css/main.css": "body{}"})
	data, cleanRef, err := readAsset(dir, "/css/main.css")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(data) != "body{}" {
		t.Errorf("expected file content, got %q", data)
	}
	if cleanRef != "css/main.css" {
		t.Errorf("expected clean ref without leading slash, got %q", cleanRef)
	}
}

// ── fingerprintManifestIcons ──────────────────────────────────────────────────

func TestFingerprintManifestIcons_RewritesIconSrc(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{"images/logo-256.png": "pngdata"})
	manifest := []byte(`{"name":"App","icons":[{"src":"/images/logo-256.png","sizes":"256x256","type":"image/png"}]}`)
	toCopy := make(map[string]string)

	got, err := fingerprintManifestIcons(manifest, dir, "", "site.webmanifest", toCopy, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(string(got), `"src":"/images/logo-256.png"`) {
		t.Errorf("expected icon src fingerprinted, got: %s", got)
	}
	hash := assetContentHash([]byte("pngdata"))
	if !strings.Contains(string(got), hash) {
		t.Errorf("expected hash %q in rewritten manifest, got: %s", hash, got)
	}
	if len(toCopy) != 1 {
		t.Fatalf("expected 1 toCopy entry, got %d: %v", len(toCopy), toCopy)
	}
	for hashed, orig := range toCopy {
		if orig != "images/logo-256.png" {
			t.Errorf("expected original=images/logo-256.png, got %q", orig)
		}
		if !strings.Contains(hashed, hash) {
			t.Errorf("expected hash %q in hashed path %q", hash, hashed)
		}
	}
}

func TestFingerprintManifestIcons_MultipleIconsAllRewritten(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{
		"images/logo-192.png": "small",
		"images/logo-512.png": "large",
	})
	manifest := []byte(`{"icons":[
		{"src":"/images/logo-192.png","sizes":"192x192"},
		{"src":"/images/logo-512.png","sizes":"512x512"}
	]}`)
	toCopy := make(map[string]string)

	got, err := fingerprintManifestIcons(manifest, dir, "", "site.webmanifest", toCopy, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(toCopy) != 2 {
		t.Fatalf("expected 2 toCopy entries, got %d: %v", len(toCopy), toCopy)
	}
	for _, want := range []string{assetContentHash([]byte("small")), assetContentHash([]byte("large"))} {
		if !strings.Contains(string(got), want) {
			t.Errorf("expected hash %q in output, got: %s", want, got)
		}
	}
}

func TestFingerprintManifestIcons_NoIconsKeyLeftByteForByteUnchanged(t *testing.T) {
	dir := t.TempDir()
	manifest := []byte(`{"name":"Example"}`)
	toCopy := make(map[string]string)

	got, err := fingerprintManifestIcons(manifest, dir, "", "site.webmanifest", toCopy, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(got) != string(manifest) {
		t.Errorf("expected byte-for-byte unchanged output for a manifest with no icons key, got: %s", got)
	}
	if len(toCopy) != 0 {
		t.Errorf("expected empty toCopy, got %v", toCopy)
	}
}

func TestFingerprintManifestIcons_EmptyIconsArrayIsNoop(t *testing.T) {
	dir := t.TempDir()
	manifest := []byte(`{"name":"Example","icons":[]}`)
	toCopy := make(map[string]string)

	got, err := fingerprintManifestIcons(manifest, dir, "", "site.webmanifest", toCopy, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(got) != string(manifest) {
		t.Errorf("expected unchanged output for an empty icons array, got: %s", got)
	}
}

func TestFingerprintManifestIcons_NonArrayIconsIsNoop(t *testing.T) {
	dir := t.TempDir()
	manifest := []byte(`{"name":"Example","icons":"not-an-array"}`)
	toCopy := make(map[string]string)

	got, err := fingerprintManifestIcons(manifest, dir, "", "site.webmanifest", toCopy, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(got) != string(manifest) {
		t.Errorf("expected unchanged output for malformed icons field, got: %s", got)
	}
}

func TestFingerprintManifestIcons_InvalidJSONLeftUnchanged(t *testing.T) {
	dir := t.TempDir()
	manifest := []byte(`{not valid json`)
	toCopy := make(map[string]string)

	got, err := fingerprintManifestIcons(manifest, dir, "", "site.webmanifest", toCopy, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(got) != string(manifest) {
		t.Errorf("expected invalid JSON left unchanged, got: %s", got)
	}
}

func TestFingerprintManifestIcons_EmptyManifestLeftUnchanged(t *testing.T) {
	dir := t.TempDir()
	toCopy := make(map[string]string)

	got, err := fingerprintManifestIcons([]byte{}, dir, "", "site.webmanifest", toCopy, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected empty manifest to stay empty, got: %s", got)
	}
}

func TestFingerprintManifestIcons_IconMissingSrcFieldSkipped(t *testing.T) {
	dir := t.TempDir()
	manifest := []byte(`{"icons":[{"sizes":"192x192"}]}`)
	toCopy := make(map[string]string)

	got, err := fingerprintManifestIcons(manifest, dir, "", "site.webmanifest", toCopy, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(got) != string(manifest) {
		t.Errorf("expected manifest unchanged when no icon has a src, got: %s", got)
	}
	if len(toCopy) != 0 {
		t.Errorf("expected empty toCopy, got %v", toCopy)
	}
}

func TestFingerprintManifestIcons_MissingAssetLeftAsIs(t *testing.T) {
	dir := t.TempDir()
	manifest := []byte(`{"icons":[{"src":"/images/ghost.png"}]}`)
	toCopy := make(map[string]string)

	got, err := fingerprintManifestIcons(manifest, dir, "", "site.webmanifest", toCopy, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(string(got), `/images/ghost.png`) {
		t.Errorf("expected missing icon asset left unchanged, got: %s", got)
	}
	if len(toCopy) != 0 {
		t.Errorf("expected empty toCopy for missing asset, got %v", toCopy)
	}
}

func TestFingerprintManifestIcons_MissingAssetLogsWarning(t *testing.T) {
	dir := t.TempDir()
	manifest := []byte(`{"icons":[{"src":"/images/ghost.png"}]}`)
	toCopy := make(map[string]string)
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	if _, err := fingerprintManifestIcons(manifest, dir, "", "site.webmanifest", toCopy, logger); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	logged := logBuf.String()
	if !strings.Contains(logged, "site.webmanifest") || !strings.Contains(logged, "/images/ghost.png") {
		t.Errorf("expected a warning naming the manifest and the unresolved src, got: %s", logged)
	}
}

func TestFingerprintManifestIcons_ExternalAndDataURISrcNoWarning(t *testing.T) {
	dir := t.TempDir()
	manifest := []byte(`{"icons":[
		{"src":"https://cdn.example.com/icon.png"},
		{"src":"data:image/png;base64,abc"}
	]}`)
	toCopy := make(map[string]string)
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	if _, err := fingerprintManifestIcons(manifest, dir, "", "site.webmanifest", toCopy, logger); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if logBuf.Len() != 0 {
		t.Errorf("expected no warning for external/data-URI icon srcs, got: %s", logBuf.String())
	}
}

func TestFingerprintManifestIcons_BasePathPrependedToAbsoluteSrc(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{"images/logo.png": "p"})
	manifest := []byte(`{"icons":[{"src":"/images/logo.png"}]}`)
	toCopy := make(map[string]string)

	got, err := fingerprintManifestIcons(manifest, dir, "/en", "site.webmanifest", toCopy, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	hash := assetContentHash([]byte("p"))
	wantSubstr := "/en/images/logo." + hash + ".png"
	if !strings.Contains(string(got), wantSubstr) {
		t.Errorf("expected %q in output, got: %s", wantSubstr, got)
	}
	// toCopy keys are on-disk paths (unprefixed), matching fingerprintLocalAssets.
	for hashed := range toCopy {
		if strings.HasPrefix(hashed, "en/") || strings.HasPrefix(hashed, "/en/") {
			t.Errorf("toCopy key must not include base_path; got %q", hashed)
		}
	}
}

func TestFingerprintManifestIcons_SameIconTwiceHashedOnce(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{"images/logo.png": "p"})
	manifest := []byte(`{"icons":[{"src":"/images/logo.png","sizes":"192x192"},{"src":"/images/logo.png","sizes":"512x512"}]}`)
	toCopy := make(map[string]string)

	if _, err := fingerprintManifestIcons(manifest, dir, "", "site.webmanifest", toCopy, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(toCopy) != 1 {
		t.Errorf("expected 1 deduplicated toCopy entry, got %d: %v", len(toCopy), toCopy)
	}
}

// ── detectMimeType ────────────────────────────────────────────────────────────

func TestDetectMimeType(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"file.css", "text/css"},
		{"file.js", "application/javascript"},
		{"file.svg", "image/svg+xml"},
		{"file.png", "image/png"},
		{"file.jpg", "image/jpeg"},
		{"file.jpeg", "image/jpeg"},
		{"file.woff", "font/woff"},
		{"file.woff2", "font/woff2"},
		{"file.ttf", "font/ttf"},
		{"file.ico", "image/x-icon"},
	}
	for _, tc := range cases {
		got := detectMimeType(tc.path, nil)
		if got != tc.want {
			t.Errorf("detectMimeType(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestDetectMimeType_UnknownExtensionSniffs(t *testing.T) {
	// Unknown extension falls back to http.DetectContentType.
	got := detectMimeType("file.bin", []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}) // PNG magic bytes
	if !strings.HasPrefix(got, "image/") {
		t.Errorf("expected image/ MIME for PNG bytes, got %q", got)
	}
}

// ── writeHashedAssets ─────────────────────────────────────────────────────────

func TestWriteHashedAssets_WritesCorrectContent(t *testing.T) {
	srcDir := newFingerprintDir(t, map[string]string{"css/main.css": "body{color:red}"})
	dstDir := t.TempDir()
	hash := assetContentHash([]byte("body{color:red}"))
	hashedRel := fmt.Sprintf("css/main.%s.css", hash)
	toCopy := map[string]string{hashedRel: "css/main.css"}
	if err := writeHashedAssets(dstDir, srcDir, toCopy); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	written, err := os.ReadFile(filepath.Join(dstDir, filepath.FromSlash(hashedRel)))
	if err != nil {
		t.Fatalf("reading written file: %v", err)
	}
	if string(written) != "body{color:red}" {
		t.Errorf("expected original content in hashed file, got %q", written)
	}
}

// ── deferred body stylesheets (the 404 bug) ──────────────────────────────────

// TestFingerprintLocalAssets_FingerprintsStylesheetHref covers the documented
// "move a stylesheet <link> into <body> to defer it" convention. The deferred
// link stays external, so its href names a file — and only fingerprinted
// copies are written to the output (copyStaticAssets deliberately does not
// copy css/ wholesale), which meant the deferred path shipped a 404 with a
// green build.
func TestFingerprintLocalAssets_FingerprintsStylesheetHref(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{
		"css/widget.css": ".widget{color:red}",
	})
	html := `<html><body>` +
		`<link rel="stylesheet" href="/css/widget.css" media="print" onload="this.media='all'">` +
		`</body></html>`

	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if strings.Contains(got, `href="/css/widget.css"`) {
		t.Error("deferred stylesheet href was left un-fingerprinted — it will 404 in production")
	}
	want := assetContentHash([]byte(".widget{color:red}"))
	if !strings.Contains(got, want) {
		t.Errorf("expected content hash %q in the rewritten href, got: %s", want, got)
	}
	if len(toCopy) == 0 {
		t.Fatal("stylesheet was not registered for copying — the file would never be written to dist")
	}
	// The media/onload attributes are what make the deferred pattern work;
	// rewriting the href must not disturb them.
	if !strings.Contains(got, `media="print"`) || !strings.Contains(got, `onload="this.media='all'"`) {
		t.Errorf("deferred-loading attributes lost during fingerprinting: %s", got)
	}
}

// TestFingerprintLocalAssets_FingerprintsNoscriptStylesheetTwin guards the
// other half of the deferred pattern: deferLocalStylesheets emits a <noscript>
// copy of the original tag, and a dead href there breaks exactly the
// JS-disabled visitors the fallback exists for.
func TestFingerprintLocalAssets_FingerprintsNoscriptStylesheetTwin(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{
		"css/widget.css": ".widget{color:red}",
	})
	html := `<html><body>` +
		`<link rel="stylesheet" href="/css/widget.css" media="print" onload="this.media='all'">` +
		"\n<noscript>" + `<link rel="stylesheet" href="/css/widget.css">` + `</noscript>` +
		`</body></html>`

	got, _, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if strings.Contains(got, `href="/css/widget.css"`) {
		t.Errorf("an un-fingerprinted stylesheet href survived (noscript twin): %s", got)
	}
	hash := assetContentHash([]byte(".widget{color:red}"))
	if n := strings.Count(got, hash); n != 2 {
		t.Errorf("expected both the deferred link and its noscript twin rewritten (2 hashed hrefs), got %d: %s", n, got)
	}
}

// TestFingerprintLocalAssets_StylesheetHrefRespectsBasePath checks the
// language-prefix case: a root-absolute href must gain the base path, the same
// way every other root-absolute asset reference does.
func TestFingerprintLocalAssets_StylesheetHrefRespectsBasePath(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{
		"css/widget.css": ".widget{color:red}",
	})
	html := `<html><body><link rel="stylesheet" href="/css/widget.css" media="print"></body></html>`

	got, _, err := fingerprintLocalAssets(html, dir, "/en")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, `href="/en/css/widget.`) {
		t.Errorf("expected the base path prepended to the rewritten stylesheet href, got: %s", got)
	}
}

// TestFingerprintLocalAssets_LeavesExternalStylesheetAlone keeps CDN
// stylesheets (e.g. a Google Fonts href) untouched.
func TestFingerprintLocalAssets_LeavesExternalStylesheetAlone(t *testing.T) {
	dir := newFingerprintDir(t, map[string]string{})
	html := `<html><head><link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Inter"></head></html>`

	got, toCopy, err := fingerprintLocalAssets(html, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, `href="https://fonts.googleapis.com/css2?family=Inter"`) {
		t.Errorf("external stylesheet href must be left unchanged, got: %s", got)
	}
	if len(toCopy) != 0 {
		t.Errorf("external stylesheet must not be registered for copying, got %v", toCopy)
	}
}
