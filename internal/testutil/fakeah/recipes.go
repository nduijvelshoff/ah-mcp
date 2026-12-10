// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package fakeah

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Synthetic recipes: one own recipe (imported from a website) and one
// Allerhande recipe, both saved in the default category.
const (
	OwnRecipeID        = 501
	AllerhandeRecipeID = 9001
)

func (f *Fake) savedRecipes() []any {
	f.mu.Lock()
	defer f.mu.Unlock()
	ownType := f.OwnRecipeType
	if ownType == "" {
		ownType = "O" // as AH did on 2026-12-10; "A" is Allerhande
	}
	cats := []any{
		map[string]any{"id": 1, "name": "Favorieten", "isDefault": true,
			"list": []any{
				map[string]any{"id": OwnRecipeID, "type": ownType},
				map[string]any{"id": AllerhandeRecipeID, "type": "A"},
			},
			// AH summarises own recipes here too, as if they were Allerhande.
			"recipes": []any{map[string]any{"id": AllerhandeRecipeID, "title": "Stamppot boerenkool",
				"time": map[string]any{"cook": 30, "oven": 0, "wait": 0}, "serving": map[string]any{"number": 4}},
				map[string]any{"id": OwnRecipeID, "title": "Rode kool-ovenschotel",
					"time": map[string]any{"cook": 15, "oven": 0, "wait": 0}, "serving": map[string]any{"number": 4}}},
		},
		map[string]any{"id": 2, "name": "Toetjes", "isDefault": false, "list": []any{}, "recipes": []any{}},
	}
	// Like AH: a saved own recipe lands in the default category as "O";
	// one assigned through the API is listed there as "A".
	def := cats[0].(map[string]any)
	for id := range f.savedOwn {
		def["list"] = append(def["list"].([]any), map[string]any{"id": id, "type": "O"})
	}
	for _, c := range cats {
		cm := c.(map[string]any)
		cm["list"] = append(cm["list"].([]any), f.assigned[idOf(cm["id"])]...)
	}
	if f.DeadSavedRecipeID != 0 {
		toetjes := cats[1].(map[string]any)
		toetjes["list"] = append(toetjes["list"].([]any), map[string]any{"id": f.DeadSavedRecipeID, "type": "A"})
	}
	return cats
}

var titleAlias = regexp.MustCompile(`(m\d+): recipeMemberRecipe\(id: (\d+)\)`)

func (f *Fake) memberRecipeTitles(q string) map[string]any {
	failures := f.RecipeFailures
	data := map[string]any{}
	var errs []any
	for _, m := range titleAlias.FindAllStringSubmatch(q, -1) {
		id, _ := strconv.Atoi(m[2])
		if id == OwnRecipeID {
			data[m[1]] = map[string]any{"id": id, "title": "Rode kool-ovenschotel",
				"servings": map[string]any{"number": 4}, "time": map[string]any{"cook": 15, "oven": 25, "wait": 0}}
			continue
		}
		if r := f.ownSaved(id); r != nil {
			data[m[1]] = map[string]any{"id": id, "title": r["title"], "servings": map[string]any{"number": r["servingsNumber"]}}
			continue
		}
		data[m[1]] = nil
		if failures || (f.DeadSavedRecipeID != 0 && id == f.DeadSavedRecipeID) {
			errs = append(errs, map[string]any{"message": "Subgraph errors redacted", "path": []any{m[1]}})
		}
	}
	out := map[string]any{"data": data}
	if len(errs) > 0 {
		out["errors"] = errs
	}
	return out
}

// redacted is AH's answer when a subgraph fails: the field is null and the
// message says nothing.
func redacted(field string, path ...any) map[string]any {
	return map[string]any{"data": map[string]any{field: nil},
		"errors": []any{map[string]any{"message": "Subgraph errors redacted", "path": path}}}
}

