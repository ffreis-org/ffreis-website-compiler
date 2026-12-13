package buildcmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"ffreis-website-compiler/internal/mediameta"
)

// srcsetGenerator holds the resolved -generate-srcset configuration plus a
// cross-page dedup cache, so the SAME source image referenced by more than
// one page (a shared hero, a logo) is only ever shelled out to cwebp once
// per build rather than once per page. Populated by newSrcsetGenerator in
// prepareBuild and stored on buildOptions.srcsetGen (nil when the flag is
// unset); generateResponsiveSrcset's nil check is this feature's entire
// backward-compatibility story — no field here is read anywhere else.
//
// Not goroutine-safe: the cache map is mutated with no locking. Safe today
// because writePages and every other page-writing path process pages
// sequentially, exactly like assetFingerprinter's own per-build hashCache.
type srcsetGenerator struct {
	cwebpBin string
	widths   []int // ascending, strictly below the source image's own width
	quality  int
	sizes    string
	outDir   string
	cache    map[string]string // "<cleanRef>\x00<width>" -> hashedRelPath already written to outDir
}

// newSrcsetGenerator returns nil when -generate-srcset is not set — the
// single switch generateResponsiveSrcset checks to no-op entirely.
func newSrcsetGenerator(opts buildOptions) *srcsetGenerator {
	if !opts.generateSrcset {
		return nil
	}
	return &srcsetGenerator{
		cwebpBin: opts.cwebpBin,
		widths:   opts.srcsetWidths,
		quality:  opts.srcsetQuality,
		sizes:    opts.srcsetSizes,
		outDir:   opts.outDir,
		cache:    make(map[string]string),
	}
}

// checkAvailable resolves cwebpBin on PATH, returning a clear, actionable
// error rather than letting the first renderRung call fail deep inside page
// rendering with a bare "executable file not found" exec error. Called once
// from prepareBuild, before any page is rendered, exactly like
// validateBuildDirs fails the build up front rather than partway through.
func (sg *srcsetGenerator) checkAvailable() error {
	if _, err := exec.LookPath(sg.cwebpBin); err != nil {
		return fmt.Errorf(
			"-generate-srcset requires the cwebp CLI on PATH (looked for %q): %w; "+
				"install the \"webp\" system package (e.g. \"apt-get install webp\" on Debian/Ubuntu, "+
				"\"brew install webp\" on macOS) or pass -cwebp-bin to point at an existing binary",
			sg.cwebpBin, err,
		)
	}
	return nil
}

// generateResponsiveSrcset finds local raster <img> tags wide enough to
// benefit from responsive variants, generates resized lossy WebP candidates
// for each (via sg, which shells out to cwebp — see checkAvailable), writes
// each candidate to outDir under the SAME content-hash fingerprint scheme
// every other local asset gets (fingerprint.go's assetContentHash +
// insertHashInPath), and adds srcset/sizes attributes to the tag.
//
// No-op (returns html unchanged) when sg is nil, i.e. -generate-srcset was
// never set — this is the whole of this feature's opt-in/backward-compat
// guarantee: zero regex scanning, zero behavior change, for every build that
// doesn't ask for it.
//
// Per-image skips, matching the graceful-degradation precedent set by
// processLQIPImages (an unsupported format there doesn't fail the build,
// it just leaves that one image alone):
//   - external refs and data URIs (an LQIP- or raster-inline-processed
//     image; isDataURI is the same guard inlineSmallLocalRasterImages uses
//     to skip LQIP output, checked here for the same reason)
//   - SVGs (vector; "width" is meaningless for a responsive raster rung)
//   - an <img> that already carries a srcset (hand-authored, or produced by
//     an earlier call when the same markup is transformed twice) — never
//     overwritten
//   - an asset that doesn't exist or doesn't decode as a supported raster
//     format
//   - an image narrower than the second-smallest usable rung: fewer than
//     two real candidates is not a responsive image, just one redundant
//     re-encode, so the tag is left untouched and -raster-inline-threshold/
//     fingerprinting handle it exactly as before this feature existed
//
// Runs after LQIP (so an LQIP-placeholder src is skipped via isDataURI) and
// before raster inlining (which itself skips any tag this function already
// gave a srcset — see inlineSmallLocalRasterImages) — see transform.go's
// transformPage for the exact call site and that ordering's rationale.
func generateResponsiveSrcset(html string, sg *srcsetGenerator, assetsDir, basePath string) (string, error) {
	if sg == nil {
		return html, nil
	}
	return replaceTagWith(html, imgTagRE, func(tag string, refs []string) (string, error) {
		src := refs[1]
		if isExternalRef(src) || isDataURI(src) || isSVGPath(src) {
			return tag, nil
		}
		if getTagAttr(tag, "srcset") != "" {
			return tag, nil // authored or already generated: never overwritten
		}

		data, cleanRef, err := readAsset(assetsDir, src)
		if err != nil {
			return tag, nil // not found or unreadable — skip, same as every other transform here
		}

		srcsetVal, err := sg.buildSrcset(data, cleanRef)
		if err != nil {
			return "", fmt.Errorf("generating srcset for %s: %w", cleanRef, err)
		}
		if srcsetVal == "" {
			return tag, nil // unsupported format, decode failure, or too narrow to benefit
		}

		rootAbsolute := strings.HasPrefix(src, "/")
		tag = addOrReplaceAttr(tag, "srcset", formatSrcsetCandidates(srcsetVal, basePath, rootAbsolute))
		if getTagAttr(tag, "sizes") == "" {
			tag = addOrReplaceAttr(tag, "sizes", sg.sizes)
		}
		return tag, nil
	})
}

