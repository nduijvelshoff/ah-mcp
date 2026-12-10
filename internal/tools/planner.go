// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package tools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/fedorov-xyz/ah-mcp/internal/ah"
	"github.com/fedorov-xyz/ah-mcp/internal/cache"
	"github.com/fedorov-xyz/ah-mcp/internal/util"
)

const plannerNote = "The week planner is the one in the AH app (Koken → Mijn maaltijdplanner), two weeks from today. Plan a recipe, product " +
	"or note with ah_plan_meal and take an entry off with ah_unplan_meal. To shop for the planned days, use ah_plan_groceries."

const favoritesNote = "Favourite lists are the user's own lists in the AH app (\"Zelfgemaakte lijstjes\", e.g. \"Basis producten\"). " +
	"The app does not show quantities, but AH keeps one per product: set it with ah_set_favorite_list_items " +
	"(e.g. 3 for three packs of milk each week). Nothing goes on the shopping list from here: use ah_plan_groceries."

// maxPlanDays caps the period of ah_meal_plan and ah_plan_groceries; AH's
// planner holds about two weeks.
const maxPlanDays = 14

// datePeriod reads from/to (YYYY-MM-DD, Dutch dates). Missing from is today,
// missing to is from plus defaultDays-1.
func (d *Deps) datePeriod(from, to string, defaultDays int) (string, string, *mcp.CallToolResult) {
	start := d.today()
	if s := strings.TrimSpace(from); s != "" {
		t, err := time.ParseInLocation(day, s, amsterdam)
		if err != nil {
			return "", "", invalid("from must be a date as YYYY-MM-DD")
		}
		start = t
	}
	end := start.AddDate(0, 0, defaultDays-1)
	if s := strings.TrimSpace(to); s != "" {
		t, err := time.ParseInLocation(day, s, amsterdam)
		if err != nil {
			return "", "", invalid("to must be a date as YYYY-MM-DD")
		}
		end = t
	}
	if end.Before(start) {
		return "", "", invalid("to must not be before from")
	}
	if end.Sub(start) > (maxPlanDays-1)*24*time.Hour+time.Hour {
		return "", "", invalid(fmt.Sprintf("the period may be at most %d days", maxPlanDays))
	}
	return start.Format(day), end.Format(day), nil
}

