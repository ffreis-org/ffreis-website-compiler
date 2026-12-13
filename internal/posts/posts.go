package posts

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/yuin/goldmark"
	meta "github.com/yuin/goldmark-meta"
	"github.com/yuin/goldmark/parser"
)

// PostMeta holds the frontmatter fields parsed from a post's index.md.
type PostMeta struct {
	Title              string
	Date               string
	Slug               string
	Summary            string
	Thumbnail          string // root-relative path: /blog/slug/images/thumb.webp (empty if none)
	Tags               []string
	CanonicalURL       string
	MediumPublished    bool
	AvailableLanguages []string // nil = available in all site languages

	// Draft keeps an unfinished post out of every build that does not pass
	// -include-drafts. Unlike the other frontmatter booleans, a non-boolean
	// value here is a hard parse error rather than being ignored: the
	// `v, ok := fm[k].(bool)` idiom used above silently leaves the field
	// false, and for this one field false means PUBLISH. `draft: "true"` is
	// a plausible thing to type and must not quietly ship the post.
	Draft bool
}

// Post holds the parsed content of a single blog post.
type Post struct {
	Meta     PostMeta
	BodyHTML string // goldmark-rendered HTML, safe to pass to safeHTML template function
	Dir      string // absolute path to the post directory (for media copying)
}

// LoadPostsDir walks postsDir (the posts/ subdirectory of ffreis-posts),
// parses each posts/<slug>/index.md, renders body to HTML, and returns
// posts sorted newest-first by date then slug.
func LoadPostsDir(postsDir string) ([]Post, error) {
	entries, err := os.ReadDir(postsDir)
	if err != nil {
		return nil, fmt.Errorf("reading posts directory %s: %w", postsDir, err)
	}

	var result []Post
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		slug := entry.Name()
		postDir := filepath.Join(postsDir, slug)
		indexPath := filepath.Join(postDir, "index.md")

		if _, err := os.Stat(indexPath); err != nil {
			continue
		}

		raw, err := os.ReadFile(indexPath)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", indexPath, err)
		}

		// Built per post: the media renderer needs this post's slug (to make
		// root-relative URLs) and its directory (to read image dimensions and
		// find video posters on disk).
		md := goldmark.New(
			goldmark.WithExtensions(meta.Meta, mediaExtension{slug: slug, postDir: postDir}),
			goldmark.WithParserOptions(parser.WithAutoHeadingID()),
		)

		context := parser.NewContext()
		var bodyBuf bytes.Buffer
		if err := md.Convert(raw, &bodyBuf, parser.WithContext(context)); err != nil {
			return nil, fmt.Errorf("rendering markdown for %s: %w", slug, err)
		}

		fm := meta.Get(context)
		postMeta, err := parsePostMeta(fm, slug, postDir)
		if err != nil {
			return nil, fmt.Errorf("parsing frontmatter for %s: %w", slug, err)
		}

		result = append(result, Post{
			Meta:     postMeta,
			BodyHTML: bodyBuf.String(),
			Dir:      postDir,
		})
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].Meta.Date != result[j].Meta.Date {
			return result[i].Meta.Date > result[j].Meta.Date
		}
		return result[i].Meta.Slug < result[j].Meta.Slug
	})

	return result, nil
}

func parsePostMeta(fm map[string]any, slug, postDir string) (PostMeta, error) {
	m := PostMeta{Slug: slug}

	if v, ok := fm["title"].(string); ok {
		m.Title = v
	}
	if m.Title == "" {
		return PostMeta{}, fmt.Errorf("missing required frontmatter field 'title'")
	}

	if v, ok := fm["date"].(string); ok {
		m.Date = v
	}
	if m.Date == "" {
		return PostMeta{}, fmt.Errorf("missing required frontmatter field 'date'")
	}

	if v, ok := fm["summary"].(string); ok {
		m.Summary = v
	}
	if v, ok := fm["canonical_url"].(string); ok {
		m.CanonicalURL = v
	}
	if v, ok := fm["medium_published"].(bool); ok {
		m.MediumPublished = v
	}
	if raw, present := fm["draft"]; present {
		v, ok := raw.(bool)
		if !ok {
			return PostMeta{}, fmt.Errorf("frontmatter 'draft' must be a boolean, got %T (%v) -- "+
				"a non-boolean here would be ignored and the post would publish", raw, raw)
		}
		m.Draft = v
	}

	// Validate slug matches directory name
	if slugField, ok := fm["slug"].(string); ok && slugField != "" && slugField != slug {
		return PostMeta{}, fmt.Errorf("frontmatter slug %q does not match directory name %q", slugField, slug)
	}

	// Resolve thumbnail to root-relative path, by the same rules the body
	// renderer applies — an off-site thumbnail URL must not be prefixed into
	// a broken /blog/<slug>/https:/... path.
	if thumbRel, ok := fm["thumbnail"].(string); ok && thumbRel != "" {
		m.Thumbnail = ResolvePostPath(thumbRel, slug)
	}

	m.Tags = parseFMStringSlice(fm, "tags")
	m.AvailableLanguages = parseFMStringSlice(fm, "available_languages")

	return m, nil
}

// parseFMStringSlice extracts a []string from a frontmatter field that contains []any.
// Returns nil if the key is absent or not a slice.
func parseFMStringSlice(fm map[string]any, key string) []string {
	items, ok := fm[key].([]any)
	if !ok {
		return nil
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			result = append(result, s)
		}
	}
	return result
}

// mediaSubdirs are the per-post media directories copied into the build
// output. A post's markdown can reference any path beneath its own directory,
// but only these are published — keeping drafts and sources beside a post
// without shipping them.
var mediaSubdirs = []string{"images", "videos"}

// CopyPostMedia copies each post's media subdirectories into
// outDir/blog/<slug>/<subdir>/ so they are served from the website. A post
// with no such directory is skipped rather than failing the build.
func CopyPostMedia(postList []Post, outDir string) error {
	for _, post := range postList {
		for _, sub := range mediaSubdirs {
			srcDir := filepath.Join(post.Dir, sub)
			if _, err := os.Stat(srcDir); err != nil {
				continue
			}
			destDir := filepath.Join(outDir, "blog", post.Meta.Slug, sub)
			if err := copyDir(srcDir, destDir); err != nil {
				return fmt.Errorf("copying %s for post %s: %w", sub, post.Meta.Slug, err)
			}
		}
	}
	return nil
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFile(path, target)
	})
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644) //nolint:gosec
}

// WithoutDrafts returns the posts not marked draft. The build applies this at
// load time unless -include-drafts is set, so a draft never reaches any
// downstream surface -- listing pages, RSS, the sitemap or site data.
func WithoutDrafts(list []Post) []Post {
	out := make([]Post, 0, len(list))
	for _, p := range list {
		if !p.Meta.Draft {
			out = append(out, p)
		}
	}
	return out
}
