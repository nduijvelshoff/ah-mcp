// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ah

import (
	"strings"
	"testing"
)

var (
	milk1 = GroceryProduct{ID: 1, Title: "AH Halfvolle melk", UnitSize: "1 l", Orderable: true}
	milk2 = GroceryProduct{ID: 2, Title: "AH Halfvolle melk", UnitSize: "2 l", Orderable: true}
	kool  = GroceryProduct{ID: 3, Title: "AH Rode kool", UnitSize: "500 g", Orderable: true}
	peper = GroceryProduct{ID: 4, Title: "AH Zwarte peper", UnitSize: "45 g", Orderable: true}
	bos   = GroceryProduct{ID: 5, Title: "AH Peterselie", UnitSize: "1 bos", Orderable: true}
	appel = GroceryProduct{ID: 6, Title: "AH Elstar appels", UnitSize: "per stuk", Orderable: true}
)

func milkNeed(recipe string, ml float64) GroceryNeed {
	return GroceryNeed{Recipe: recipe, Ingredient: "melk", Amount: ml, Unit: "ml", Product: milk1, Quantity: 1}
}

func lineOf(p GroceryPlan, id int) *GroceryLine {
	for i := range p.Lines {
		if p.Lines[i].ProductID == id {
			return &p.Lines[i]
		}
	}
	return nil
}

func TestPlanGroceriesAddsUpRecipes(t *testing.T) {
	needs := []GroceryNeed{milkNeed("Pannenkoeken", 200), milkNeed("Kwarktaart", 200), milkNeed("Puree", 200)}
	p := PlanGroceries(nil, needs, nil, GroceryOptions{StandingShare: 1})
	l := lineOf(p, milk1.ID)
	if len(p.Lines) != 1 || l == nil || l.Quantity != 1 || l.Wanted != 1 || !strings.Contains(l.Reasons[0], "600 ml") {
		t.Fatalf("plan = %+v", p)
	}
	// 1,2 l is two packs.
	needs = append(needs, milkNeed("Vla", 600))
	if l := lineOf(PlanGroceries(nil, needs, nil, GroceryOptions{StandingShare: 1}), milk1.ID); l == nil || l.Quantity != 2 {
		t.Fatalf("1,2 l = %+v", l)
	}
}

func TestPlanGroceriesStandingCoversRecipes(t *testing.T) {
	standing := []GroceryWant{{Product: milk2, Quantity: 3, Source: "Basis producten"}}
	needs := []GroceryNeed{milkNeed("Pannenkoeken", 200), milkNeed("Kwarktaart", 200), milkNeed("Puree", 200)}
	p := PlanGroceries(standing, needs, nil, GroceryOptions{StandingShare: 1})
	if lineOf(p, milk1.ID) != nil || len(p.Merged) != 1 || !strings.Contains(p.Merged[0].Summary, "600 ml") || !strings.Contains(p.Merged[0].Summary, "6 l") {
		t.Fatalf("plan = %+v", p)
	}
	if l := lineOf(p, milk2.ID); l == nil || l.Quantity != 3 || l.Reasons[0] != "Basis producten: 3" {
		t.Fatalf("standing line = %+v", l)
	}
	// Not covering: the recipes get their own pack.
	q := PlanGroceries(standing, needs, nil, GroceryOptions{})
	if l := lineOf(q, milk1.ID); l == nil || l.Quantity != 1 {
		t.Fatalf("not covering = %+v", q)
	}
	// Partly covered: 2 l on hand, 2,6 l needed: one more litre.
	needs = append(needs, milkNeed("Rijstepap", 2000))
	r := PlanGroceries([]GroceryWant{{Product: milk2, Quantity: 1, Source: "Basis producten"}}, needs, nil, GroceryOptions{StandingShare: 1})
	if l := lineOf(r, milk1.ID); l == nil || l.Quantity != 1 || !strings.Contains(l.Reasons[0], "2 l of it") {
		t.Fatalf("partly covered = %+v", r)
	}
}

