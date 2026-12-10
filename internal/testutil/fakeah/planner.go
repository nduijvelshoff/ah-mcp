// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package fakeah

import (
	"fmt"
	"strings"
	"time"
)

// Synthetic week planner, favourite lists and catalogue products.
const (
	PancakesRecipeID   = 9002 // Allerhande, 300 ml melk
	CheesecakeRecipeID = 9003 // Allerhande, 200 ml melk, optional slagroom
	Milk1L             = 300100
	Milk2L             = 300200
	Yoghurt            = 300300
	Baguette           = 300400
	BasicsListID       = "305e6a50-a970-457b-8831-409f572832d4"
	FavouritesListID   = "8b1c2d3e-0000-4000-8000-000000000002"
)

// catalogue answers the product detail endpoint for the planner products.
var catalogue = map[int][2]string{
	Milk1L:   {"AH Halfvolle melk", "1 l"},
	Milk2L:   {"AH Halfvolle melk", "2 l"},
	Yoghurt:  {"AH Griekse yoghurt", "1 kg"},
	Baguette: {"AH Stokbrood wit", "per stuk"},
}

func productCard(id int) (map[string]any, bool) {
	p, ok := catalogue[id]
	if !ok {
		return nil, false
	}
	return map[string]any{"productCard": map[string]any{"webshopId": id, "title": p[0], "salesUnitSize": p[1],
		"currentPrice": 1.5, "availableOnline": true, "isOrderable": true}}, true
}

// groceryProduct answers MCPGroceryProduct like AH: an unknown id gives
// null data and a redacted error.
func groceryProduct(id int) map[string]any {
	p, ok := catalogue[id]
	if !ok {
		return map[string]any{"data": nil, "errors": []any{map[string]any{"message": "Subgraph errors redacted", "path": []any{"product"}}}}
	}
	return map[string]any{"data": map[string]any{"product": map[string]any{"id": id, "title": p[0], "salesUnitSize": p[1],
		"availability": map[string]any{"isOrderable": true}}}}
}

type favItem struct {
	id        string
	productID int
	quantity  int
}

type favList struct {
	id, name string
	items    []favItem
}

func defaultFavorites() []*favList {
	return []*favList{
		{id: BasicsListID, name: "Basis producten", items: []favItem{
			{id: "item-1", productID: Milk2L, quantity: 3},
			{id: "item-2", productID: Yoghurt, quantity: 0}, // added in the app: no quantity
		}},
		{id: FavouritesListID, name: "Mijn favorieten"},
	}
}

// Favorite returns the quantity of a product on a list (0 when absent).
func (f *Fake) Favorite(listID string, productID int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.favorites {
		if strings.EqualFold(l.id, listID) {
			for _, it := range l.items {
				if it.productID == productID {
					return it.quantity
				}
			}
		}
	}
	return 0
}

func (f *Fake) favoriteLists(vars map[string]any, withItems bool) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids, _ := vars["ids"].([]any)
	out := []any{}
	for _, l := range f.favorites {
		if len(ids) > 0 {
			match := false
			for _, id := range ids {
				// AH takes the ids in upper case; the fake checks it.
				s, _ := id.(string)
				match = match || (s == strings.ToUpper(l.id))
			}
			if !match {
				continue
			}
		}
		m := map[string]any{"id": l.id, "description": l.name, "totalSize": len(l.items), "updatedAt": "2026-12-01T10:00:00Z"}
		if withItems {
			items := []any{}
			for _, it := range l.items {
				items = append(items, map[string]any{"id": it.id, "productId": it.productID, "quantity": it.quantity})
			}
			m["items"] = items
		}
		out = append(out, m)
	}
	return map[string]any{"data": map[string]any{"favoriteListV2": out}}
}

func (f *Fake) favoriteList(id any) *favList {
	s, _ := id.(string)
	for _, l := range f.favorites {
		if s == strings.ToUpper(l.id) {
			return l
		}
	}
	return nil
}

