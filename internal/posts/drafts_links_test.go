package posts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPostsDir_ParsesDraftFrontmatter(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []struct{ slug, draft string }{
		{"published-post", ""},
		{"work-in-progress", "draft: true\n"},
	} {
		postDir := filepath.Join(dir, p.slug)
		if err := os.MkdirAll(postDir, 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		body := "---\ntitle: \"T\"\ndate: \"2026-08-01\"\n" + p.draft + "---\n\nBody.\n"
		if err := os.WriteFile(filepath.Join(postDir, "index.md"), []byte(body), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	loaded, err := LoadPostsDir(dir)
	if err != nil {
		t.Fatalf("LoadPostsDir: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("loaded %d posts, want 2", len(loaded))
	}

	kept := WithoutDrafts(loaded)
	if len(kept) != 1 || kept[0].Meta.Slug != "published-post" {
		t.Fatalf("kept = %v, want only the published post", kept)
	}
}

// draft exists to keep a post unpublished, so a value that fails the type check
// must not quietly mean "not a draft".

func TestLoadPostsDir_RejectsNonBooleanDraft(t *testing.T) {
	dir := t.TempDir()
	postDir := filepath.Join(dir, "typo-draft")
	if err := os.MkdirAll(postDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	body := "---\ntitle: \"T\"\ndate: \"2026-08-01\"\ndraft: \"yes\"\n---\n\nBody.\n"
	if err := os.WriteFile(filepath.Join(postDir, "index.md"), []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	_, err := LoadPostsDir(dir)
	if err == nil || !strings.Contains(err.Error(), "'draft' must be a boolean") {
		t.Fatalf("err = %v, want a non-boolean draft rejection", err)
	}
}

// Same invariant as projects and courses, reached a different way: post
// frontmatter arrives untyped, so a value that is not a YAML boolean is an
// error rather than being coerced. Either outcome is safe; a post that quietly
// becomes publishable is not.

func TestLoadPostsDir_DraftIsNeverSilentlyFalse(t *testing.T) {
	for _, value := range []string{`yes`, `"yes"`, `on`, `"true"`, `1`, `True`, `TRUE`, `true`} {
		t.Run(value, func(t *testing.T) {
			dir := t.TempDir()
			postDir := filepath.Join(dir, "probe")
			if err := os.MkdirAll(postDir, 0o750); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			body := "---\ntitle: \"T\"\ndate: \"2026-08-01\"\ndraft: " + value + "\n---\n\nBody.\n"
			if err := os.WriteFile(filepath.Join(postDir, "index.md"), []byte(body), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}

			loaded, err := LoadPostsDir(dir)
			if err != nil {
				return // rejected outright — also safe
			}
			if !loaded[0].Meta.Draft {
				t.Fatalf("draft: %s parsed as NOT a draft — the post would publish", value)
			}
		})
	}
}

// ── CopyPostImages ──────────────────────────────────────────────────────────

// Post images are referenced as ./images/x.webp and rewritten to
// /blog/<slug>/images/x.webp, so the copy is what makes those URLs resolve. A
// silently skipped copy is a broken image on a live page.
