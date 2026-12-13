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