func (f *Fake) favoriteSet(vars map[string]any) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.favoriteList(vars["id"])
	if l == nil {
		return map[string]any{"data": map[string]any{"favoriteListProductsAddV2": map[string]any{"status": "FAILED", "errorMessage": "no list"}}}
	}
	products, _ := vars["products"].([]any)
	for _, p := range products {
		m, _ := p.(map[string]any)
		pid, qty := idOf(m["productId"]), idOf(m["quantity"])
		found := false
		for i := range l.items {
			if l.items[i].productID == pid {
				l.items[i].quantity, found = qty, true
			}
		}
		if !found {
			f.seq++
			l.items = append(l.items, favItem{id: fmt.Sprintf("item-n%d", f.seq), productID: pid, quantity: qty})
		}
	}
	return map[string]any{"data": map[string]any{"favoriteListProductsAddV2": map[string]any{"status": "SUCCESS"}}}
}

func (f *Fake) favoriteDelete(vars map[string]any) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.favoriteList(vars["id"])
	if l == nil {
		return map[string]any{"data": map[string]any{"favoriteListProductsDeleteV2": map[string]any{"status": "FAILED"}}}
	}
	ids, _ := vars["itemIds"].([]any)
	drop := map[string]bool{}
	for _, id := range ids {
		s, _ := id.(string)
		drop[s] = true
	}
	kept := l.items[:0]
	for _, it := range l.items {
		if !drop[it.id] {
			kept = append(kept, it)
		}
	}
	l.items = kept
	return map[string]any{"data": map[string]any{"favoriteListProductsDeleteV2": map[string]any{"status": "SUCCESS"}}}
}

// mealPlan is today and the next 13 days: pancakes today, a baguette and
// the own recipe tomorrow, a note and cheesecake the day after, and
// pancakes again in nine days (outside a default week). With
// MealPlanFailures one entry fails like an unpublished recipe.
func (f *Fake) mealPlan() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.initPlanner()
	today := plannerToday()
	var errs []any
	days := []any{}
	for i := 0; i < 14; i++ {
		items := []any{}
		for _, it := range f.planner[i] {
			items = append(items, it)
		}
		if f.MealPlanFailures && i == 3 {
			items = append(items, nil)
			errs = append(errs, map[string]any{"message": "Subgraph errors redacted", "path": []any{"recipeWeekPlannerOverview", "days", 3, "items", len(items) - 1}})
		}
		days = append(days, map[string]any{"date": today.AddDate(0, 0, i).Format("2006-01-02"), "items": items})
	}
	out := map[string]any{"data": map[string]any{"recipeWeekPlannerOverview": map[string]any{"days": days}}}
	if errs != nil {
		out["errors"] = errs
	}
	return out
}

func plannerToday() time.Time {
	loc, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		loc = time.UTC
	}
	t := time.Now().In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

func (f *Fake) plannerID() int {
	f.seq++
	return 15950000 + f.seq
}

func (f *Fake) initPlanner() {
	if f.planner != nil {
		return
	}
	item := func(m map[string]any) map[string]any {
		m["id"] = f.plannerID()
		return m
	}
	f.planner = map[int][]map[string]any{
		0: {item(map[string]any{"__typename": "WeekPlannerRecipeItem", "recipeId": PancakesRecipeID, "recipeTitle": "Pannenkoeken"})},
		1: {item(map[string]any{"__typename": "WeekPlannerProductItem", "productId": Baguette, "productTitle": "AH Stokbrood wit"}),
			item(map[string]any{"__typename": "WeekPlannerMemberRecipeItem", "recipeId": OwnRecipeID, "recipeTitle": "Rode kool-ovenschotel"})},
		2: {item(map[string]any{"__typename": "WeekPlannerNoteItem", "text": "Kerstmarkt school &amp; daarna uit eten."}),
			item(map[string]any{"__typename": "WeekPlannerRecipeItem", "recipeId": CheesecakeRecipeID, "recipeTitle": "Kwarktaart"})},
		9: {item(map[string]any{"__typename": "WeekPlannerRecipeItem", "recipeId": PancakesRecipeID, "recipeTitle": "Pannenkoeken"})},
	}
}

