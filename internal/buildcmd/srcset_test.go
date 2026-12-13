package buildcmd

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// testJPEG returns an encoded JPEG of the given pixel dimensions. Real
// (non-trivial) pixel content is used rather than a solid fill because a
// uniformly-colored image compresses to near-zero bytes under some
// encoders, which is not representative of what this feature actually
// processes.
func testJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 100, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encoding test JPEG: %v", err)
	}
	return buf.Bytes()
}

// requireCwebp skips the test when the cwebp CLI is not on PATH. The feature
// this test exercises REQUIRES cwebp in production (see checkAvailable and
// .claude/reference/automatic-page-transforms.md); skipping here only means
// this specific CI runner doesn't have the "webp" system package installed,
// not that the behavior is untested in every environment.
func requireCwebp(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("cwebp"); err != nil {
		t.Skip("cwebp not found on PATH; skipping real-encoder srcset test (install the \"webp\" system package to run it)")
	}
}

func newTestSrcsetGenerator(outDir string) *srcsetGenerator {
	return &srcsetGenerator{
		cwebpBin: "cwebp",
		widths:   []int{480, 960},
		quality:  80,
		sizes:    "100vw",
		outDir:   outDir,
		cache:    make(map[string]string),
	}
}

// ─────────────────────────────────────────── generateResponsiveSrcset: skip paths (no cwebp needed) ──

