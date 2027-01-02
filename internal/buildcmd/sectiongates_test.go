package buildcmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ffreisRegistry mirrors the shape ffreis-website declares: every known section
// gated, all off by default because none is production-ready. The gate list
// must cover every entry in sectionTable -- knownSections() derives from it,
// so a section added there without a gate here fails coverage validation,
// which is the behaviour TestResolveSectionGates_MissingGateIsAnError pins.
const ffreisRegistry = `{
  "version": 1,
  "project": "ffreis-website",
  "flags": [
    {"name": "section_blog",     "kind": "gate", "category": "content", "binding": "compile", "effect": "toggle", "default": false},
    {"name": "section_courses",  "kind": "gate", "category": "content", "binding": "compile", "effect": "toggle", "default": false},
    {"name": "section_projects", "kind": "gate", "category": "content", "binding": "compile", "effect": "toggle", "default": false},
    {"name": "section_listings", "kind": "gate", "category": "content", "binding": "compile", "effect": "toggle", "default": false},
    {"name": "section_support",  "kind": "gate", "category": "content", "binding": "compile", "effect": "toggle", "default": false}
  ]
}`

// markforgeRegistry mirrors the shape ffreis-markforge-maker and
// ffreis-markforge-detector-web actually declare: a fleet-wide flag registry of
// adapters, env-bound values and a feature kill switch, and not one section_*
// gate among them. flags/flags.json enumerates every deliberate point of
// variation in a project, so a repo can carry a full registry and have never
// heard of content-section gating -- which is why the file existing cannot be
// read as adoption. Note detector_backend's default is the STRING "mock": a
// non-boolean default is fatal for a section gate, so a registry like this one
// passing at all proves the gate checks are not applied to non-section flags.
const markforgeRegistry = `{
  "version": 1,
  "project": "ffreis-markforge-maker",
  "flags": [
    {"name": "detector_backend", "kind": "adapter", "category": "api",     "binding": "runtime", "effect": "route",  "options": ["mock", "engine"],      "default": "mock",     "env": "DETECTOR_BACKEND", "scope": "env", "seam": "markforge-web/src/detector.rs"},
    {"name": "maker_store",      "kind": "adapter", "category": "data",    "binding": "runtime", "effect": "route",  "options": ["memory", "dynamodb"],  "default": "memory",   "env": "MAKER_STORE",      "scope": "env", "seam": "markforge-web/src/state.rs"},
    {"name": "engine_profile",   "kind": "value",   "category": "model",   "binding": "runtime", "effect": "route",  "options": ["preview", "standard"], "default": "standard", "env": "ENGINE_PROFILE",   "scope": "env", "seam": "markforge-web/src/state.rs"},
    {"name": "detector_api_base","kind": "value",   "category": "api",     "binding": "runtime", "effect": "route",  "default": "http://localhost:3000", "env": "DETECTOR_API_BASE", "scope": "env", "seam": "markforge-web/src/api.rs"},
    {"name": "videoseal_detector","kind": "gate",   "category": "feature", "binding": "runtime", "effect": "toggle", "default": false,                   "env": "VIDEOSEAL_DETECTOR", "scope": "env", "seam": "markforge-lab/src/benchmark.rs"}
  ]
}`

func registryAt(t *testing.T, body string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "flags"), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(root, registryRelPath)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	return path
}

func mustResolve(t *testing.T, registry string, enable, disable []string) []string {
	t.Helper()
	got, err := resolveSectionGates(registry, enable, disable)
	if err != nil {
		t.Fatalf("resolveSectionGates: %v", err)
	}
	return got
}

// The landmine: a prod build whose per-environment section config goes missing
// — dropped in a promote, lost in a branch divergence — must not publish
// not-ready sections. With a registry, no overrides means the declared
// defaults, which are off.
func TestResolveSectionGates_NoOverridesKeepsDeclaredDefaultsOff(t *testing.T) {
	got := mustResolve(t, registryAt(t, ffreisRegistry), nil, nil)
	want := []string{"blog", "courses", "listings", "projects", "support"}
	if !slices.Equal(got, want) {
		t.Fatalf("disabled = %v, want %v — a build with no section config must ship nothing not-ready", got, want)
	}
}

