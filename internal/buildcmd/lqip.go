package buildcmd

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png" // register PNG decoder for image.Decode
	"strconv"
	"strings"

	_ "golang.org/x/image/webp" // register WebP decoder for image.Decode
)

// LQIP (Low Quality Image Placeholder) defaults. Each one is a DEFAULT, not a
// constant of the technique: the -lqip-* flags override every one of them, and
// defaultLQIPOptions below is what both the flag defaults and the tests read,
// so the two cannot drift.
const (
	// defaultLQIPWidth is the placeholder's width in pixels. 20px of a 1600px
	// source is a 1:80 preview — enough to carry the subject's shape and
	// palette under an 8px blur, for ~350 bytes of base64 in the page. Raising
	// it buys a better preview and costs HTML on every page that shows the
	// image, which is exactly why it is a knob rather than a constant: a
	// thumbnail grid wants the cheap end, a full-screen lightbox the other.
	defaultLQIPWidth = 20
	// defaultLQIPQuality is the placeholder JPEG's quality (1-100).
	// Deliberately low: the result is blurred before anyone sees it, so detail
	// the encoder would spend bytes preserving is thrown away by the filter.
	defaultLQIPQuality = 20
	// defaultLQIPBlur is the CSS blur radius, in px, applied while the real
	// image loads. It is what turns an obviously-pixelated thumbnail into
	// something that reads as "this image, loading".
	defaultLQIPBlur = 8.0
	// defaultLQIPFadeMS is how long the blur takes to clear once the full
	// image has swapped in, in milliseconds.
	defaultLQIPFadeMS = 300
	// defaultLQIPMatte is the colour transparent source pixels are flattened
	// onto. JPEG has no alpha channel, so a cut-out PNG/WebP has to land on
	// SOME colour, and white is right for this fleet's light page grounds. A
	// dark-ground site should pass its own background to -lqip-matte.
	defaultLQIPMatte = "#ffffff"

	// maxLQIPWidth is a guard against the obviously-wrong, not a tuning
	// opinion: past a few hundred pixels an inlined base64 placeholder stops
	// being a placeholder and becomes a second copy of the image embedded in
	// the HTML of every page that shows it.
	maxLQIPWidth = 256
	// maxLQIPBlur likewise: a blur wider than the placeholder is rendered at
	// erases it completely, leaving a flat smear of the average colour.
	maxLQIPBlur = 100.0
)

// lqipOptions configures the blur-up placeholder pass. The zero value is not
// usable (it would ask for a 0px-wide placeholder at quality 0) — construct it
// with defaultLQIPOptions and override from flags.
type lqipOptions struct {
	// enabled turns the whole pass off. Honoured inside processLQIPImages
	// rather than only at the call site, so the field cannot be set and
	// silently ignored. Off, eager images keep their real src and load
	// normally — which is what a site whose CSS sizes an image from its
	// intrinsic dimensions wants, since a placeholder's intrinsic size is the
	// placeholder's.
	enabled bool
	// width is the placeholder's width in pixels; its height follows from the
	// source's aspect ratio. A source narrower than this is never upscaled.
	width int
	// quality is the placeholder JPEG's quality, 1-100.
	quality int
	// blur is the CSS blur radius in px applied while the real image loads;
	// 0 ships the placeholder unblurred (a visibly pixelated preview).
	blur float64
	// fadeMS is the CSS transition duration in ms for clearing the blur once
	// the full image has loaded; 0 clears it instantly.
	fadeMS int
	// matte is the opaque colour transparent source pixels are flattened onto.
	matte color.RGBA
}

// defaultLQIPOptions returns the fleet defaults. parseBuildOptions wires the
// same constants as its flag defaults; this exists so tests and any
// non-flag caller get the shipped behaviour without restating it.
func defaultLQIPOptions() lqipOptions {
	matte, err := parseHexRGB(defaultLQIPMatte)
	if err != nil {
		// defaultLQIPMatte is a literal in this file; an unparseable one is a
		// programming error, not a configuration error.
		panic("buildcmd: defaultLQIPMatte is not a valid hex colour: " + err.Error())
	}
	return lqipOptions{
		enabled: true,
		width:   defaultLQIPWidth,
		quality: defaultLQIPQuality,
		blur:    defaultLQIPBlur,
		fadeMS:  defaultLQIPFadeMS,
		matte:   matte,
	}
}

