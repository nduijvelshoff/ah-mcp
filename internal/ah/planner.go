// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ah

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"
)

// The week planner ("Mijn maaltijdplanner" in the app): AH returns two
// weeks from today, each day with Allerhande recipes, own recipes, products
// and notes, each with its own id.
//
// Reading: query shape from olekpuchka/albert-heijn-mcp@f6f0486 (Apache-2.0,
// no code copied). Verified against the real API on 2026-12-10.
//
// Writing, verified against the real API on 2026-12-10 (the reports that AH
// refuses planning through the API were wrong): recipeUpdateWeekPlannerItems
// takes whole days. A day sent replaces all the items of that day; other
// days stay as they are. An item sent with its id keeps that id; without
// one AH stores it as a new item. Every item needs its full content, also
// with an id: text for a note, recipeId and recipeTitle for a recipe (type
// RECIPE for Allerhande, MEMBER_RECIPE for an own recipe), productId and
// productTitle for a product. AH stores any title it is given, so the
// caller sends the real one. One incomplete item makes AH answer FAILED
// (with the member id in its message) and leave the whole day unchanged.
// An empty items list empties the day.

// Planner item types.
const (
	PlannerRecipe  = "recipe"
	PlannerProduct = "product"
	PlannerNote    = "note"
	PlannerOther   = "other"
)

// PlannerItem is one entry of a planner day.
type PlannerItem struct {
	// ID is AH's id of the entry (not of the recipe or product).
	ID         int        `json:"id,omitempty"`
	Type       string     `json:"type"`
	RecipeKind RecipeKind `json:"recipe_kind,omitempty"`
	RecipeID   int        `json:"recipe_id,omitempty"`
	ProductID  int        `json:"product_id,omitempty"`
	Title      string     `json:"title,omitempty"`
	Text       string     `json:"text,omitempty"`
	// raw is the title or text as AH holds it (HTML entities and all),
	// written back unchanged when the day is rewritten.
	raw string
}

// PlannerDay is a date (YYYY-MM-DD) and what is planned on it.
type PlannerDay struct {
	Date  string        `json:"date"`
	Items []PlannerItem `json:"items"`
}

const mealPlanQuery = `query MCPMealPlan {
  recipeWeekPlannerOverview {
    days {
      date
      items {
        __typename
        ... on WeekPlannerRecipeItem { id recipeId recipeTitle }
        ... on WeekPlannerMemberRecipeItem { id recipeId recipeTitle }
        ... on WeekPlannerNoteItem { id text }
        ... on WeekPlannerProductItem { id productId productTitle }
      }
    }
  }
}`

type plannerItemResp struct {
	Typename     string `json:"__typename"`
	ID           int    `json:"id"`
	RecipeID     int    `json:"recipeId"`
	RecipeTitle  string `json:"recipeTitle"`
	Text         string `json:"text"`
	ProductID    int    `json:"productId"`
	ProductTitle string `json:"productTitle"`
}

func plainText(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(s)), " ")
}

func (i *plannerItemResp) toItem() PlannerItem {
	if i == nil {
		return PlannerItem{Type: PlannerOther}
	}
	switch i.Typename {
	case "WeekPlannerRecipeItem":
		if i.RecipeID != 0 {
			return PlannerItem{ID: i.ID, Type: PlannerRecipe, RecipeKind: RecipeAllerhande, RecipeID: i.RecipeID, Title: plainText(i.RecipeTitle), raw: i.RecipeTitle}
		}
	case "WeekPlannerMemberRecipeItem":
		if i.RecipeID != 0 {
			return PlannerItem{ID: i.ID, Type: PlannerRecipe, RecipeKind: RecipeOwn, RecipeID: i.RecipeID, Title: plainText(i.RecipeTitle), raw: i.RecipeTitle}
		}
	case "WeekPlannerProductItem":
		if i.ProductID != 0 {
			return PlannerItem{ID: i.ID, Type: PlannerProduct, ProductID: i.ProductID, Title: plainText(i.ProductTitle), raw: i.ProductTitle}
		}
	case "WeekPlannerNoteItem":
		return PlannerItem{ID: i.ID, Type: PlannerNote, Text: plainText(i.Text), raw: i.Text}
	}
	// A type this server does not know, or an entry without its id: shown,
	// not hidden (and never written back: see WritePlannerDay).
	return PlannerItem{ID: i.ID, Type: PlannerOther, Title: plainText(i.RecipeTitle + i.ProductTitle + i.Text)}
}

// NewPlannerNote, NewPlannerRecipe and NewPlannerProduct make an item to
// write; title and text are sent to AH as they are.
func NewPlannerNote(text string) PlannerItem {
	return PlannerItem{Type: PlannerNote, Text: text, raw: text}
}

