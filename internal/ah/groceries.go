// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ah

import (
	"fmt"
	"math"
	"strings"

	"github.com/fedorov-xyz/ah-mcp/internal/util"
)

// Groceries for a period: what the planned recipes need, added up per
// article and rounded up to whole packages, on top of the products the
// household always wants (favourite lists, products in the planner), minus
// what is already on the shopping list.
//
// Products are the same article when their titles are the same apart from
// the size and their sizes measure the same thing ("AH Halfvolle melk",
// 1 l and 2 l). Three recipes with 200 ml milk need 600 ml: one pack of
// 1 l. Recipes may take a share of the standing products of that article
// (by default 1/6: 1 l of 3 × 2 l milk on "Basis producten"); what they need
// beyond that share is bought extra. Each such merge is reported.

// GroceryProduct is a product and its package size as AH writes it.
type GroceryProduct struct {
	ID        int
	Title     string
	UnitSize  string
	Orderable bool
}

// GroceryWant is a product wanted in a quantity: a favourite list item, a
// product planned in the week planner, or a product on the shopping list.
type GroceryWant struct {
	Product  GroceryProduct
	Quantity int
	// Source says where it comes from, for the reasons ("Basis producten").
	Source string
}

// GroceryNeed is one ingredient of one planned recipe and the product AH
// suggests for it.
type GroceryNeed struct {
	// Recipe names the recipe (and day) for the reasons.
	Recipe     string
	Ingredient string
	// Amount and Unit as AH parsed the ingredient; 0 when it has none.
	Amount  float64
	Unit    string
	Product GroceryProduct
	// Quantity is how many packages AH suggests for this recipe alone.
	Quantity int
}

// GroceryLine is a product to have on the list.
type GroceryLine struct {
	ProductID int    `json:"product_id"`
	Title     string `json:"title"`
	UnitSize  string `json:"unit_size,omitempty"`
	// Quantity is how many to add now: Wanted minus OnList.
	Quantity  int      `json:"quantity"`
	Wanted    int      `json:"wanted"`
	OnList    int      `json:"on_list,omitempty"`
	Orderable bool     `json:"orderable"`
	Reasons   []string `json:"reasons"`
}

// GroceryMerge reports, per article, how what the planned recipes need
// meets the standing products and the shopping list: what the recipes take
// of the standing stock and how many packages are bought extra. Amounts are
// in Unit (ml, g or pc).
type GroceryMerge struct {
	// Article is the title of the product the recipes need most.
	Article string `json:"article"`
	// Recipes are the needs merged ("Pannenkoeken (2026-12-11): melk").
	Recipes     []string `json:"recipes"`
	RecipeCount int      `json:"recipe_count"`
	Unit        string   `json:"unit"`
	Need        float64  `json:"need"`
	// Standing is the standing stock of the article: favourite-list and
	// planned products with their quantities, described in StandingFrom.
	Standing     float64  `json:"standing"`
	StandingFrom []string `json:"standing_from,omitempty"`
	// Share of Standing the recipes may take; Allowed is that amount and
	// FromStanding what they take of it.
	Share        float64 `json:"share"`
	Allowed      float64 `json:"allowed"`
	FromStanding float64 `json:"from_standing"`
	// FromList is what they take of products already on the shopping list
	// (or in the active order) beyond the standing quantities.
	FromList float64 `json:"from_list"`
	// ExtraPacks of ProductID are added for the rest; 0 when none.
	ExtraPacks int    `json:"extra_packs"`
	ProductID  int    `json:"product_id"`
	UnitSize   string `json:"unit_size,omitempty"`
	// Summary says the same in one sentence.
	Summary string `json:"summary"`
}

// GroceryPlan is the result of PlanGroceries.
type GroceryPlan struct {
	Lines []GroceryLine `json:"lines"`
	// Merged has an entry for each article that recipes need and that
	// standing products or the shopping list already hold.
	Merged []GroceryMerge `json:"merged"`
}

// DefaultStandingShare is the share of the standing stock of an article
// that planned recipes may take by default: 1 l of 3 × 2 l milk.
const DefaultStandingShare = 1.0 / 6

