// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package tools

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/fedorov-xyz/ah-mcp/internal/ah"
	"github.com/fedorov-xyz/ah-mcp/internal/util"
)

// Limits on an own recipe written through ah_save_own_recipe.
const (
	maxRecipeTitle = 100
	maxRecipeText  = 1000
	maxRecipeLines = 50
)

const ownRecipeNote = "Own recipes are saved in the AH app's \"Mijn recepten\" (AH also puts a new one in its default category). " +
	"Set its photo with ah_set_own_recipe_photo. To plan it, use ah_plan_meal with recipe_kind own."

func cleanLines(in []string, maxLen int) ([]string, bool) {
	out := []string{}
	for _, s := range in {
		s = strings.Join(strings.Fields(s), " ")
		if s == "" {
			continue
		}
		if len([]rune(s)) > maxLen {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// findCategory finds a saved-recipe category by id or name (ignoring case).
func findCategory(cats []ah.RecipeCategory, want string) (ah.RecipeCategory, bool) {
	w := strings.TrimSpace(want)
	for _, c := range cats {
		if strconv.Itoa(c.ID) == w || strings.EqualFold(c.Name, w) {
			return c, true
		}
	}
	return ah.RecipeCategory{}, false
}

// inCategory: AH adds a recipe to a category again when it is already
// there (seen on 2026-12-10), so it is only assigned when missing.
func inCategory(c ah.RecipeCategory, id int) bool {
	for _, r := range c.Recipes {
		if r.ID == id {
			return true
		}
	}
	return false
}

func (d *Deps) saveOwnRecipeTool() server.ServerTool {
	tool := mcp.NewTool("ah_save_own_recipe",
		mcp.WithDescription("Save an own recipe (\"Eigen recept\") in the user's AH recipes, e.g. one typed over from a cookbook photo: title, "+
			"ingredients as written (one line each, with amounts), preparation steps, servings, minutes, an optional description and source_url. "+
			"category puts it in one of the user's recipe categories (name or id from ah_saved_recipes, e.g. \"Eigen recepten\"). "+
			"A new recipe whose title equals an own saved recipe is refused (pass recipe_id to change that one instead). Passing recipe_id replaces "+
			"that own recipe's text and requires confirm=\"yes\" (without it: confirm_required with a preview). Show the user the recipe before "+
			"saving it. "+ownRecipeNote),
		mcp.WithString("title", mcp.Required(), mcp.Description(fmt.Sprintf("Recipe title, at most %d characters.", maxRecipeTitle))),
		mcp.WithArray("ingredients", mcp.Required(), mcp.Description("Every ingredient, one per line, with its amount and form, e.g. \"2 uien, gesnipperd\"."),
			mcp.MinItems(1), mcp.MaxItems(maxRecipeLines), mcp.WithStringItems()),
		mcp.WithArray("steps", mcp.Required(), mcp.Description("Complete preparation steps, in order: every action with its amounts, temperatures and times, one action per step."),
			mcp.MinItems(1), mcp.MaxItems(maxRecipeLines), mcp.WithStringItems()),
		mcp.WithInteger("servings", mcp.Description("Number of servings."), mcp.Min(1), mcp.Max(50)),
		mcp.WithInteger("minutes", mcp.Description("Cooking time in minutes."), mcp.Min(1), mcp.Max(1440)),
		mcp.WithString("description", mcp.Description("A short description (optional).")),
		mcp.WithString("source_url", mcp.Description("Web page the recipe comes from (optional, https).")),
		mcp.WithString("category", mcp.Description("Also put it in this recipe category (name or id from ah_saved_recipes).")),
		mcp.WithInteger("recipe_id", mcp.Description("An own recipe's id, to replace its text.")),
		confirmParam(`Must be "yes" to replace an existing own recipe (recipe_id).`),
		mcp.WithToolAnnotation(mcp.ToolAnnotation{
			Title:           "Albert Heijn: Save Own Recipe",
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(true), // with recipe_id it replaces a recipe
			IdempotentHint:  mcp.ToBoolPtr(false),
			OpenWorldHint:   mcp.ToBoolPtr(true), // own recipes may hold text from websites
		}),
	)
	return server.ServerTool{Tool: tool, Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var a struct {
			Title       string   `json:"title"`
			Ingredients []string `json:"ingredients"`
			Steps       []string `json:"steps"`
			Servings    int      `json:"servings"`
			Minutes     int      `json:"minutes"`
			Description string   `json:"description"`
			SourceURL   string   `json:"source_url"`
			Category    string   `json:"category"`
			RecipeID    int      `json:"recipe_id"`
			Confirm     string   `json:"confirm"`
		}
		if r := bind(req, &a); r != nil {
			return r, nil
		}
		in := ah.OwnRecipeInput{ID: a.RecipeID, Title: strings.Join(strings.Fields(a.Title), " "),
			Description: strings.TrimSpace(a.Description), Servings: a.Servings, Minutes: a.Minutes, SourceURL: strings.TrimSpace(a.SourceURL)}
		var okIng, okSteps bool
		in.Ingredients, okIng = cleanLines(a.Ingredients, maxRecipeText)
		in.Steps, okSteps = cleanLines(a.Steps, maxRecipeText)
		switch {
		case in.Title == "" || len([]rune(in.Title)) > maxRecipeTitle:
			return invalid(fmt.Sprintf("title is required, at most %d characters", maxRecipeTitle)), nil
		case !okIng || !okSteps || len(in.Ingredients) == 0 || len(in.Steps) == 0 || len(in.Ingredients) > maxRecipeLines || len(in.Steps) > maxRecipeLines:
			return invalid(fmt.Sprintf("pass 1 to %d ingredients and 1 to %d steps, each at most %d characters", maxRecipeLines, maxRecipeLines, maxRecipeText)), nil
		case len([]rune(in.Description)) > maxRecipeText:
			return invalid(fmt.Sprintf("description may be at most %d characters", maxRecipeText)), nil
		case a.Servings < 0 || a.Servings > 50 || a.Minutes < 0 || a.Minutes > 1440 || a.RecipeID < 0:
			return invalid("servings must be 1 to 50, minutes 1 to 1440, recipe_id positive"), nil
		}
		if in.SourceURL != "" {
			u, err := url.Parse(in.SourceURL)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" {
				return invalid("source_url must be an https address"), nil
			}
		}
		c, fail := d.begin(ctx)
		if fail != nil {
			return fail, nil
		}
		cats, _, err := ah.SavedRecipes(ctx, c.c)
		if err != nil {
			return d.upstream(c, "get saved recipes", err), nil
		}
		var cat *ah.RecipeCategory
		if strings.TrimSpace(a.Category) != "" {
			found, ok := findCategory(cats, a.Category)
			if !ok {
				names := make([]string, 0, len(cats))
				for _, c := range cats {
					names = append(names, c.Name)
				}
				return toolError(codeNotFound, fmt.Sprintf("no recipe category %q; the categories are: %s", a.Category, strings.Join(names, ", ")), nil), nil
			}
			cat = &found
		}
		// A new recipe with the title of an own saved recipe is most likely
		// the same one twice.
		if in.ID == 0 {
			for _, c := range cats {
				for _, r := range c.Recipes {
					if r.Kind == ah.RecipeOwn && strings.EqualFold(strings.TrimSpace(r.Title), in.Title) {
						return toolError(codeInvalid, fmt.Sprintf("an own recipe %q already exists (id %d); pass recipe_id=%d with confirm=\"yes\" to replace it, "+
							"or choose another title", r.Title, r.ID, r.ID), map[string]any{"existing": r}), nil
					}
				}
			}
		} else {
			old, err := ah.GetRecipe(ctx, c.c, ah.RecipeOwn, in.ID)
			if errors.Is(err, ah.ErrRecipeNotFound) {
				return toolError(codeNotFound, fmt.Sprintf("no own recipe %d", in.ID), nil), nil
			}
			if err != nil {
				return d.upstream(c, "get recipe", err), nil
			}
			if !util.IsYes(a.Confirm) {
				return toolError(codeConfirm, fmt.Sprintf("this replaces the text of own recipe %q", old.Title),
					map[string]any{"current": old, "would_save": in}), nil
			}
		}
		id, err := ah.SaveOwnRecipe(ctx, c.c, in)
		if errors.Is(err, ah.ErrRecipeRefused) {
			return toolError(codeUpstream, "Albert Heijn refused to save the recipe", nil), nil
		}
		if err != nil {
			return d.upstream(c, "save own recipe", err), nil
		}
		v := map[string]any{"note": ownRecipeNote}
		if cat != nil && !cat.IsDefault && !inCategory(*cat, id) {
			if err := ah.AssignRecipeToCategories(ctx, c.c, id, []int{cat.ID}); err != nil {
				d.logAH(c, "assign recipe", err)
				v["warning"] = fmt.Sprintf("saved, but AH did not put it in %q; the user can do that in the app", cat.Name)
			}
		}
		saved, err := ah.GetRecipe(ctx, c.c, ah.RecipeOwn, id)
		if err != nil {
			d.logAH(c, "get recipe", err)
			saved = &ah.Recipe{Kind: ah.RecipeOwn, ID: id, Title: in.Title}
		}
		v["recipe"] = saved
		where := ""
		if cat != nil {
			v["category"] = map[string]any{"id": cat.ID, "name": cat.Name}
			where = fmt.Sprintf(" in %q", cat.Name)
		}
		verb := "Saved"
		if in.ID != 0 {
			verb = "Replaced"
		}
		return ok(fmt.Sprintf("%s own recipe %q (id %d)%s.", verb, saved.Title, id, where), v), nil
	}}
}