func TestPlanGroceriesShoppingListMakesItIdempotent(t *testing.T) {
	standing := []GroceryWant{{Product: milk2, Quantity: 3, Source: "Basis producten"}}
	needs := []GroceryNeed{milkNeed("Pannenkoeken", 200), {Recipe: "Ovenschotel", Ingredient: "500 g rode kool", Amount: 500, Unit: "g", Product: kool, Quantity: 1}}
	first := PlanGroceries(standing, needs, nil, GroceryOptions{StandingShare: 1})
	var list []GroceryWant
	for _, l := range first.Lines {
		list = append(list, GroceryWant{Product: GroceryProduct{ID: l.ProductID, Title: l.Title, UnitSize: l.UnitSize}, Quantity: l.Quantity})
	}
	second := PlanGroceries(standing, needs, list, GroceryOptions{StandingShare: 1})
	for _, l := range second.Lines {
		if l.Quantity != 0 || l.OnList != l.Wanted {
			t.Fatalf("second run adds %+v", second)
		}
	}
	// A litre already on the list covers a recipe's 200 ml, also without standing products.
	onList := []GroceryWant{{Product: milk1, Quantity: 1}}
	third := PlanGroceries(nil, []GroceryNeed{milkNeed("Pannenkoeken", 200)}, onList, GroceryOptions{StandingShare: 1})
	if len(third.Lines) != 0 || len(third.Merged) != 1 || third.Merged[0].FromList != 200 || third.Merged[0].ExtraPacks != 0 {
		t.Fatalf("on list = %+v", third)
	}
}

func TestPlanGroceriesUncountedAndUnsized(t *testing.T) {
	needs := []GroceryNeed{
		{Recipe: "A", Ingredient: "peper", Product: peper, Quantity: 1},
		{Recipe: "B", Ingredient: "peper en zout", Product: peper, Quantity: 1},
		{Recipe: "A", Ingredient: "1 bos peterselie", Amount: 1, Unit: "bos", Product: bos, Quantity: 1},
		{Recipe: "B", Ingredient: "1 bos peterselie", Amount: 1, Unit: "bos", Product: bos, Quantity: 1},
		{Recipe: "C", Ingredient: "verse kruiden", Product: bos, Quantity: 1},
		{Recipe: "A", Ingredient: "2 appels", Amount: 2, Product: appel, Quantity: 2},
		{Recipe: "B", Ingredient: "1 appel", Amount: 1, Product: appel, Quantity: 1},
	}
	p := PlanGroceries(nil, needs, nil, GroceryOptions{StandingShare: 1})
	if l := lineOf(p, peper.ID); l == nil || l.Quantity != 1 {
		t.Fatalf("pepper (no amount: one pack for all) = %+v", l)
	}
	if l := lineOf(p, bos.ID); l == nil || l.Quantity != 3 {
		t.Fatalf("bunches (no size: as AH suggests) = %+v", l)
	}
	if l := lineOf(p, appel.ID); l == nil || l.Quantity != 3 {
		t.Fatalf("apples by the piece = %+v", l)
	}
}

func TestPlanGroceriesStandingOnlyAndCap(t *testing.T) {
	standing := []GroceryWant{{Product: kool, Quantity: 2, Source: "Basis producten"}, {Product: kool, Quantity: 1, Source: "planner 2026-12-10"},
		{Product: peper, Quantity: 150, Source: "Groot"}}
	p := PlanGroceries(standing, nil, []GroceryWant{{Product: kool, Quantity: 1}}, GroceryOptions{StandingShare: 1})
	if l := lineOf(p, kool.ID); l == nil || l.Wanted != 3 || l.Quantity != 2 || l.OnList != 1 || len(l.Reasons) != 2 {
		t.Fatalf("standing = %+v", l)
	}
	if l := lineOf(p, peper.ID); l.Quantity != 99 {
		t.Fatalf("cap = %+v", l)
	}
}