// planDays returns the planner days in [from, to].
func planDays(days []ah.PlannerDay, from, to string, withEmpty bool) []ah.PlannerDay {
	out := []ah.PlannerDay{}
	for _, dd := range days {
		date := util.DayOf(dd.Date)
		if date < from || date > to || (!withEmpty && len(dd.Items) == 0) {
			continue
		}
		dd.Date = date
		out = append(out, dd)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

func (d *Deps) mealPlanTool() server.ServerTool {
	tool := mcp.NewTool("ah_meal_plan",
		mcp.WithDescription("Show the week planner of the AH app (\"Mijn maaltijdplanner\") per day: planned Allerhande recipes and own recipes "+
			"(type recipe, with recipe_kind and recipe_id for ah_get_recipe and ah_recipe_products), products (product_id) and notes "+
			"(e.g. \"Uit de vriezer\"). Default: today and the next 6 days. incomplete=true means AH failed on some entries. "+plannerNote),
		mcp.WithString("from", mcp.Description("First day, YYYY-MM-DD (default today).")),
		mcp.WithString("to", mcp.Description("Last day, YYYY-MM-DD (default 6 days after from; at most 14 days in all).")),
		mcp.WithBoolean("include_empty_days", mcp.Description("Also list days with nothing planned (default false).")),
		readOnlyOutside("Albert Heijn: Meal Planner"),
	)
	return server.ServerTool{Tool: tool, Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var a struct {
			From      string `json:"from"`
			To        string `json:"to"`
			WithEmpty bool   `json:"include_empty_days"`
		}
		if r := bind(req, &a); r != nil {
			return r, nil
		}
		from, to, fail := d.datePeriod(a.From, a.To, 7)
		if fail != nil {
			return fail, nil
		}
		c, fail := d.begin(ctx)
		if fail != nil {
			return fail, nil
		}
		all, incomplete, err := ah.MealPlan(ctx, c.c)
		if err != nil {
			return d.upstream(c, "get meal plan", err), nil
		}
		days := planDays(all, from, to, a.WithEmpty)
		items := 0
		for _, dd := range days {
			items += len(dd.Items)
		}
		v := map[string]any{"from": from, "to": to, "days": days, "item_count": items, "note": plannerNote}
		if incomplete {
			v["incomplete"] = true
		}
		return ok(fmt.Sprintf("%d planned item(s) on %d day(s) from %s to %s.", items, len(days), from, to), v), nil
	}}
}

// groceryProduct looks a product up for its title and size (cached: it is
// AH's catalogue, the same for everyone).
func (d *Deps) groceryProduct(c *call, id int) (ah.GroceryProduct, error) {
	return cache.GetOrLoad(d.Cache, cache.Global, fmt.Sprintf("grocery-product:%d", id), cache.TTLProduct, func() (ah.GroceryProduct, error) {
		return ah.GroceryProductByID(c.ctx, c.c, id)
	})
}

// groceryProducts looks up several products, one at a time (the client is
// not shared between goroutines; the lookups are cached). A product AH
// cannot find keeps a placeholder title and is not orderable.
func (d *Deps) groceryProducts(c *call, ids []int) (map[int]ah.GroceryProduct, error) {
	out := make(map[int]ah.GroceryProduct, len(ids))
	for _, id := range ids {
		if _, done := out[id]; done {
			continue
		}
		p, err := d.groceryProduct(c, id)
		switch {
		case err == nil:
			out[id] = p
		case errors.Is(err, ah.ErrProductUnknown):
			out[id] = ah.GroceryProduct{ID: id, Title: fmt.Sprintf("product %d (not found at AH)", id)}
		default:
			return out, err
		}
	}
	return out, nil
}

// findFavoriteList finds a list by id or by name (exact, ignoring case,
// else the one list whose name contains the text).
func findFavoriteList(lists []ah.FavoriteList, want string) (ah.FavoriteList, *mcp.CallToolResult) {
	w := strings.ToLower(strings.TrimSpace(want))
	var partial []ah.FavoriteList
	for _, l := range lists {
		if strings.EqualFold(l.ID, w) || strings.ToLower(l.Name) == w {
			return l, nil
		}
		if strings.Contains(strings.ToLower(l.Name), w) {
			partial = append(partial, l)
		}
	}
	if len(partial) == 1 && w != "" {
		return partial[0], nil
	}
	names := make([]string, 0, len(lists))
	for _, l := range lists {
		names = append(names, l.Name)
	}
	msg := fmt.Sprintf("no favourite list %q; the lists are: %s", want, strings.Join(names, ", "))
	if len(partial) > 1 {
		msg = fmt.Sprintf("%q matches several favourite lists; name one of: %s", want, strings.Join(names, ", "))
	}
	return ah.FavoriteList{}, toolError(codeNotFound, msg, nil)
}

type favoriteLine struct {
	ProductID int    `json:"product_id"`
	Title     string `json:"title"`
	UnitSize  string `json:"unit_size,omitempty"`
	Quantity  int    `json:"quantity"`
	Orderable bool   `json:"orderable"`
}

func (d *Deps) favoriteLines(c *call, items []ah.FavoriteItem) ([]favoriteLine, error) {
	ids := make([]int, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ProductID)
	}
	products, err := d.groceryProducts(c, ids)
	out := make([]favoriteLine, 0, len(items))
	for _, it := range items {
		p := products[it.ProductID]
		out = append(out, favoriteLine{ProductID: it.ProductID, Title: p.Title, UnitSize: p.UnitSize, Quantity: it.Quantity, Orderable: p.Orderable})
	}
	return out, err
}

func (d *Deps) favoriteListsTool() server.ServerTool {
	tool := mcp.NewTool("ah_favorite_lists",
		mcp.WithDescription("List the user's favourite lists in the AH app, or with list, the products on one list with title, unit size and the "+
			"quantity AH keeps for each. "+favoritesNote),
		mcp.WithString("list", mcp.Description("Name or id of one list, e.g. \"Basis producten\". Omit to list all lists.")),
		readOnly("Albert Heijn: Favourite Lists"),
	)
	return server.ServerTool{Tool: tool, Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var a struct {
			List string `json:"list"`
		}
		if r := bind(req, &a); r != nil {
			return r, nil
		}
		c, fail := d.begin(ctx)
		if fail != nil {
			return fail, nil
		}
		lists, err := ah.FavoriteLists(ctx, c.c)
		if err != nil {
			return d.upstream(c, "get favourite lists", err), nil
		}
		if strings.TrimSpace(a.List) == "" {
			return ok(fmt.Sprintf("%d favourite list(s).", len(lists)), map[string]any{"lists": lists, "note": favoritesNote}), nil
		}
		l, fail := findFavoriteList(lists, a.List)
		if fail != nil {
			return fail, nil
		}
		items, err := ah.FavoriteListItems(ctx, c.c, l.ID)
		if err != nil {
			return d.upstream(c, "get favourite list", err), nil
		}
		lines, err := d.favoriteLines(c, items)
		if err != nil {
			d.logAH(c, "get product", err)
		}
		return ok(fmt.Sprintf("%s: %d product(s).", l.Name, len(lines)),
			map[string]any{"list": l, "items": lines, "note": favoritesNote}), nil
	}}
}

