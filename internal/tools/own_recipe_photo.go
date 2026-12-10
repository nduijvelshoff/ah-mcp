// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package tools

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/fedorov-xyz/ah-mcp/internal/ah"
	"github.com/fedorov-xyz/ah-mcp/internal/util"
)

// Limits on a photo for ah_set_own_recipe_photo.
const (
	maxPhotoBytes  = 10 << 20
	maxPhotoSide   = 8000
	maxPhotoPixels = 25_000_000
	photoQuality   = 90
)

// contentEncoded marks a string property as encoded content (JSON Schema
// contentEncoding and contentMediaType). De Assistent hands a chat photo to
// a property marked base64 and image/*.
func contentEncoded(encoding, mediaType string) mcp.PropertyOption {
	return func(p map[string]any) {
		p["contentEncoding"] = encoding
		p["contentMediaType"] = mediaType
	}
}

func cropParam(name, desc string) mcp.ToolOption {
	return mcp.WithNumber(name, mcp.Description(desc), mcp.Min(0), mcp.Max(1))
}

func (d *Deps) setOwnRecipePhotoTool() server.ServerTool {
	tool := mcp.NewTool("ah_set_own_recipe_photo",
		mcp.WithDescription("Set the photo of an own recipe (\"Eigen recept\", e.g. one just saved with ah_save_own_recipe) from a photo in the chat. "+
			"photo is the image as base64 (JPEG or PNG, at most 10 MB and 25 megapixels; HEIC is not accepted, send it as JPEG); it is "+
			"turned upright by its EXIF orientation and sent to AH as a JPEG without EXIF. When the photo is a cookbook page, "+
			"crop it to the picture of the dish with crop_left, crop_top, crop_width and crop_height (fractions 0 to 1 of the upright "+
			"photo's width and height, all four or none); a rough box around the dish is enough, a little margin is fine. A photo the chat names for a recipe link (\"[Foto foto-… van link …]\") is already the dish: pass it without a crop. When the page has no picture of the dish, do not upload the page: ask the user for a photo of "+
			"the dish instead. Only own recipes; Allerhande recipes are refused. A recipe that already has a photo needs confirm=\"yes\" "+
			"to replace it (without it: confirm_required with a preview)."),
		mcp.WithInteger("recipe_id", mcp.Required(), mcp.Description("The own recipe's id (kind own, from ah_saved_recipes or ah_save_own_recipe).")),
		mcp.WithString("photo", mcp.Required(), mcp.Description("The photo, base64-encoded (JPEG or PNG)."),
			contentEncoded("base64", "image/*")),
		cropParam("crop_left", "Left edge of the crop, as a fraction of the photo's width (0 to 1)."),
		cropParam("crop_top", "Top edge of the crop, as a fraction of the photo's height (0 to 1)."),
		cropParam("crop_width", "Width of the crop, as a fraction of the photo's width (0 to 1)."),
		cropParam("crop_height", "Height of the crop, as a fraction of the photo's height (0 to 1)."),
		confirmParam(`Must be "yes" to replace the photo of a recipe that already has one.`),
		mcp.WithToolAnnotation(mcp.ToolAnnotation{
			Title:           "Albert Heijn: Set Own Recipe Photo",
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(true), // it may replace a photo
			IdempotentHint:  mcp.ToBoolPtr(false),
			OpenWorldHint:   mcp.ToBoolPtr(false), // the result names the recipe by id only: no imported text, so a client may pass a chat photo after reading this plugin
		}),
	)
	return server.ServerTool{Tool: tool, Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var a struct {
			RecipeID   int      `json:"recipe_id"`
			Photo      string   `json:"photo"`
			CropLeft   *float64 `json:"crop_left"`
			CropTop    *float64 `json:"crop_top"`
			CropWidth  *float64 `json:"crop_width"`
			CropHeight *float64 `json:"crop_height"`
			Confirm    string   `json:"confirm"`
		}
		if r := bind(req, &a); r != nil {
			return r, nil
		}
		if a.RecipeID <= 0 {
			return invalid("recipe_id is required: an own recipe's id"), nil
		}
		var box *util.FracBox
		switch n := util.CountNonNil(a.CropLeft, a.CropTop, a.CropWidth, a.CropHeight); n {
		case 0:
		case 4:
			box = &util.FracBox{Left: *a.CropLeft, Top: *a.CropTop, Width: *a.CropWidth, Height: *a.CropHeight}
			if !box.Valid() {
				return invalid("the crop must lie within the photo: each value 0 to 1, crop_width and crop_height above 0, " +
					"crop_left + crop_width and crop_top + crop_height at most 1"), nil
			}
		default:
			return invalid("pass all four of crop_left, crop_top, crop_width and crop_height, or none"), nil
		}
		raw, err := util.DecodeBase64(a.Photo, maxPhotoBytes)
		switch {
		case errors.Is(err, util.ErrTooLarge):
			return invalid("the photo may be at most 10 MB"), nil
		case err != nil:
			return invalid("photo must be the image as base64"), nil
		}
		jpg, size, err := util.ToJPEG(raw, box, maxPhotoSide, maxPhotoPixels, photoQuality)
		switch {
		case errors.Is(err, util.ErrImageFormat):
			return invalid("photo must be a JPEG or PNG image"), nil
		case errors.Is(err, util.ErrImageTooWide):
			return invalid(fmt.Sprintf("the photo may be at most %d pixels wide and high (%d megapixels)", maxPhotoSide, maxPhotoPixels/1_000_000)), nil
		case err != nil:
			return invalid("the photo could not be processed"), nil
		}

		c, fail := d.begin(ctx)
		if fail != nil {
			return fail, nil
		}
		recipe, err := ah.GetRecipe(ctx, c.c, ah.RecipeOwn, a.RecipeID)
		if errors.Is(err, ah.ErrRecipeNotFound) {
			return toolError(codeNotFound, fmt.Sprintf("no own recipe %d; only own recipes (kind own) get a photo here", a.RecipeID), nil), nil
		}
		if err != nil {
			return d.upstream(c, "get recipe", err), nil
		}
		images, err := ah.OwnRecipeImages(ctx, c.c, a.RecipeID)
		if err != nil {
			return d.upstream(c, "get recipe images", err), nil
		}
		if len(images) > 0 && !util.IsYes(a.Confirm) {
			return toolError(codeConfirm, fmt.Sprintf("own recipe %d already has a photo; this replaces it", recipe.ID),
				map[string]any{"recipe": map[string]any{"id": recipe.ID}, "has_photo": true}), nil
		}
		member, err := ah.MemberNumber(ctx, c.c)
		if err != nil {
			return d.upstream(c, "get member id", err), nil
		}
		if err := d.AH.UploadOwnRecipePhoto(ctx, c.sess, member, a.RecipeID, jpg); err != nil {
			if errors.Is(err, ah.ErrPhotoRefused) {
				d.logAH(c, "upload recipe photo", err)
				return toolError(codeUpstream, "Albert Heijn refused the photo", nil), nil
			}
			return d.upstream(c, "upload recipe photo", err), nil
		}
		v := map[string]any{"recipe_id": recipe.ID,
			"uploaded": map[string]any{"width": size.X, "height": size.Y, "cropped": box != nil}}
		after, changed, err := d.readBackImages(ctx, c, a.RecipeID, images)
		switch {
		case err != nil:
			d.logAH(c, "get recipe images", err)
			v["warning"] = "uploaded, but the recipe's images could not be read back"
		case !changed:
			v["images"], v["image_count"] = after, len(after)
			v["pending"] = true
			v["note"] = "AH accepted the photo but does not list it yet; it usually shows in the app within a minute. Do not upload it again."
		default:
			v["images"], v["image_count"] = after, len(after)
		}
		if d.Logger != nil {
			// One line per upload: recipe id, outcome and image counts only.
			outcome := "listed"
			switch {
			case err != nil:
				outcome = "read_back_failed"
			case !changed:
				outcome = "pending"
			}
			d.Logger.Info("recipe photo uploaded", "recipe_id", recipe.ID, "outcome", outcome,
				"images_before", len(images), "images_after", len(after), "cropped", box != nil,
				"width", size.X, "height", size.Y)
		}
		return ok(fmt.Sprintf("Set the photo of own recipe %d.", recipe.ID), v), nil
	}}
}

// defaultPhotoReadBack: AH lists an uploaded photo after a few seconds, not at once.
var defaultPhotoReadBack = []time.Duration{2 * time.Second, 3 * time.Second, 5 * time.Second}

// readBackImages reads the recipe's images until they differ from those
// before the upload, at most len(waits) times. changed is false when AH still
// lists the old images after the last read.
func (d *Deps) readBackImages(ctx context.Context, c *call, id int, before []ah.RecipeImage) ([]ah.RecipeImage, bool, error) {
	waits := d.PhotoReadBack
	if waits == nil {
		waits = defaultPhotoReadBack
	}
	old := make(map[string]bool, len(before))
	for _, im := range before {
		old[im.URL] = true
	}
	var after []ah.RecipeImage
	for _, w := range waits {
		select {
		case <-ctx.Done():
			return after, false, ctx.Err()
		case <-time.After(w):
		}
		imgs, err := ah.OwnRecipeImages(ctx, c.c, id)
		if err != nil {
			return after, false, err
		}
		after = imgs
		for _, im := range imgs {
			if !old[im.URL] {
				return imgs, true, nil
			}
		}
	}
	return after, false, nil
}
