package buildcmd

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ffreis-website-compiler/internal/flagregistry"
)

// registryRelPath is where a website declares its flag registry, relative to
// -website-root. Discovered automatically, like sitemap.yaml.
const registryRelPath = "flags/flags.json"

// knownSections is the closed set of content sections the compiler can gate,
// derived from sectionTable rather than restated. sectionTable's own doc
// comment names itself the single source of truth every gating mechanism
// resolves against, and a second hardcoded list here had already drifted from
// it -- it omitted "listings", so no site could ever declare a gate for a
// section the compiler does in fact gate, and declaring one would have been
// rejected as unknown.
//
// Adding a section to sectionTable without declaring its gate in the registry
// of a site that HAS ADOPTED section gating makes that site's build fail until
// the gate is declared. That is the point: once a site gates sections, an
// undeclared point of variation is a defect, not a default. Coverage is not
// demanded of a site that declares no section gate at all -- see
// resolveSectionGates for why the file existing is not adoption.
func knownSections() []string {
	names := make([]string, 0, len(sectionTable))
	for _, s := range sectionTable {
		names = append(names, s.name)
	}
	sort.Strings(names)
	return names
}

// findFlagRegistry returns the path to the website's flag registry, or "" when
// the site does not declare one (sites that have not adopted the registry yet).
func findFlagRegistry(websiteRoot string) string {
	path := filepath.Join(websiteRoot, registryRelPath)
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

// resolveSectionGates computes the list of content sections to disable for this
// build, from the site's declared registry defaults plus the per-environment
// overrides the deployer passes.
//
// Three modes, and what separates them is the DECLARATION, not the file:
//
//   - No registry (legacy): sections are ON unless -disable-sections names them.
//     The safe state requires configuration, so dropping the config re-enables
//     everything. Kept only for sites that have not declared a registry yet.
//
//   - Registry present, no section_<name> gate in it: the site has not adopted
//     section gating, and behaves exactly like the legacy mode above.
//     flags/flags.json is the FLEET-WIDE flag registry — it enumerates every
//     deliberate point of variation in a project, adapters and env-bound values
//     and seams included (see internal/flagregistry's package doc). Most repos
//     that carry one have nothing to do with content sections, so reading its
//     mere existence as adoption failed builds that had declared nothing of the
//     sort: ffreis-markforge-maker and ffreis-markforge-detector-web, whose
//     registries hold only adapter and value flags, were rejected for omitting
//     gates they never claimed. This mirrors internal/conventions, where the
//     declaration IS the adoption event: a site adopts a rule by naming it in
//     conventions.yaml, and a conventions.yaml that names none adopts none.
//
//   - One or more section_<name> gates declared (fail-closed): the site HAS
//     adopted section gating, so every known section's default must come from
//     its declared gate — a partial declaration is a hard error, because the
//     section left out would silently fall back to "published". Losing the
//     per-environment override falls back to the declared default — for a
//     not-ready section that default is off, so a config that goes missing
//     cannot publish it.
//
// disable always beats enable: between two contradictory instructions, the one
// that ships less is the safe one.
func resolveSectionGates(registryPath string, enable, disable []string) ([]string, error) {
	if registryPath == "" {
		if len(enable) > 0 {
			return nil, fmt.Errorf(
				"-enable-sections %q requires a flag registry at <website-root>/%s; "+
					"without one, sections default to enabled and -enable-sections is meaningless",
				strings.Join(enable, ","), registryRelPath,
			)
		}
		return append([]string(nil), disable...), nil
	}

	reg, err := flagregistry.Load(registryPath)
	if err != nil {
		return nil, err
	}
	gates, err := reg.SectionGates()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", registryPath, err)
	}

	// A registry that declares no section gate at all has not adopted section
	// gating — legacy behaviour, and no coverage demanded of it. The error below
	// deliberately does not reuse the "requires a flag registry at ..." wording:
	// the registry is right there, what is missing is a declaration inside it.
	if len(gates) == 0 {
		if len(enable) > 0 {
			return nil, fmt.Errorf(
				"-enable-sections %q needs declared section gates, but %s declares none; "+
					"to adopt section gating declare a %s<name> gate flag (boolean default) "+
					"for every known section (%s)",
				strings.Join(enable, ","), registryPath,
				flagregistry.SectionGatePrefix, strings.Join(knownSections(), ", "),
			)
		}
		return append([]string(nil), disable...), nil
	}

	if err := validateGateCoverage(registryPath, gates); err != nil {
		return nil, err
	}
	// enable first, then disable, so disable wins on conflict.
	if err := applyGateOverrides(gates, enable, true, "-enable-sections", registryPath); err != nil {
		return nil, err
	}
	if err := applyGateOverrides(gates, disable, false, "-disable-sections", registryPath); err != nil {
		return nil, err
	}

	var disabled []string
	for name, enabled := range gates {
		if !enabled {
			disabled = append(disabled, name)
		}
	}
	sort.Strings(disabled)
	return disabled, nil
}

// validateGateCoverage requires a registry that has adopted section gating to
// declare exactly the known sections: no missing gate (which would silently
// re-enable a section) and no gate for a section the compiler does not know (a
// dangling declaration that would never be read). Only reached once at least
// one section_<name> gate is declared — resolveSectionGates short-circuits a
// registry that declares none, which has adopted nothing to be partial about.
func validateGateCoverage(registryPath string, gates map[string]bool) error {
	var missing []string
	for _, name := range knownSections() {
		if _, ok := gates[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf(
			"%s declares section gates but is missing gate flags for section(s) %s; "+
				"declare %s%s so the shipped state is explicit",
			registryPath, strings.Join(missing, ", "),
			flagregistry.SectionGatePrefix, missing[0],
		)
	}

	sections := knownSections()
	known := make(map[string]bool, len(sections))
	for _, name := range sections {
		known[name] = true
	}
	var dangling []string
	for name := range gates {
		if !known[name] {
			dangling = append(dangling, name)
		}
	}
	if len(dangling) > 0 {
		sort.Strings(dangling)
		return fmt.Errorf(
			"%s declares gate flag(s) for unknown section(s) %s; known sections are %s",
			registryPath, strings.Join(dangling, ", "), strings.Join(sections, ", "),
		)
	}
	return nil
}

// applyGateOverrides sets the named sections to value, rejecting any name the
// registry does not declare so a typo fails the build instead of silently
// leaving the declared default in place.
func applyGateOverrides(gates map[string]bool, names []string, value bool, flagName, registryPath string) error {
	for _, name := range names {
		if _, ok := gates[name]; !ok {
			return fmt.Errorf(
				"%s names section %q, which is not declared in %s; declare %s%s or fix the name",
				flagName, name, registryPath, flagregistry.SectionGatePrefix, name,
			)
		}
		gates[name] = value
	}
	return nil
}
