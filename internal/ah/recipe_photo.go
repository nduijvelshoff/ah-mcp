package ah

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"sync/atomic"

	"github.com/fedorov-xyz/ah-mcp/internal/session"
)

// The photo of an own recipe, verified against the real API on 2026-12-10:
// POST /v1/member-recipe/{recipeId}/media/upload?memberId={memberId}, with
// the usual bearer token and client headers, as multipart/form-data with one
// part "mediaFile" (filename mediaFile.jpg, image/jpeg). AH answers 200 with
// an empty body; without the part 400 ("Required part 'mediaFile' is not
// present."). The member id is GraphQL member { id }; the photos are
// recipeMemberRecipe(id) { images { url width } }. Whether a second upload
// replaces the photo or adds one is not known.

// RecipeImage is an image of an own recipe as AH lists it.
type RecipeImage struct {
	URL   string `json:"url"`
	Width int    `json:"width,omitempty"`
}

// ErrPhotoRefused: AH answered the upload with an error status.
var ErrPhotoRefused = errors.New("ah: Albert Heijn refused the photo")

const memberNumberQuery = `query MCPMemberID { member { id } }`

// MemberNumber returns the member's AH id.
func MemberNumber(ctx context.Context, c GraphQLDoer) (int, error) {
	var resp struct {
		Member *struct {
			ID int `json:"id"`
		} `json:"member"`
	}
	if err := c.DoGraphQL(ctx, memberNumberQuery, nil, &resp); err != nil {
		return 0, fmt.Errorf("member id: %w", err)
	}
	if resp.Member == nil || resp.Member.ID <= 0 {
		return 0, errors.New("member id: AH returned none")
	}
	return resp.Member.ID, nil
}

const ownRecipeImagesQuery = `query MCPMemberRecipeImages($id: Int!) {
  recipeMemberRecipe(id: $id) { id images { url width } }
}`

// OwnRecipeImages returns the images of an own recipe.
func OwnRecipeImages(ctx context.Context, c GraphQLDoer, id int) ([]RecipeImage, error) {
	var resp struct {
		R *struct {
			ID     int           `json:"id"`
			Images []RecipeImage `json:"images"`
		} `json:"recipeMemberRecipe"`
	}
	err := graphQLPartial(ctx, c, ownRecipeImagesQuery, map[string]any{"id": id}, &resp)
	if err != nil {
		return nil, fmt.Errorf("own recipe images: %w", err)
	}
	if resp.R == nil || resp.R.ID == 0 {
		return nil, ErrRecipeNotFound
	}
	out := []RecipeImage{}
	for _, im := range resp.R.Images {
		if im.URL != "" {
			out = append(out, im)
		}
	}
	return out, nil
}

// UploadOwnRecipePhoto uploads a JPEG as the photo of an own recipe. The
// request goes through an appie-go client, so it carries the same headers
// as every other AH call; only its body is replaced by the multipart form.
// Errors never carry the request URL, which holds the member id.
func (f *Factory) UploadOwnRecipePhoto(ctx context.Context, s session.Session, memberID, recipeID int, photo []byte) error {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="mediaFile"; filename="mediaFile.jpg"`)
	h.Set("Content-Type", "image/jpeg")
	part, err := mw.CreatePart(h)
	if err != nil {
		return err
	}
	if _, err := part.Write(photo); err != nil {
		return err
	}
	if err := mw.Close(); err != nil {
		return err
	}
	hc := f.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	swap := &bodySwap{base: hc.Transport, body: body.Bytes(), contentType: mw.FormDataContentType()}
	c := f.client(s, &http.Client{Timeout: hc.Timeout, Transport: swap})
	path := fmt.Sprintf("/v1/member-recipe/%d/media/upload?memberId=%d", recipeID, memberID)
	err = c.DoRequest(ctx, http.MethodPost, path, nil, nil)
	if err == nil {
		return nil
	}
	var se *StatusError
	if errors.As(err, &se) {
		return fmt.Errorf("upload recipe photo: %w", se)
	}
	if st := swap.status.Load(); st >= 400 {
		return fmt.Errorf("upload recipe photo: %w (HTTP %d)", ErrPhotoRefused, st)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("upload recipe photo: %w", ue.Err)
	}
	return errors.New("upload recipe photo: request failed")
}

// bodySwap sends every request with its own body and content type, and
// records the last status. A redirect would re-send the whole body to the
// new location (no redirect has been seen from AH on this upload).
type bodySwap struct {
	base        http.RoundTripper
	body        []byte
	contentType string
	status      atomic.Int64
}

func (t *bodySwap) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Body = io.NopCloser(bytes.NewReader(t.body))
	r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(t.body)), nil }
	r.ContentLength = int64(len(t.body))
	r.Header.Set("Content-Type", t.contentType)
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(r)
	if resp != nil {
		t.status.Store(int64(resp.StatusCode))
	}
	return resp, err
}
