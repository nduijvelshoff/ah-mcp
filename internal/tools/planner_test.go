// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package tools

import (
	"fmt"
	"strings"
	"testing"

	"github.com/fedorov-xyz/ah-mcp/internal/testutil/fakeah"
)

func addItemsOf(v map[string]any) map[int]int {
	out := map[int]int{}
	for _, raw := range list(v["add_items"]) {
		m := raw.(map[string]any)
		out[int(m["product_id"].(float64))] = int(m["quantity"].(float64))
	}
	return out
}

func TestMealPlan(t *testing.T) {
	h := newHarness(t)
	v := h.ok("ah_meal_plan", nil)
	days := list(v["days"])
	if len(days) != 3 || v["item_count"] != 5.0 || v["incomplete"] != nil {
		t.Fatalf("meal plan = %v", v)
	}
	first := list(days[0].(map[string]any)["items"])[0].(map[string]any)
	if first["type"] != "recipe" || first["recipe_kind"] != "allerhande" || first["recipe_id"] != float64(fakeah.PancakesRecipeID) {
		t.Fatalf("first item = %v", first)
	}
	second := list(days[1].(map[string]any)["items"])
	if second[0].(map[string]any)["product_id"] != float64(fakeah.Baguette) || second[1].(map[string]any)["recipe_kind"] != "own" {
		t.Fatalf("second day = %v", second)
	}
	note := list(days[2].(map[string]any)["items"])[0].(map[string]any)
	if note["type"] != "note" || note["text"] != "Kerstmarkt school & daarna uit eten." {
		t.Fatalf("note = %v", note)
	}
	// Two weeks, with the empty days.
	from := v["from"].(string)
	all := h.ok("ah_meal_plan", map[string]any{"from": from, "to": h.d.today().AddDate(0, 0, 13).Format(day), "include_empty_days": true})
	if len(list(all["days"])) != 14 {
		t.Fatalf("two weeks = %d days", len(list(all["days"])))
	}
	h.fails("ah_meal_plan", map[string]any{"from": "morgen"}, codeInvalid)
	h.fails("ah_meal_plan", map[string]any{"from": from, "to": h.d.today().AddDate(0, 0, 20).Format(day)}, codeInvalid)
	h.fails("ah_meal_plan", map[string]any{"from": from, "to": h.d.today().AddDate(0, 0, -1).Format(day)}, codeInvalid)

	// An entry AH fails on: the rest stays, marked incomplete.
	h.fake.MealPlanFailures = true
	f := h.ok("ah_meal_plan", nil)
	if f["incomplete"] != true || f["item_count"] != 6.0 {
		t.Fatalf("with a failure = %v", f)
	}
}

func TestFavoriteLists(t *testing.T) {
	h := newHarness(t)
	v := h.ok("ah_favorite_lists", nil)
	if len(list(v["lists"])) != 2 {
		t.Fatalf("lists = %v", v)
	}
	b := h.ok("ah_favorite_lists", map[string]any{"list": "basis"})
	items := list(b["items"])
	if len(items) != 2 {
		t.Fatalf("basics = %v", b)
	}
	milk := items[0].(map[string]any)
	yoghurt := items[1].(map[string]any)
	if milk["title"] != "AH Halfvolle melk" || milk["unit_size"] != "2 l" || milk["quantity"] != 3.0 || yoghurt["quantity"] != 1.0 {
		t.Fatalf("items = %v", items)
	}
	h.fails("ah_favorite_lists", map[string]any{"list": "kerst"}, codeNotFound)
}