// NewPlannerRecipe makes a recipe item (kind own or allerhande).
func NewPlannerRecipe(kind RecipeKind, id int, title string) PlannerItem {
	return PlannerItem{Type: PlannerRecipe, RecipeKind: kind, RecipeID: id, Title: title, raw: title}
}

// NewPlannerProduct makes a product item.
func NewPlannerProduct(id int, title string) PlannerItem {
	return PlannerItem{Type: PlannerProduct, ProductID: id, Title: title, raw: title}
}

// ErrPlannerItemUnknown: the day holds an entry this server cannot write
// back in full, so rewriting the day would lose it.
var ErrPlannerItemUnknown = errors.New("ah: the day holds a planner entry this server does not know")

// ErrPlannerRefused: AH answered FAILED and left the day as it was.
var ErrPlannerRefused = errors.New("ah: Albert Heijn refused the planner change")

func (i PlannerItem) input() (map[string]any, error) {
	m := map[string]any{}
	if i.ID != 0 {
		m["id"] = i.ID
	}
	switch {
	case i.Type == PlannerNote:
		m["type"], m["text"] = "NOTE", i.raw
	case i.Type == PlannerProduct && i.ProductID != 0:
		m["type"], m["productId"], m["productTitle"] = "PRODUCT", i.ProductID, i.raw
	case i.Type == PlannerRecipe && i.RecipeID != 0 && i.RecipeKind == RecipeAllerhande:
		m["type"], m["recipeId"], m["recipeTitle"] = "RECIPE", i.RecipeID, i.raw
	case i.Type == PlannerRecipe && i.RecipeID != 0 && i.RecipeKind == RecipeOwn:
		m["type"], m["recipeId"], m["recipeTitle"] = "MEMBER_RECIPE", i.RecipeID, i.raw
	default:
		return nil, ErrPlannerItemUnknown
	}
	if strings.TrimSpace(i.raw) == "" {
		return nil, ErrPlannerItemUnknown
	}
	return m, nil
}

const plannerWriteMutation = `mutation MCPPlannerWrite($input: UpdateRecipeWeekPlannerInput!) {
  recipeUpdateWeekPlannerItems(updateRecipeWeekPlannerInput: $input) { status errorMessage }
}`

// WritePlannerDay replaces the items of one day (YYYY-MM-DD) with items.
// Items read from the planner keep their id; new ones get one from AH.
func WritePlannerDay(ctx context.Context, c GraphQLDoer, date string, items []PlannerItem) error {
	in := make([]map[string]any, 0, len(items))
	for _, it := range items {
		m, err := it.input()
		if err != nil {
			return err
		}
		in = append(in, m)
	}
	var resp struct {
		Result *struct {
			Status string `json:"status"`
		} `json:"recipeUpdateWeekPlannerItems"`
	}
	vars := map[string]any{"input": map[string]any{"days": []any{map[string]any{"date": date, "items": in}}}}
	if err := c.DoGraphQL(ctx, plannerWriteMutation, vars, &resp); err != nil {
		return fmt.Errorf("write planner day: %w", err)
	}
	// The error message names the member id: never passed on.
	if resp.Result == nil || resp.Result.Status != "SUCCESS" {
		return ErrPlannerRefused
	}
	return nil
}

// MealPlan returns the planner days AH gives (from today). incomplete is
// true when AH failed on some days or entries: those are left out or shown
// as type other. A planner never used is an empty plan.
func MealPlan(ctx context.Context, c GraphQLDoer) (days []PlannerDay, incomplete bool, err error) {
	var resp struct {
		Overview *struct {
			Days []*struct {
				Date  string             `json:"date"`
				Items []*plannerItemResp `json:"items"`
			} `json:"days"`
		} `json:"recipeWeekPlannerOverview"`
	}
	gerr := graphQLPartial(ctx, c, mealPlanQuery, nil, &resp)
	if gerr != nil {
		var ge *GraphQLError
		if !errors.As(gerr, &ge) {
			return nil, false, fmt.Errorf("meal plan: %w", gerr)
		}
		usable := false
		if resp.Overview != nil {
			for _, d := range resp.Overview.Days {
				usable = usable || d != nil
			}
		}
		if !usable {
			return nil, false, fmt.Errorf("meal plan: %w", gerr)
		}
	}
	days = []PlannerDay{}
	if resp.Overview == nil {
		return days, false, nil
	}
	for _, d := range resp.Overview.Days {
		if d == nil {
			continue
		}
		day := PlannerDay{Date: d.Date, Items: []PlannerItem{}}
		for _, it := range d.Items {
			day.Items = append(day.Items, it.toItem())
		}
		days = append(days, day)
	}
	return days, gerr != nil, nil
}
