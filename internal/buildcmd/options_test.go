package buildcmd

import (
	"image/color"
	"strings"
	"testing"
)

func TestParseBuildOptions_ContentSourceGuard(t *testing.T) {
	t.Run("default prod rejects mock courses path", func(t *testing.T) {
		_, err := parseBuildOptions([]string{
			"-website-root", ".",
			"-courses-file", "/some/repo/mock/courses.yaml",
		})
		if err == nil {
			t.Fatal("expected error for mock path with prod source, got nil")
		}
		if !strings.Contains(err.Error(), "/mock/") {
			t.Errorf("error should mention /mock/, got: %v", err)
		}
	})

	t.Run("explicit prod rejects mock posts path", func(t *testing.T) {
		_, err := parseBuildOptions([]string{
			"-website-root", ".",
			"-content-source", "prod",
			"-posts-dir", "/some/repo/mock/posts",
		})
		if err == nil {
			t.Fatal("expected error for mock path with prod source, got nil")
		}
	})

	t.Run("mock source allows mock paths", func(t *testing.T) {
		_, err := parseBuildOptions([]string{
			"-website-root", ".",
			"-content-source", "mock",
			"-courses-file", "/some/repo/mock/courses.yaml",
			"-posts-dir", "/some/repo/mock/posts",
		})
		if err != nil {
			t.Fatalf("expected no error for mock paths with mock source, got: %v", err)
		}
	})

	t.Run("prod source allows non-mock paths", func(t *testing.T) {
		_, err := parseBuildOptions([]string{
			"-website-root", ".",
			"-courses-file", "/some/repo/courses.yaml",
			"-posts-dir", "/some/repo/posts",
		})
		if err != nil {
			t.Fatalf("expected no error for real paths with prod source, got: %v", err)
		}
	})
}

func TestDisableSectionsHelpText_ListsEverySectionTableName(t *testing.T) {
	help := disableSectionsHelpText()
	for _, name := range sectionNames() {
		if !strings.Contains(help, name) {
			t.Errorf("disable-sections help text missing section %q: %s", name, help)
		}
	}
}