// measureTolerance (in ml, g or pieces) absorbs rounding, so 166,67 g
// against 1/6 of 1 kg counts as within the share.
const measureTolerance = 0.01

// GroceryOptions tune PlanGroceries.
type GroceryOptions struct {
	// StandingShare (0..1) is the share of the standing products
	// (favourite lists, planned products) of an article that recipes may
	// take; what they need beyond it is bought extra. 0 gives recipes their
	// own packages on top, 1 lets the standing products cover them fully.
	// Products on the shopping list beyond the standing quantities always
	// count in full.
	StandingShare float64
}

type measure struct {
	amount float64
	base   string
}

func sizeOf(p GroceryProduct) (measure, bool) {
	a, b, ok := util.ParseSize(p.UnitSize)
	return measure{a, b}, ok
}

// GroceryTitleKey is the article part of a title: its significant words
// without numbers and sizes. Products with the same key and a size of the
// same kind are counted as one article.
func GroceryTitleKey(title string) string {
	var words []string
	for _, t := range TitleTokenList(title) {
		if strings.ContainsAny(t, "0123456789") {
			continue
		}
		if _, _, unit := util.UnitFactor(t); unit {
			continue
		}
		words = append(words, t)
	}
	return strings.Join(words, " ")
}

func articleKey(p GroceryProduct) string {
	m, ok := sizeOf(p)
	t := GroceryTitleKey(p.Title)
	if !ok || t == "" {
		return fmt.Sprintf("id:%d", p.ID)
	}
	return t + "|" + m.base
}

type article struct {
	key   string
	title string // GroceryTitleKey of the first product
	base  string
	parts []string
	// counted adds up; once is the largest need of an ingredient without an
	// amount ("peper", "olijfolie om in te bakken"): one package serves all.
	counted, once float64
	demand        map[int]float64
	order         []int
	recipes       map[string]bool
}

// coveredBy reports whether product p is the article a recipe needs: the
// same article key, or (for an article of at least two words) a product of
// the same kind of size whose title holds all those words, such as "De
// Zaanse Hoeve Halfvolle melk" for "AH Halfvolle melk". One word is too
// little to tell ("Rode uien" are not the "Uien" a recipe asks for).
func (a *article) coveredBy(p GroceryProduct) bool {
	if articleKey(p) == a.key {
		return true
	}
	need := strings.Fields(a.title)
	size, ok := sizeOf(p)
	if len(need) < 2 || !ok || size.base != a.base {
		return false
	}
	have := map[string]bool{}
	for _, w := range strings.Fields(GroceryTitleKey(p.Title)) {
		have[w] = true
	}
	for _, w := range need {
		if !have[w] {
			return false
		}
	}
	return true
}