func (d *Deps) setFavoriteListItemsTool() server.ServerTool {
	tool := mcp.NewTool("ah_set_favorite_list_items",
		mcp.WithDescription("Set how many of a product the household wants on one of their favourite lists (adds the product when it is not on the "+
			"list yet), e.g. 3 packs of milk on \"Basis producten\". Quantity 0 removes the product from the list, which requires confirm=\"yes\" "+
			"(without it: confirm_required with a preview). The result re-reads the list. "+favoritesNote),
		mcp.WithString("list", mcp.Required(), mcp.Description("Name or id of the list, from ah_favorite_lists.")),
		mcp.WithArray("items", mcp.Required(), mcp.Description("Products and the quantity to keep on the list."), mcp.MinItems(1), mcp.MaxItems(50),
			mcp.Items(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"product_id": map[string]any{"type": "integer", "minimum": 1},
					"quantity":   map[string]any{"type": "integer", "minimum": 0, "maximum": 99},
				},
				"required": []string{"product_id", "quantity"},
			})),
		confirmParam(`Must be "yes" to remove products (quantity 0).`),
		annotations("Albert Heijn: Set Favourite List Items", false, true, true),
	)
	return server.ServerTool{Tool: tool, Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var a struct {
			List  string `json:"list"`
			Items []struct {
				ProductID int  `json:"product_id"`
				Quantity  *int `json:"quantity"`
			} `json:"items"`
			Confirm string `json:"confirm"`
		}
		if r := bind(req, &a); r != nil {
			return r, nil
		}
		if strings.TrimSpace(a.List) == "" {
			return invalid("list is required"), nil
		}
		if len(a.Items) == 0 || len(a.Items) > 50 {
			return invalid("pass 1 to 50 items"), nil
		}
		set, remove := map[int]int{}, map[int]bool{}
		for _, it := range a.Items {
			if it.ProductID <= 0 || it.Quantity == nil || *it.Quantity < 0 || *it.Quantity > 99 {
				return invalid("every item needs a positive product_id and a quantity from 0 to 99"), nil
			}
			if *it.Quantity == 0 {
				remove[it.ProductID] = true
				delete(set, it.ProductID)
			} else {
				set[it.ProductID] = *it.Quantity
				delete(remove, it.ProductID)
			}
		}
		c, fail := d.begin(ctx)
		if fail != nil {
			return fail, nil
		}
		lists, err := ah.FavoriteLists(ctx, c.c)
		if err != nil {
			return d.upstream(c, "get favourite lists", err), nil
		}
		l, fail := findFavoriteList(lists, a.List)
		if fail != nil {
			return fail, nil
		}
		before, err := ah.FavoriteListItems(ctx, c.c, l.ID)
		if err != nil {
			return d.upstream(c, "get favourite list", err), nil
		}
		var itemIDs []string
		var removing []ah.FavoriteItem
		notOnList := []int{}
		for pid := range remove {
			found := false
			for _, it := range before {
				if it.ProductID == pid {
					itemIDs = append(itemIDs, it.ItemID)
					removing = append(removing, it)
					found = true
				}
			}
			if !found {
				notOnList = append(notOnList, pid)
			}
		}
		sort.Ints(notOnList)
		if len(itemIDs) > 0 && !util.IsYes(a.Confirm) {
			lines, _ := d.favoriteLines(c, removing)
			return toolError(codeConfirm, fmt.Sprintf("this removes %d product(s) from %q", len(lines), l.Name),
				map[string]any{"would_remove": lines}), nil
		}
		if len(set) > 0 {
			if err := ah.SetFavoriteQuantities(ctx, c.c, l.ID, set); err != nil {
				return d.upstream(c, "set favourite list quantities", err), nil
			}
		}
		if len(itemIDs) > 0 {
			if err := ah.RemoveFavoriteItems(ctx, c.c, l.ID, itemIDs); err != nil {
				return d.upstream(c, "remove from favourite list", err), nil
			}
		}
		after, err := ah.FavoriteListItems(ctx, c.c, l.ID)
		if err != nil {
			return d.upstream(c, "get favourite list", err), nil
		}
		now := map[int]int{}
		for _, it := range after {
			now[it.ProductID] += it.Quantity
		}
		notApplied := []map[string]any{}
		for pid, q := range set {
			if now[pid] != q {
				notApplied = append(notApplied, map[string]any{"product_id": pid, "wanted": q, "on_list": now[pid]})
			}
		}
		for pid := range remove {
			if now[pid] > 0 {
				notApplied = append(notApplied, map[string]any{"product_id": pid, "wanted": 0, "on_list": now[pid]})
			}
		}
		lines, err := d.favoriteLines(c, after)
		if err != nil {
			d.logAH(c, "get product", err)
		}
		v := map[string]any{"list": l, "items": lines, "not_applied": notApplied, "not_on_list": notOnList}
		summary := fmt.Sprintf("%s: set %d, removed %d product(s).", l.Name, len(set), len(itemIDs))
		if len(notApplied) > 0 {
			summary += fmt.Sprintf(" AH did not apply %d change(s): see not_applied.", len(notApplied))
		}
		return ok(summary, v), nil
	}}
}

