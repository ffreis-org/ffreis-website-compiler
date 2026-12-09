package buildcmd

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ── test image helpers ────────────────────────────────────────────────────────

func makePNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x * 10), G: uint8(y * 10), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encoding test PNG: %v", err)
	}
	return buf.Bytes()
}

func makeJPEGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("encoding test JPEG: %v", err)
	}
	return buf.Bytes()
}

func writePNG(t *testing.T, dir, relPath string, w, h int) string {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(full, makePNGBytes(t, w, h), 0o644); err != nil {
		t.Fatalf("write PNG: %v", err)
	}
	return full
}

// ── generateLQIP ──────────────────────────────────────────────────────────────

func TestGenerateLQIP_ProducesJPEGDataURI(t *testing.T) {
	data := makePNGBytes(t, 200, 100)
	uri, err := generateLQIP(data, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasPrefix(uri, "data:image/jpeg;base64,") {
		t.Fatalf("expected JPEG data URI, got prefix: %q", clampLen(uri, 50))
	}
}

func TestGenerateLQIP_ProducesSmallOutput(t *testing.T) {
	// A 800×600 PNG should produce a small LQIP (< 1 KB).
	data := makePNGBytes(t, 800, 600)
	uri, err := generateLQIP(data, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// base64 of a 20px wide quality-20 JPEG should be comfortably under 1 KB
	if len(uri) > 1024 {
		t.Errorf("expected LQIP data URI < 1024 bytes, got %d", len(uri))
	}
}

func TestGenerateLQIP_AcceptsJPEG(t *testing.T) {
	data := makeJPEGBytes(t, 100, 100)
	uri, err := generateLQIP(data, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error for JPEG: %v", err)
	}
	if !strings.HasPrefix(uri, "data:image/jpeg;base64,") {
		t.Fatalf("expected JPEG data URI for JPEG input, got: %q", clampLen(uri, 50))
	}
}

func TestGenerateLQIP_FailsOnGarbage(t *testing.T) {
	_, err := generateLQIP([]byte("not an image"), defaultLQIPOptions())
	if err == nil {
		t.Fatal("expected error for non-image data, got nil")
	}
}

func TestGenerateLQIP_FailsOnEmptyInput(t *testing.T) {
	_, err := generateLQIP([]byte{}, defaultLQIPOptions())
	if err == nil {
		t.Fatal("expected error for empty input, got nil")
	}
}

// ── buildLQIPTag ──────────────────────────────────────────────────────────────

func TestBuildLQIPTag_ReplacesSrcWithDataURIAndAddsDataSrc(t *testing.T) {
	tag := `<img src="/hero.png" alt="hero" loading="eager">`
	got := buildLQIPTag(tag, "/hero.png", "data:image/jpeg;base64,blur")
	if !strings.Contains(got, `src="data:image/jpeg;base64,blur"`) {
		t.Errorf("expected data URI in src, got: %s", got)
	}
	if !strings.Contains(got, `data-src="/hero.png"`) {
		t.Errorf("expected original src moved to data-src, got: %s", got)
	}
}

func TestBuildLQIPTag_AddsLQIPPendingClassWhenNone(t *testing.T) {
	tag := `<img src="/hero.png" loading="eager">`
	got := buildLQIPTag(tag, "/hero.png", "data:image/jpeg;base64,x")
	if !strings.Contains(got, `class="lqip-pending"`) {
		t.Errorf("expected lqip-pending class added, got: %s", got)
	}
}

func TestBuildLQIPTag_AppendsToExistingClass(t *testing.T) {
	tag := `<img src="/hero.png" class="hero-img" loading="eager">`
	got := buildLQIPTag(tag, "/hero.png", "data:image/jpeg;base64,x")
	if !strings.Contains(got, "hero-img") {
		t.Errorf("expected existing class preserved, got: %s", got)
	}
	if !strings.Contains(got, "lqip-pending") {
		t.Errorf("expected lqip-pending appended to class, got: %s", got)
	}
}

func TestBuildLQIPTag_SingleQuoteAttributes(t *testing.T) {
	tag := `<img src='/hero.png' loading='eager'>`
	got := buildLQIPTag(tag, "/hero.png", "data:image/jpeg;base64,x")
	if !strings.Contains(got, `data-src='/hero.png'`) {
		t.Errorf("expected single-quote attr handling, got: %s", got)
	}
}

// ── processLQIPImages ─────────────────────────────────────────────────────────

func TestProcessLQIPImages_ProcessesEagerPNGImage(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "images/hero.png", 100, 50)
	html := `<html><head></head><body><img src="/images/hero.png" loading="eager" alt="hero"></body></html>`
	got, err := processLQIPImages(html, dir, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, "data:image/jpeg;base64,") {
		t.Error("expected LQIP data URI in src")
	}
	if !strings.Contains(got, `data-src="/images/hero.png"`) {
		t.Error("expected original src in data-src")
	}
	if !strings.Contains(got, "lqip-pending") {
		t.Error("expected lqip-pending class")
	}
}

func TestProcessLQIPImages_InjectsLQIPCSSAndScriptOnce(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "a.png", 10, 10)
	writePNG(t, dir, "b.png", 10, 10)
	html := `<html><head></head><body>` +
		`<img src="/a.png" loading="eager">` +
		`<img src="/b.png" loading="eager">` +
		`</body></html>`
	got, err := processLQIPImages(html, dir, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// CSS must appear exactly once.
	if strings.Count(got, "lqip-pending{filter:blur") != 1 {
		t.Errorf("expected LQIP CSS injected exactly once, got: %s", got)
	}
	// Script must appear exactly once.
	if strings.Count(got, "querySelectorAll") != 1 {
		t.Errorf("expected LQIP script injected exactly once, got: %s", got)
	}
}

func TestProcessLQIPImages_SkipsLazyLoadedImages(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "lazy.png", 10, 10)
	html := `<html><head></head><body><img src="/lazy.png" loading="lazy"></body></html>`
	got, err := processLQIPImages(html, dir, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, "data:image/jpeg") {
		t.Error("expected lazy image not processed by LQIP")
	}
	if strings.Contains(got, "lqip-pending") {
		t.Error("expected no LQIP class for lazy image")
	}
}

