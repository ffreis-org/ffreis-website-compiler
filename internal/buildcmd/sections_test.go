package buildcmd

import (
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/sitemap"

	"ffreis-website-compiler/internal/sitegen"
)

func TestSectionEnabled_DefaultsToEnabledWhenAbsent(t *testing.T) {
	if !sectionEnabled(map[string]any{}, "blog") {
		t.Fatal("section with no sections map should default to enabled")
	}
	sd := map[string]any{"sections": map[string]any{"courses": true}}
	if !sectionEnabled(sd, "blog") {
		t.Fatal("section absent from sections map should default to enabled")
	}
}

func TestSectionEnabled_RespectsFalse(t *testing.T) {
	sd := map[string]any{"sections": map[string]any{"blog": false, "courses": true}}
	if sectionEnabled(sd, "blog") {
		t.Fatal("blog explicitly false must be disabled")
	}
	if !sectionEnabled(sd, "courses") {
		t.Fatal("courses explicitly true must be enabled")
	}
}

func TestFilterInternalPages_DropsDisabledSectionPages(t *testing.T) {
	pages := []sitegen.PageTemplate{
		{Name: "index"}, {Name: "about"},
		{Name: "blog"}, {Name: "post"},
		{Name: "courses"}, {Name: "projects"},
		{Name: "listings"}, {Name: "listing"},
		{Name: "support"},
	}
	sd := map[string]any{"sections": map[string]any{"blog": false, "courses": false, "projects": true, "listings": false, "support": false}}

	got := filterInternalPages(pages, sd)
	names := map[string]bool{}
	for _, p := range got {
		names[p.Name] = true
	}
	for _, dropped := range []string{"blog", "post", "courses", "listings", "listing", "support"} {
		if names[dropped] {
			t.Errorf("disabled-section page %q should have been dropped", dropped)
		}
	}
	for _, kept := range []string{"index", "about", "projects"} {
		if !names[kept] {
			t.Errorf("page %q should have been kept", kept)
		}
	}
}

func TestFilterDisabledSectionURLs_DropsMatchingPaths(t *testing.T) {
	urls := []sitemap.URLItem{
		{Path: "/"}, {Path: "/about/"},
		{Path: "/blog/"}, {Path: "/courses/"}, {Path: "/projects/"}, {Path: "/listings/"},
		{Path: "/support/"},
	}
	sd := map[string]any{"sections": map[string]any{"blog": false, "courses": false, "projects": true, "listings": false, "support": false}}

	got := filterDisabledSectionURLs(urls, sd)
	kept := map[string]bool{}
	for _, u := range got {
		kept[u.Path] = true
	}
	if kept["/blog/"] || kept["/courses/"] || kept["/listings/"] || kept["/support/"] {
		t.Error("disabled-section sitemap paths should be dropped")
	}
	for _, want := range []string{"/", "/about/", "/projects/"} {
		if !kept[want] {
			t.Errorf("path %q should have been kept", want)
		}
	}
}