// The control for the test above: identical inputs with no registry produce the
// opposite result. This is precisely the old behaviour, and precisely why the
// registry exists — without it, absent config means "publish everything".
func TestResolveSectionGates_LegacyNoRegistryDefaultsEverythingOn(t *testing.T) {
	got := mustResolve(t, "", nil, nil)
	if len(got) != 0 {
		t.Fatalf("disabled = %v, want none: without a registry, absent config enables every section", got)
	}
}

func TestResolveSectionGates_EnableOptsSectionsInPerEnvironment(t *testing.T) {
	got := mustResolve(t, registryAt(t, ffreisRegistry), []string{"blog", "projects"}, nil)
	if !slices.Equal(got, []string{"courses", "listings", "support"}) {
		t.Fatalf("disabled = %v, want [courses listings support]", got)
	}
}

// Between two contradictory instructions the one that ships less wins.
func TestResolveSectionGates_DisableBeatsEnable(t *testing.T) {
	got := mustResolve(t, registryAt(t, ffreisRegistry), []string{"blog"}, []string{"blog"})
	if !slices.Contains(got, "blog") {
		t.Fatalf("disabled = %v, want blog disabled when both enabled and disabled", got)
	}
}

func TestResolveSectionGates_LegacyPassesDisableListThrough(t *testing.T) {
	got := mustResolve(t, "", nil, []string{"blog", "courses"})
	if !slices.Equal(got, []string{"blog", "courses"}) {
		t.Fatalf("disabled = %v, want [blog courses]", got)
	}
}

func TestResolveSectionGates_EnableWithoutRegistryIsAnError(t *testing.T) {
	_, err := resolveSectionGates("", []string{"blog"}, nil)
	if err == nil || !strings.Contains(err.Error(), "requires a flag registry") {
		t.Fatalf("err = %v, want a registry-required error", err)
	}
}

// A typo must fail the build, not silently leave the declared default standing.
func TestResolveSectionGates_UnknownSectionNameIsAnError(t *testing.T) {
	for _, tc := range []struct{ name, section string }{
		{"enable", "blogs"},
		{"disable", "projekts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var enable, disable []string
			if tc.name == "enable" {
				enable = []string{tc.section}
			} else {
				disable = []string{tc.section}
			}
			_, err := resolveSectionGates(registryAt(t, ffreisRegistry), enable, disable)
			if err == nil || !strings.Contains(err.Error(), tc.section) {
				t.Fatalf("err = %v, want an error naming %q", err, tc.section)
			}
		})
	}
}

// A registry that forgets a section would let that section fall back to "on".
// Declaring one gate IS the adoption event, so a site that declares section_blog
// and stops there has adopted section gating and owes the rest of the table --
// this is the fail-closed guarantee, and it is deliberately NOT weakened by the
// markforge fix below (which only spares registries declaring no gate at all).
func TestResolveSectionGates_IncompleteRegistryIsAnError(t *testing.T) {
	incomplete := `{"version": 1, "flags": [
	  {"name": "section_blog", "kind": "gate", "category": "content", "binding": "compile", "effect": "toggle", "default": false}
	]}`
	_, err := resolveSectionGates(registryAt(t, incomplete), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "missing gate flags") {
		t.Fatalf("err = %v, want a missing-gate error", err)
	}
	for _, want := range []string{"courses", "listings", "projects"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to name the missing section %q", err, want)
		}
	}
}