// buildSrcset decodes data's intrinsic width, works out which configured
// rungs it's wide enough to support, and returns a ready srcset value whose
// candidate paths are bare hashed-relative paths (not yet basePath-prefixed
// — see formatSrcsetCandidates, called by the one caller after this
// returns, so a decode/generation error path never needs to care about
// basePath at all). Returns "" (no error) for every graceful-skip case
// generateResponsiveSrcset's doc comment lists as unsupported format,
// decode failure, or too narrow.
func (sg *srcsetGenerator) buildSrcset(data []byte, cleanRef string) (string, error) {
	width, _, err := mediameta.ImageDimensions(data)
	if err != nil || width <= 0 {
		return "", nil
	}

	rungWidths := sg.candidateWidths(width)
	if len(rungWidths) < 2 {
		return "", nil
	}

	srcTmp, err := writeTempSourceFile(data, cleanRef)
	if err != nil {
		return "", err
	}
	defer os.Remove(srcTmp) // best-effort temp file cleanup

	candidates := make([]string, 0, len(rungWidths))
	for _, w := range rungWidths {
		hashedRelPath, err := sg.renderRung(srcTmp, cleanRef, w)
		if err != nil {
			return "", err
		}
		candidates = append(candidates, hashedRelPath+" "+strconv.Itoa(w)+"w")
	}
	return strings.Join(candidates, ", "), nil
}

// candidateWidths returns the ascending pixel widths to generate for a
// source image of the given intrinsic width: every configured rung strictly
// narrower than it, plus the image's own width as the final, uncapped top
// rung (never upscaled — a configured rung >= the source width is simply
// dropped, which is also why the top rung can never duplicate one of them).
func (sg *srcsetGenerator) candidateWidths(origWidth int) []int {
	widths := make([]int, 0, len(sg.widths)+1)
	for _, w := range sg.widths {
		if w < origWidth {
			widths = append(widths, w)
		}
	}
	return append(widths, origWidth)
}

// renderRung returns the hashed output-relative path for cleanRef resized to
// width pixels wide, generating and writing it via cwebp on first request
// and serving every later request (this page or a later one, same build)
// out of sg.cache.
func (sg *srcsetGenerator) renderRung(srcTmp, cleanRef string, width int) (string, error) {
	key := cleanRef + "\x00" + strconv.Itoa(width)
	if cached, ok := sg.cache[key]; ok {
		return cached, nil
	}

	webpBytes, err := sg.runCwebp(srcTmp, width)
	if err != nil {
		return "", err
	}

	hash := assetContentHash(webpBytes)
	hashedRelPath := insertHashInPath(srcsetCandidateRelPath(cleanRef, width), hash)

	dst := filepath.Join(sg.outDir, filepath.FromSlash(hashedRelPath))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", fmt.Errorf("creating directory for srcset candidate %s: %w", hashedRelPath, err)
	}
	if err := os.WriteFile(dst, webpBytes, 0o644); err != nil { //nolint:gosec // 0o644 matches every other asset write in this package
		return "", fmt.Errorf("writing srcset candidate %s: %w", hashedRelPath, err)
	}

	sg.cache[key] = hashedRelPath
	return hashedRelPath, nil
}