// plannerWrite answers recipeUpdateWeekPlannerItems as AH did on
// 2026-12-10: each day sent replaces that day's items; an item with an id
// keeps it, one without gets a new one; one incomplete item (or a day
// outside the two weeks) fails the whole write, naming the member id.
func (f *Fake) plannerWrite(vars map[string]any) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.initPlanner()
	failed := map[string]any{"data": map[string]any{"recipeUpdateWeekPlannerItems": map[string]any{
		"status": "FAILED", "errorMessage": "Mutation 'recipeUpdateWeekPlannerItems' failed for memberId: 12345678"}}}
	if f.PlannerRefuses {
		return failed
	}
	input, _ := vars["input"].(map[string]any)
	daysIn, _ := input["days"].([]any)
	today := plannerToday()
	next := map[int][]map[string]any{}
	for _, raw := range daysIn {
		dm, _ := raw.(map[string]any)
		date, _ := dm["date"].(string)
		t, err := time.ParseInLocation("2006-01-02", date, today.Location())
		offset := int(t.Sub(today).Hours()/24 + 0.5)
		if err != nil || offset < 0 || offset > 13 {
			return failed
		}
		items, _ := dm["items"].([]any)
		day := []map[string]any{}
		for _, ri := range items {
			m, _ := ri.(map[string]any)
			id := idOf(m["id"])
			if id == 0 {
				id = f.plannerID()
			}
			str := func(k string) string { v, _ := m[k].(string); return v }
			var out map[string]any
			switch m["type"] {
			case "NOTE":
				if str("text") != "" {
					out = map[string]any{"__typename": "WeekPlannerNoteItem", "text": str("text")}
				}
			case "RECIPE", "MEMBER_RECIPE":
				if idOf(m["recipeId"]) != 0 && str("recipeTitle") != "" {
					tn := "WeekPlannerRecipeItem"
					if m["type"] == "MEMBER_RECIPE" {
						tn = "WeekPlannerMemberRecipeItem"
					}
					out = map[string]any{"__typename": tn, "recipeId": idOf(m["recipeId"]), "recipeTitle": str("recipeTitle")}
				}
			case "PRODUCT":
				if idOf(m["productId"]) != 0 && str("productTitle") != "" {
					out = map[string]any{"__typename": "WeekPlannerProductItem", "productId": idOf(m["productId"]), "productTitle": str("productTitle")}
				}
			}
			if out == nil {
				return failed
			}
			out["id"] = id
			day = append(day, out)
		}
		next[offset] = day
	}
	for off, day := range next {
		f.planner[off] = day
	}
	return map[string]any{"data": map[string]any{"recipeUpdateWeekPlannerItems": map[string]any{"status": "SUCCESS", "errorMessage": nil}}}
}

// PlannerDay returns the items AH holds on the day offset days from today
// (as GraphQL objects).
func (f *Fake) PlannerDay(offset int) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.initPlanner()
	return append([]map[string]any(nil), f.planner[offset]...)
}

func sizedSuggestion(index int, text string, optional bool, amount float64, unit string, productID int, qty float64) map[string]any {
	p := catalogue[productID]
	return map[string]any{"index": index, "optional": optional,
		"ingredient": map[string]any{"completeText": text, "rawIngredientText": text, "name": text, "quantityFloat": amount, "quantityUnit": unit},
		"productSuggestion": map[string]any{"quantity": qty, "product": map[string]any{
			"id": productID, "title": p[0], "salesUnitSize": p[1],
			"priceV2": map[string]any{"now": map[string]any{"amount": 1.5}}, "availability": map[string]any{"isOrderable": true}}}}
}

// plannerRecipeProducts answers the suggestions of the planner's Allerhande
// recipes; nil for other ids.
func plannerRecipeProducts(id int) []any {
	switch id {
	case PancakesRecipeID:
		return []any{
			sizedSuggestion(0, "300 ml halfvolle melk", false, 300, "ml", Milk1L, 1),
			suggestion(1, "3 eieren", false, 0, "", 0, false),
		}
	case CheesecakeRecipeID:
		return []any{
			sizedSuggestion(0, "200 ml halfvolle melk", false, 200, "ml", Milk1L, 1),
			sizedSuggestion(1, "500 g Griekse yoghurt", false, 500, "g", Yoghurt, 1),
			sizedSuggestion(2, "slagroom", true, 0, "", Milk1L, 1),
		}
	}
	return nil
}
