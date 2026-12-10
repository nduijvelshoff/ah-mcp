// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package tools

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"log/slog"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/fedorov-xyz/ah-mcp/internal/testutil/fakeah"
)

func pngBase64(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 80, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestSetOwnRecipePhotoSchema(t *testing.T) {
	h := newHarness(t)
	tool := h.tool("ah_set_own_recipe_photo")
	p, _ := tool.InputSchema.Properties["photo"].(map[string]any)
	if p["type"] != "string" || p["contentEncoding"] != "base64" || p["contentMediaType"] != "image/*" {
		t.Fatalf("photo schema = %v", p)
	}
	if strings.Join(tool.InputSchema.Required, ",") != "recipe_id,photo" {
		t.Fatalf("required = %v", tool.InputSchema.Required)
	}
}

func TestSetOwnRecipePhotoCropped(t *testing.T) {
	h := newHarness(t)
	saved := h.ok("ah_save_own_recipe", quiche())
	id := int(saved["recipe"].(map[string]any)["id"].(float64))

	v := h.ok("ah_set_own_recipe_photo", map[string]any{"recipe_id": id, "photo": pngBase64(t, 200, 100),
		"crop_left": 0.5, "crop_top": 0, "crop_width": 0.5, "crop_height": 1})
	if v["title"] != nil || int(v["recipe_id"].(float64)) != id || v["image_count"] != 1.0 || len(list(v["images"])) != 1 {
		t.Fatalf("result = %v", v)
	}
	if up := v["uploaded"].(map[string]any); up["width"] != 100.0 || up["height"] != 100.0 || up["cropped"] != true {
		t.Fatalf("uploaded = %v", up)
	}
	if got := h.fake.RecipePhotos(id); len(got) != 1 || got[0] != (fakeah.RecipePhoto{Width: 100, Height: 100}) {
		t.Fatalf("fake received %v", got)
	}
	// A second photo (confirmed); the result names no member id.
	res, data := h.call("ah_set_own_recipe_photo", map[string]any{"recipe_id": id, "photo": pngBase64(t, 10, 10), "confirm": "yes"})
	text := res.Content[0].(mcp.TextContent).Text
	if res.IsError || strings.Contains(text, "memberId") || strings.Contains(text, fakeah.MemberID) {
		t.Fatalf("second upload: %v", data)
	}
	if n := len(h.fake.RecipePhotos(id)); n != 2 {
		t.Fatalf("uploads = %d", n)
	}
}

// Each upload leaves one log line with the recipe id and outcome, and no
// member id.
func TestSetOwnRecipePhotoLogsUpload(t *testing.T) {
	h := newHarness(t)
	var buf strings.Builder
	h.d.Logger = slog.New(slog.NewTextHandler(&buf, nil))
	saved := h.ok("ah_save_own_recipe", quiche())
	id := int(saved["recipe"].(map[string]any)["id"].(float64))
	h.ok("ah_set_own_recipe_photo", map[string]any{"recipe_id": id, "photo": pngBase64(t, 20, 10)})
	line := buf.String()
	want := fmt.Sprintf(`msg="recipe photo uploaded" recipe_id=%d outcome=listed images_before=0 images_after=1`, id)
	if !strings.Contains(line, want) || strings.Contains(line, fakeah.MemberID) {
		t.Fatalf("log = %s", line)
	}
}

func TestSetOwnRecipePhotoNotListedYet(t *testing.T) {
	h := newHarness(t)
	saved := h.ok("ah_save_own_recipe", quiche())
	id := int(saved["recipe"].(map[string]any)["id"].(float64))
	h.fake.SetImageLag(true)
	v := h.ok("ah_set_own_recipe_photo", map[string]any{"recipe_id": id, "photo": pngBase64(t, 20, 20)})
	if v["pending"] != true || v["image_count"] != 0.0 || v["note"] == nil || v["warning"] != nil {
		t.Fatalf("result = %v", v)
	}
	if n := len(h.fake.RecipePhotos(id)); n != 1 {
		t.Fatalf("uploads = %d", n)
	}
}

func TestSetOwnRecipePhotoReplaceNeedsConfirm(t *testing.T) {
	h := newHarness(t)
	h.fake.SetRecipePhoto(fakeah.OwnRecipeID)
	args := map[string]any{"recipe_id": fakeah.OwnRecipeID, "photo": pngBase64(t, 20, 20)}
	p := h.fails("ah_set_own_recipe_photo", args, codeConfirm)
	if r := p["recipe"].(map[string]any); r["title"] != nil || int(r["id"].(float64)) != 501 || p["has_photo"] != true {
		t.Fatalf("preview = %v", p)
	}
	if n := h.fake.Ops("recipe_upload"); n != 0 {
		t.Fatalf("uploaded %d times without confirm", n)
	}
	args["confirm"] = "yes"
	v := h.ok("ah_set_own_recipe_photo", args)
	if v["image_count"] != 2.0 {
		t.Fatalf("result = %v", v)
	}
	if up := v["uploaded"].(map[string]any); up["cropped"] != false || up["width"] != 20.0 {
		t.Fatalf("uploaded = %v", up)
	}
}

func TestSetOwnRecipePhotoRefusals(t *testing.T) {
	h := newHarness(t)
	photo := pngBase64(t, 20, 20)
	bad := func(args map[string]any, code string) {
		t.Helper()
		h.fails("ah_set_own_recipe_photo", args, code)
	}
	own := fakeah.OwnRecipeID
	var gifBuf bytes.Buffer
	if err := gif.Encode(&gifBuf, image.NewPaletted(image.Rect(0, 0, 4, 4), color.Palette{color.Black, color.White}), nil); err != nil {
		t.Fatal(err)
	}

	bad(map[string]any{"recipe_id": own}, codeInvalid)
	bad(map[string]any{"photo": photo}, codeInvalid)
	bad(map[string]any{"recipe_id": own, "photo": "not base64 !!"}, codeInvalid)
	bad(map[string]any{"recipe_id": own, "photo": base64.StdEncoding.EncodeToString([]byte("hello, not an image"))}, codeInvalid)
	bad(map[string]any{"recipe_id": own, "photo": base64.StdEncoding.EncodeToString(gifBuf.Bytes())}, codeInvalid)
	bad(map[string]any{"recipe_id": own, "photo": strings.Repeat("A", 14<<20)}, codeInvalid)
	// Crop: all four or none, within the photo.
	bad(map[string]any{"recipe_id": own, "photo": photo, "crop_left": 0.1, "crop_top": 0.1, "crop_width": 0.5}, codeInvalid)
	bad(map[string]any{"recipe_id": own, "photo": photo, "crop_left": 0.6, "crop_top": 0, "crop_width": 0.5, "crop_height": 0.5}, codeInvalid)
	bad(map[string]any{"recipe_id": own, "photo": photo, "crop_left": 0, "crop_top": 0, "crop_width": 0, "crop_height": 0.5}, codeInvalid)
	bad(map[string]any{"recipe_id": own, "photo": photo, "crop_left": -0.1, "crop_top": 0, "crop_width": 0.5, "crop_height": 0.5}, codeInvalid)
	bad(map[string]any{"recipe_id": own, "photo": photo, "crop_left": 0, "crop_top": 0, "crop_width": 1.5, "crop_height": 0.5}, codeInvalid)
	// Allerhande and unknown recipes are refused.
	bad(map[string]any{"recipe_id": fakeah.AllerhandeRecipeID, "photo": photo, "confirm": "yes"}, codeNotFound)
	bad(map[string]any{"recipe_id": 999, "photo": photo, "confirm": "yes"}, codeNotFound)

	if n := h.fake.Ops("recipe_upload"); n != 0 {
		t.Fatalf("uploaded %d times", n)
	}
}