func TestParseBuildOptions_SrcsetWidths(t *testing.T) {
	t.Run("defaults apply when the flag is off", func(t *testing.T) {
		opts, err := parseBuildOptions([]string{"-website-root", "."})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if opts.generateSrcset {
			t.Error("expected generateSrcset to default to false")
		}
		if len(opts.srcsetWidths) != 0 {
			t.Errorf("expected no widths parsed when -generate-srcset is not set, got %v", opts.srcsetWidths)
		}
	})

	t.Run("default widths parsed when the flag is on", func(t *testing.T) {
		opts, err := parseBuildOptions([]string{"-website-root", ".", "-generate-srcset"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !intSlicesEqual(opts.srcsetWidths, []int{480, 960}) {
			t.Errorf("expected default widths [480 960], got %v", opts.srcsetWidths)
		}
		if opts.srcsetQuality != 80 {
			t.Errorf("expected default quality 80, got %d", opts.srcsetQuality)
		}
		if opts.srcsetSizes != "100vw" {
			t.Errorf("expected default sizes 100vw, got %q", opts.srcsetSizes)
		}
		if opts.cwebpBin != "cwebp" {
			t.Errorf("expected default cwebp-bin \"cwebp\", got %q", opts.cwebpBin)
		}
	})

	t.Run("custom ascending widths accepted", func(t *testing.T) {
		opts, err := parseBuildOptions([]string{"-website-root", ".", "-generate-srcset", "-srcset-widths", "320,640,1024"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !intSlicesEqual(opts.srcsetWidths, []int{320, 640, 1024}) {
			t.Errorf("expected [320 640 1024], got %v", opts.srcsetWidths)
		}
	})

	t.Run("non-ascending widths rejected", func(t *testing.T) {
		_, err := parseBuildOptions([]string{"-website-root", ".", "-generate-srcset", "-srcset-widths", "960,480"})
		if err == nil {
			t.Fatal("expected an error for non-ascending widths")
		}
	})

	t.Run("duplicate widths rejected", func(t *testing.T) {
		_, err := parseBuildOptions([]string{"-website-root", ".", "-generate-srcset", "-srcset-widths", "480,480"})
		if err == nil {
			t.Fatal("expected an error for duplicate (non-strictly-ascending) widths")
		}
	})

	t.Run("non-integer width rejected", func(t *testing.T) {
		_, err := parseBuildOptions([]string{"-website-root", ".", "-generate-srcset", "-srcset-widths", "480,wide"})
		if err == nil {
			t.Fatal("expected an error for a non-integer width")
		}
	})

	t.Run("non-positive width rejected", func(t *testing.T) {
		_, err := parseBuildOptions([]string{"-website-root", ".", "-generate-srcset", "-srcset-widths", "0,480"})
		if err == nil {
			t.Fatal("expected an error for a non-positive width")
		}
	})

	t.Run("empty widths string rejected", func(t *testing.T) {
		_, err := parseBuildOptions([]string{"-website-root", ".", "-generate-srcset", "-srcset-widths", ""})
		if err == nil {
			t.Fatal("expected an error when no widths remain and the flag is on")
		}
	})

	t.Run("quality out of range rejected", func(t *testing.T) {
		_, err := parseBuildOptions([]string{"-website-root", ".", "-generate-srcset", "-srcset-quality", "101"})
		if err == nil {
			t.Fatal("expected an error for a quality above 100")
		}
	})

	t.Run("negative quality rejected", func(t *testing.T) {
		_, err := parseBuildOptions([]string{"-website-root", ".", "-generate-srcset", "-srcset-quality", "-1"})
		if err == nil {
			t.Fatal("expected an error for a negative quality")
		}
	})

	t.Run("empty cwebp-bin rejected", func(t *testing.T) {
		_, err := parseBuildOptions([]string{"-website-root", ".", "-generate-srcset", "-cwebp-bin", "  "})
		if err == nil {
			t.Fatal("expected an error for a blank -cwebp-bin")
		}
	})

	t.Run("custom cwebp-bin and sizes accepted", func(t *testing.T) {
		opts, err := parseBuildOptions([]string{
			"-website-root", ".", "-generate-srcset",
			"-cwebp-bin", "/usr/local/bin/cwebp",
			"-srcset-sizes", "(max-width: 600px) 100vw, 50vw",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if opts.cwebpBin != "/usr/local/bin/cwebp" {
			t.Errorf("expected custom cwebp-bin, got %q", opts.cwebpBin)
		}
		if opts.srcsetSizes != "(max-width: 600px) 100vw, 50vw" {
			t.Errorf("expected custom sizes, got %q", opts.srcsetSizes)
		}
	})
}

func TestParseBuildOptions_RecaptchaSiteKey(t *testing.T) {
	t.Parallel()

	t.Run("defaults to empty so the site-data value stands", func(t *testing.T) {
		opts, err := parseBuildOptions([]string{"-website-root", "site"})
		if err != nil {
			t.Fatalf("parseBuildOptions() error = %v", err)
		}
		if opts.recaptchaSiteKey != "" {
			t.Fatalf("recaptchaSiteKey = %q, want empty by default", opts.recaptchaSiteKey)
		}
	})

	t.Run("captures the flag value", func(t *testing.T) {
		opts, err := parseBuildOptions([]string{
			"-website-root", "site",
			"-recaptcha-site-key", "6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKhI",
		})
		if err != nil {
			t.Fatalf("parseBuildOptions() error = %v", err)
		}
		if opts.recaptchaSiteKey != "6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKhI" {
			t.Fatalf("recaptchaSiteKey = %q, want the flag value", opts.recaptchaSiteKey)
		}
	})
}

func TestParseBuildOptions_OutputTests(t *testing.T) {
	t.Parallel()
	opts, err := parseBuildOptions([]string{
		"-website-root", "site",
		"-run-output-tests",
		"-output-test-manifest", "tests/release.yaml",
	})
	if err != nil {
		t.Fatalf("parseBuildOptions() error = %v", err)
	}
	if !opts.runOutputTests || opts.outputTestManifest != "tests/release.yaml" {
		t.Fatalf("output test options = %+v, want enabled custom manifest", opts)
	}
}

func TestParseBuildOptions_LQIPDefaultsMatchDefaultLQIPOptions(t *testing.T) {
	t.Parallel()
	opts, err := parseBuildOptions([]string{"-website-root", "site"})
	if err != nil {
		t.Fatalf("parseBuildOptions() error = %v", err)
	}
	if opts.lqip != defaultLQIPOptions() {
		t.Fatalf("lqip defaults = %+v, want %+v", opts.lqip, defaultLQIPOptions())
	}
}

func TestParseBuildOptions_LQIPFlagsOverrideEveryField(t *testing.T) {
	t.Parallel()
	opts, err := parseBuildOptions([]string{
		"-website-root", "site",
		"-lqip-width", "40",
		"-lqip-quality", "35",
		"-lqip-blur", "4.5",
		"-lqip-fade-ms", "120",
		"-lqip-matte", "#201426",
	})
	if err != nil {
		t.Fatalf("parseBuildOptions() error = %v", err)
	}
	want := lqipOptions{
		enabled: true,
		width:   40,
		quality: 35,
		blur:    4.5,
		fadeMS:  120,
		matte:   color.RGBA{R: 0x20, G: 0x14, B: 0x26, A: 0xff},
	}
	if opts.lqip != want {
		t.Fatalf("lqip options = %+v, want %+v", opts.lqip, want)
	}
}

func TestParseBuildOptions_LQIPCanBeDisabled(t *testing.T) {
	t.Parallel()
	opts, err := parseBuildOptions([]string{"-website-root", "site", "-lqip=false"})
	if err != nil {
		t.Fatalf("parseBuildOptions() error = %v", err)
	}
	if opts.lqip.enabled {
		t.Fatal("expected -lqip=false to disable the pass")
	}
}

func TestParseBuildOptions_RejectsBadLQIPValues(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"width past the inline guard", []string{"-lqip-width", "4000"}, "-lqip-width"},
		{"zero width", []string{"-lqip-width", "0"}, "-lqip-width"},
		{"quality past 100", []string{"-lqip-quality", "200"}, "-lqip-quality"},
		{"negative blur", []string{"-lqip-blur", "-2"}, "-lqip-blur"},
		{"negative fade", []string{"-lqip-fade-ms", "-5"}, "-lqip-fade-ms"},
		{"unparseable matte", []string{"-lqip-matte", "papayawhip"}, "-lqip-matte"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, err := parseBuildOptions(append([]string{"-website-root", "site"}, c.args...))
			if err == nil {
				t.Fatalf("expected %s rejected, got nil", c.name)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error should name %s, got: %v", c.want, err)
			}
		})
	}
}

func TestParseBuildOptions_LCPImagePreloadDefaultsOn(t *testing.T) {
	opts, err := parseBuildOptions([]string{"-website-root", "."})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !opts.lcpImagePreload {
		t.Error("expected -lcp-image-preload on by default")
	}
}

func TestParseBuildOptions_LCPImagePreloadOptOut(t *testing.T) {
	opts, err := parseBuildOptions([]string{"-website-root", ".", "-lcp-image-preload=false"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if opts.lcpImagePreload {
		t.Error("expected -lcp-image-preload=false to disable the hint")
	}
}