// validate rejects values that would produce no placeholder, a broken JPEG, or
// an "inline the whole image twice" placeholder. It runs even when the pass is
// disabled: a nonsense -lqip-width is a typo worth reporting, and reporting it
// only once someone re-enables LQIP hides the mistake for as long as it takes
// to notice.
func (o lqipOptions) validate() error {
	if o.width < 1 || o.width > maxLQIPWidth {
		return fmt.Errorf("-lqip-width must be between 1 and %d, got %d: "+
			"beyond that an inlined base64 placeholder is a second copy of the image in every page's HTML",
			maxLQIPWidth, o.width)
	}
	if o.quality < 1 || o.quality > 100 {
		return fmt.Errorf("-lqip-quality must be between 1 and 100, got %d", o.quality)
	}
	if o.blur < 0 || o.blur > maxLQIPBlur {
		return fmt.Errorf("-lqip-blur must be between 0 and %g, got %g", maxLQIPBlur, o.blur)
	}
	if o.fadeMS < 0 {
		return fmt.Errorf("-lqip-fade-ms must not be negative, got %d", o.fadeMS)
	}
	return nil
}

// pendingCSS is the one rule injected into <head> on a page that has
// placeholders. A class rather than inline styles, which would have to win a
// specificity fight with whatever the site already says about the image.
//
// Returns "" when the configuration asks for neither a blur nor a fade, so a
// site that wants the raw pixelated preview gets no empty rule shipped.
func (o lqipOptions) pendingCSS() string {
	var decls []string
	if o.blur > 0 {
		decls = append(decls, "filter:blur("+formatCSSNumber(o.blur)+"px)")
	}
	if o.fadeMS > 0 {
		decls = append(decls, "transition:filter "+strconv.Itoa(o.fadeMS)+"ms ease")
	}
	if len(decls) == 0 {
		return ""
	}
	return `<style>.lqip-pending{` + strings.Join(decls, ";") + `}</style>`
}