func TestProcessLQIPImages_SkipsImagesWithoutLoadingAttr(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "normal.png", 10, 10)
	html := `<html><head></head><body><img src="/normal.png" alt="x"></body></html>`
	got, err := processLQIPImages(html, dir, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, "lqip-pending") {
		t.Error("expected image without loading attr not processed")
	}
}

func TestProcessLQIPImages_SkipsSVGSources(t *testing.T) {
	dir := t.TempDir()
	html := `<html><head></head><body><img src="/logo.svg" loading="eager"></body></html>`
	got, err := processLQIPImages(html, dir, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, "lqip-pending") {
		t.Error("expected SVG src skipped by LQIP")
	}
}

func TestProcessLQIPImages_SkipsExternalURLs(t *testing.T) {
	dir := t.TempDir()
	html := `<html><head></head><body><img src="https://cdn.example.com/hero.jpg" loading="eager"></body></html>`
	got, err := processLQIPImages(html, dir, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, "lqip-pending") {
		t.Error("expected external URL skipped by LQIP")
	}
}

func TestProcessLQIPImages_SkipsAlreadyDataURI(t *testing.T) {
	dir := t.TempDir()
	html := `<html><head></head><body><img src="data:image/png;base64,abc" loading="eager"></body></html>`
	got, err := processLQIPImages(html, dir, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, "lqip-pending") {
		t.Error("expected data URI src skipped by LQIP")
	}
}

func TestProcessLQIPImages_NoInjectionWhenNoEagerImages(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "img.png", 10, 10)
	html := `<html><head></head><body><img src="/img.png"></body></html>`
	got, err := processLQIPImages(html, dir, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, "lqip-pending{filter:blur") {
		t.Error("expected no LQIP CSS when no eager images")
	}
}