// PlanGroceries works out what to have on the shopping list.
func PlanGroceries(standing []GroceryWant, needs []GroceryNeed, onList []GroceryWant, opt GroceryOptions) GroceryPlan {
	products := map[int]GroceryProduct{}
	// order holds every product that may be wanted, so each gets a line;
	// products only on the shopping list join it when a recipe needs them.
	var order []int
	inOrder := map[int]bool{}
	see := func(p GroceryProduct) {
		if !inOrder[p.ID] {
			inOrder[p.ID] = true
			order = append(order, p.ID)
			products[p.ID] = p
		}
	}
	wanted := map[int]int{}
	standingQty := map[int]int{}
	standingFrom := map[int][]string{}
	reasons := map[int][]string{}
	for _, s := range standing {
		if s.Product.ID == 0 || s.Quantity <= 0 {
			continue
		}
		see(s.Product)
		wanted[s.Product.ID] += s.Quantity
		standingQty[s.Product.ID] += s.Quantity
		standingFrom[s.Product.ID] = append(standingFrom[s.Product.ID], s.Source)
		reasons[s.Product.ID] = append(reasons[s.Product.ID], fmt.Sprintf("%s: %d", s.Source, s.Quantity))
	}
	listQty := map[int]int{}
	var listIDs []int
	for _, l := range onList {
		if l.Product.ID == 0 {
			continue
		}
		if _, counted := listQty[l.Product.ID]; !counted {
			listIDs = append(listIDs, l.Product.ID)
		}
		listQty[l.Product.ID] += l.Quantity
		if _, known := products[l.Product.ID]; !known {
			products[l.Product.ID] = l.Product // known for its size, not wanted
		}
	}

	articles := map[string]*article{}
	var articleOrder []string
	packs := map[int]*article{} // products without a readable size
	for _, n := range needs {
		p := n.Product
		if p.ID == 0 {
			continue
		}
		see(p)
		qty := max(n.Quantity, 1)
		part := n.Recipe + ": " + n.Ingredient
		size, sized := sizeOf(p)
		if !sized {
			a := packs[p.ID]
			if a == nil {
				a = &article{demand: map[int]float64{}}
				packs[p.ID] = a
			}
			if n.Amount > 0 {
				a.counted += float64(qty)
			} else {
				a.once = math.Max(a.once, float64(qty))
			}
			a.parts = append(a.parts, part)
			continue
		}
		key := articleKey(p)
		a := articles[key]
		if a == nil {
			a = &article{key: key, title: GroceryTitleKey(p.Title), base: size.base, demand: map[int]float64{}, recipes: map[string]bool{}}
			articles[key] = a
			articleOrder = append(articleOrder, key)
		}
		if _, seen := a.demand[p.ID]; !seen {
			a.order = append(a.order, p.ID)
			a.demand[p.ID] = 0
		}
		amount, counted := 0.0, n.Amount > 0
		if base, f, ok := util.UnitFactor(n.Unit); ok && base == size.base && n.Amount > 0 {
			amount = n.Amount * f
		} else if n.Amount > 0 && strings.TrimSpace(n.Unit) == "" && size.base == util.UnitPiece {
			amount = n.Amount // "2 appels" and a product sold per piece
		} else {
			amount = float64(qty) * size.amount // AH's own estimate
		}
		if counted {
			a.counted += amount
		} else {
			a.once = math.Max(a.once, amount)
		}
		a.demand[p.ID] += amount
		a.parts = append(a.parts, part)
		a.recipes[n.Recipe] = true
	}

	share := math.Min(math.Max(opt.StandingShare, 0), 1)
	if math.IsNaN(opt.StandingShare) {
		share = 0
	}
	known := append([]int{}, order...)
	for _, id := range listIDs {
		if !inOrder[id] {
			known = append(known, id)
		}
	}
	merged := []GroceryMerge{}
	for _, key := range articleOrder {
		a := articles[key]
		need := a.counted + a.once
		// Standing stock and what the list holds beyond it. Calling again
		// after adding finds the extra packs on the list beyond the standing
		// quantities, so they count in full and nothing is added twice.
		standing, onList := 0.0, 0.0
		var from []string
		for _, id := range known {
			p := products[id]
			if !a.coveredBy(p) {
				continue
			}
			size, _ := sizeOf(p)
			if q := standingQty[id]; q > 0 {
				standing += float64(q) * size.amount
				from = append(from, fmt.Sprintf("%d × %s %s (%s)", q, p.UnitSize, p.Title, strings.Join(util.UniqueNonEmpty(standingFrom[id]...), ", ")))
			}
			onList += float64(max(0, listQty[id]-standingQty[id])) * size.amount
		}
		allowed := share * standing
		fromStanding := math.Min(need, allowed)
		fromList := math.Min(need-fromStanding, onList)
		supply := allowed + onList
		pick := a.order[0]
		for _, id := range a.order {
			if a.demand[id] > a.demand[pick] {
				pick = id
			}
		}
		size, _ := sizeOf(products[pick])
		extra := 0
		if need > supply+measureTolerance {
			extra = int(math.Ceil((need-supply-measureTolerance)/size.amount - 1e-9))
			// The list's packs of pick beyond the standing ones are already
			// part of supply: the extra comes on top of what the list holds.
			wanted[pick] = max(wanted[pick], listQty[pick]) + extra
			why := fmt.Sprintf("recipes need %s (%s)", util.FormatMeasure(need, a.base), strings.Join(a.parts, "; "))
			if fromStanding+fromList > 0 {
				why += fmt.Sprintf("; %s of it from standing products or the list", util.FormatMeasure(fromStanding+fromList, a.base))
			}
			reasons[pick] = append(reasons[pick], fmt.Sprintf("%s: %d × %s", why, extra, products[pick].UnitSize))
		}
		if standing == 0 && onList == 0 {
			continue // nothing merged: the line's reason says it all
		}
		m := GroceryMerge{Article: products[pick].Title, Recipes: a.parts, RecipeCount: len(a.recipes), Unit: a.base,
			Need: util.Round2(need), Standing: util.Round2(standing), StandingFrom: from, Share: math.Round(share*10000) / 10000,
			Allowed: util.Round2(allowed), FromStanding: util.Round2(fromStanding), FromList: util.Round2(fromList),
			ExtraPacks: extra, ProductID: pick, UnitSize: products[pick].UnitSize}
		m.Summary = mergeSummary(m, onList)
		merged = append(merged, m)
	}
	for _, id := range order {
		a := packs[id]
		if a == nil {
			continue
		}
		n := int(a.counted + a.once)
		wanted[id] += n
		reasons[id] = append(reasons[id], fmt.Sprintf("recipes (%s): %d package(s) as AH suggests", strings.Join(a.parts, "; "), n))
	}

	plan := GroceryPlan{Lines: []GroceryLine{}, Merged: merged}
	for _, id := range order {
		w := wanted[id]
		if w <= 0 {
			continue
		}
		p := products[id]
		add := min(max(0, w-listQty[id]), 99)
		plan.Lines = append(plan.Lines, GroceryLine{ProductID: id, Title: p.Title, UnitSize: p.UnitSize, Quantity: add, Wanted: w,
			OnList: listQty[id], Orderable: p.Orderable, Reasons: reasons[id]})
	}
	return plan
}