type plannedRecipe struct {
	date  string
	kind  ah.RecipeKind
	id    int
	title string
}

func (d *Deps) planGroceriesTool() server.ServerTool {
	tool := mcp.NewTool("ah_plan_groceries",
		mcp.WithDescription("Work out the groceries for a period from the AH week planner and the user's favourite lists, without adding anything. "+
			"Ingredients of all planned recipes are added up per article and rounded up to whole packages (3 recipes with 200 ml milk: one "+
			"1 l pack, not three); products of favourite lists (with their quantity) and products planned in the planner are wanted as they are; "+
			"recipes may take a share of those standing products of the same article (now "+util.FormatFraction(d.standingShare())+
			" by default: with 3 × 2 l milk on \"Basis producten\" that is "+util.FormatMeasure(6000*d.standingShare(), util.UnitML)+
			"), and what they need beyond it is bought extra in whole packs; what is already on "+
			"the shopping list or in the active order is subtracted, so calling it twice adds nothing twice. Returns add_items, ready for "+
			"ah_add_to_shopping_list items, with the reasons per product; unmatched ingredients have no AH product (search them with "+
			"ah_search_products); merged reports per article what the recipes need, the standing stock, the share they take, the extra packs "+
			"(0 if none) and a summary sentence. Show the plan to the user, always say per merged product briefly what the recipes take from "+
			"the standing products and whether extra was added, and let them drop what they still have (e.g. spices) before adding. "+plannerNote),
		mcp.WithString("from", mcp.Description("First day, YYYY-MM-DD (default today).")),
		mcp.WithString("to", mcp.Description("Last day, YYYY-MM-DD (default 6 days after from; at most 14 days in all).")),
		mcp.WithArray("favorite_lists", mcp.Description("Names or ids of favourite lists to buy as well, e.g. [\"Basis producten\"]. Default none."),
			mcp.MaxItems(10), mcp.Items(map[string]any{"type": "string", "minLength": 1})),
		mcp.WithInteger("servings", mcp.Min(1), mcp.Max(50),
			mcp.Description("Allerhande recipes: scale to this many servings (default: each recipe's own). Own recipes keep their quantities.")),
		mcp.WithBoolean("include_optional", mcp.Description("Also buy optional ingredients (default false).")),
		mcp.WithNumber("standing_share_for_recipes", mcp.Min(0), mcp.Max(1), mcp.Description("Share (0..1) of the favourite-list and planned "+
			"products of an article that recipes may take (default "+strconv.FormatFloat(math.Round(d.standingShare()*10000)/10000, 'f', -1, 64)+
			" = "+util.FormatFraction(d.standingShare())+"). 0 buys the recipes' packages on top, 1 lets the standing products cover them fully.")),
		mcp.WithBoolean("standing_covers_recipes", mcp.Description("False is the same as standing_share_for_recipes 0 (default true).")),
		readOnlyOutside("Albert Heijn: Plan Groceries"),
	)
	return server.ServerTool{Tool: tool, Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var a struct {
			From            string   `json:"from"`
			To              string   `json:"to"`
			FavoriteLists   []string `json:"favorite_lists"`
			Servings        int      `json:"servings"`
			IncludeOptional bool     `json:"include_optional"`
			StandingCovers  *bool    `json:"standing_covers_recipes"`
			StandingShare   *float64 `json:"standing_share_for_recipes"`
		}
		if r := bind(req, &a); r != nil {
			return r, nil
		}
		from, to, fail := d.datePeriod(a.From, a.To, 7)
		if fail != nil {
			return fail, nil
		}
		if a.Servings < 0 || a.Servings > 50 {
			return invalid("servings must be between 1 and 50"), nil
		}
		if len(a.FavoriteLists) > 10 {
			return invalid("at most 10 favourite lists"), nil
		}
		share := d.standingShare()
		if a.StandingShare != nil {
			share = *a.StandingShare
			if math.IsNaN(share) || share < 0 || share > 1 {
				return invalid("standing_share_for_recipes must be between 0 and 1"), nil
			}
		}
		if a.StandingCovers != nil && !*a.StandingCovers {
			if a.StandingShare != nil && share > 0 {
				return invalid("standing_covers_recipes false contradicts standing_share_for_recipes above 0: give one of them"), nil
			}
			share = 0
		}
		c, fail := d.begin(ctx)
		if fail != nil {
			return fail, nil
		}
		return d.planGroceries(c, from, to, a.FavoriteLists, a.Servings, a.IncludeOptional, share), nil
	}}
}