func TestProcessLQIPImages_InjectsScriptBeforeBodyClose(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "hero.png", 10, 10)
	html := `<html><head></head><body><img src="/hero.png" loading="eager"></body></html>`
	got, err := processLQIPImages(html, dir, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	bodyIdx := strings.Index(got, "</body>")
	scriptIdx := strings.Index(got, "querySelectorAll")
	if scriptIdx >= bodyIdx {
		t.Error("expected LQIP script injected before </body>")
	}
}

func TestProcessLQIPImages_FallsBackToBeforeHtmlClose(t *testing.T) {
	// Document without </body> — script must go before </html>.
	dir := t.TempDir()
	writePNG(t, dir, "hero.png", 10, 10)
	html := `<html><head></head><img src="/hero.png" loading="eager"></html>`
	got, err := processLQIPImages(html, dir, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, "querySelectorAll") {
		t.Error("expected LQIP script injected")
	}
}

func TestProcessLQIPImages_MissingFileSkipped(t *testing.T) {
	dir := t.TempDir()
	html := `<html><head></head><body><img src="/ghost.png" loading="eager"></body></html>`
	got, err := processLQIPImages(html, dir, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Missing file: tag left unchanged, no LQIP injected.
	if strings.Contains(got, "lqip-pending") {
		t.Error("expected missing image skipped cleanly")
	}
}

// ── downsampleFlatten ──────────────────────────────────────────────────────────────

func TestDownsampleFlatten_OutputDimensions(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 200, 100))
	dst := downsampleFlatten(src, 20, 10, opaqueWhite())
	b := dst.Bounds()
	if b.Dx() != 20 || b.Dy() != 10 {
		t.Errorf("expected 20×10, got %d×%d", b.Dx(), b.Dy())
	}
}

func TestDownsampleFlatten_SinglePixelOutput(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 100, 100))
	dst := downsampleFlatten(src, 1, 1, opaqueWhite())
	b := dst.Bounds()
	if b.Dx() != 1 || b.Dy() != 1 {
		t.Errorf("expected 1×1, got %d×%d", b.Dx(), b.Dy())
	}
}

