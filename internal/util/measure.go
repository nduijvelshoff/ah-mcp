package util

import (
	"regexp"
	"strconv"
	"strings"
)

// Base units of a measure: millilitres, grams and pieces.
const (
	UnitML    = "ml"
	UnitGram  = "g"
	UnitPiece = "pc"
)

// unitFactors maps a (Dutch or metric) unit to its base unit and factor.
var unitFactors = map[string]struct {
	base   string
	factor float64
}{
	"ml": {UnitML, 1}, "milliliter": {UnitML, 1}, "cl": {UnitML, 10}, "centiliter": {UnitML, 10},
	"dl": {UnitML, 100}, "deciliter": {UnitML, 100},
	"l": {UnitML, 1000}, "lt": {UnitML, 1000}, "ltr": {UnitML, 1000}, "liter": {UnitML, 1000}, "liters": {UnitML, 1000},
	"el": {UnitML, 15}, "eetlepel": {UnitML, 15}, "eetlepels": {UnitML, 15},
	"tl": {UnitML, 5}, "theelepel": {UnitML, 5}, "theelepels": {UnitML, 5},
	"g": {UnitGram, 1}, "gr": {UnitGram, 1}, "gram": {UnitGram, 1}, "grams": {UnitGram, 1},
	"kg": {UnitGram, 1000}, "kilo": {UnitGram, 1000}, "kilogram": {UnitGram, 1000},
	"st": {UnitPiece, 1}, "stk": {UnitPiece, 1}, "stuk": {UnitPiece, 1}, "stuks": {UnitPiece, 1},
	"pcs": {UnitPiece, 1}, "piece": {UnitPiece, 1}, "pieces": {UnitPiece, 1},
}

// UnitFactor returns the base unit (UnitML, UnitGram or UnitPiece) and the
// factor to it for a unit such as "l", "gram", "el" or "stuks". ok is false
// for units that have no fixed size ("blik", "bosje", "snufje").
func UnitFactor(unit string) (base string, factor float64, ok bool) {
	u := strings.Trim(strings.ToLower(strings.TrimSpace(unit)), ".")
	f, ok := unitFactors[u]
	if !ok {
		return "", 0, false
	}
	return f.base, f.factor, true
}

var (
	sizeMulti  = regexp.MustCompile(`^(\d+(?:\.\d+)?)\s*x\s*(\d+(?:\.\d+)?)\s*([a-z]+)$`)
	sizeSingle = regexp.MustCompile(`^(\d+(?:\.\d+)?)\s*([a-z]+)$`)
)

// ParseSize reads a package size such as "1 l", "1,5 liter", "500 g",
// "2 x 1 l", "ca. 400 g", "6 stuks" or "per stuk" into an amount in its base
// unit (UnitML, UnitGram or UnitPiece). ok is false when it is not a size.
func ParseSize(s string) (amount float64, base string, ok bool) {
	v := strings.ToLower(strings.TrimSpace(s))
	v = strings.ReplaceAll(v, ",", ".")
	v = strings.ReplaceAll(v, "×", "x")
	for _, p := range []string{"ca.", "ca ", "±", "circa "} {
		v = strings.TrimSpace(strings.TrimPrefix(v, p))
	}
	if v == "per stuk" || v == "stuk" || v == "per st" {
		return 1, UnitPiece, true
	}
	num := func(t string) float64 { f, _ := strconv.ParseFloat(t, 64); return f }
	if m := sizeMulti.FindStringSubmatch(v); m != nil {
		b, f, known := UnitFactor(m[3])
		if !known {
			return 0, "", false
		}
		if amount = num(m[1]) * num(m[2]) * f; amount <= 0 {
			return 0, "", false
		}
		return amount, b, true
	}
	if m := sizeSingle.FindStringSubmatch(v); m != nil {
		b, f, known := UnitFactor(m[2])
		if !known {
			return 0, "", false
		}
		if amount = num(m[1]) * f; amount <= 0 {
			return 0, "", false
		}
		return amount, b, true
	}
	return 0, "", false
}

// FormatMeasure writes an amount in a base unit for people: "600 ml",
// "1,5 l", "750 g", "2 kg", "3 stuks".
func FormatMeasure(amount float64, base string) string {
	trim := func(f float64) string {
		return strings.ReplaceAll(strconv.FormatFloat(Round2(f), 'f', -1, 64), ".", ",")
	}
	switch base {
	case UnitML:
		if amount >= 1000 {
			return trim(amount/1000) + " l"
		}
		return trim(amount) + " ml"
	case UnitGram:
		if amount >= 1000 {
			return trim(amount/1000) + " kg"
		}
		return trim(amount) + " g"
	case UnitPiece:
		if amount == 1 {
			return "1 stuk"
		}
		return trim(amount) + " stuks"
	}
	return trim(amount)
}
