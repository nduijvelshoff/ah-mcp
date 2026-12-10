// Package util holds small pure helper functions (numbers, text, slices,
// URLs, network addresses) shared across ah-mcp packages. Every function
// here is deterministic, has no side effects and is covered by tests.
// Domain logic does not belong here.
package util

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Round2 rounds to 2 decimals (cents).
func Round2(v float64) float64 { return math.Round(v*100) / 100 }

// Round1 rounds to 1 decimal.
func Round1(v float64) float64 { return math.Round(v*10) / 10 }

// PercentOff returns the discount from was to now in percent, rounded to
// one decimal (0 when there is no discount or was is not positive).
func PercentOff(was, now float64) float64 {
	if was <= 0 || now < 0 || now >= was {
		return 0
	}
	return Round1((was - now) / was * 100)
}

// ParseEuro parses a price string such as "1.29", "1,29" or "€ 1,29" into
// euros rounded to cents. Unparseable input yields 0.
func ParseEuro(s string) float64 {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "€"))
	f, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return Round2(f)
}

// ToFloat converts a decoded JSON number (float64, json.Number or numeric
// string) to float64; anything else yields 0.
func ToFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(n, 64)
		return f
	}
	return 0
}

// FormatFraction writes a share between 0 and 1 for people: "0", "1",
// "1/6", "2/3" for a simple fraction (denominator up to 12, within 0.0005),
// otherwise a percentage such as "17,5%". Values outside 0..1 are clamped.
func FormatFraction(f float64) string {
	if math.IsNaN(f) || f <= 0 {
		return "0"
	}
	if f >= 1 {
		return "1"
	}
	for d := 2; d <= 12; d++ {
		n := math.Round(f * float64(d))
		if n >= 1 && n < float64(d) && math.Abs(f-n/float64(d)) < 0.0005 {
			return strconv.Itoa(int(n)) + "/" + strconv.Itoa(d)
		}
	}
	return strings.ReplaceAll(strconv.FormatFloat(Round1(f*100), 'f', -1, 64), ".", ",") + "%"
}

// ParseShare reads a share between 0 and 1 written as a fraction ("1/6",
// "2/3") or a decimal ("0.2", "0,2"). It refuses anything else, values
// outside 0..1, a zero denominator, NaN and infinities.
func ParseShare(s string) (float64, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		return 0, errors.New("empty share")
	}
	num := func(t string) (float64, bool) {
		f, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(t), ",", "."), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	var f float64
	if n, d, isFrac := strings.Cut(v, "/"); isFrac {
		a, okA := num(n)
		b, okB := num(d)
		if !okA || !okB || b == 0 {
			return 0, fmt.Errorf("invalid fraction %q", s)
		}
		f = a / b
	} else {
		var ok bool
		if f, ok = num(v); !ok {
			return 0, fmt.Errorf("invalid share %q: use a fraction such as 1/6 or a decimal such as 0.2", s)
		}
	}
	if f < 0 || f > 1 {
		return 0, fmt.Errorf("share %q must be between 0 and 1", s)
	}
	return f, nil
}