func TestDownsampleFlatten_PreservesColorApproximately(t *testing.T) {
	// A solid red image should produce a red 1×1 pixel.
	src := image.NewRGBA(image.Rect(0, 0, 50, 50))
	for y := range 50 {
		for x := range 50 {
			src.Set(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	dst := downsampleFlatten(src, 1, 1, opaqueWhite())
	r, g, b, _ := dst.At(0, 0).RGBA()
	if r>>8 < 200 || g>>8 > 10 || b>>8 > 10 {
		t.Errorf("expected red pixel, got r=%d g=%d b=%d", r>>8, g>>8, b>>8)
	}
}

func clampLen(s string, max int) string {
	if len(s) < max {
		return s
	}
	return s[:max]
}

// ── lqipThumbSize ─────────────────────────────────────────────────────────────

func TestLQIPThumbSize_RoundsHeightToNearest(t *testing.T) {
	// The regression this guards: 1110*20/1600 = 13.875, and truncating it to
	// 13 gave the placeholder an aspect ratio 6.7% off the real image, so a
	// painting visibly changed shape as it sharpened. Rounding gives 14.
	cases := []struct {
		name       string
		srcW, srcH int
		want       [2]int
	}{
		{"non-integer ratio rounds up", 1600, 1110, [2]int{20, 14}},
		{"square", 1600, 1600, [2]int{20, 20}},
		{"exact ratio unchanged", 200, 100, [2]int{20, 10}},
		{"non-integer ratio rounds down", 1600, 1090, [2]int{20, 14}},
		{"portrait", 1000, 1500, [2]int{20, 30}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, h := lqipThumbSize(c.srcW, c.srcH, defaultLQIPWidth)
			if w != c.want[0] || h != c.want[1] {
				t.Errorf("lqipThumbSize(%d, %d, %d) = %dx%d, want %dx%d",
					c.srcW, c.srcH, defaultLQIPWidth, w, h, c.want[0], c.want[1])
			}
		})
	}
}

func TestLQIPThumbSize_NeverUpscalesANarrowSource(t *testing.T) {
	w, h := lqipThumbSize(16, 16, 20)
	if w != 16 || h != 16 {
		t.Errorf("expected a 16x16 source to stay 16x16, got %dx%d", w, h)
	}
}

func TestLQIPThumbSize_HeightNeverZero(t *testing.T) {
	// A 1000x10 banner rounds to 0.2px tall; a zero-height image cannot be
	// encoded, so it floors at 1.
	_, h := lqipThumbSize(1000, 10, 20)
	if h != 1 {
		t.Errorf("expected height floored at 1, got %d", h)
	}
}

func TestLQIPThumbSize_HonoursARequestedWidth(t *testing.T) {
	w, h := lqipThumbSize(1600, 1110, 40)
	if w != 40 || h != 28 {
		t.Errorf("expected 40x28 at width 40, got %dx%d", w, h)
	}
}

// ── downsampleFlatten: alpha ──────────────────────────────────────────────────

func opaqueWhite() color.RGBA { return color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff} }

func TestDownsampleFlatten_TransparentBecomesMatteNotBlack(t *testing.T) {
	// The regression this guards: image/color returns ALPHA-PREMULTIPLIED
	// values, so copying them into an RGBA destination and encoding to JPEG
	// (which has no alpha) turned every transparent pixel BLACK. A cut-out
	// product shot on a light page got a placeholder with a black slab where
	// the page should show through.
	src := image.NewRGBA(image.Rect(0, 0, 8, 8)) // zero value = fully transparent
	dst := downsampleFlatten(src, 2, 2, opaqueWhite())
	r, g, b, a := dst.At(0, 0).RGBA()
	if r>>8 < 250 || g>>8 < 250 || b>>8 < 250 {
		t.Errorf("expected transparent source flattened to white, got r=%d g=%d b=%d", r>>8, g>>8, b>>8)
	}
	if a>>8 != 0xff {
		t.Errorf("expected an opaque result, got a=%d", a>>8)
	}
}

func TestDownsampleFlatten_HonoursTheMatteColour(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 4, 4))
	dst := downsampleFlatten(src, 1, 1, color.RGBA{R: 0x20, G: 0x14, B: 0x26, A: 0xff})
	r, g, b, _ := dst.At(0, 0).RGBA()
	if r>>8 != 0x20 || g>>8 != 0x14 || b>>8 != 0x26 {
		t.Errorf("expected the matte colour, got r=%#x g=%#x b=%#x", r>>8, g>>8, b>>8)
	}
}

func TestDownsampleFlatten_PartialAlphaBlendsWithMatte(t *testing.T) {
	// Half-opaque red (premultiplied: R=128, A=128) over white should land
	// about half way between red and white, not at either end.
	src := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			src.SetRGBA(x, y, color.RGBA{R: 0x80, G: 0, B: 0, A: 0x80})
		}
	}
	dst := downsampleFlatten(src, 1, 1, opaqueWhite())
	r, g, b, _ := dst.At(0, 0).RGBA()
	if r>>8 < 0xf0 {
		t.Errorf("expected red to stay saturated, got r=%d", r>>8)
	}
	if g>>8 < 0x60 || g>>8 > 0xa0 {
		t.Errorf("expected green about half way to white, got g=%d", g>>8)
	}
	if b>>8 < 0x60 || b>>8 > 0xa0 {
		t.Errorf("expected blue about half way to white, got b=%d", b>>8)
	}
}

func TestDownsampleFlatten_AveragesRatherThanPointSampling(t *testing.T) {
	// A fine black/white checkerboard averages to mid grey. Point sampling —
	// what this used to do — returns whichever single pixel it happened to
	// land on, so it can only ever answer pure black or pure white.
	src := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			v := uint8(0)
			if (x+y)%2 == 0 {
				v = 0xff
			}
			src.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: 0xff})
		}
	}
	dst := downsampleFlatten(src, 2, 2, opaqueWhite())
	r, _, _, _ := dst.At(0, 0).RGBA()
	if got := r >> 8; got < 0x60 || got > 0xa0 {
		t.Errorf("expected a mid-grey average of the checkerboard, got %d", got)
	}
}