// formatCSSNumber prints a float the way CSS wants it: 8 not 8.000000, 6.5
// kept as 6.5.
func formatCSSNumber(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// parseHexRGB accepts #rgb and #rrggbb (with or without the leading #) and
// returns an opaque colour. Deliberately narrow: this value exists to name a
// page background, and accepting rgb()/hsl()/named colours here would mean
// shipping a CSS colour parser to pick one JPEG matte.
func parseHexRGB(s string) (color.RGBA, error) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(h) == 3 {
		// #abc -> #aabbcc
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	if len(h) != 6 {
		return color.RGBA{}, fmt.Errorf("want #rgb or #rrggbb, got %q", s)
	}
	// bitSize 24, not 32: it makes every byte below provably in range, so the
	// narrowing conversions need no overflow suppression.
	v, err := strconv.ParseUint(h, 16, 24)
	if err != nil {
		return color.RGBA{}, fmt.Errorf("want #rgb or #rrggbb, got %q", s)
	}
	return color.RGBA{
		R: uint8(v >> 16),
		G: uint8((v >> 8) & 0xff),
		B: uint8(v & 0xff),
		A: 0xff,
	}, nil
}

// The script swaps in the full image (from data-src) once it's loaded.
// Using a helper Image to load in the background; swaps src and removes the
// blur class atomically so there's no visible flash of the pixelated thumbnail.
const lqipScript = `<script>(function(){` +
	`document.querySelectorAll("img[data-src]").forEach(function(img){` +
	`var s=new Image();` +
	`s.onload=function(){img.src=s.src;img.classList.remove("lqip-pending")};` +
	`s.onerror=function(){img.src=img.dataset.src;img.classList.remove("lqip-pending")};` +
	`s.src=img.dataset.src;` +
	`if(s.complete&&s.naturalWidth>0){img.src=s.src;img.classList.remove("lqip-pending")}` +
	`})})();</script>`

// processLQIPImages finds local raster images with loading="eager", generates a
// tiny blurry placeholder (LQIP), and rewrites each img tag to show the blur-up
// while the full image loads in the background via a small injected script.
//
// SVGs, external URLs, data URIs, and images that fail to decode are left unchanged.
//
// Keying on loading="eager" is structural, not a convenience, which is why it
// is not configurable: the injected script starts every placeholder's real
// fetch immediately, so putting a placeholder on a loading="lazy" image would
// defeat the deferral that attribute asks for. Opting an image in means marking
// it eager; opting the site out means -lqip=false.
func processLQIPImages(html, assetsDir string, opts lqipOptions) (string, error) {
	if !opts.enabled {
		return html, nil
	}

	hasLQIP := false

	var err error
	html, err = replaceTagWith(html, imgTagRE, func(tag string, refs []string) (string, error) {
		src := refs[1]
		if getTagAttr(tag, "loading") != "eager" {
			return tag, nil
		}
		if isExternalRef(src) || isDataURI(src) || isSVGPath(src) {
			return tag, nil
		}

		data, _, readErr := readAsset(assetsDir, src)
		if readErr != nil {
			return tag, nil // not found or unreadable — skip
		}
		lqipURI, genErr := generateLQIP(data, opts)
		if genErr != nil {
			return tag, nil // unsupported format or decode failure — skip
		}

		hasLQIP = true
		return buildLQIPTag(tag, src, lqipURI), nil
	})
	if err != nil {
		return "", err
	}

	if !hasLQIP {
		return html, nil
	}

	if css := opts.pendingCSS(); css != "" {
		html = strings.Replace(html, "</head>", css+"\n</head>", 1)
	}
	if strings.Contains(html, "</body>") {
		html = strings.Replace(html, "</body>", lqipScript+"\n</body>", 1)
	} else {
		html = strings.Replace(html, "</html>", lqipScript+"\n</html>", 1)
	}
	return html, nil
}

// generateLQIP decodes data as a raster image, scales it to opts.width wide,
// and returns a base64-encoded JPEG data URI for use as a blur-up placeholder.
func generateLQIP(data []byte, opts lqipOptions) (string, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("decoding image: %w", err)
	}

	srcW, srcH := src.Bounds().Dx(), src.Bounds().Dy()
	if srcW == 0 || srcH == 0 {
		return "", fmt.Errorf("zero-dimension image")
	}

	w, h := lqipThumbSize(srcW, srcH, opts.width)
	thumb := downsampleFlatten(src, w, h, opts.matte)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: opts.quality}); err != nil {
		return "", fmt.Errorf("encoding LQIP JPEG: %w", err)
	}

	return "data:image/jpeg;base64," + encodeBase64(buf.Bytes()), nil
}

// lqipThumbSize picks the placeholder's pixel dimensions for a source of
// srcW x srcH.
//
// The height ROUNDS rather than truncating, and that is a bug fix, not a
// refinement. Integer division gave a 1600x1110 painting a 20x13 placeholder
// (13.875 floored), an aspect ratio 6.7% off the real image: stretched to the
// frame the full image would occupy, the preview was visibly the wrong shape
// and the artwork "settled" as it sharpened. Rounded it is 20x14 — 0.9% off,
// the closest any integer pair at this width can be.
//
// A source narrower than the requested width is never upscaled: blowing a 16px
// icon up to 20px and inlining it would cost more bytes than the icon.
func lqipThumbSize(srcW, srcH, wantW int) (w, h int) {
	w = wantW
	if srcW < w {
		w = srcW
	}
	h = (srcH*w + srcW/2) / srcW
	if h < 1 {
		h = 1
	}
	return w, h
}