func TestSectionForPath(t *testing.T) {
	cases := map[string]string{
		"/blog/": "blog", "/blog/a-post/": "blog", "/pt/blog/": "blog", "/en/courses/": "courses",
		"/courses/": "courses", "/projects/": "projects", "/pt/projects/": "projects",
		"/listings/": "listings", "/listings/some-id/": "listings", "/pt/listings/": "listings",
		"/support/": "support", "/pt/support/": "support", "/en/support/": "support",
		"/": "", "/about/": "", "/blogging/": "", "/pt/about/": "", "/listing/": "",
		"/supporters/": "",
	}
	for path, want := range cases {
		if got := sectionForPath(path); got != want {
			t.Errorf("sectionForPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestPageSection(t *testing.T) {
	cases := map[string]string{
		"blog": "blog", "post": "blog",
		"projects": "projects",
		"courses":  "courses",
		"listings": "listings", "listing": "listings",
		"support": "support",
		"index":   "", "about": "",
	}
	for name, want := range cases {
		if got := pageSection(name); got != want {
			t.Errorf("pageSection(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestSectionNames_MatchesTable(t *testing.T) {
	got := sectionNames()
	if len(got) != len(sectionTable) {
		t.Fatalf("sectionNames() returned %d names, want %d (one per table entry)", len(got), len(sectionTable))
	}
	for i, s := range sectionTable {
		if got[i] != s.name {
			t.Errorf("sectionNames()[%d] = %q, want %q", i, got[i], s.name)
		}
	}
}

func TestPruneDisabledSectionData_ClearsStaleListingsCarouselData(t *testing.T) {
	sd := map[string]any{
		"listings": []any{map[string]any{"id": "stale", "title": "Stale"}},
	}
	pruneDisabledSectionData(sd, []string{"listings"})

	got, ok := sd["listings"].([]any)
	if !ok {
		t.Fatalf("expected siteData[\"listings\"] to remain a []any, got %T", sd["listings"])
	}
	if len(got) != 0 {
		t.Errorf("expected stale listings carousel data to be cleared, got %v", got)
	}
}

// TestPruneDisabledSectionData_DropsDisabledSectionLinks covers the half of
// section-disabling that filterInternalPages does not: a disabled section's
// pages stop being emitted, but the nav list and the human sitemap page's link
// list are plain site data that templates render unconditionally. If these are
// not pruned the build still succeeds and ships links to pages that 404, which
// the internal link checker then flags.
func TestPruneDisabledSectionData_DropsDisabledSectionLinks(t *testing.T) {
	link := func(href string) any { return map[string]any{"href": href, "label": href} }
	sd := map[string]any{
		"nav": []any{link("/"), link("/support/"), link("/contact/")},
		"pages": map[string]any{
			"sitemap": map[string]any{
				"links": []any{link("/about/"), link("/support/"), link("/blog/")},
			},
		},
	}
	pruneDisabledSectionData(sd, []string{"support"})

	hrefs := func(v any) []string {
		items, _ := v.([]any)
		out := make([]string, 0, len(items))
		for _, it := range items {
			m, _ := it.(map[string]any)
			h, _ := m["href"].(string)
			out = append(out, h)
		}
		return out
	}
	for _, tc := range []struct {
		what string
		got  []string
		want []string
	}{
		{"nav", hrefs(sd["nav"]), []string{"/", "/contact/"}},
		{"sitemap links", hrefs(sd["pages"].(map[string]any)["sitemap"].(map[string]any)["links"]), []string{"/about/", "/blog/"}},
	} {
		if len(tc.got) != len(tc.want) {
			t.Errorf("%s = %v, want %v", tc.what, tc.got, tc.want)
			continue
		}
		for i := range tc.want {
			if tc.got[i] != tc.want[i] {
				t.Errorf("%s = %v, want %v", tc.what, tc.got, tc.want)
				break
			}
		}
	}
}

func TestPruneDisabledSectionData_LeavesListingsUntouchedWhenNotDisabled(t *testing.T) {
	sd := map[string]any{
		"listings": []any{map[string]any{"id": "kept", "title": "Kept"}},
	}
	pruneDisabledSectionData(sd, []string{"blog"})

	got, ok := sd["listings"].([]any)
	if !ok || len(got) != 1 {
		t.Errorf("expected listings data to be untouched when listings is not disabled, got %v", sd["listings"])
	}
}

// TestSectionNames_MatchesInternalRegistry locks the exported accessor the
// `version --json` capability manifest reads to the same section table the
// -disable-sections flag and pageSection/sectionForPath use. A consumer CI
// script feature-detects against this list, so it going empty or drifting
// from the real registry would be acted on as fact.
func TestSectionNames_MatchesInternalRegistry(t *testing.T) {
	got := SectionNames()

	if len(got) == 0 {
		t.Fatal("SectionNames() is empty — the capability manifest would advertise no sections")
	}

	want := sectionNames()
	if len(got) != len(want) {
		t.Fatalf("SectionNames() = %v, want the internal registry %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("SectionNames()[%d] = %q, want %q (table order must be preserved)", i, got[i], want[i])
		}
	}

	// Spot-check a section that must exist for the manifest to be useful.
	found := false
	for _, name := range got {
		if name == "blog" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("SectionNames() = %v, expected it to include \"blog\"", got)
	}
}
