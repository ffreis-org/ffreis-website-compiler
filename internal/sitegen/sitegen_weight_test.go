package sitegen

import (
	"strings"
	"testing"
)

func item(weight any, extra ...string) map[string]any {
	m := map[string]any{}
	if weight != nil {
		m["weight"] = weight
	}
	for i := 0; i+1 < len(extra); i += 2 {
		m[extra[i]] = extra[i+1]
	}
	return m
}

func TestSortedKeysByWeight_OrdersByWeightNotAlphabetically(t *testing.T) {
	t.Parallel()

	// Deliberately chosen so that alphabetical order (the order a template's
	// own `range` over a map would produce) is the exact reverse of weight
	// order -- a test that passed under both would prove nothing.
	got, err := sortedKeysByWeight(map[string]any{
		"zebra":  item(10),
		"middle": item(20),
		"apple":  item(30),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"zebra", "middle", "apple"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSortedKeysByWeight_TiesBreakOnKeySoOrderIsTotal(t *testing.T) {
	t.Parallel()

	for range 20 { // map iteration order is randomised; one pass proves little
		got, err := sortedKeysByWeight(map[string]any{
			"delta": item(10),
			"alpha": item(10),
			"charl": item(10),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Join(got, ",") != "alpha,charl,delta" {
			t.Fatalf("tie order is not stable: got %v", got)
		}
	}
}

func TestSortedKeysByWeight_AcceptsFloatWeights(t *testing.T) {
	t.Parallel()

	// YAML decodes an integer as int, but a layer that has been through JSON
	// (export-site-data and back) decodes the same value as float64. Both
	// have to order identically or the shape of the pipeline would change the
	// page.
	got, err := sortedKeysByWeight(map[string]any{
		"second": item(float64(20)),
		"first":  item(float64(10)),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Join(got, ",") != "first,second" {
		t.Fatalf("got %v", got)
	}
}

func TestSortedKeysByWeight_RejectsACollectionThatIsNotAMap(t *testing.T) {
	t.Parallel()

	if _, err := sortedKeysByWeight([]any{item(10)}); err == nil {
		t.Fatal("expected an error when handed a list instead of a map")
	}
	if _, err := sortedKeysByWeight("projects"); err == nil {
		t.Fatal("expected an error when handed a scalar")
	}
}

func TestSortedKeysByWeight_MissingWeightIsAnErrorNamingTheItem(t *testing.T) {
	t.Parallel()

	_, err := sortedKeysByWeight(map[string]any{
		"has-one":   item(10),
		"forgotten": item(nil),
	})
	if err == nil {
		t.Fatal("expected an error when an item has no weight")
	}
	// The message has to name the offending key: a build failure that only
	// says "some item" sends the author hunting through the whole collection.
	if !strings.Contains(err.Error(), `"forgotten"`) {
		t.Fatalf("error does not name the item: %v", err)
	}
}

func TestSortedKeysByWeight_EmptyAndAbsentCollectionsAreNotErrors(t *testing.T) {
	t.Parallel()

	// A section whose collection was pruned (disable_sections) renders
	// nothing; that is a legitimate state, not a build failure.
	for name, input := range map[string]any{
		"nil":   nil,
		"empty": map[string]any{},
	} {
		got, err := sortedKeysByWeight(input)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", name, err)
		}
		if len(got) != 0 {
			t.Fatalf("%s: expected no keys, got %v", name, got)
		}
	}
}

func TestSortedByWeight_OrdersListEntriesAndLeavesInputAlone(t *testing.T) {
	t.Parallel()

	input := []any{
		item(30, "id", "third"),
		item(10, "id", "first"),
		item(20, "id", "second"),
	}
	got, err := sortedByWeight(input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var ids []string
	for _, entry := range got {
		ids = append(ids, entry.(map[string]any)["id"].(string))
	}
	if strings.Join(ids, ",") != "first,second,third" {
		t.Fatalf("got %v", ids)
	}
	// The caller's slice is site data shared with every other template on the
	// page; reordering it in place would be a cross-page side effect.
	if input[0].(map[string]any)["id"].(string) != "third" {
		t.Fatal("sortedByWeight mutated its input")
	}
}

func TestSortedByWeight_TiesBreakOnIdThenTitle(t *testing.T) {
	t.Parallel()

	got, err := sortedByWeight([]any{
		item(10, "id", "b"),
		item(10, "id", "a"),
		item(10, "title", "A-title-sorts-before-b"),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	first := got[0].(map[string]any)
	if first["title"] != "A-title-sorts-before-b" {
		t.Fatalf("expected the title-only entry first, got %v", got[0])
	}
}

func TestSortedByWeight_RejectsAMapAndNamesTheIndexOfABadEntry(t *testing.T) {
	t.Parallel()

	if _, err := sortedByWeight(map[string]any{"a": item(10)}); err == nil {
		t.Fatal("expected an error when handed a map instead of a list")
	}
	_, err := sortedByWeight([]any{item(10, "id", "ok"), item(nil, "id", "bad")})
	if err == nil {
		t.Fatal("expected an error when a list entry has no weight")
	}
	if !strings.Contains(err.Error(), "index 1") {
		t.Fatalf("error does not name the position: %v", err)
	}
}

// The build renders every page twice: once through the access tracer, which
// wraps maps and slices in tracedMap/tracedSlice, and once plainly. Helpers
// that only understood the plain forms passed every unit test here and then
// failed the real build on its trace pass, so both forms are covered.
func TestSortedByWeight_AcceptsTheTracerSOwnMapAndSliceTypes(t *testing.T) {
	t.Parallel()

	keys, err := sortedKeysByWeight(tracedMap{
		"second": tracedMap{"weight": 20},
		"first":  tracedMap{"weight": 10},
	})
	if err != nil {
		t.Fatalf("tracedMap collection: %v", err)
	}
	if strings.Join(keys, ",") != "first,second" {
		t.Fatalf("got %v", keys)
	}

	entries, err := sortedByWeight(tracedSlice{
		tracedMap{"weight": 20, "id": "b"},
		tracedMap{"weight": 10, "id": "a"},
	})
	if err != nil {
		t.Fatalf("tracedSlice collection: %v", err)
	}
	first, _ := asMap(entries[0])
	if first["id"] != "a" {
		t.Fatalf("got %v", entries)
	}
}