func TestGenerateResponsiveSrcset_NoOpWhenDisabled(t *testing.T) {
	dir := t.TempDir()
	mustWriteBytes(t, filepath.Join(dir, "images", "hero.jpg"), testJPEG(t, 1600, 1000))
	doc := `<html><body><img src="/images/hero.jpg" alt="hero"></body></html>`

	got, err := generateResponsiveSrcset(doc, nil, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != doc {
		t.Fatalf("expected no change when sg is nil, got:\n%s", got)
	}
}

func TestGenerateResponsiveSrcset_SkipsExternalRef(t *testing.T) {
	dir := t.TempDir()
	sg := newTestSrcsetGenerator(t.TempDir())
	doc := `<html><body><img src="https://cdn.example.com/hero.jpg" alt="hero"></body></html>`

	got, err := generateResponsiveSrcset(doc, sg, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != doc {
		t.Fatalf("expected external ref untouched, got:\n%s", got)
	}
}

func TestGenerateResponsiveSrcset_SkipsDataURI(t *testing.T) {
	dir := t.TempDir()
	sg := newTestSrcsetGenerator(t.TempDir())
	// Simulates an LQIP-processed image: src is already a placeholder data URI.
	doc := `<html><body><img class="lqip-pending" src="data:image/jpeg;base64,abc=" data-src="/images/hero.jpg"></body></html>`

	got, err := generateResponsiveSrcset(doc, sg, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != doc {
		t.Fatalf("expected LQIP-processed image untouched, got:\n%s", got)
	}
}

func TestGenerateResponsiveSrcset_SkipsSVG(t *testing.T) {
	dir := t.TempDir()
	sg := newTestSrcsetGenerator(t.TempDir())
	doc := `<html><body><img src="/images/icon.svg" alt="icon"></body></html>`

	got, err := generateResponsiveSrcset(doc, sg, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != doc {
		t.Fatalf("expected SVG untouched, got:\n%s", got)
	}
}

func TestGenerateResponsiveSrcset_SkipsExistingSrcset(t *testing.T) {
	dir := t.TempDir()
	mustWriteBytes(t, filepath.Join(dir, "images", "hero.jpg"), testJPEG(t, 1600, 1000))
	sg := newTestSrcsetGenerator(t.TempDir())
	doc := `<html><body><img src="/images/hero.jpg" srcset="/images/hero-480.jpg 480w" alt="hero"></body></html>`

	got, err := generateResponsiveSrcset(doc, sg, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != doc {
		t.Fatalf("expected an authored srcset to be left alone, got:\n%s", got)
	}
}

func TestGenerateResponsiveSrcset_SkipsMissingAsset(t *testing.T) {
	dir := t.TempDir()
	sg := newTestSrcsetGenerator(t.TempDir())
	doc := `<html><body><img src="/images/does-not-exist.jpg" alt="x"></body></html>`

	got, err := generateResponsiveSrcset(doc, sg, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != doc {
		t.Fatalf("expected missing asset untouched (left for fingerprinting to leave as-is), got:\n%s", got)
	}
}

func TestGenerateResponsiveSrcset_SkipsImageNarrowerThanSecondRung(t *testing.T) {
	dir := t.TempDir()
	// 300px wide: narrower than both configured rungs (480, 960), so only the
	// image's own width would survive as a candidate — fewer than two
	// candidates is not a responsive image.
	mustWriteBytes(t, filepath.Join(dir, "images", "icon.jpg"), testJPEG(t, 300, 200))
	sg := newTestSrcsetGenerator(t.TempDir())
	doc := `<html><body><img src="/images/icon.jpg" alt="icon"></body></html>`

	got, err := generateResponsiveSrcset(doc, sg, dir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != doc {
		t.Fatalf("expected narrow image untouched, got:\n%s", got)
	}
}

// ─────────────────────────────────────────────────────── pure helper functions (no cwebp needed) ──

func TestCandidateWidths(t *testing.T) {
	sg := &srcsetGenerator{widths: []int{480, 960}}
	tests := []struct {
		name      string
		origWidth int
		want      []int
	}{
		{"wider than every rung", 1600, []int{480, 960, 1600}},
		{"between the two rungs", 700, []int{480, 700}},
		{"narrower than both rungs", 300, []int{300}},
		{"exactly matches a configured rung", 960, []int{480, 960}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := sg.candidateWidths(tc.origWidth)
			if !intSlicesEqual(got, tc.want) {
				t.Errorf("candidateWidths(%d) = %v, want %v", tc.origWidth, got, tc.want)
			}
		})
	}
}

func intSlicesEqual(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSrcsetCandidateRelPath(t *testing.T) {
	tests := []struct {
		cleanRef string
		width    int
		want     string
	}{
		{"images/portrait.jpg", 480, "images/portrait-480w.webp"},
		{"images/sub/dir/hero.png", 1600, "images/sub/dir/hero-1600w.webp"},
		{"logo.jpeg", 960, "logo-960w.webp"},
	}
	for _, tc := range tests {
		if got := srcsetCandidateRelPath(tc.cleanRef, tc.width); got != tc.want {
			t.Errorf("srcsetCandidateRelPath(%q, %d) = %q, want %q", tc.cleanRef, tc.width, got, tc.want)
		}
	}
}

func TestFormatSrcsetCandidates(t *testing.T) {
	tests := []struct {
		name         string
		srcsetVal    string
		basePath     string
		rootAbsolute bool
		want         string
	}{
		{
			name:         "root-absolute src with a base path prepends it to every candidate",
			srcsetVal:    "images/a.webp 480w, images/b.webp 960w",
			basePath:     "/en",
			rootAbsolute: true,
			want:         "/en/images/a.webp 480w, /en/images/b.webp 960w",
		},
		{
			name:         "relative src is left untouched regardless of base path",
			srcsetVal:    "images/a.webp 480w",
			basePath:     "/en",
			rootAbsolute: false,
			want:         "images/a.webp 480w",
		},
		{
			name:         "root-absolute src with no base path is left untouched",
			srcsetVal:    "images/a.webp 480w",
			basePath:     "",
			rootAbsolute: true,
			want:         "images/a.webp 480w",
		},
		{
			name:         "trailing slash on base path is normalised",
			srcsetVal:    "images/a.webp 480w",
			basePath:     "/en/",
			rootAbsolute: true,
			want:         "/en/images/a.webp 480w",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := formatSrcsetCandidates(tc.srcsetVal, tc.basePath, tc.rootAbsolute)
			if got != tc.want {
				t.Errorf("formatSrcsetCandidates(%q, %q, %v) = %q, want %q", tc.srcsetVal, tc.basePath, tc.rootAbsolute, got, tc.want)
			}
		})
	}
}

// ───────────────────────────────────────────────────────────── newSrcsetGenerator / checkAvailable ──

func TestNewSrcsetGenerator_NilWhenFlagDisabled(t *testing.T) {
	opts := buildOptions{generateSrcset: false}
	if got := newSrcsetGenerator(opts); got != nil {
		t.Errorf("expected nil generator when generateSrcset is false, got %+v", got)
	}
}

func TestNewSrcsetGenerator_PopulatedWhenFlagEnabled(t *testing.T) {
	opts := buildOptions{
		generateSrcset: true,
		cwebpBin:       "cwebp",
		srcsetWidths:   []int{480, 960},
		srcsetQuality:  80,
		srcsetSizes:    "100vw",
		outDir:         "dist",
	}
	sg := newSrcsetGenerator(opts)
	if sg == nil {
		t.Fatal("expected non-nil generator when generateSrcset is true")
	}
	if sg.cwebpBin != "cwebp" || sg.quality != 80 || sg.sizes != "100vw" || sg.outDir != "dist" {
		t.Errorf("generator fields not copied from opts correctly: %+v", sg)
	}
	if sg.cache == nil {
		t.Error("expected a non-nil cache map")
	}
}

func TestSrcsetGenerator_CheckAvailable_MissingBinaryReturnsClearError(t *testing.T) {
	sg := &srcsetGenerator{cwebpBin: "this-binary-definitely-does-not-exist-12345"}
	err := sg.checkAvailable()
	if err == nil {
		t.Fatal("expected an error for a missing cwebp binary")
	}
	if !strings.Contains(err.Error(), "this-binary-definitely-does-not-exist-12345") {
		t.Errorf("expected error to name the binary it looked for, got: %v", err)
	}
	if !strings.Contains(err.Error(), "webp") {
		t.Errorf("expected error to mention the \"webp\" package install hint, got: %v", err)
	}
}

func TestSrcsetGenerator_CheckAvailable_FoundBinarySucceeds(t *testing.T) {
	requireCwebp(t)
	sg := &srcsetGenerator{cwebpBin: "cwebp"}
	if err := sg.checkAvailable(); err != nil {
		t.Errorf("expected cwebp on PATH to resolve cleanly, got: %v", err)
	}
}

// ──────────────────────────────────────────────────────────────── real-encoder integration tests ──

func TestGenerateResponsiveSrcset_GeneratesExpectedCandidatesAndWritesFiles(t *testing.T) {
	requireCwebp(t)

	assetsDir := t.TempDir()
	outDir := t.TempDir()
	mustWriteBytes(t, filepath.Join(assetsDir, "images", "hero.jpg"), testJPEG(t, 1600, 1000))

	sg := newTestSrcsetGenerator(outDir)
	doc := `<html><body><img src="/images/hero.jpg" alt="hero"></body></html>`

	got, err := generateResponsiveSrcset(doc, sg, assetsDir, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	srcsetAttr := getTagAttr(got, "srcset")
	if srcsetAttr == "" {
		t.Fatalf("expected a srcset attribute to be added, got:\n%s", got)
	}
	for _, descriptor := range []string{"480w", "960w", "1600w"} {
		if !strings.Contains(srcsetAttr, descriptor) {
			t.Errorf("expected srcset to contain %q, got %q", descriptor, srcsetAttr)
		}
	}
	if !strings.Contains(got, `sizes="100vw"`) {
		t.Errorf("expected a default sizes=\"100vw\" attribute, got:\n%s", got)
	}
	// The original src must be left exactly as-is: fingerprintLocalAssets (a
	// later step in the real pipeline) is what rewrites it, and a browser
	// that doesn't support srcset falls back to it.
	if !strings.Contains(got, `src="/images/hero.jpg"`) {
		t.Errorf("expected original src attribute untouched, got:\n%s", got)
	}

	// Every candidate path in the srcset must name a real file actually
	// written under outDir, with real WebP content — reproducing the exact
	// "candidate files never copied into dist/" bug this feature exists to
	// fix (see src/templates/partials/img.gohtml's comment in any consuming
	// site) would mean this assertion fails.
	for _, candidate := range strings.Split(srcsetAttr, ", ") {
		fields := strings.Fields(candidate)
		if len(fields) != 2 {
			t.Fatalf("malformed srcset candidate %q", candidate)
		}
		relPath := strings.TrimPrefix(fields[0], "/")
		data, err := os.ReadFile(filepath.Join(outDir, relPath))
		if err != nil {
			t.Fatalf("candidate %q was not written to outDir: %v", relPath, err)
		}
		if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
			t.Errorf("candidate %q does not look like a WebP file", relPath)
		}
		if !strings.Contains(relPath, "-"+fields[1][:len(fields[1])-1]+"w.") {
			t.Errorf("candidate path %q does not encode its own width descriptor %q", relPath, fields[1])
		}
	}
}

func TestGenerateResponsiveSrcset_PrependsBasePathForRootAbsoluteSrc(t *testing.T) {
	requireCwebp(t)

	assetsDir := t.TempDir()
	outDir := t.TempDir()
	mustWriteBytes(t, filepath.Join(assetsDir, "images", "hero.jpg"), testJPEG(t, 1600, 1000))

	sg := newTestSrcsetGenerator(outDir)
	doc := `<html><body><img src="/images/hero.jpg" alt="hero"></body></html>`

	got, err := generateResponsiveSrcset(doc, sg, assetsDir, "/en")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	srcsetAttr := getTagAttr(got, "srcset")
	for _, candidate := range strings.Split(srcsetAttr, ", ") {
		if !strings.HasPrefix(candidate, "/en/images/") {
			t.Errorf("expected every candidate to carry the /en base path, got %q", candidate)
		}
	}
}

func TestGenerateResponsiveSrcset_DedupesTheSameImageAcrossCalls(t *testing.T) {
	requireCwebp(t)

	assetsDir := t.TempDir()
	outDir := t.TempDir()
	mustWriteBytes(t, filepath.Join(assetsDir, "images", "shared-logo.jpg"), testJPEG(t, 1600, 1000))

	sg := newTestSrcsetGenerator(outDir)
	doc := `<html><body><img src="/images/shared-logo.jpg" alt="logo"></body></html>`

	first, err := generateResponsiveSrcset(doc, sg, assetsDir, "")
	if err != nil {
		t.Fatalf("first call: unexpected error: %v", err)
	}
	firstSrcset := getTagAttr(first, "srcset")
	if firstSrcset == "" {
		t.Fatal("expected a srcset after the first call")
	}

	// Delete every generated file. If the second call were to regenerate
	// (i.e. the cache were not consulted), it would recreate them; if it
	// instead serves the cached hashed paths without touching disk again,
	// the files stay missing.
	for _, candidate := range strings.Split(firstSrcset, ", ") {
		relPath := strings.TrimPrefix(strings.Fields(candidate)[0], "/")
		if err := os.Remove(filepath.Join(outDir, relPath)); err != nil {
			t.Fatalf("removing generated file for test setup: %v", err)
		}
	}

	second, err := generateResponsiveSrcset(doc, sg, assetsDir, "")
	if err != nil {
		t.Fatalf("second call: unexpected error: %v", err)
	}
	secondSrcset := getTagAttr(second, "srcset")
	if secondSrcset != firstSrcset {
		t.Errorf("expected identical srcset on a cache hit\nfirst:  %q\nsecond: %q", firstSrcset, secondSrcset)
	}
	for _, candidate := range strings.Split(secondSrcset, ", ") {
		relPath := strings.TrimPrefix(strings.Fields(candidate)[0], "/")
		if _, err := os.Stat(filepath.Join(outDir, relPath)); err == nil {
			t.Errorf("candidate %q was rewritten to disk — dedup cache was not used", relPath)
		}
	}
}