// ── lqipOptions ───────────────────────────────────────────────────────────────

func TestDefaultLQIPOptions_IsEnabledWithAnOpaqueWhiteMatte(t *testing.T) {
	o := defaultLQIPOptions()
	if !o.enabled {
		t.Error("expected LQIP enabled by default")
	}
	if o.matte != opaqueWhite() {
		t.Errorf("expected an opaque white default matte, got %+v", o.matte)
	}
	if err := o.validate(); err != nil {
		t.Errorf("expected the defaults to validate, got %v", err)
	}
}

func TestLQIPOptions_PendingCSSCarriesBlurAndFade(t *testing.T) {
	got := defaultLQIPOptions().pendingCSS()
	for _, want := range []string{".lqip-pending{", "filter:blur(8px)", "transition:filter 300ms ease"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in %q", want, got)
		}
	}
}

func TestLQIPOptions_PendingCSSFormatsFractionalBlur(t *testing.T) {
	o := defaultLQIPOptions()
	o.blur = 6.5
	if got := o.pendingCSS(); !strings.Contains(got, "filter:blur(6.5px)") {
		t.Errorf("expected a 6.5px blur, got %q", got)
	}
}

func TestLQIPOptions_PendingCSSEmptyWhenNothingToStyle(t *testing.T) {
	o := defaultLQIPOptions()
	o.blur, o.fadeMS = 0, 0
	if got := o.pendingCSS(); got != "" {
		t.Errorf("expected no rule when neither blur nor fade is wanted, got %q", got)
	}
}

func TestLQIPOptions_PendingCSSOmitsTheFadeAlone(t *testing.T) {
	o := defaultLQIPOptions()
	o.fadeMS = 0
	got := o.pendingCSS()
	if !strings.Contains(got, "filter:blur(8px)") {
		t.Errorf("expected the blur kept, got %q", got)
	}
	if strings.Contains(got, "transition") {
		t.Errorf("expected no transition when fade is 0, got %q", got)
	}
}

func TestLQIPOptions_ValidateRejectsOutOfRangeValues(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*lqipOptions)
	}{
		{"zero width", func(o *lqipOptions) { o.width = 0 }},
		{"negative width", func(o *lqipOptions) { o.width = -1 }},
		{"width past the inline guard", func(o *lqipOptions) { o.width = maxLQIPWidth + 1 }},
		{"zero quality", func(o *lqipOptions) { o.quality = 0 }},
		{"quality past 100", func(o *lqipOptions) { o.quality = 101 }},
		{"negative blur", func(o *lqipOptions) { o.blur = -1 }},
		{"blur past the guard", func(o *lqipOptions) { o.blur = maxLQIPBlur + 1 }},
		{"negative fade", func(o *lqipOptions) { o.fadeMS = -1 }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := defaultLQIPOptions()
			c.mutate(&o)
			if err := o.validate(); err == nil {
				t.Errorf("expected %s rejected, got nil", c.name)
			}
		})
	}
}

func TestLQIPOptions_ValidateRunsEvenWhenDisabled(t *testing.T) {
	// A nonsense value is a typo worth reporting now, not once someone
	// re-enables the pass months later.
	o := defaultLQIPOptions()
	o.enabled, o.width = false, 0
	if err := o.validate(); err == nil {
		t.Error("expected validation to reject a bad width with the pass disabled")
	}
}

// ── parseHexRGB ───────────────────────────────────────────────────────────────

