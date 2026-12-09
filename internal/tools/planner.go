// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package tools

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/fedorov-xyz/ah-mcp/internal/ah"
	"github.com/fedorov-xyz/ah-mcp/internal/cache"
	"github.com/fedorov-xyz/ah-mcp/internal/util"
)

const plannerNote = "The week planner is read only here: AH's API refuses planning, so the user adds recipes, products and notes to a day " +
	"in the AH app (Koken → Mijn maaltijdplanner). To shop for the planned days, use ah_plan_groceries."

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
		p, err := ah.GetProduct(c.ctx, c.c, id, false)
		if err != nil {
			return ah.GroceryProduct{}, err
		}
		return ah.GroceryProduct{ID: id, Title: p.Title, UnitSize: p.UnitSize, Orderable: p.IsOrderable}, nil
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
		case ah.StatusOf(err) == http.StatusNotFound:
			out[id] = ah.GroceryProduct{ID: id, Title: fmt.Sprintf("product %d (no longer sold)", id)}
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
			"what those already give covers the recipes (3 × 2 l milk on \"Basis producten\" covers the 600 ml: no extra pack); what is already on "+
			"the shopping list or in the active order is subtracted, so calling it twice adds nothing twice. Returns add_items, ready for "+
			"ah_add_to_shopping_list items, with the reasons per product; unmatched ingredients have no AH product (search them with "+
			"ah_search_products); covered lists the recipe needs that need nothing extra. Show the plan to the user and let them drop what they "+
			"still have (e.g. spices) before adding. "+plannerNote),
		mcp.WithString("from", mcp.Description("First day, YYYY-MM-DD (default today).")),
		mcp.WithString("to", mcp.Description("Last day, YYYY-MM-DD (default 6 days after from; at most 14 days in all).")),
		mcp.WithArray("favorite_lists", mcp.Description("Names or ids of favourite lists to buy as well, e.g. [\"Basis producten\"]. Default none."),
			mcp.MaxItems(10), mcp.Items(map[string]any{"type": "string", "minLength": 1})),
		mcp.WithInteger("servings", mcp.Min(1), mcp.Max(50),
			mcp.Description("Allerhande recipes: scale to this many servings (default: each recipe's own). Own recipes keep their quantities.")),
		mcp.WithBoolean("include_optional", mcp.Description("Also buy optional ingredients (default false).")),
		mcp.WithBoolean("standing_covers_recipes", mcp.Description("Let favourite-list and planned products cover what recipes need of the same "+
			"article (default true). False buys the recipes' packages on top.")),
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
		c, fail := d.begin(ctx)
		if fail != nil {
			return fail, nil
		}
		return d.planGroceries(c, from, to, a.FavoriteLists, a.Servings, a.IncludeOptional, a.StandingCovers == nil || *a.StandingCovers), nil
	}}
}

func (d *Deps) planGroceries(c *call, from, to string, listNames []string, servings int, withOptional, covers bool) *mcp.CallToolResult {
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

	plan := ah.PlanGroceries(standing, needs, onList, ah.GroceryOptions{StandingCovers: covers})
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
		"covered":             util.NonNil(plan.Covered),
		"unmatched":           unmatched,
		"skipped_optional":    optional,
		"unavailable":         unavailable,
		"failed_recipes":      failed,
		"planner_notes":       notes,
		"favorite_lists_used": len(chosen),
		"has_active_order":    b.HasActiveOrder(),
		"next":                "Show add_items with their reasons; after the user agrees (and drops what they still have), pass them to ah_add_to_shopping_list as items, at most 50 per call.",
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
