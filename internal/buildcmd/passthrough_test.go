package buildcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyStaticAssets_PassthroughCopiesExtraFile(t *testing.T) {
	srcRoot := t.TempDir()
	dstRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcRoot, "embed.html"), []byte("<p>demo</p>"), 0o644); err != nil {
		t.Fatalf("writing fixture file: %v", err)
	}

	if err := copyStaticAssets(srcRoot, dstRoot, []string{"embed.html"}); err != nil {
		t.Fatalf("copyStaticAssets: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dstRoot, "embed.html"))
	if err != nil {
		t.Fatalf("expected embed.html copied to output, got error: %v", err)
	}
	if string(got) != "<p>demo</p>" {
		t.Errorf("content = %q, want <p>demo</p>", got)
	}
}

func TestCopyStaticAssets_PassthroughCopiesExtraDirectory(t *testing.T) {
	srcRoot := t.TempDir()
	dstRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcRoot, "extra", "nested"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "extra", "nested", "file.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatalf("writing fixture file: %v", err)
	}

	if err := copyStaticAssets(srcRoot, dstRoot, []string{"extra"}); err != nil {
		t.Fatalf("copyStaticAssets: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dstRoot, "extra", "nested", "file.txt")); err != nil {
		t.Errorf("expected extra/nested/file.txt copied to output, got: %v", err)
	}
}

// A declared path that isn't there used to be dropped silently, which hid the
// mistake twice over: the file never reached dist, and linkcheck exempted an
// <a href> to it on the strength of the same declaration, so a typo shipped a
// dead link no gate caught. The well-known list keeps its old tolerance; see
// TestCopyStaticAssets_MissingWellKnownFileIsStillNotAnError below.
func TestCopyStaticAssets_PassthroughMissingPathIsAnError(t *testing.T) {
	srcRoot := t.TempDir()
	dstRoot := t.TempDir()

	err := copyStaticAssets(srcRoot, dstRoot, []string{"does-not-exist.html"})
	if err == nil {
		t.Fatal("expected a missing passthrough path to fail the build, got nil")
	}
	if !strings.Contains(err.Error(), "does-not-exist.html") {
		t.Errorf("expected the offending path in the error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "-passthrough-files") {
		t.Errorf("expected the error to name the flag that declared it, got: %v", err)
	}
}

// The error names the assets dir the entries were resolved against: these paths
// are assets-dir-relative, so "portfolio.pdf not found" is unactionable without
// saying which directory was searched.
func TestCopyStaticAssets_PassthroughErrorNamesTheAssetsDir(t *testing.T) {
	srcRoot := t.TempDir()
	dstRoot := t.TempDir()

	err := copyStaticAssets(srcRoot, dstRoot, []string{"nope.pdf"})
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), srcRoot) {
		t.Errorf("expected the assets dir %q in the error, got: %v", srcRoot, err)
	}
}

// Reported together rather than one per build, so fixing three typos takes one
// build and not three.
func TestCopyStaticAssets_PassthroughReportsAllMissingPathsAtOnce(t *testing.T) {
	srcRoot := t.TempDir()
	dstRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcRoot, "present.pdf"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := copyStaticAssets(srcRoot, dstRoot, []string{"gone-a.pdf", "present.pdf", "gone-b.pdf"})
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"gone-a.pdf", "gone-b.pdf"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q in the error, got: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "present.pdf") {
		t.Errorf("did not expect the path that exists to be reported, got: %v", err)
	}
}

// The hardcoded well-known list stays tolerant — a site may ship none of these,
// and nothing declared them. Only -passthrough-files became strict.
func TestCopyStaticAssets_MissingWellKnownFileIsStillNotAnError(t *testing.T) {
	srcRoot := t.TempDir()
	dstRoot := t.TempDir()

	if err := copyStaticAssets(srcRoot, dstRoot, nil); err != nil {
		t.Fatalf("expected an assets dir with no well-known files to be fine, got: %v", err)
	}
}

func TestClassifyPassthroughPaths(t *testing.T) {
	srcRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcRoot, "a-file.html"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcRoot, "a-dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	dirs, files, err := classifyPassthroughPaths(srcRoot, []string{"a-file.html", "a-dir"})
	if err != nil {
		t.Fatalf("classifyPassthroughPaths: %v", err)
	}
	if len(dirs) != 1 || dirs[0] != "a-dir" {
		t.Errorf("dirs = %v, want [a-dir]", dirs)
	}
	if len(files) != 1 || files[0] != "a-file.html" {
		t.Errorf("files = %v, want [a-file.html]", files)
	}
}

func TestClassifyPassthroughPaths_MissingEntryErrorsInsteadOfBeingDropped(t *testing.T) {
	srcRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcRoot, "a-file.html"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	dirs, files, err := classifyPassthroughPaths(srcRoot, []string{"a-file.html", "missing"})
	if err == nil {
		t.Fatal("expected an error for the missing entry, got nil")
	}
	if dirs != nil || files != nil {
		t.Errorf("expected no partial classification on error, got dirs=%v files=%v", dirs, files)
	}
}
