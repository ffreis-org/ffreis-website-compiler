package buildcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ffreis-website-compiler/internal/testutil"
)

// setupDraftProjectsTestSite builds a minimal site with one published and one
// draft project, and returns the website root plus the projects file path.
func setupDraftProjectsTestSite(t *testing.T) (websiteRoot, projectsPath string) {
	t.Helper()
	websiteRoot = newTestWebsiteRoot(t)
	testutil.WriteFiles(t, map[string]string{
		filepath.Join(websiteRoot, "src", "assets", "css", fileMainCSS): mainCSSContent,
		filepath.Join(websiteRoot, "src", "data", fileSiteYAML): `pages:
  projects:
    internal: true
`,
		filepath.Join(websiteRoot, "src", "data", fileSiteContractYAML):            "",
		filepath.Join(websiteRoot, "src", "templates", "pages", "projects.gohtml"): `{{define "page"}}<main>{{range .Items}}<article>{{dig . "title"}}</article>{{end}}</main>{{end}}`,
		filepath.Join(websiteRoot, "src", "templates", "pages", "index.gohtml"):    `{{define "page"}}<main>{{range .SiteData.projects}}<span>{{dig . "title"}}</span>{{end}}</main>{{end}}`,
	})

	projectsPath = filepath.Join(t.TempDir(), "projects.yaml")
	testutil.WriteFiles(t, map[string]string{
		projectsPath: `- title: "Shipped Project"
  description: published
  order: 1
- title: "Unfinished Project"
  description: wip
  order: 2
  draft: true
`,
	})
	return websiteRoot, projectsPath
}

// outputContains reports whether any file under dir contains needle. A draft
// must not survive anywhere in the tree -- not in a detail page, a listing, a
// carousel, a sitemap or a feed -- so the assertion is over the whole output
// rather than one file a future surface could bypass.
func outputContains(t *testing.T, dir, needle string) bool {
	t.Helper()
	found := false
	if err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		b, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(b), needle) {
			found = true
		}
		return nil
	}); err != nil {
		t.Fatalf("walking output: %v", err)
	}
	return found
}

func TestRun_DraftProjectLeavesNoTraceInTheOutputTree(t *testing.T) {
	websiteRoot, projectsPath := setupDraftProjectsTestSite(t)
	outDir := t.TempDir()

	if err := Run([]string{
		flagWebsiteRoot, websiteRoot,
		flagOut, outDir,
		"-projects-file", projectsPath,
	}, testutil.DiscardLogger()); err != nil {
		t.Fatalf(buildRunFailed, err)
	}

	if !outputContains(t, outDir, "Shipped Project") {
		t.Fatal("the published project is missing from the output")
	}
	if outputContains(t, outDir, "Unfinished Project") {
		t.Fatal("a draft project reached the output tree")
	}
}

func TestRun_IncludeDraftsPublishesThem(t *testing.T) {
	websiteRoot, projectsPath := setupDraftProjectsTestSite(t)
	outDir := t.TempDir()

	if err := Run([]string{
		flagWebsiteRoot, websiteRoot,
		flagOut, outDir,
		"-projects-file", projectsPath,
		"-include-drafts",
	}, testutil.DiscardLogger()); err != nil {
		t.Fatalf(buildRunFailed, err)
	}

	if !outputContains(t, outDir, "Unfinished Project") {
		t.Fatal("-include-drafts did not publish the draft")
	}
}
