package buildcmd

import (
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
