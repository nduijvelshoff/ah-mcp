// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package tools

import (
	"strings"
	"testing"

	"github.com/fedorov-xyz/ah-mcp/internal/testutil/fakeah"
)

func quiche() map[string]any {
	return map[string]any{
		"title":       "Miniquiche met ham",
		"ingredients": []any{"12 plakjes stevige ham", " 4  eieren ", "", "4 eetlepels mascarpone"},
		"steps":       []any{"Verwarm de oven voor.", "Vul de bakjes en bak ze 15 minuten."},
		"servings":    4,
		"minutes":     15,
		"category":    "toetjes",
	}
}

func TestSaveOwnRecipe(t *testing.T) {
	h := newHarness(t)
	v := h.ok("ah_save_own_recipe", quiche())
	r := v["recipe"].(map[string]any)
	id := int(r["id"].(float64))
	if id != fakeah.SavedOwnRecipeID || r["kind"] != "own" || r["title"] != "Miniquiche met ham" {
		t.Fatalf("saved = %v", v)
	}
	sent := h.fake.OwnRecipe(id)
	if got := sent["ingredients"].([]any); len(got) != 3 || got[1] != "4 eieren" {
		t.Fatalf("ingredients sent = %v", got)
	}
	if sent["description"] != "" || sent["servingsNumber"] != 4.0 || sent["cookTime"] != 15.0 {
		t.Fatalf("recipe sent = %v", sent)
	}
	if c := v["category"].(map[string]any); c["name"] != "Toetjes" {
		t.Fatalf("category = %v", v["category"])
	}

	// It is own in both categories, though AH lists the assigned one as "A".
	saved := h.ok("ah_saved_recipes", map[string]any{"query": "miniquiche"})
	cats := list(saved["categories"])
	if len(cats) != 2 {
		t.Fatalf("saved recipes = %v", saved)
	}
	for _, c := range cats {
		rs := list(c.(map[string]any)["recipes"])
		if len(rs) != 1 || rs[0].(map[string]any)["kind"] != "own" {
			t.Fatalf("category %v", c)
		}
	}

	// The same title again is refused; replacing needs confirm.
	h.fails("ah_save_own_recipe", quiche(), codeInvalid)
	again := quiche()
	again["recipe_id"] = id
	again["title"] = "Miniquiches met ham"
	delete(again, "category")
	p := h.fails("ah_save_own_recipe", again, codeConfirm)
	if !strings.Contains(p["message"].(string), "Miniquiche met ham") {
		t.Fatalf("preview = %v", p)
	}
	again["confirm"] = "yes"
	again["category"] = "Toetjes"
	v = h.ok("ah_save_own_recipe", again)
	if r := v["recipe"].(map[string]any); r["title"] != "Miniquiches met ham" || int(r["id"].(float64)) != id {
		t.Fatalf("replaced = %v", v)
	}

	// Already in Toetjes: not assigned twice (AH would list it twice).
	if n := h.fake.Ops("recipe_assign"); n != 1 {
		t.Fatalf("assigned %d times", n)
	}

	// The default category needs no assignment; it is planned as own.
	h.ok("ah_plan_meal", map[string]any{"date": h.plannerOffset(1), "recipe_kind": "own", "recipe_id": id})
}

func TestSaveOwnRecipeRefusals(t *testing.T) {
	h := newHarness(t)
	bad := func(change func(map[string]any), code string) {
		t.Helper()
		a := quiche()
		change(a)
		h.fails("ah_save_own_recipe", a, code)
	}
	bad(func(a map[string]any) { a["title"] = "  " }, codeInvalid)
	bad(func(a map[string]any) { a["title"] = strings.Repeat("x", 101) }, codeInvalid)
	bad(func(a map[string]any) { a["ingredients"] = []any{" "} }, codeInvalid)
	bad(func(a map[string]any) { a["steps"] = []any{strings.Repeat("y", 1001)} }, codeInvalid)
	bad(func(a map[string]any) { a["source_url"] = "http://example.com/x" }, codeInvalid)
	bad(func(a map[string]any) { a["category"] = "Bestaat niet" }, codeNotFound)
	bad(func(a map[string]any) { a["recipe_id"] = 999; a["confirm"] = "yes" }, codeNotFound)
	// An existing own recipe's title (case ignored).
	bad(func(a map[string]any) { a["title"] = "rode KOOL-ovenschotel" }, codeInvalid)

	h.fake.RecipeSaveRefuses = true
	v := h.fails("ah_save_own_recipe", quiche(), codeUpstream)
	if strings.Contains(v["message"].(string), "memberId") {
		t.Fatalf("member id leaked: %v", v)
	}
}