// recipeAnswer answers a recipe detail query; with RecipeFailures an id
// asked as the wrong kind fails instead of being null.
func (f *Fake) recipeAnswer(field string, recipe any) map[string]any {
	if recipe == nil && f.RecipeFailures {
		return redacted(field, field)
	}
	return map[string]any{"data": map[string]any{field: recipe}}
}

func idOf(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

func (f *Fake) memberRecipe(id any, small bool) any {
	if r := f.ownSaved(idOf(id)); r != nil {
		ings := []any{}
		for _, i := range r["ingredients"].([]any) {
			ings = append(ings, map[string]any{"text": i})
		}
		out := map[string]any{"id": idOf(id), "title": r["title"], "ingredients": ings, "servings": map[string]any{"number": r["servingsNumber"]}}
		if !small {
			out["description"] = r["description"]
			out["preparation"] = map[string]any{"steps": r["preparationSteps"], "summary": nil}
			out["time"] = map[string]any{"cook": r["cookTime"], "oven": 0, "wait": 0}
			out["author"] = map[string]any{"origin": map[string]any{"type": "MEMBER_CREATED"}}
		}
		return out
	}
	if idOf(id) != OwnRecipeID {
		return nil
	}
	if small {
		return map[string]any{"id": OwnRecipeID, "title": "Rode kool-ovenschotel",
			"ingredients": []any{map[string]any{"text": "500 g rode kool"}, map[string]any{"text": "1 kg kruimige aardappelen"},
				map[string]any{"text": "2 appels"}, map[string]any{"text": "paneermeel"}},
			"servings": map[string]any{"number": 4}}
	}
	return map[string]any{"id": OwnRecipeID, "title": "Rode kool-ovenschotel", "description": "Uit de oven.",
		"ingredients": []any{map[string]any{"text": "500 g rode kool"}, map[string]any{"text": "1 kg kruimige aardappelen"},
			map[string]any{"text": "2 appels"}, map[string]any{"text": "paneermeel"}},
		"preparation": map[string]any{"steps": []any{"Kook de aardappelen.", "Stoof de kool met de appel.", "Bak 25 minuten in de oven."}, "summary": nil},
		"servings":    map[string]any{"number": 4},
		"time":        map[string]any{"cook": 15, "oven": 25, "wait": 0},
		"author":      map[string]any{"origin": map[string]any{"type": "IMPORTED", "hostName": "www.example.nl", "url": "https://www.example.nl/rode-kool"}},
	}
}

func allerhandeRecipe(id any) any {
	if idOf(id) != AllerhandeRecipeID {
		return nil
	}
	return map[string]any{"id": AllerhandeRecipeID, "title": "Stamppot boerenkool", "description": "Klassieker.",
		"cookTime": 30, "ovenTime": 0, "waitTime": 0, "href": "/allerhande/recept/R-R9001/stamppot-boerenkool",
		"servings":    map[string]any{"number": 4},
		"ingredients": []any{map[string]any{"text": "1 kg boerenkool"}, map[string]any{"text": "1 rookworst"}},
		"preparation": map[string]any{"steps": []any{"Kook alles.", "Stamp."}, "summary": nil},
	}
}

func recipeSearch(vars map[string]any) map[string]any {
	q, _ := vars["query"].(map[string]any)
	text, _ := q["searchText"].(string)
	result := []any{}
	if strings.Contains(strings.ToLower(text), "boerenkool") {
		result = append(result, map[string]any{"id": AllerhandeRecipeID, "title": "Stamppot boerenkool",
			"time": map[string]any{"cook": 30, "oven": 0, "wait": 0}, "serving": map[string]any{"number": 4}})
	}
	return map[string]any{"data": map[string]any{"recipeSearch": map[string]any{
		"page": map[string]any{"total": len(result), "hasNextPage": false}, "result": result}}}
}

func suggestion(index int, text string, optional bool, productID int, title string, qty float64, orderable bool) map[string]any {
	s := map[string]any{"index": index, "optional": optional,
		"ingredient": map[string]any{"completeText": text, "rawIngredientText": text, "name": text}}
	if productID != 0 {
		s["productSuggestion"] = map[string]any{"quantity": qty, "product": map[string]any{
			"id": productID, "title": title, "salesUnitSize": "1 st",
			"priceV2":      map[string]any{"now": map[string]any{"amount": 1.99}},
			"availability": map[string]any{"isOrderable": orderable}}}
	} else {
		s["productSuggestion"] = nil
	}
	return s
}

func recipeProducts(q string, vars map[string]any) map[string]any {
	opts, _ := vars["options"].(map[string]any)
	id := idOf(opts["recipeId"])
	field, list := "recipeProductSuggestionsV2", []any{}
	if strings.Contains(q, "MCPMemberRecipeProducts") {
		field = "memberRecipeProductSuggestions"
		if id == OwnRecipeID {
			// Out of order on purpose: the adapter sorts by index.
			list = []any{
				suggestion(1, "1 kg kruimige aardappelen", false, 200002, "AH Kruimige aardappelen", 1, true),
				suggestion(0, "500 g rode kool", false, 200001, "AH Rode kool", 1.2, true),
				suggestion(2, "2 appels", false, 0, "", 0, false),
				suggestion(3, "paneermeel", true, 200003, "AH Paneermeel", 1, true),
			}
		}
	} else if id == AllerhandeRecipeID {
		list = []any{suggestion(0, "1 kg boerenkool", false, 200010, "AH Boerenkool", 2, false)}
	} else if planned := plannerRecipeProducts(id); planned != nil {
		list = planned
	}
	return map[string]any{"data": map[string]any{field: list}}
}

// SavedOwnRecipeID is the first id the fake gives a saved own recipe.
const SavedOwnRecipeID = 10500000

func (f *Fake) ownSaved(id int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.savedOwn[id]
}

// OwnRecipe returns an own recipe saved through the API, as it was sent.
func (f *Fake) OwnRecipe(id int) map[string]any { return f.ownSaved(id) }

// saveOwnRecipe mimics recipeSaveMemberRecipe: a new id, or the given id
// replaced; FAILED carries the member id like AH.
func (f *Fake) saveOwnRecipe(vars map[string]any) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, _ := vars["recipe"].(map[string]any)
	fail := map[string]any{"data": map[string]any{"recipeSaveMemberRecipe": map[string]any{
		"status": "FAILED", "errorMessage": "save failed for memberId: 12345678", "result": nil}}}
	if f.RecipeSaveRefuses || r == nil || r["title"] == nil || r["description"] == nil {
		return fail
	}
	if f.savedOwn == nil {
		f.savedOwn = map[int]map[string]any{}
	}
	id := idOf(r["id"])
	if id == 0 {
		id = SavedOwnRecipeID + len(f.savedOwn)
	} else if f.savedOwn[id] == nil {
		return fail
	}
	if r["ingredients"] == nil {
		r["ingredients"] = []any{}
	}
	f.savedOwn[id] = r
	return map[string]any{"data": map[string]any{"recipeSaveMemberRecipe": map[string]any{
		"status": "SUCCESS", "errorMessage": nil, "result": map[string]any{"id": id}}}}
}

