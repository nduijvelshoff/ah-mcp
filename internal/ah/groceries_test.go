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
	p := PlanGroceries(nil, needs, nil, GroceryOptions{StandingCovers: true})
	l := lineOf(p, milk1.ID)
	if len(p.Lines) != 1 || l == nil || l.Quantity != 1 || l.Wanted != 1 || !strings.Contains(l.Reasons[0], "600 ml") {
		t.Fatalf("plan = %+v", p)
	}
	// 1,2 l is two packs.
	needs = append(needs, milkNeed("Vla", 600))
	if l := lineOf(PlanGroceries(nil, needs, nil, GroceryOptions{StandingCovers: true}), milk1.ID); l == nil || l.Quantity != 2 {
		t.Fatalf("1,2 l = %+v", l)
	}
}

func TestPlanGroceriesStandingCoversRecipes(t *testing.T) {
	standing := []GroceryWant{{Product: milk2, Quantity: 3, Source: "Basis producten"}}
	needs := []GroceryNeed{milkNeed("Pannenkoeken", 200), milkNeed("Kwarktaart", 200), milkNeed("Puree", 200)}
	p := PlanGroceries(standing, needs, nil, GroceryOptions{StandingCovers: true})
	if lineOf(p, milk1.ID) != nil || len(p.Covered) != 1 || !strings.Contains(p.Covered[0], "600 ml") || !strings.Contains(p.Covered[0], "6 l") {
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
	r := PlanGroceries([]GroceryWant{{Product: milk2, Quantity: 1, Source: "Basis producten"}}, needs, nil, GroceryOptions{StandingCovers: true})
	if l := lineOf(r, milk1.ID); l == nil || l.Quantity != 1 || !strings.Contains(l.Reasons[0], "2 l of it") {
		t.Fatalf("partly covered = %+v", r)
	}
}

func TestPlanGroceriesShoppingListMakesItIdempotent(t *testing.T) {
	standing := []GroceryWant{{Product: milk2, Quantity: 3, Source: "Basis producten"}}
	needs := []GroceryNeed{milkNeed("Pannenkoeken", 200), {Recipe: "Ovenschotel", Ingredient: "500 g rode kool", Amount: 500, Unit: "g", Product: kool, Quantity: 1}}
	first := PlanGroceries(standing, needs, nil, GroceryOptions{StandingCovers: true})
	var list []GroceryWant
	for _, l := range first.Lines {
		list = append(list, GroceryWant{Product: GroceryProduct{ID: l.ProductID, Title: l.Title, UnitSize: l.UnitSize}, Quantity: l.Quantity})
	}
	second := PlanGroceries(standing, needs, list, GroceryOptions{StandingCovers: true})
	for _, l := range second.Lines {
		if l.Quantity != 0 || l.OnList != l.Wanted {
			t.Fatalf("second run adds %+v", second)
		}
	}
	// A litre already on the list covers a recipe's 200 ml, also without standing products.
	onList := []GroceryWant{{Product: milk1, Quantity: 1}}
	third := PlanGroceries(nil, []GroceryNeed{milkNeed("Pannenkoeken", 200)}, onList, GroceryOptions{StandingCovers: true})
	if len(third.Lines) != 0 || len(third.Covered) != 1 {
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
	p := PlanGroceries(nil, needs, nil, GroceryOptions{StandingCovers: true})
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
	p := PlanGroceries(standing, nil, []GroceryWant{{Product: kool, Quantity: 1}}, GroceryOptions{StandingCovers: true})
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
	p := PlanGroceries(standing, needs, nil, GroceryOptions{StandingCovers: true})
	if lineOf(p, milk1.ID) != nil || len(p.Covered) != 1 || !strings.Contains(p.Covered[0], "2 l") {
		t.Fatalf("plan = %+v", p)
	}
	// On the shopping list it covers too, without StandingCovers.
	onList := []GroceryWant{{Product: zaanse, Quantity: 1}}
	if q := PlanGroceries(nil, needs, onList, GroceryOptions{}); lineOf(q, milk1.ID) != nil {
		t.Fatalf("on list = %+v", q)
	}
	// A size of another kind does not count.
	pack := GroceryProduct{ID: 21, Title: "Zaanse Hoeve Halfvolle melk", UnitSize: "per stuk"}
	if q := PlanGroceries([]GroceryWant{{Product: pack, Quantity: 1, Source: "x"}}, needs, nil, GroceryOptions{StandingCovers: true}); lineOf(q, milk1.ID) == nil {
		t.Fatalf("per stuk covered = %+v", q)
	}
}

func TestPlanGroceriesOneWordArticleNeedsSameKey(t *testing.T) {
	uien := GroceryProduct{ID: 30, Title: "AH Uien", UnitSize: "1 kg", Orderable: true}
	rode := GroceryProduct{ID: 31, Title: "AH Rode uien", UnitSize: "500 g", Orderable: true}
	needs := []GroceryNeed{{Recipe: "Soep", Ingredient: "ui", Amount: 200, Unit: "g", Product: uien, Quantity: 1}}
	p := PlanGroceries([]GroceryWant{{Product: rode, Quantity: 1, Source: "Basis producten"}}, needs, nil, GroceryOptions{StandingCovers: true})
	if l := lineOf(p, uien.ID); l == nil || l.Quantity != 1 {
		t.Fatalf("plan = %+v", p)
	}
}
