package sitegen

import (
	"fmt"
	"sort"
)

// Declared display order for a site-data collection.
//
// A site's content collections -- a portfolio's projects, a gallery's
// paintings, a showcase's sites -- need an order that is neither alphabetical
// nor file order, and which an author can state per item rather than by
// shuffling a list. The fleet already settled on the word for that in Go:
// internal/projects and internal/courses both sort by an `order` field. These
// two helpers bring the same idea to collections that live in site data and
// are rendered straight from a template, where no Go loader is involved.
//
// WHY THESE HAVE TO BE HELPERS AT ALL
// html/template cannot sort. Its builtins offer no ordering primitive, and a
// `range` walks a map in sorted-KEY order, which is alphabetical and almost
// never display order. Before these existed, every such collection carried a
// hand-maintained parallel list of slugs -- `project_order`, `watercolor_order`
// and so on -- that templates ranged instead, and the real risk was never that
// the list was wrong on the day it was written but that it drifted from the
// collection it ordered: add an item, forget the list, and the item silently
// never renders. These helpers delete that whole class of bug by making the
// collection its own source of order.
//
// `weight`: lowest first. Ties, and items that share a weight, fall back to
// the map key (or the entry's id/title) so the result is always total and
// stable -- a build must not reorder between runs. The convention in the data
// repos is to leave gaps (10, 20, 30) so an item can be slotted between two
// others without renumbering, but nothing here requires it.
//
// A missing or non-integer weight is a hard error rather than a silent
// "sorts last". An unordered item in an ordered collection is a mistake every
// time, and a template error names the collection and the offending key,
// where a quiet default would just render the page subtly wrong.

// asMap and asSlice normalise the two forms every site-data value arrives in.
// The build renders each page twice -- once through the access tracer, which
// wraps every map and slice in tracedMap/tracedSlice so it can record which
// paths templates actually read, and once plainly. A helper that only
// understood the plain forms would work in the real render and fail the trace
// pass, which is exactly how this was caught: "expected a map of items, got
// sitegen.tracedMap". `dig` normalises the same way (see descend).
func asMap(value any) (map[string]any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		return typed, true
	case tracedMap:
		return map[string]any(typed), true
	default:
		return nil, false
	}
}

func asSlice(value any) ([]any, bool) {
	switch typed := value.(type) {
	case []any:
		return typed, true
	case tracedSlice:
		return []any(typed), true
	default:
		return nil, false
	}
}

// weightOf extracts an entry's `weight`. YAML integers decode as int, but a
// value that has been through JSON (an exported/re-imported layer) arrives as
// float64, so both are accepted. label is used only to build the error.
func weightOf(entry any, label string) (float64, error) {
	fields, ok := asMap(entry)
	if !ok {
		return 0, fmt.Errorf("sortedByWeight: %s is not a map (got %T), so it has no weight", label, entry)
	}
	switch w := fields["weight"].(type) {
	case int:
		return float64(w), nil
	case int64:
		return float64(w), nil
	case float64:
		return w, nil
	case nil:
		return 0, fmt.Errorf("sortedByWeight: %s has no `weight` -- every item in an ordered collection needs one", label)
	default:
		return 0, fmt.Errorf("sortedByWeight: %s has a non-numeric `weight` (%T: %v)", label, w, w)
	}
}

// sortedKeysByWeight returns a slug-keyed collection's keys in display order:
// `weight` ascending, then the key itself so ties are stable.
//
// Templates use it in place of the parallel `<collection>_order` list they
// used to range:
//
//	{{range $slug := sortedKeysByWeight (dig .SiteData "projects")}}
//	  {{$p := dig $.SiteData "projects" $slug}}
//
// An empty or absent collection yields an empty list, not an error -- a
// section that renders nothing because its collection was pruned (see the
// compiler's own `disable_sections`) is a legitimate state, and the template's
// own `with`/`if` is the right place to decide what to do about it.
func sortedKeysByWeight(collection any) ([]string, error) {
	if collection == nil {
		return nil, nil
	}
	entries, ok := asMap(collection)
	if !ok {
		return nil, fmt.Errorf("sortedKeysByWeight: expected a map of items, got %T", collection)
	}

	keys := make([]string, 0, len(entries))
	weights := make(map[string]float64, len(entries))
	for key, entry := range entries {
		weight, err := weightOf(entry, fmt.Sprintf("item %q", key))
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
		weights[key] = weight
	}

	sort.Slice(keys, func(i, j int) bool {
		if weights[keys[i]] != weights[keys[j]] {
			return weights[keys[i]] < weights[keys[j]]
		}
		return keys[i] < keys[j]
	})
	return keys, nil
}

// sortedByWeight returns a LIST collection's entries in display order:
// `weight` ascending, then the entry's own `id` (or `title`) so ties are
// stable. The input slice is not modified.
//
// This is the shape a catalog/listing uses -- a flat list of entries rather
// than a slug-keyed map -- so the entries come back directly and the template
// ranges them without a second lookup:
//
//	{{range sortedByWeight (dig .SiteData "listings")}}
//	  <h3>{{dig . "title"}}</h3>
func sortedByWeight(collection any) ([]any, error) {
	if collection == nil {
		return nil, nil
	}
	entries, ok := asSlice(collection)
	if !ok {
		return nil, fmt.Errorf("sortedByWeight: expected a list of items, got %T", collection)
	}

	sorted := make([]any, len(entries))
	copy(sorted, entries)

	weights := make([]float64, len(sorted))
	labels := make([]string, len(sorted))
	for i, entry := range sorted {
		weight, err := weightOf(entry, fmt.Sprintf("item at index %d", i))
		if err != nil {
			return nil, err
		}
		weights[i] = weight
		labels[i] = tiebreakLabel(entry, i)
	}

	index := make([]int, len(sorted))
	for i := range index {
		index[i] = i
	}
	sort.SliceStable(index, func(a, b int) bool {
		if weights[index[a]] != weights[index[b]] {
			return weights[index[a]] < weights[index[b]]
		}
		return labels[index[a]] < labels[index[b]]
	})

	ordered := make([]any, len(sorted))
	for position, original := range index {
		ordered[position] = sorted[original]
	}
	return ordered, nil
}

// tiebreakLabel is the stable secondary sort key for a list entry: its `id`,
// else its `title`, else its original position. Position is the last resort so
// that a collection with neither field still sorts deterministically instead
// of depending on the slice's incoming order.
func tiebreakLabel(entry any, position int) string {
	fields, ok := asMap(entry)
	if !ok {
		return fmt.Sprintf("%09d", position)
	}
	for _, field := range []string{"id", "title"} {
		if value, ok := fields[field].(string); ok && value != "" {
			return value
		}
	}
	return fmt.Sprintf("%09d", position)
}