// mergeSummary says in one sentence what the recipes take of the standing
// products and the list and what is bought extra; onList is what the list
// holds beyond the standing quantities.
func mergeSummary(m GroceryMerge, onList float64) string {
	f := func(v float64) string { return util.FormatMeasure(v, m.Unit) }
	recipes := "recipes"
	if m.RecipeCount == 1 {
		recipes = "recipe"
	}
	parts := []string{fmt.Sprintf("%s: %s for %d %s (%s)", m.Article, f(m.Need), m.RecipeCount, recipes, strings.Join(m.Recipes, "; "))}
	if m.Standing > 0 {
		stock := fmt.Sprintf("the standing %s (%s)", f(m.Standing), strings.Join(m.StandingFrom, ", "))
		share := fmt.Sprintf("the %s share (%s) recipes may take", util.FormatFraction(m.Share), f(m.Allowed))
		switch {
		case m.Share <= 0:
			parts = append(parts, "recipes take none of "+stock)
		case m.Share >= 1 && m.FromStanding >= m.Need-measureTolerance:
			parts = append(parts, "comes out of "+stock)
		case m.Share >= 1:
			parts = append(parts, fmt.Sprintf("is more than %s; %s comes out of it", stock, f(m.FromStanding)))
		case m.FromStanding >= m.Need-measureTolerance:
			parts = append(parts, "comes out of "+stock+", within "+share)
		default:
			parts = append(parts, fmt.Sprintf("is more than %s of %s; %s comes out of it", share, stock, f(m.FromStanding)))
		}
	}
	if m.FromList > 0 {
		parts = append(parts, fmt.Sprintf("%s from the %s already on the shopping list", f(m.FromList), f(onList)))
	}
	if m.ExtraPacks == 0 {
		parts = append(parts, "no extra pack")
	} else {
		parts = append(parts, fmt.Sprintf("%d × %s %s extra", m.ExtraPacks, m.UnitSize, m.Article))
	}
	return strings.Join(parts, "; ")
}