// The CI regression this guards: ffreis-markforge-maker and
// ffreis-markforge-detector-web both carry a registry of pure adapter/value
// flags and no section_* gate, and both site builds failed with "missing gate
// flags for section(s) blog, courses, listings, projects". The mechanism was
// that SectionGates() returns an EMPTY map when nothing carries the prefix, and
// the coverage check then reports every known section as missing. A registry is
// not an adoption: the declaration is.
func TestResolveSectionGates_RegistryWithNoSectionGatesKeepsLegacyBehaviour(t *testing.T) {
	for _, tc := range []struct {
		name    string
		disable []string
		want    []string
	}{
		{"no overrides leaves every section on", nil, nil},
		{"disable list passes through", []string{"blog", "courses"}, []string{"blog", "courses"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := mustResolve(t, registryAt(t, markforgeRegistry), nil, tc.disable)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("disabled = %v, want %v — a registry declaring no section gate has adopted no gating", got, tc.want)
			}
		})
	}
}

// -enable-sections against a registry that declares no gates is still an error
// (there is no declared default to override), but the message must not claim the
// registry is absent — it is right there, and sending someone to create a file
// they already have is how a clear failure becomes a confusing one.
func TestResolveSectionGates_EnableWithNoDeclaredGatesNamesWhatToDeclare(t *testing.T) {
	registry := registryAt(t, markforgeRegistry)
	_, err := resolveSectionGates(registry, []string{"blog"}, nil)
	if err == nil {
		t.Fatalf("err = nil, want an error: there is no declared gate for -enable-sections to override")
	}
	if strings.Contains(err.Error(), "requires a flag registry") {
		t.Errorf("err = %v, must not claim the registry is missing — it is at %s", err, registry)
	}
	for _, want := range []string{registry, "declares none", "section_<name>"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to mention %q so the fix is obvious", err, want)
		}
	}
}

// The adopted path, unchanged: every gate declared, overrides still applied
// enable-then-disable so disable wins on the section named by both. "listings"
// and "support" are in neither override list, so they keep their declared
// default of off -- which is the third thing this asserts.
func TestResolveSectionGates_FullyDeclaredRegistryStillAppliesOverrides(t *testing.T) {
	got := mustResolve(t, registryAt(t, ffreisRegistry), []string{"blog", "courses", "projects"}, []string{"courses"})
	want := []string{"courses", "listings", "support"}
	if !slices.Equal(got, want) {
		t.Fatalf("disabled = %v, want %v — enable opts in, disable beats enable, undeclared overrides keep their default", got, want)
	}
}

func TestResolveSectionGates_DanglingGateIsAnError(t *testing.T) {
	dangling := `{"version": 1, "flags": [
	  {"name": "section_blog",     "kind": "gate", "category": "content", "binding": "compile", "effect": "toggle", "default": false},
	  {"name": "section_courses",  "kind": "gate", "category": "content", "binding": "compile", "effect": "toggle", "default": false},
	  {"name": "section_projects", "kind": "gate", "category": "content", "binding": "compile", "effect": "toggle", "default": false},
	  {"name": "section_listings", "kind": "gate", "category": "content", "binding": "compile", "effect": "toggle", "default": false},
	  {"name": "section_support",  "kind": "gate", "category": "content", "binding": "compile", "effect": "toggle", "default": false},
	  {"name": "section_podcast",  "kind": "gate", "category": "content", "binding": "compile", "effect": "toggle", "default": false}
	]}`
	_, err := resolveSectionGates(registryAt(t, dangling), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "podcast") {
		t.Fatalf("err = %v, want an error naming the dangling gate", err)
	}
}

func TestFindFlagRegistry(t *testing.T) {
	path := registryAt(t, ffreisRegistry)
	root := filepath.Dir(filepath.Dir(path))
	if got := findFlagRegistry(root); got != path {
		t.Errorf("findFlagRegistry = %q, want %q", got, path)
	}
	if got := findFlagRegistry(t.TempDir()); got != "" {
		t.Errorf("findFlagRegistry on a site with no registry = %q, want empty", got)
	}
}