// downsampleFlatten scales src down to (w, h) by averaging every source pixel
// that falls in each destination pixel's block, then composites the result over
// an opaque matte.
//
// Two things here are not obvious:
//
// AVERAGING, not point sampling. Taking one source pixel in 80 (the old
// behaviour) let a single stray pixel own 1/400th of the preview, and turned
// fine regular texture — a watercolour's paper grain, a halftone, a woven
// pattern — into arbitrary speckle, because a regular sampling grid laid over a
// regular pattern aliases rather than summarising it. Averaging over each
// pixel's own block is what makes the placeholder look like a small copy of the
// image rather than a sample of it. A BOUNDED number of taps per block is not
// enough: 16 evenly-spaced taps over a fine checkerboard land on one phase of
// it and return pure white, which is the test
// TestDownsampleFlatten_AveragesRatherThanPointSampling pins.
//
// The cost is one pass over the source, which sounds worse than it is: the
// image/png, image/jpeg or webp decode immediately before it is the same order
// of work on the same pixels, and that decode already happened once per page
// the image appears on. If this ever does become the build's bottleneck the fix
// is a per-build cache keyed on (path, options), not a cheaper filter.
//
// FLATTENING onto a matte. JPEG has no alpha channel, so every transparent
// source pixel has to land on some colour. Copying image/color's
// ALPHA-PREMULTIPLIED values straight into an RGBA destination — the old code's
// shape — made transparent mean BLACK, so a cut-out product shot on a light
// page got a placeholder with a black slab where the page should show through:
// the one colour guaranteed to be wrong. Averaging in premultiplied space and
// compositing over the matte is correct for partial alpha too, so an
// anti-aliased cut-out edge stays an edge.
func downsampleFlatten(src image.Image, w, h int, matte color.RGBA) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	bnds := src.Bounds()
	srcW, srcH := bnds.Dx(), bnds.Dy()

	// Matte in the same 16-bit space as color.Color.RGBA() returns, and
	// opaque, so it needs no premultiplication of its own.
	mr := uint64(matte.R) * 0x101
	mg := uint64(matte.G) * 0x101
	mb := uint64(matte.B) * 0x101

	for y := range h {
		y0, y1 := bnds.Min.Y+y*srcH/h, bnds.Min.Y+(y+1)*srcH/h
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := range w {
			x0, x1 := bnds.Min.X+x*srcW/w, bnds.Min.X+(x+1)*srcW/w
			if x1 <= x0 {
				x1 = x0 + 1
			}

			var sumR, sumG, sumB, sumA, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					r, g, b, a := src.At(sx, sy).RGBA()
					sumR += uint64(r)
					sumG += uint64(g)
					sumB += uint64(b)
					sumA += uint64(a)
					n++
				}
			}

			// n >= 1 always: x1 > x0 and y1 > y0 are enforced above.
			avgA := sumA / n
			over := func(sum uint64, m uint64) uint8 {
				// Premultiplied average plus the matte showing through the
				// average's transparency, back down to 8 bits. All of it stays
				// in uint64 until the clamp, which is what makes the final
				// narrowing provably safe rather than merely true.
				v := sum/n + m*(0xffff-avgA)/0xffff
				if v > 0xffff {
					v = 0xffff
				}
				return uint8(v >> 8)
			}
			dst.SetRGBA(x, y, color.RGBA{
				R: over(sumR, mr),
				G: over(sumG, mg),
				B: over(sumB, mb),
				A: 0xff,
			})
		}
	}
	return dst
}

// buildLQIPTag rewrites an img tag to use the LQIP data URI as src, moving the
// original src to data-src, and adds the lqip-pending class for the blur filter.
func buildLQIPTag(tag, originalSrc, lqipURI string) string {
	// Replace src="original" with src="lqip" data-src="original"
	for _, q := range []string{`"`, `'`} {
		placeholder := `src=` + q + originalSrc + q
		if strings.Contains(tag, placeholder) {
			tag = strings.Replace(tag, placeholder,
				`src=`+q+lqipURI+q+` data-src=`+q+originalSrc+q, 1)
			break
		}
	}

	// Add lqip-pending to existing class or insert new class attribute
	for _, q := range []string{`"`, `'`} {
		prefix := `class=` + q
		if idx := strings.Index(tag, prefix); idx != -1 {
			end := idx + len(prefix)
			closeIdx := strings.Index(tag[end:], q)
			if closeIdx >= 0 {
				existing := tag[end : end+closeIdx]
				newClass := strings.TrimSpace(existing + " lqip-pending")
				tag = tag[:end] + newClass + tag[end+closeIdx:]
				return tag
			}
		}
	}
	return strings.Replace(tag, "<img ", `<img class="lqip-pending" `, 1)
}

// isSVGPath reports whether the path ends in .svg.
func isSVGPath(ref string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(ref)), ".svg")
}
