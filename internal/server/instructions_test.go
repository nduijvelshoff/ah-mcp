// Copyright (C) Igor Fedorov and contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"strings"
	"testing"
)

// The instructions must describe the own-recipe flow and must not call own
// recipes read only, or a client refuses to save one.
func TestDefaultInstructionsOwnRecipes(t *testing.T) {
	for _, want := range []string{"ah_save_own_recipe", "\"Eigen recepten\"", "only after the user agrees",
		"confirm=\"yes\"", "AH app", "never the book's sentences", "do not shorten", "doneness cue", "offer both", "ah_plan_meal with recipe_kind own", "Allerhande recipes are read only",
		"ah_set_own_recipe_photo", "dish crop", "ah_plan_groceries always say per merged product"} {
		if !strings.Contains(defaultInstructions, want) {
			t.Errorf("instructions lack %q", want)
		}
	}
	if strings.Contains(defaultInstructions, "own \\\"Eigen recept\\\" and Allerhande) are read only") ||
		strings.Contains(defaultInstructions, "and Allerhande) are read only") {
		t.Error("instructions still call own recipes read only")
	}
	if strings.Contains(defaultInstructions, "photo can only be added") {
		t.Error("instructions still say a photo can only be added in the app")
	}
	// De Assistent puts at most 4000 characters of a server's instructions in its prompt (core 0.59.2).
	if n := len([]rune(defaultInstructions)); n > 4000 {
		t.Errorf("instructions are %d characters, want at most 4000", n)
	}
}
