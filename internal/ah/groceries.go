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
// 1 l. When standing products of that article already give enough (3 × 2 l),
// the recipes need nothing extra.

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

// GroceryPlan is the result of PlanGroceries.
type GroceryPlan struct {
	Lines []GroceryLine `json:"lines"`
	// Covered says which recipe needs need no extra packages, and why.
	Covered []string `json:"covered,omitempty"`
}

// GroceryOptions tune PlanGroceries.
type GroceryOptions struct {
	// StandingCovers lets standing products (favourite lists, planned
	// products) cover what recipes need of the same article. Off, recipes
	// get their own packages on top.
	StandingCovers bool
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
	var order []int
	see := func(p GroceryProduct) {
		if _, known := products[p.ID]; !known {
			order = append(order, p.ID)
			products[p.ID] = p
		}
	}
	wanted := map[int]int{}
	standingQty := map[int]int{}
	reasons := map[int][]string{}
	for _, s := range standing {
		if s.Product.ID == 0 || s.Quantity <= 0 {
			continue
		}
		see(s.Product)
		wanted[s.Product.ID] += s.Quantity
		standingQty[s.Product.ID] += s.Quantity
		reasons[s.Product.ID] = append(reasons[s.Product.ID], fmt.Sprintf("%s: %d", s.Source, s.Quantity))
	}
	listQty := map[int]int{}
	for _, l := range onList {
		if l.Product.ID == 0 {
			continue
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
			a = &article{key: key, title: GroceryTitleKey(p.Title), base: size.base, demand: map[int]float64{}}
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
	}

	var covered []string
	for _, key := range articleOrder {
		a := articles[key]
		need := a.counted + a.once
		supply := 0.0
		for id, p := range products {
			if !a.coveredBy(p) {
				continue
			}
			size, _ := sizeOf(p)
			have := max(0, listQty[id]-standingQty[id])
			if opt.StandingCovers {
				have = max(standingQty[id], listQty[id])
			}
			supply += float64(have) * size.amount
		}
		recipes := strings.Join(a.parts, "; ")
		if need <= supply+1e-9 {
			covered = append(covered, fmt.Sprintf("%s for recipes (%s): covered by %s already wanted or on the list",
				util.FormatMeasure(need, a.base), recipes, util.FormatMeasure(supply, a.base)))
			continue
		}
		pick := a.order[0]
		for _, id := range a.order {
			if a.demand[id] > a.demand[pick] {
				pick = id
			}
		}
		size, _ := sizeOf(products[pick])
		extra := int(math.Ceil((need-supply)/size.amount - 1e-9))
		wanted[pick] += extra
		why := fmt.Sprintf("recipes need %s (%s)", util.FormatMeasure(need, a.base), recipes)
		if supply > 0 {
			why += fmt.Sprintf("; %s of it already wanted or on the list", util.FormatMeasure(supply, a.base))
		}
		reasons[pick] = append(reasons[pick], fmt.Sprintf("%s: %d × %s", why, extra, products[pick].UnitSize))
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

	plan := GroceryPlan{Lines: []GroceryLine{}, Covered: covered}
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