func (d *Deps) planGroceries(c *call, from, to string, listNames []string, servings int, withOptional bool, share float64) *mcp.CallToolResult {
	all, incomplete, err := ah.MealPlan(c.ctx, c.c)
	if err != nil {
		return d.upstream(c, "get meal plan", err)
	}
	days := planDays(all, from, to, false)
	var recipes []plannedRecipe
	var plannedProducts []ah.PlannerItem
	plannedOn := map[int][]string{}
	notes := []map[string]string{}
	for _, dd := range days {
		for _, it := range dd.Items {
			switch it.Type {
			case ah.PlannerRecipe:
				recipes = append(recipes, plannedRecipe{date: dd.Date, kind: it.RecipeKind, id: it.RecipeID, title: it.Title})
			case ah.PlannerProduct:
				plannedProducts = append(plannedProducts, it)
				plannedOn[it.ProductID] = append(plannedOn[it.ProductID], dd.Date)
			case ah.PlannerNote:
				notes = append(notes, map[string]string{"date": dd.Date, "text": it.Text})
			default:
				incomplete = true
			}
		}
	}

	// Recipes: AH's product per ingredient. The same recipe twice is needed twice.
	type fetched struct {
		list []ah.RecipeProduct
		err  error
	}
	byRecipe := map[string]fetched{}
	var needs []ah.GroceryNeed
	unmatched := []map[string]string{}
	optional := []map[string]string{}
	failed := []map[string]any{}
	for _, r := range recipes {
		key := fmt.Sprintf("%s:%d", r.kind, r.id)
		f, done := byRecipe[key]
		if !done {
			f.list, f.err = ah.RecipeProducts(c.ctx, c.c, r.kind, r.id, servings)
			byRecipe[key] = f
			if f.err != nil {
				d.logAH(c, "get recipe products", f.err)
			}
		}
		name := fmt.Sprintf("%s (%s)", util.Or(r.title, fmt.Sprintf("recipe %d", r.id)), r.date)
		if f.err != nil || len(f.list) == 0 {
			// No suggestions: the ingredients as text, to search one by one.
			if rec, err := d.recipeAnyKind(c, r.kind, r.id); err == nil && len(rec.Ingredients) > 0 {
				for _, in := range rec.Ingredients {
					unmatched = append(unmatched, map[string]string{"recipe": name, "ingredient": in})
				}
				continue
			}
			failed = append(failed, map[string]any{"date": r.date, "title": r.title, "recipe_kind": r.kind, "recipe_id": r.id})
			continue
		}
		for _, p := range f.list {
			switch {
			case p.Optional && !withOptional:
				optional = append(optional, map[string]string{"recipe": name, "ingredient": p.Ingredient})
			case p.Product == nil:
				unmatched = append(unmatched, map[string]string{"recipe": name, "ingredient": p.Ingredient})
			default:
				needs = append(needs, ah.GroceryNeed{Recipe: name, Ingredient: p.Ingredient, Amount: p.Amount, Unit: p.Unit, Quantity: p.Product.Quantity,
					Product: ah.GroceryProduct{ID: p.Product.ProductID, Title: p.Product.Title, UnitSize: p.Product.UnitSize, Orderable: p.Product.Orderable}})
			}
		}
	}

	// Standing products: favourite lists and products in the planner.
	var standing []ah.GroceryWant
	var lookup []int
	type listItems struct {
		list  ah.FavoriteList
		items []ah.FavoriteItem
	}
	var chosen []listItems
	if len(listNames) > 0 {
		lists, err := ah.FavoriteLists(c.ctx, c.c)
		if err != nil {
			return d.upstream(c, "get favourite lists", err)
		}
		seen := map[string]bool{}
		for _, name := range listNames {
			l, fail := findFavoriteList(lists, name)
			if fail != nil {
				return fail
			}
			if seen[l.ID] {
				continue
			}
			seen[l.ID] = true
			items, err := ah.FavoriteListItems(c.ctx, c.c, l.ID)
			if err != nil {
				return d.upstream(c, "get favourite list", err)
			}
			chosen = append(chosen, listItems{l, items})
			for _, it := range items {
				lookup = append(lookup, it.ProductID)
			}
		}
	}
	for _, it := range plannedProducts {
		lookup = append(lookup, it.ProductID)
	}

	// The shopping list and the active order, to subtract.
	b, err := ah.FetchBasket(c.ctx, c.c)
	if err != nil {
		return d.upstream(c, "get shopping list", err)
	}
	keys := map[string]bool{}
	for _, n := range needs {
		keys[ah.GroceryTitleKey(n.Product.Title)] = true
	}
	known := map[int]bool{}
	for _, n := range needs {
		known[n.Product.ID] = true
	}
	for _, id := range lookup {
		known[id] = true
	}
	basketItems := append(append([]ah.BasketItem{}, b.ItemsInList...), b.ItemsInOrder...)
	for _, it := range basketItems {
		// A product of an article a recipe needs: its size counts.
		if pid := it.ProductID(); !known[pid] && keys[ah.GroceryTitleKey(it.Product.Title)] {
			lookup = append(lookup, pid)
			known[pid] = true
		}
	}
	products, err := d.groceryProducts(c, lookup)
	if err != nil {
		return d.upstream(c, "get product", err)
	}
	for _, n := range needs {
		products[n.Product.ID] = n.Product
	}
	for _, l := range chosen {
		for _, it := range l.items {
			standing = append(standing, ah.GroceryWant{Product: products[it.ProductID], Quantity: it.Quantity, Source: l.list.Name})
		}
	}
	for _, it := range plannedProducts {
		dates := plannedOn[it.ProductID]
		if len(dates) == 0 {
			continue // counted at its first day
		}
		p := products[it.ProductID]
		if p.Title == "" || strings.HasPrefix(p.Title, "product ") {
			p.Title = util.Or(it.Title, p.Title)
		}
		standing = append(standing, ah.GroceryWant{Product: p, Quantity: len(dates), Source: "planner " + strings.Join(dates, ", ")})
		plannedOn[it.ProductID] = nil
	}
	var onList []ah.GroceryWant
	for _, it := range basketItems {
		pid := it.ProductID()
		p, ok := products[pid]
		if !ok {
			p = ah.GroceryProduct{ID: pid, Title: it.Product.Title}
		}
		onList = append(onList, ah.GroceryWant{Product: p, Quantity: it.Quantity})
	}

	plan := ah.PlanGroceries(standing, needs, onList, ah.GroceryOptions{StandingShare: share})
	addItems := []productQty{}
	unavailable := []ah.GroceryLine{}
	for _, l := range plan.Lines {
		switch {
		case l.Quantity == 0:
		case !l.Orderable:
			unavailable = append(unavailable, l)
		default:
			addItems = append(addItems, productQty{ProductID: l.ProductID, Quantity: l.Quantity})
		}
	}
	v := map[string]any{
		"from": from, "to": to,
		"recipes":             len(recipes),
		"add_items":           addItems,
		"lines":               plan.Lines,
		"merged":              plan.Merged,
		"unmatched":           unmatched,
		"skipped_optional":    optional,
		"unavailable":         unavailable,
		"failed_recipes":      failed,
		"planner_notes":       notes,
		"favorite_lists_used": len(chosen),
		"has_active_order":    b.HasActiveOrder(),
		"next":                "Show add_items with their reasons and, per merged product, the summary in short (what the recipes take from the standing products, extra packs or none); after the user agrees (and drops what they still have), pass them to ah_add_to_shopping_list as items, at most 50 per call.",
	}
	if incomplete {
		v["incomplete"] = true
	}
	if len(addItems) > 50 {
		v["next"] = "add_items has more than 50 products: call ah_add_to_shopping_list in parts of at most 50."
	}
	summary := fmt.Sprintf("%d recipe(s) from %s to %s: %d product(s) to add", len(recipes), from, to, len(addItems))
	if len(unmatched) > 0 {
		summary += fmt.Sprintf(", %d ingredient(s) without a product", len(unmatched))
	}
	if len(failed) > 0 {
		summary += fmt.Sprintf(", %d recipe(s) AH gave no products for", len(failed))
	}
	return ok(summary+".", v)
}