func TestGroceryTitleKey(t *testing.T) {
	for in, want := range map[string]string{
		"AH Halfvolle melk":       "HALFVOLLE MELK",
		"AH Halfvolle melk 1,5 L": "HALFVOLLE MELK",
		"Campina Volle melk":      "CAMPINA VOLLE MELK",
	} {
		if got := GroceryTitleKey(in); got != want {
			t.Errorf("GroceryTitleKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// Seen on the real account (2026-12-10): "Basis producten" holds a brand of
// milk, the recipe's product is AH's own.
func TestPlanGroceriesBrandVariantCovers(t *testing.T) {
	zaanse := GroceryProduct{ID: 20, Title: "De Zaanse Hoeve Halfvolle melk", UnitSize: "2 l", Orderable: true}
	standing := []GroceryWant{{Product: zaanse, Quantity: 1, Source: "Basis producten"}}
	needs := []GroceryNeed{milkNeed("Groentegratin", 500)}
	p := PlanGroceries(standing, needs, nil, GroceryOptions{StandingShare: 1})
	if lineOf(p, milk1.ID) != nil || len(p.Merged) != 1 || !strings.Contains(p.Merged[0].Summary, "2 l") {
		t.Fatalf("plan = %+v", p)
	}
	// On the shopping list it covers too, without StandingCovers.
	onList := []GroceryWant{{Product: zaanse, Quantity: 1}}
	if q := PlanGroceries(nil, needs, onList, GroceryOptions{}); lineOf(q, milk1.ID) != nil {
		t.Fatalf("on list = %+v", q)
	}
	// A size of another kind does not count.
	pack := GroceryProduct{ID: 21, Title: "Zaanse Hoeve Halfvolle melk", UnitSize: "per stuk"}
	if q := PlanGroceries([]GroceryWant{{Product: pack, Quantity: 1, Source: "x"}}, needs, nil, GroceryOptions{StandingShare: 1}); lineOf(q, milk1.ID) == nil {
		t.Fatalf("per stuk covered = %+v", q)
	}
}

func TestPlanGroceriesOneWordArticleNeedsSameKey(t *testing.T) {
	uien := GroceryProduct{ID: 30, Title: "AH Uien", UnitSize: "1 kg", Orderable: true}
	rode := GroceryProduct{ID: 31, Title: "AH Rode uien", UnitSize: "500 g", Orderable: true}
	needs := []GroceryNeed{{Recipe: "Soep", Ingredient: "ui", Amount: 200, Unit: "g", Product: uien, Quantity: 1}}
	p := PlanGroceries([]GroceryWant{{Product: rode, Quantity: 1, Source: "Basis producten"}}, needs, nil, GroceryOptions{StandingShare: 1})
	if l := lineOf(p, uien.ID); l == nil || l.Quantity != 1 {
		t.Fatalf("plan = %+v", p)
	}
}

// Recipes take at most a share of the standing stock (Nick, 2026-12-10):
// by default 1/6, so 1 l of 3 × 2 l milk.
func TestPlanGroceriesStandingShare(t *testing.T) {
	standing := []GroceryWant{{Product: milk2, Quantity: 3, Source: "Basis producten"}}
	for _, c := range []struct {
		name               string
		share              float64
		need               float64 // ml, one recipe each 200 ml or one big one
		extra              int
		fromStanding       float64
		summaryHas, hasNot string
	}{
		{"default 0.6 l", DefaultStandingShare, 600, 0, 600, "within the 1/6 share (1 l)", "1 l AH Halfvolle melk extra"},
		{"default 1 l", DefaultStandingShare, 1000, 0, 1000, "no extra pack", "more than"},
		{"default 1.5 l", DefaultStandingShare, 1500, 1, 1000, "is more than the 1/6 share (1 l)", "no extra pack"},
		{"default 7 l", DefaultStandingShare, 7000, 6, 1000, "6 × 1 l AH Halfvolle melk extra", "no extra pack"},
		{"share 0", 0, 600, 1, 0, "recipes take none of the standing 6 l", "within"},
		{"share 1", 1, 600, 0, 600, "comes out of the standing 6 l (3 × 2 l AH Halfvolle melk (Basis producten))", "share"},
		{"share 1, 7 l", 1, 7000, 1, 6000, "is more than the standing 6 l", "no extra pack"},
	} {
		t.Run(c.name, func(t *testing.T) {
			needs := []GroceryNeed{milkNeed("Pannenkoeken", c.need/2), milkNeed("Kwarktaart", c.need/2)}
			p := PlanGroceries(standing, needs, nil, GroceryOptions{StandingShare: c.share})
			got := 0
			if l := lineOf(p, milk1.ID); l != nil {
				got = l.Quantity
			}
			if got != c.extra || len(p.Merged) != 1 {
				t.Fatalf("extra = %d, want %d\n%+v", got, c.extra, p)
			}
			m := p.Merged[0]
			if m.ExtraPacks != c.extra || m.FromStanding != c.fromStanding || m.Need != c.need || m.Standing != 6000 || m.Unit != "ml" ||
				m.RecipeCount != 2 || m.ProductID != milk1.ID || m.Article != "AH Halfvolle melk" || m.UnitSize != "1 l" ||
				len(m.StandingFrom) != 1 || m.StandingFrom[0] != "3 × 2 l AH Halfvolle melk (Basis producten)" {
				t.Fatalf("merged = %+v", m)
			}
			if !strings.Contains(m.Summary, c.summaryHas) || strings.Contains(m.Summary, c.hasNot) {
				t.Fatalf("summary = %q", m.Summary)
			}
			// The standing line is unchanged.
			if l := lineOf(p, milk2.ID); l == nil || l.Wanted != 3 {
				t.Fatalf("standing line = %+v", l)
			}
			// Adding what it says and planning again adds nothing.
			var list []GroceryWant
			for _, l := range p.Lines {
				list = append(list, GroceryWant{Product: GroceryProduct{ID: l.ProductID, Title: l.Title, UnitSize: l.UnitSize}, Quantity: l.Quantity})
			}
			again := PlanGroceries(standing, needs, list, GroceryOptions{StandingShare: c.share})
			for _, l := range again.Lines {
				if l.Quantity != 0 {
					t.Fatalf("second run adds %+v", again)
				}
			}
			if m := again.Merged[0]; m.ExtraPacks != 0 || m.FromList != c.need-c.fromStanding {
				t.Fatalf("second run merged = %+v", m)
			}
		})
	}
}

func TestPlanGroceriesShareAndShoppingList(t *testing.T) {
	standing := []GroceryWant{{Product: milk2, Quantity: 3, Source: "Basis producten"}}
	needs := []GroceryNeed{milkNeed("Rijstepap", 1500)}
	// 4 × 2 l on the list: 3 are the standing ones, the fourth counts in full.
	p := PlanGroceries(standing, needs, []GroceryWant{{Product: milk2, Quantity: 4}}, GroceryOptions{StandingShare: DefaultStandingShare})
	if l := lineOf(p, milk1.ID); l != nil {
		t.Fatalf("extra bought = %+v", l)
	}
	m := p.Merged[0]
	if m.FromStanding != 1000 || m.FromList != 500 || m.ExtraPacks != 0 || !strings.Contains(m.Summary, "500 ml from the 2 l already on the shopping list") {
		t.Fatalf("merged = %+v", m)
	}
	// Only the standing three on the list: they are not counted twice.
	q := PlanGroceries(standing, needs, []GroceryWant{{Product: milk2, Quantity: 3}}, GroceryOptions{StandingShare: DefaultStandingShare})
	if l := lineOf(q, milk1.ID); l == nil || l.Quantity != 1 || q.Merged[0].FromList != 0 {
		t.Fatalf("standing on list = %+v", q)
	}
	// The recipe's product is the standing one: the extra pack comes on top
	// of the standing three, and a second run adds nothing.
	big := []GroceryNeed{{Recipe: "Pap", Ingredient: "melk", Amount: 3, Unit: "l", Product: milk2, Quantity: 2}}
	r := PlanGroceries(standing, big, nil, GroceryOptions{StandingShare: DefaultStandingShare})
	if l := lineOf(r, milk2.ID); l == nil || l.Wanted != 4 || r.Merged[0].ExtraPacks != 1 {
		t.Fatalf("same product = %+v", r)
	}
	s := PlanGroceries(standing, big, []GroceryWant{{Product: milk2, Quantity: 4}}, GroceryOptions{StandingShare: DefaultStandingShare})
	if l := lineOf(s, milk2.ID); l == nil || l.Quantity != 0 || s.Merged[0].ExtraPacks != 0 {
		t.Fatalf("same product again = %+v", s)
	}
}

func TestPlanGroceriesMergedOnlyWhenSomethingMerges(t *testing.T) {
	p := PlanGroceries(nil, []GroceryNeed{milkNeed("Pannenkoeken", 200)}, nil, GroceryOptions{StandingShare: DefaultStandingShare})
	if len(p.Merged) != 0 || p.Merged == nil {
		t.Fatalf("merged = %#v", p.Merged)
	}
}

// addOf is how many of a product the plan adds (0 without a line).
func addOf(p GroceryPlan, id int) int {
	if l := lineOf(p, id); l != nil {
		return l.Quantity
	}
	return 0
}

// Review of e68a71d: the extra packs land on the list in full, also when the
// list already holds the product, and planning again adds nothing.
func TestPlanGroceriesReplanAfterAdding(t *testing.T) {
	st := []GroceryWant{{Product: milk2, Quantity: 3, Source: "Basis producten"}}
	opt := GroceryOptions{StandingShare: DefaultStandingShare}
	one := []GroceryNeed{milkNeed("A", 1500)}
	grown := []GroceryNeed{milkNeed("A", 1500), milkNeed("B", 1000)}
	afterFirst := []GroceryWant{{Product: milk2, Quantity: 3}, {Product: milk1, Quantity: 1}}
	self := []GroceryNeed{{Recipe: "C", Ingredient: "melk", Amount: 2500, Unit: "ml", Product: milk2, Quantity: 1}}
	selfGrown := append(append([]GroceryNeed{}, self...), GroceryNeed{Recipe: "D", Ingredient: "melk", Amount: 2000, Unit: "ml", Product: milk2, Quantity: 1})
	for _, c := range []struct {
		name     string
		standing []GroceryWant
		needs    []GroceryNeed
		list     []GroceryWant
		id, add  int
	}{
		{"first run", st, one, nil, milk1.ID, 1},
		{"again, same recipes", st, one, afterFirst, milk1.ID, 0},
		{"again, recipes grew", st, grown, afterFirst, milk1.ID, 1},
		{"no standing, 1 l on the list, 2,5 l needed", nil, []GroceryNeed{milkNeed("A", 2500)}, []GroceryWant{{Product: milk1, Quantity: 1}}, milk1.ID, 2},
		{"standing product needed, first run", st, self, nil, milk2.ID, 4},
		{"standing product, 4 on the list, recipes grew", st, selfGrown, []GroceryWant{{Product: milk2, Quantity: 4}}, milk2.ID, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := PlanGroceries(c.standing, c.needs, c.list, opt)
			if got := addOf(p, c.id); got != c.add {
				t.Fatalf("adds %d of %d, want %d\n%+v", got, c.id, c.add, p)
			}
			extra := 0
			for _, m := range p.Merged {
				extra += m.ExtraPacks
			}
			// What merged reports as extra is what the lines add for it.
			if c.id == milk1.ID && extra != c.add {
				t.Fatalf("merged extra %d, lines add %d\n%+v", extra, c.add, p)
			}
			// Add it and plan again: nothing more.
			list := append([]GroceryWant{}, c.list...)
			for _, l := range p.Lines {
				list = append(list, GroceryWant{Product: GroceryProduct{ID: l.ProductID, Title: l.Title, UnitSize: l.UnitSize}, Quantity: l.Quantity})
			}
			again := PlanGroceries(c.standing, c.needs, list, opt)
			for _, l := range again.Lines {
				if l.Quantity != 0 {
					t.Fatalf("second run adds %+v", again)
				}
			}
		})
	}
}

// 166,67 g against 1/6 of 1 kg is within the share: no pack bought.
func TestPlanGroceriesShareTolerance(t *testing.T) {
	bloem := GroceryProduct{ID: 9, Title: "AH Bloem", UnitSize: "1 kg", Orderable: true}
	p := PlanGroceries([]GroceryWant{{Product: bloem, Quantity: 1, Source: "Basis producten"}},
		[]GroceryNeed{{Recipe: "E", Ingredient: "bloem", Amount: 166.67, Unit: "g", Product: bloem, Quantity: 1}}, nil,
		GroceryOptions{StandingShare: DefaultStandingShare})
	if l := lineOf(p, bloem.ID); l == nil || l.Wanted != 1 || p.Merged[0].ExtraPacks != 0 || !strings.Contains(p.Merged[0].Summary, "within the 1/6 share") {
		t.Fatalf("plan = %+v", p)
	}
}
