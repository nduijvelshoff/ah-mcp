// Copyright (C) the gwillem/appie-go contributors
// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Adapted from github.com/gwillem/appie-go/shoppinglist.go
// (GetShoppingListItems, AddToFavoriteList, RemoveFromFavoriteList)
// @ 65f41abdeaffb4b990cc35525cc0f20837102e1c (AGPL-3.0).
//
// Changes: own operation names and types, statuses checked case-blind, the
// list overview over GraphQL instead of REST, no quantity floor on write.

package ah

import (
	"context"
	"fmt"
	"strings"
)

// Favourite lists ("Zelfgemaakte lijstjes" / "Mijn lijstjes" in the app):
// named lists of products, each with a quantity. The app does not show the
// quantity, but AH keeps it, and favoriteListProductsAddV2 sets it ("add a
// product to a favorite list or update the quantity of an existing one",
// AH's schema of 2026-01-18).
//
// From gwillem/appie-go@65f41ab (shoppinglist.go: favoriteListV2,
// favoriteListProductsAddV2, favoriteListProductsDeleteV2, ids in upper
// case) and olekpuchka/albert-heijn-mcp@f6f0486 (updatedAt; Apache-2.0, query
// shape only). Verified against the real API on 2026-12-10: reading lists and
// items, and setting a quantity (AH keeps it; the list keeps its order).
// Lists are never cached.
//
// UNVERIFIED: favoriteListProductsDeleteV2 (removing) from
// gwillem/appie-go@65f41ab; not run on a real list yet.

// FavoriteList is a named list.
type FavoriteList struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ItemCount int    `json:"item_count"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// FavoriteItem is a product on a favourite list.
type FavoriteItem struct {
	ItemID    string `json:"-"`
	ProductID int    `json:"product_id"`
	Quantity  int    `json:"quantity"`
}

const favoriteListsQuery = `query MCPFavoriteLists($ids: [String!]!) {
  favoriteListV2(ids: $ids) { id description totalSize updatedAt }
}`

const favoriteItemsQuery = `query MCPFavoriteListItems($ids: [String!]!) {
  favoriteListV2(ids: $ids) { id description totalSize items { id productId quantity } }
}`

const favoriteAddMutation = `mutation MCPFavoriteListSet($id: String!, $products: [FavoriteListProductMutation!]!) {
  favoriteListProductsAddV2(id: $id, products: $products) { status errorMessage }
}`

const favoriteDeleteMutation = `mutation MCPFavoriteListDelete($id: String!, $itemIds: [String!]!) {
  favoriteListProductsDeleteV2(id: $id, itemIds: $itemIds) { status errorMessage }
}`

// ErrFavoriteListNotFound: AH has no list with that id.
var ErrFavoriteListNotFound = fmt.Errorf("ah: favourite list not found")

func listID(id string) string { return strings.ToUpper(strings.TrimSpace(id)) }

// FavoriteLists returns all the member's favourite lists.
func FavoriteLists(ctx context.Context, c GraphQLDoer) ([]FavoriteList, error) {
	var resp struct {
		Lists []struct {
			ID          string `json:"id"`
			Description string `json:"description"`
			TotalSize   int    `json:"totalSize"`
			UpdatedAt   string `json:"updatedAt"`
		} `json:"favoriteListV2"`
	}
	if err := c.DoGraphQL(ctx, favoriteListsQuery, map[string]any{"ids": []string{}}, &resp); err != nil {
		return nil, fmt.Errorf("favourite lists: %w", err)
	}
	out := make([]FavoriteList, 0, len(resp.Lists))
	for _, l := range resp.Lists {
		out = append(out, FavoriteList{ID: l.ID, Name: plainText(l.Description), ItemCount: l.TotalSize, UpdatedAt: l.UpdatedAt})
	}
	return out, nil
}

// FavoriteListItems returns the products on one list with their quantity
// (at least 1: AH may leave it 0 for products added in the app).
func FavoriteListItems(ctx context.Context, c GraphQLDoer, id string) ([]FavoriteItem, error) {
	var resp struct {
		Lists []struct {
			ID    string `json:"id"`
			Items []struct {
				ID        string `json:"id"`
				ProductID int    `json:"productId"`
				Quantity  int    `json:"quantity"`
			} `json:"items"`
		} `json:"favoriteListV2"`
	}
	if err := c.DoGraphQL(ctx, favoriteItemsQuery, map[string]any{"ids": []string{listID(id)}}, &resp); err != nil {
		return nil, fmt.Errorf("favourite list items: %w", err)
	}
	if len(resp.Lists) == 0 {
		return nil, ErrFavoriteListNotFound
	}
	out := make([]FavoriteItem, 0, len(resp.Lists[0].Items))
	for _, it := range resp.Lists[0].Items {
		if it.ProductID == 0 {
			continue
		}
		out = append(out, FavoriteItem{ItemID: it.ID, ProductID: it.ProductID, Quantity: max(it.Quantity, 1)})
	}
	return out, nil
}

type mutationStatus struct {
	Status       string `json:"status"`
	ErrorMessage string `json:"errorMessage"`
}

func (m mutationStatus) err(what string) error {
	if strings.EqualFold(m.Status, "SUCCESS") {
		return nil
	}
	return fmt.Errorf("%s: status %q", what, m.Status)
}

// SetFavoriteQuantities adds products to a list or sets the quantity of
// products already on it (product id → quantity, each at least 1).
func SetFavoriteQuantities(ctx context.Context, c GraphQLDoer, id string, quantities map[int]int) error {
	products := make([]map[string]int, 0, len(quantities))
	for pid, q := range quantities {
		products = append(products, map[string]int{"productId": pid, "quantity": max(q, 1)})
	}
	var resp struct {
		R mutationStatus `json:"favoriteListProductsAddV2"`
	}
	if err := c.DoGraphQL(ctx, favoriteAddMutation, map[string]any{"id": listID(id), "products": products}, &resp); err != nil {
		return fmt.Errorf("set favourite list quantities: %w", err)
	}
	return resp.R.err("set favourite list quantities")
}

// RemoveFavoriteItems removes list items by their item id (from
// FavoriteListItems).
func RemoveFavoriteItems(ctx context.Context, c GraphQLDoer, id string, itemIDs []string) error {
	var resp struct {
		R mutationStatus `json:"favoriteListProductsDeleteV2"`
	}
	if err := c.DoGraphQL(ctx, favoriteDeleteMutation, map[string]any{"id": listID(id), "itemIds": itemIDs}, &resp); err != nil {
		return fmt.Errorf("remove from favourite list: %w", err)
	}
	return resp.R.err("remove from favourite list")
}