// plannerDay reads the planner and returns the day date (YYYY-MM-DD) as AH
// holds it. AH only shows (and takes) the two weeks from today.
func (d *Deps) plannerDay(c *call, date string) (ah.PlannerDay, *mcp.CallToolResult) {
	all, _, err := ah.MealPlan(c.ctx, c.c)
	if err != nil {
		return ah.PlannerDay{}, d.upstream(c, "get meal plan", err)
	}
	for _, dd := range all {
		if util.DayOf(dd.Date) == date {
			dd.Date = date
			return dd, nil
		}
	}
	return ah.PlannerDay{}, invalid(fmt.Sprintf("%s is not in the planner: AH's planner holds today and the next 13 days", date))
}

// writableDay refuses a day with an entry the server cannot write back.
func writableDay(dd ah.PlannerDay) *mcp.CallToolResult {
	for _, it := range dd.Items {
		if it.Type == ah.PlannerOther {
			return toolError(codeUpstream, dd.Date+" holds a planner entry this server cannot read in full; change this day in the AH app", nil)
		}
	}
	return nil
}

func plannerDate(s string) (string, *mcp.CallToolResult) {
	t, err := time.ParseInLocation(day, strings.TrimSpace(s), amsterdam)
	if err != nil {
		return "", invalid("date must be a date as YYYY-MM-DD")
	}
	return t.Format(day), nil
}