func TestParseHexRGB(t *testing.T) {
	cases := []struct {
		in   string
		want color.RGBA
	}{
		{"#ffffff", color.RGBA{0xff, 0xff, 0xff, 0xff}},
		{"ffffff", color.RGBA{0xff, 0xff, 0xff, 0xff}},
		{"#fff", color.RGBA{0xff, 0xff, 0xff, 0xff}},
		{"#000000", color.RGBA{0, 0, 0, 0xff}},
		{"#201426", color.RGBA{0x20, 0x14, 0x26, 0xff}},
		{"  #FAF9F9  ", color.RGBA{0xfa, 0xf9, 0xf9, 0xff}},
		{"#abc", color.RGBA{0xaa, 0xbb, 0xcc, 0xff}},
	}
	for _, c := range cases {
		got, err := parseHexRGB(c.in)
		if err != nil {
			t.Errorf("parseHexRGB(%q) returned %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("parseHexRGB(%q) = %+v, want %+v", c.in, got, c.want)
		}
	}
}

func TestParseHexRGB_RejectsNonHex(t *testing.T) {
	for _, in := range []string{"", "#", "#ff", "#ffff", "#fffffff", "white", "rgb(1,2,3)", "#gggggg"} {
		if _, err := parseHexRGB(in); err == nil {
			t.Errorf("expected %q rejected, got nil", in)
		}
	}
}

// ── processLQIPImages / generateLQIP: configurability ─────────────────────────

func TestProcessLQIPImages_DisabledLeavesTheHTMLAlone(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "images/hero.png", 100, 50)
	html := `<html><head></head><body><img src="/images/hero.png" loading="eager" alt="hero"></body></html>`
	opts := defaultLQIPOptions()
	opts.enabled = false
	got, err := processLQIPImages(html, dir, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != html {
		t.Errorf("expected the HTML returned verbatim with LQIP off, got: %s", got)
	}
}

func TestProcessLQIPImages_InjectsTheConfiguredBlurAndFade(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "hero.png", 100, 50)
	html := `<html><head></head><body><img src="/hero.png" loading="eager"></body></html>`
	opts := defaultLQIPOptions()
	opts.blur, opts.fadeMS = 3, 80
	got, err := processLQIPImages(html, dir, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, "filter:blur(3px)") || !strings.Contains(got, "transition:filter 80ms ease") {
		t.Errorf("expected the configured blur/fade in the injected CSS, got: %s", got)
	}
}

func decodeLQIPDimensions(t *testing.T, uri string) (int, int) {
	t.Helper()
	const prefix = "data:image/jpeg;base64,"
	if !strings.HasPrefix(uri, prefix) {
		t.Fatalf("not a JPEG data URI: %q", clampLen(uri, 40))
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, prefix))
	if err != nil {
		t.Fatalf("decoding base64: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decoding JPEG config: %v", err)
	}
	return cfg.Width, cfg.Height
}

func TestGenerateLQIP_HonoursTheConfiguredWidth(t *testing.T) {
	data := makePNGBytes(t, 160, 111)
	opts := defaultLQIPOptions()
	opts.width = 40
	uri, err := generateLQIP(data, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	w, h := decodeLQIPDimensions(t, uri)
	if w != 40 || h != 28 {
		t.Errorf("expected a 40x28 placeholder, got %dx%d", w, h)
	}
}

func TestGenerateLQIP_RoundsTheHeightOfTheEmittedJPEG(t *testing.T) {
	// End to end on the shape that produced the bug: 1600x1110 at width 20.
	data := makePNGBytes(t, 160, 111)
	uri, err := generateLQIP(data, defaultLQIPOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	w, h := decodeLQIPDimensions(t, uri)
	if w != 20 || h != 14 {
		t.Errorf("expected a 20x14 placeholder, got %dx%d", w, h)
	}
}

func TestGenerateLQIP_HonoursTheConfiguredQuality(t *testing.T) {
	data := makePNGBytes(t, 400, 400)
	low, high := defaultLQIPOptions(), defaultLQIPOptions()
	low.quality, high.quality = 5, 95
	lowURI, err := generateLQIP(data, low)
	if err != nil {
		t.Fatalf("unexpected error at quality 5: %v", err)
	}
	highURI, err := generateLQIP(data, high)
	if err != nil {
		t.Fatalf("unexpected error at quality 95: %v", err)
	}
	if len(highURI) <= len(lowURI) {
		t.Errorf("expected quality 95 (%d bytes) to be larger than quality 5 (%d bytes)",
			len(highURI), len(lowURI))
	}
}
