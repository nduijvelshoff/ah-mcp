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

	// With the basics list: recipes take at most 1/6 of the standing
	// products. The 500 ml milk fits in 1/6 of 3 × 2 l; the cheesecake's
	// 500 g yoghurt is more than 1/6 of the 1 kg on the list: one kilo extra.
	b := h.ok("ah_plan_groceries", map[string]any{"favorite_lists": []any{"Basis producten"}})
	got = addItemsOf(b)
	want = map[int]int{fakeah.Milk2L: 3, fakeah.Yoghurt: 2, fakeah.Baguette: 1, 200001: 2}
	merged := fmt.Sprint(b["merged"])
	if fmt.Sprint(got) != fmt.Sprint(want) || !strings.Contains(merged, "500 ml for 2 recipes") || !strings.Contains(merged, "within the 1/6 share (1 l)") ||
		!strings.Contains(merged, "1 × 1 kg AH Griekse yoghurt extra") || !strings.Contains(merged, "extra_packs:1") {
		t.Fatalf("with basics = %v, want %v\n%v", got, want, b)
	}
	// Share 1: the standing products cover the recipes fully (the old way).
	all := addItemsOf(h.ok("ah_plan_groceries", map[string]any{"favorite_lists": []any{"Basis producten"}, "standing_share_for_recipes": 1}))
	if all[fakeah.Yoghurt] != 1 || all[fakeah.Milk1L] != 0 {
		t.Fatalf("share 1 = %v", all)
	}
	// Not covering: the recipes' litre comes on top.
	nc := addItemsOf(h.ok("ah_plan_groceries", map[string]any{"favorite_lists": []any{"basis"}, "standing_covers_recipes": false}))
	if nc[fakeah.Milk1L] != 1 || nc[fakeah.Milk2L] != 3 {
		t.Fatalf("not covering = %v", nc)
	}
	if z := addItemsOf(h.ok("ah_plan_groceries", map[string]any{"favorite_lists": []any{"basis"}, "standing_share_for_recipes": 0})); fmt.Sprint(z) != fmt.Sprint(nc) {
		t.Fatalf("share 0 = %v, want %v", z, nc)
	}
	for _, bad := range []map[string]any{
		{"standing_share_for_recipes": 1.5}, {"standing_share_for_recipes": -0.1}, {"standing_share_for_recipes": "1/6"},
		{"standing_share_for_recipes": 0.5, "standing_covers_recipes": false},
	} {
		h.fails("ah_plan_groceries", bad, codeInvalid)
	}
	h.ok("ah_plan_groceries", map[string]any{"standing_share_for_recipes": 0, "standing_covers_recipes": false})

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

// plannerOffset is the date offset days from today.
func (h *harness) plannerOffset(offset int) string {
	return h.d.today().AddDate(0, 0, offset).Format(day)
}

func dayItems(v map[string]any) []map[string]any {
	out := []map[string]any{}
	for _, raw := range list(v["day"].(map[string]any)["items"]) {
		out = append(out, raw.(map[string]any))
	}
	return out
}

func TestPlanMeal(t *testing.T) {
	h := newHarness(t)
	five := h.plannerOffset(5)

	// A note on an empty day.
	v := h.ok("ah_plan_meal", map[string]any{"date": five, "text": "  Uit de   vriezer "})
	items := dayItems(v)
	if v["added"] != true || len(items) != 1 || items[0]["type"] != "note" || items[0]["text"] != "Uit de vriezer" || items[0]["id"] == nil {
		t.Fatalf("note = %v", v)
	}
	noteID := items[0]["id"]

	// A product next to it: the note stays, with its id; the title is AH's.
	v = h.ok("ah_plan_meal", map[string]any{"date": five, "product_id": fakeah.Milk1L})
	items = dayItems(v)
	if len(items) != 2 || items[0]["id"] != noteID || items[1]["title"] != "AH Halfvolle melk" || v["warning"] != nil {
		t.Fatalf("product = %v", v)
	}

	// An Allerhande and an own recipe, with their real titles.
	v = h.ok("ah_plan_meal", map[string]any{"date": five, "recipe_kind": "allerhande", "recipe_id": fakeah.AllerhandeRecipeID})
	if items = dayItems(v); len(items) != 3 || items[2]["recipe_kind"] != "allerhande" || items[2]["title"] != "Stamppot boerenkool" {
		t.Fatalf("recipe = %v", v)
	}
	v = h.ok("ah_plan_meal", map[string]any{"date": five, "recipe_kind": "own", "recipe_id": fakeah.OwnRecipeID})
	if items = dayItems(v); len(items) != 4 || items[3]["recipe_kind"] != "own" {
		t.Fatalf("own recipe = %v", v)
	}

	// The same recipe again: nothing written.
	writes := h.fake.Ops("planner_write")
	v = h.ok("ah_plan_meal", map[string]any{"date": five, "recipe_kind": "own", "recipe_id": fakeah.OwnRecipeID})
	if v["added"] != false || h.fake.Ops("planner_write") != writes {
		t.Fatalf("duplicate = %v", v)
	}

	// Existing entries are written back as AH holds them (HTML entities too).
	h.ok("ah_plan_meal", map[string]any{"date": h.plannerOffset(2), "text": "Boodschappen halen"})
	day2 := h.fake.PlannerDay(2)
	if len(day2) != 3 || day2[0]["text"] != "Kerstmarkt school &amp; daarna uit eten." {
		t.Fatalf("day 2 = %v", day2)
	}

	// Arguments.
	h.fails("ah_plan_meal", map[string]any{"date": five}, codeInvalid)
	h.fails("ah_plan_meal", map[string]any{"date": five, "text": "x", "product_id": fakeah.Milk1L}, codeInvalid)
	h.fails("ah_plan_meal", map[string]any{"date": five, "recipe_id": fakeah.OwnRecipeID}, codeInvalid)
	h.fails("ah_plan_meal", map[string]any{"date": five, "recipe_kind": "mine", "recipe_id": 1}, codeInvalid)
	h.fails("ah_plan_meal", map[string]any{"date": "morgen", "text": "x"}, codeInvalid)
	h.fails("ah_plan_meal", map[string]any{"date": five, "text": strings.Repeat("x", 201)}, codeInvalid)
	h.fails("ah_plan_meal", map[string]any{"date": h.plannerOffset(20), "text": "x"}, codeInvalid)
	h.fails("ah_plan_meal", map[string]any{"date": h.plannerOffset(-1), "text": "x"}, codeInvalid)
	h.fails("ah_plan_meal", map[string]any{"date": five, "product_id": 999999}, codeNotFound)
}