func samePlanned(a, b ah.PlannerItem) bool {
	switch {
	case a.Type != b.Type:
		return false
	case a.Type == ah.PlannerRecipe:
		return a.RecipeKind == b.RecipeKind && a.RecipeID == b.RecipeID
	case a.Type == ah.PlannerProduct:
		return a.ProductID == b.ProductID
	case a.Type == ah.PlannerNote:
		return strings.EqualFold(strings.TrimSpace(a.Text), strings.TrimSpace(b.Text))
	}
	return false
}

func plannerAnnotations(title string, destructive, idempotent bool) mcp.ToolOption {
	return mcp.WithToolAnnotation(mcp.ToolAnnotation{
		Title:           title,
		ReadOnlyHint:    mcp.ToBoolPtr(false),
		DestructiveHint: mcp.ToBoolPtr(destructive),
		IdempotentHint:  mcp.ToBoolPtr(idempotent),
		OpenWorldHint:   mcp.ToBoolPtr(true), // the day shows own recipes and notes
	})
}

// maxNoteRunes caps a planner note.
const maxNoteRunes = 200

func (d *Deps) planMealTool() server.ServerTool {
	tool := mcp.NewTool("ah_plan_meal",
		mcp.WithDescription("Put one thing on a day of the AH week planner (\"Mijn maaltijdplanner\"): a recipe (recipe_kind and recipe_id, "+
			"from ah_saved_recipes, ah_search_recipes or ah_meal_plan), a product (product_id) or a note (text, e.g. \"Uit de vriezer\"). "+
			"Pass exactly one of these. What is already on the day stays; the same recipe, product or note twice is not added again. "+
			"The result re-reads the day. "+plannerNote),
		mcp.WithString("date", mcp.Required(), mcp.Description("The day, YYYY-MM-DD: today or one of the next 13 days.")),
		mcp.WithString("recipe_kind", mcp.Enum(string(ah.RecipeAllerhande), string(ah.RecipeOwn)), mcp.Description("allerhande or own, with recipe_id.")),
		mcp.WithNumber("recipe_id", mcp.Description("Id of the recipe, with recipe_kind.")),
		mcp.WithNumber("product_id", mcp.Description("Id of a product, from a search or list tool.")),
		mcp.WithString("text", mcp.Description(fmt.Sprintf("A note, at most %d characters.", maxNoteRunes))),
		plannerAnnotations("Albert Heijn: Plan Meal", false, true),
	)
	return server.ServerTool{Tool: tool, Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var a struct {
			Date       string `json:"date"`
			RecipeKind string `json:"recipe_kind"`
			RecipeID   int    `json:"recipe_id"`
			ProductID  int    `json:"product_id"`
			Text       string `json:"text"`
		}
		if r := bind(req, &a); r != nil {
			return r, nil
		}
		date, fail := plannerDate(a.Date)
		if fail != nil {
			return fail, nil
		}
		text := strings.Join(strings.Fields(a.Text), " ")
		given := 0
		for _, set := range []bool{a.RecipeID != 0 || a.RecipeKind != "", a.ProductID != 0, text != ""} {
			if set {
				given++
			}
		}
		switch {
		case given != 1:
			return invalid("pass exactly one of recipe_kind with recipe_id, product_id or text"), nil
		case (a.RecipeID != 0 || a.RecipeKind != "") && (a.RecipeID <= 0 || (a.RecipeKind != string(ah.RecipeAllerhande) && a.RecipeKind != string(ah.RecipeOwn))):
			return invalid("a recipe needs recipe_kind (allerhande or own) and a positive recipe_id"), nil
		case a.ProductID < 0:
			return invalid("product_id must be positive"), nil
		case len([]rune(text)) > maxNoteRunes:
			return invalid(fmt.Sprintf("text may be at most %d characters", maxNoteRunes)), nil
		}
		c, fail := d.begin(ctx)
		if fail != nil {
			return fail, nil
		}
		dd, fail := d.plannerDay(c, date)
		if fail != nil {
			return fail, nil
		}
		// The real title: AH stores whatever title it is sent.
		var item ah.PlannerItem
		switch {
		case a.RecipeID != 0:
			r, err := ah.GetRecipe(ctx, c.c, ah.RecipeKind(a.RecipeKind), a.RecipeID)
			if errors.Is(err, ah.ErrRecipeNotFound) {
				return toolError(codeNotFound, fmt.Sprintf("no %s recipe %d", a.RecipeKind, a.RecipeID), nil), nil
			}
			if err != nil {
				return d.upstream(c, "get recipe", err), nil
			}
			item = ah.NewPlannerRecipe(ah.RecipeKind(a.RecipeKind), a.RecipeID, r.Title)
		case a.ProductID != 0:
			p, err := d.groceryProduct(c, a.ProductID)
			if errors.Is(err, ah.ErrProductUnknown) {
				return toolError(codeNotFound, fmt.Sprintf("Albert Heijn has no product %d", a.ProductID), nil), nil
			}
			if err != nil {
				return d.upstream(c, "get product", err), nil
			}
			item = ah.NewPlannerProduct(a.ProductID, p.Title)
		default:
			item = ah.NewPlannerNote(text)
		}
		for _, it := range dd.Items {
			if samePlanned(it, item) {
				return ok(fmt.Sprintf("Already planned on %s; nothing changed.", date),
					map[string]any{"day": dd, "added": false, "note": plannerNote}), nil
			}
		}
		if fail := writableDay(dd); fail != nil {
			return fail, nil
		}
		if err := ah.WritePlannerDay(ctx, c.c, date, append(append([]ah.PlannerItem{}, dd.Items...), item)); err != nil {
			if errors.Is(err, ah.ErrPlannerRefused) {
				return toolError(codeUpstream, "Albert Heijn refused the change; the day is as it was", nil), nil
			}
			return d.upstream(c, "write planner day", err), nil
		}
		after, fail := d.plannerDay(c, date)
		if fail != nil {
			return fail, nil
		}
		added, kept := false, 0
		for _, it := range after.Items {
			added = added || samePlanned(it, item)
			for _, was := range dd.Items {
				if it.ID != 0 && it.ID == was.ID {
					kept++
				}
			}
		}
		v := map[string]any{"day": after, "added": added, "note": plannerNote}
		if !added || kept != len(dd.Items) {
			v["warning"] = "the day re-read differs from what was written: check it in the AH app"
		}
		what := item.Title
		if item.Type == ah.PlannerNote {
			what = "note"
		}
		return ok(fmt.Sprintf("Planned %s on %s (%d item(s) on that day).", what, date, len(after.Items)), v), nil
	}}
}