// assignRecipe mimics recipeCollectionAssignRecipeToCategories: the recipe
// is listed in each category as "A", whatever its kind.
func (f *Fake) assignRecipe(vars map[string]any) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.assigned == nil {
		f.assigned = map[int][]any{}
	}
	ids, _ := vars["categoryIds"].([]any)
	for _, c := range ids {
		f.assigned[idOf(c)] = append(f.assigned[idOf(c)], map[string]any{"id": idOf(vars["recipeId"]), "type": "A"})
	}
	return map[string]any{"data": map[string]any{"recipeCollectionAssignRecipeToCategories": map[string]any{"status": "SUCCESS"}}}
}

// RecipePhoto is a photo uploaded to the fake: its size as decoded.
type RecipePhoto struct{ Width, Height int }

// SetRecipePhoto gives a recipe an image, as if one was added in the app.
func (f *Fake) SetRecipePhoto(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addImageLocked(id, 1200)
}

// SetImageLag makes uploads not show in the recipe's images, as AH does
// for a few seconds after an upload.
func (f *Fake) SetImageLag(lag bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.imageLag = lag
}

// RecipePhotos returns the photos uploaded through the API for a recipe.
func (f *Fake) RecipePhotos(id int) []RecipePhoto {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]RecipePhoto(nil), f.uploads[id]...)
}

