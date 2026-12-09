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

// The week planner ("Mijn maaltijdplanner" in the app), read only: AH
// returns about two weeks from today, each day with Allerhande recipes, own
// recipes, products and notes.
//
// UNVERIFIED: from olekpuchka/albert-heijn-mcp@f6f0486 (query shape only,
// Apache-2.0, no code copied); helmerzNL/MealieShopper@99e7c53 runs the
// same query on real accounts. Not run by this server yet. Both report that
// AH refuses planning through the API (its planner mutation), so
// writing to the planner is not offered.

// Planner item types.
const (
	PlannerRecipe  = "recipe"
	PlannerProduct = "product"
	PlannerNote    = "note"
	PlannerOther   = "other"
)

// PlannerItem is one entry of a planner day.
type PlannerItem struct {
	Type       string     `json:"type"`
	RecipeKind RecipeKind `json:"recipe_kind,omitempty"`
	RecipeID   int        `json:"recipe_id,omitempty"`
	ProductID  int        `json:"product_id,omitempty"`
	Title      string     `json:"title,omitempty"`
	Text       string     `json:"text,omitempty"`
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
        ... on WeekPlannerRecipeItem { recipeId recipeTitle }
        ... on WeekPlannerMemberRecipeItem { recipeId recipeTitle }
        ... on WeekPlannerNoteItem { text }
        ... on WeekPlannerProductItem { productId productTitle }
      }
    }
  }
}`

type plannerItemResp struct {
	Typename     string `json:"__typename"`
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
			return PlannerItem{Type: PlannerRecipe, RecipeKind: RecipeAllerhande, RecipeID: i.RecipeID, Title: plainText(i.RecipeTitle)}
		}
	case "WeekPlannerMemberRecipeItem":
		if i.RecipeID != 0 {
			return PlannerItem{Type: PlannerRecipe, RecipeKind: RecipeOwn, RecipeID: i.RecipeID, Title: plainText(i.RecipeTitle)}
		}
	case "WeekPlannerProductItem":
		if i.ProductID != 0 {
			return PlannerItem{Type: PlannerProduct, ProductID: i.ProductID, Title: plainText(i.ProductTitle)}
		}
	case "WeekPlannerNoteItem":
		return PlannerItem{Type: PlannerNote, Text: plainText(i.Text)}
	}
	// A type this server does not know, or an entry without its id: shown,
	// not hidden.
	return PlannerItem{Type: PlannerOther, Title: plainText(i.RecipeTitle + i.ProductTitle + i.Text)}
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