func (d *Deps) unplanMealTool() server.ServerTool {
	tool := mcp.NewTool("ah_unplan_meal",
		mcp.WithDescription("Take one entry off a day of the AH week planner. item_id is the entry's id from ah_meal_plan (not the recipe or "+
			"product id). Requires confirm=\"yes\" (without it: confirm_required with a preview). The rest of the day stays. "+
			"The result re-reads the day. "+plannerNote),
		mcp.WithString("date", mcp.Required(), mcp.Description("The day, YYYY-MM-DD.")),
		mcp.WithNumber("item_id", mcp.Required(), mcp.Description("The entry's id from ah_meal_plan.")),
		confirmParam(`Must be "yes" to take the entry off the planner.`),
		plannerAnnotations("Albert Heijn: Unplan Meal", true, true),
	)
	return server.ServerTool{Tool: tool, Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var a struct {
			Date    string `json:"date"`
			ItemID  int    `json:"item_id"`
			Confirm string `json:"confirm"`
		}
		if r := bind(req, &a); r != nil {
			return r, nil
		}
		date, fail := plannerDate(a.Date)
		if fail != nil {
			return fail, nil
		}
		if a.ItemID <= 0 {
			return invalid("item_id must be the entry's id from ah_meal_plan"), nil
		}
		c, fail := d.begin(ctx)
		if fail != nil {
			return fail, nil
		}
		dd, fail := d.plannerDay(c, date)
		if fail != nil {
			return fail, nil
		}
		var target *ah.PlannerItem
		rest := []ah.PlannerItem{}
		for i, it := range dd.Items {
			if it.ID == a.ItemID {
				target = &dd.Items[i]
				continue
			}
			rest = append(rest, it)
		}
		if target == nil {
			return toolError(codeNotFound, fmt.Sprintf("%s has no planner entry %d", date, a.ItemID), map[string]any{"day": dd}), nil
		}
		if !util.IsYes(a.Confirm) {
			return toolError(codeConfirm, fmt.Sprintf("this takes one entry off the planner on %s", date),
				map[string]any{"would_remove": target, "day": dd}), nil
		}
		if fail := writableDay(dd); fail != nil {
			return fail, nil
		}
		if err := ah.WritePlannerDay(ctx, c.c, date, rest); err != nil {
			if errors.Is(err, ah.ErrPlannerRefused) {
				return toolError(codeUpstream, "Albert Heijn refused the change; the day is as it was", nil), nil
			}
			return d.upstream(c, "write planner day", err), nil
		}
		after, fail := d.plannerDay(c, date)
		if fail != nil {
			return fail, nil
		}
		v := map[string]any{"day": after, "removed": target, "note": plannerNote}
		for _, it := range after.Items {
			if it.ID == a.ItemID {
				v["warning"] = "the entry is still on the day: check it in the AH app"
			}
		}
		if len(after.Items) != len(rest) {
			v["warning"] = "the day re-read differs from what was written: check it in the AH app"
		}
		return ok(fmt.Sprintf("Took 1 entry off %s (%d item(s) left).", date, len(after.Items)), v), nil
	}}
}