// runCwebp resizes srcTmp to width pixels wide (height computed by cwebp to
// preserve aspect ratio: the "0" companion argument) and lossy-encodes it to
// WebP at sg.quality, returning the encoded bytes. A cwebp failure (corrupt
// source, unsupported color mode, binary disappeared mid-build) is returned
// as an error carrying cwebp's own stderr/stdout — the caller's caller
// decides whether that is build-fatal or a graceful per-image skip.
func (sg *srcsetGenerator) runCwebp(srcTmp string, width int) ([]byte, error) {
	outTmp, err := os.CreateTemp("", "srcset-out-*.webp")
	if err != nil {
		return nil, fmt.Errorf("creating temp output file: %w", err)
	}
	outPath := outTmp.Name()
	_ = outTmp.Close()
	defer os.Remove(outPath) // best-effort temp file cleanup

	cmd := exec.CommandContext(context.Background(), sg.cwebpBin, //nolint:gosec // sg.cwebpBin is an operator-chosen build flag, not untrusted input — same trust model as validatesanitycmd's exec.LookPath-resolved interpreters
		"-quiet",
		"-q", strconv.Itoa(sg.quality),
		"-resize", strconv.Itoa(width), "0",
		srcTmp,
		"-o", outPath,
	)
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		return nil, fmt.Errorf("cwebp -resize %d 0 failed: %w\n%s", width, runErr, strings.TrimSpace(string(out)))
	}

	webpBytes, err := os.ReadFile(outPath) // outPath is our own os.CreateTemp result
	if err != nil {
		return nil, fmt.Errorf("reading cwebp output: %w", err)
	}
	return webpBytes, nil
}

// writeTempSourceFile copies data to a temp file so cwebp (a real CLI, not
// an in-process decoder) has a path to read — cwebp takes a file argument,
// not stdin. The extension is preserved from cleanRef purely for a human
// reading a stale temp dir during debugging; cwebp sniffs the actual format
// from file content, not the name.
func writeTempSourceFile(data []byte, cleanRef string) (string, error) {
	f, err := os.CreateTemp("", "srcset-src-*"+path.Ext(cleanRef))
	if err != nil {
		return "", fmt.Errorf("creating temp source file: %w", err)
	}
	defer f.Close() // write error, checked below, is what matters
	if _, err := f.Write(data); err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("writing temp source file: %w", err)
	}
	return f.Name(), nil
}

// srcsetCandidateRelPath returns cleanRef's path with "-<width>w" inserted
// before the extension and the extension replaced with .webp:
// "images/portrait.jpg" + 480 -> "images/portrait-480w.webp". This (pre-hash)
// path is what insertHashInPath then inserts the content hash into, exactly
// as fingerprint.go does for every other asset.
func srcsetCandidateRelPath(cleanRef string, width int) string {
	ext := path.Ext(cleanRef)
	base := strings.TrimSuffix(cleanRef, ext)
	return base + "-" + strconv.Itoa(width) + "w.webp"
}

// formatSrcsetCandidates applies the same root-absolute-vs-relative
// basePath handling fingerprint.go's assetFingerprinter.resolve uses for
// every other local asset reference: a root-absolute src ("/images/x.jpg")
// gets basePath prepended to each candidate so the srcset keeps working
// under a path-prefixed deployment (e.g. "/en"); a relative src is left as
// a bare relative path, resolved the same way via the page's injected
// <base href> exactly like a relative <img src> already is.
func formatSrcsetCandidates(srcsetVal, basePath string, rootAbsolute bool) string {
	if !rootAbsolute || basePath == "" {
		return srcsetVal
	}
	normalizedBase := strings.TrimRight(basePath, "/")
	parts := strings.Split(srcsetVal, ", ")
	for i, p := range parts {
		parts[i] = normalizedBase + "/" + p
	}
	return strings.Join(parts, ", ")
}