func (f *Fake) addImageLocked(id, width int) {
	if f.images == nil {
		f.images = map[int][]any{}
	}
	n := len(f.images[id]) + 1
	f.images[id] = append(f.images[id], map[string]any{"url": fmt.Sprintf("https://static.ah.nl/fake/member-recipe/%d/%d.jpg", id, n), "width": width})
}

func (f *Fake) isOwnRecipe(id int) bool {
	return id == OwnRecipeID || f.ownSaved(id) != nil
}

// memberRecipeImages answers recipeMemberRecipe(id) { id images { url width } }.
func (f *Fake) memberRecipeImages(id int) map[string]any {
	if !f.isOwnRecipe(id) {
		return f.recipeAnswer("recipeMemberRecipe", nil)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	images := append([]any{}, f.images[id]...)
	return map[string]any{"data": map[string]any{"recipeMemberRecipe": map[string]any{"id": id, "images": images}}}
}

var uploadPath = regexp.MustCompile(`^/v1/member-recipe/(\d+)/media/upload$`)

// serveRecipeUpload mimics POST /v1/member-recipe/{id}/media/upload: one
// multipart part "mediaFile" (a JPEG), the member id in the query, an empty
// 200 answer, and a problem JSON without the part.
func (f *Fake) serveRecipeUpload(w http.ResponseWriter, r *http.Request) {
	f.op("recipe_upload")
	m := uploadPath.FindStringSubmatch(r.URL.Path)
	id, _ := strconv.Atoi(m[1])
	problem := func(status int, detail string) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "about:blank", "title": http.StatusText(status), "status": status, "detail": detail})
	}
	if r.URL.Query().Get("memberId") != MemberID {
		problem(http.StatusForbidden, "member mismatch")
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") || r.Header.Get("x-client-name") != "appie-ios" {
		problem(http.StatusUnsupportedMediaType, "Content-Type not supported")
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		problem(http.StatusBadRequest, "bad multipart")
		return
	}
	var img image.Image
	parts := 0
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			problem(http.StatusBadRequest, "bad multipart")
			return
		}
		parts++
		if part.FormName() != "mediaFile" {
			continue
		}
		if part.FileName() != "mediaFile.jpg" || part.Header.Get("Content-Type") != "image/jpeg" {
			problem(http.StatusBadRequest, "bad part")
			return
		}
		if img, err = jpeg.Decode(io.LimitReader(part, 20<<20)); err != nil {
			problem(http.StatusBadRequest, "not a JPEG")
			return
		}
	}
	if img == nil || parts != 1 {
		problem(http.StatusBadRequest, "Required part 'mediaFile' is not present.")
		return
	}
	if !f.isOwnRecipe(id) {
		problem(http.StatusNotFound, "recipe not found")
		return
	}
	f.mu.Lock()
	if f.uploads == nil {
		f.uploads = map[int][]RecipePhoto{}
	}
	b := img.Bounds()
	f.uploads[id] = append(f.uploads[id], RecipePhoto{Width: b.Dx(), Height: b.Dy()})
	if !f.imageLag {
		f.addImageLocked(id, b.Dx())
	}
	f.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}