func TestPlanMealRefused(t *testing.T) {
	h := newHarness(t)
	h.fake.PlannerRefuses = true
	d := h.fails("ah_plan_meal", map[string]any{"date": h.plannerOffset(4), "text": "x"}, codeUpstream)
	if strings.Contains(fmt.Sprint(d), "12345678") || len(h.fake.PlannerDay(4)) != 0 {
		t.Fatalf("refused = %v, day = %v", d, h.fake.PlannerDay(4))
	}
	// A day with an entry the server cannot read is not rewritten.
	h.fake.PlannerRefuses = false
	h.fake.MealPlanFailures = true
	h.fails("ah_plan_meal", map[string]any{"date": h.plannerOffset(3), "text": "x"}, codeUpstream)
	h.ok("ah_plan_meal", map[string]any{"date": h.plannerOffset(4), "text": "x"})
}

func TestUnplanMeal(t *testing.T) {
	h := newHarness(t)
	one := h.plannerOffset(1)
	before := h.fake.PlannerDay(1) // baguette, own recipe
	baguette, own := before[0]["id"], before[1]["id"]

	d := h.fails("ah_unplan_meal", map[string]any{"date": one, "item_id": baguette}, codeConfirm)
	if d["would_remove"].(map[string]any)["product_id"] != float64(fakeah.Baguette) || len(h.fake.PlannerDay(1)) != 2 {
		t.Fatalf("preview = %v", d)
	}
	v := h.ok("ah_unplan_meal", map[string]any{"date": one, "item_id": baguette, "confirm": "yes"})
	after := h.fake.PlannerDay(1)
	if len(after) != 1 || after[0]["id"] != own || v["warning"] != nil || len(dayItems(v)) != 1 {
		t.Fatalf("unplan = %v, day = %v", v, after)
	}
	h.fails("ah_unplan_meal", map[string]any{"date": one, "item_id": baguette, "confirm": "yes"}, codeNotFound)
	h.fails("ah_unplan_meal", map[string]any{"date": one, "item_id": 0}, codeInvalid)

	// The last entry: the day is empty afterwards.
	h.ok("ah_unplan_meal", map[string]any{"date": one, "item_id": own, "confirm": "yes"})
	if len(h.fake.PlannerDay(1)) != 0 {
		t.Fatalf("day = %v", h.fake.PlannerDay(1))
	}
}

// The default share comes from AH_MCP_STANDING_SHARE (Deps.StandingShare)
// and the tool description states it.
func TestPlanGroceriesConfiguredShare(t *testing.T) {
	h := newHarness(t)
	if desc := h.tool("ah_plan_groceries").Description; !strings.Contains(desc, "now 1/6 by default") || !strings.Contains(desc, "that is 1 l") {
		t.Fatalf("default description = %s", desc)
	}
	quarter := 0.25
	h.d.StandingShare = &quarter
	tool := h.tool("ah_plan_groceries")
	if !strings.Contains(tool.Description, "now 1/4 by default") || !strings.Contains(tool.Description, "that is 1,5 l") ||
		!strings.Contains(fmt.Sprint(tool.InputSchema.Properties["standing_share_for_recipes"]), "default 0.25 = 1/4") {
		t.Fatalf("description = %s\n%v", tool.Description, tool.InputSchema.Properties["standing_share_for_recipes"])
	}
	// With 1/4 of 1 kg (250 g) the cheesecake's 500 g still needs a kilo extra;
	// the merged entry reports the share used.
	v := h.ok("ah_plan_groceries", map[string]any{"favorite_lists": []any{"Basis producten"}})
	if merged := fmt.Sprint(v["merged"]); !strings.Contains(merged, "share:0.25") || !strings.Contains(merged, "the 1/4 share (250 g)") {
		t.Fatalf("merged = %v", merged)
	}
}