func TestSetFavoriteListItems(t *testing.T) {
	h := newHarness(t)
	v := h.ok("ah_set_favorite_list_items", map[string]any{"list": "Basis producten",
		"items": []any{map[string]any{"product_id": fakeah.Yoghurt, "quantity": 2}, map[string]any{"product_id": fakeah.Baguette, "quantity": 1}}})
	if h.fake.Favorite(fakeah.BasicsListID, fakeah.Yoghurt) != 2 || h.fake.Favorite(fakeah.BasicsListID, fakeah.Baguette) != 1 ||
		len(list(v["items"])) != 3 || len(list(v["not_applied"])) != 0 {
		t.Fatalf("set = %v", v)
	}
	// Removing asks first.
	remove := map[string]any{"list": fakeah.BasicsListID, "items": []any{map[string]any{"product_id": fakeah.Milk2L, "quantity": 0},
		map[string]any{"product_id": 12345, "quantity": 0}}}
	p := h.fails("ah_set_favorite_list_items", remove, codeConfirm)
	if len(list(p["would_remove"])) != 1 || h.fake.Favorite(fakeah.BasicsListID, fakeah.Milk2L) != 3 {
		t.Fatalf("preview = %v", p)
	}
	remove["confirm"] = "yes"
	r := h.ok("ah_set_favorite_list_items", remove)
	if h.fake.Favorite(fakeah.BasicsListID, fakeah.Milk2L) != 0 || fmt.Sprint(r["not_on_list"]) != "[12345]" {
		t.Fatalf("removed = %v", r)
	}
	h.fails("ah_set_favorite_list_items", map[string]any{"list": "basis", "items": []any{map[string]any{"product_id": 1}}}, codeInvalid)
	h.fails("ah_set_favorite_list_items", map[string]any{"list": "basis", "items": []any{map[string]any{"product_id": 1, "quantity": 100}}}, codeInvalid)
}

func TestPlanGroceriesFromPlanner(t *testing.T) {
	h := newHarness(t)
	v := h.ok("ah_plan_groceries", nil)
	got := addItemsOf(v)
	// 300 + 200 ml milk: one litre; 500 g yoghurt: one kilo; the planned
	// baguette; the own recipe's kool. The potatoes are already on the list.
	want := map[int]int{fakeah.Milk1L: 1, fakeah.Yoghurt: 1, fakeah.Baguette: 1, 200001: 2}
	if fmt.Sprint(got) != fmt.Sprint(want) || v["recipes"] != 3.0 {
		t.Fatalf("add_items = %v, want %v\n%v", got, want, v)
	}
	unmatched := fmt.Sprint(v["unmatched"])
	if !strings.Contains(unmatched, "3 eieren") || !strings.Contains(unmatched, "2 appels") {
		t.Fatalf("unmatched = %v", unmatched)
	}
	if len(list(v["skipped_optional"])) != 2 || len(list(v["planner_notes"])) != 1 {
		t.Fatalf("optional/notes = %v / %v", v["skipped_optional"], v["planner_notes"])
	}

	// With the basics list: 3 × 2 l milk covers the recipes, and the
	// yoghurt on the list covers the cheesecake.
	b := h.ok("ah_plan_groceries", map[string]any{"favorite_lists": []any{"Basis producten"}})
	got = addItemsOf(b)
	want = map[int]int{fakeah.Milk2L: 3, fakeah.Yoghurt: 1, fakeah.Baguette: 1, 200001: 2}
	covered := fmt.Sprint(b["covered"])
	if fmt.Sprint(got) != fmt.Sprint(want) || !strings.Contains(covered, "500 ml for recipes") || !strings.Contains(covered, "covered by 6 l") {
		t.Fatalf("with basics = %v, want %v\n%v", got, want, b)
	}
	// Not covering: the recipes' litre comes on top.
	nc := addItemsOf(h.ok("ah_plan_groceries", map[string]any{"favorite_lists": []any{"basis"}, "standing_covers_recipes": false}))
	if nc[fakeah.Milk1L] != 1 || nc[fakeah.Milk2L] != 3 {
		t.Fatalf("not covering = %v", nc)
	}

	// Add them, plan again: nothing more to add.
	var items []any
	for pid, q := range got {
		items = append(items, map[string]any{"product_id": pid, "quantity": q})
	}
	h.ok("ah_add_to_shopping_list", map[string]any{"items": items})
	again := h.ok("ah_plan_groceries", map[string]any{"favorite_lists": []any{"Basis producten"}})
	if len(addItemsOf(again)) != 0 {
		t.Fatalf("second run adds %v", again["add_items"])
	}

	// Two weeks: the pancakes again, 600 ml + 200 ml, still one litre.
	two := h.ok("ah_plan_groceries", map[string]any{"to": h.d.today().AddDate(0, 0, 13).Format(day), "favorite_lists": []any{"Mijn favorieten"}})
	if two["recipes"] != 4.0 {
		t.Fatalf("two weeks = %v", two)
	}
	h.fails("ah_plan_groceries", map[string]any{"favorite_lists": []any{"Kerst"}}, codeNotFound)
	h.fails("ah_plan_groceries", map[string]any{"servings": 99}, codeInvalid)
}
