package records

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/occupysaas/servidora/internal/tables"
)

const dateTimeLayout = "2006-01-02 15:04:05"

var (
	plainNumber = regexp.MustCompile(`^-?([0-9]+(\.[0-9]*)?|\.[0-9]+)$`)
	hexID       = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// recordID reads 32 hexadecimal digits.
func recordID(s string) (string, bool) { return s, hexID.MatchString(s) }

func parseYesNo(s string) (yes, ok bool) {
	switch s {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	}
	return false, false
}

// parseDateTime reads a time in UTC, a day, or a time with its own offset.
func parseDateTime(s string) (time.Time, bool) {
	for _, layout := range []string{dateTimeLayout, time.DateOnly, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			t = t.UTC().Truncate(time.Second)
			return t, t.Year() >= 1 && t.Year() <= 9999
		}
	}
	return time.Time{}, false
}

// text turns a value from a request body into text. Programs may also send back
// a field the way they got it, as an object with its value.
func text(v any, shown bool) (string, bool) {
	switch v := v.(type) {
	case nil:
		return "", true
	case string:
		return v, true
	case bool:
		return strconv.FormatBool(v), true
	case json.Number:
		s := v.String()
		if strings.ContainsAny(s, "eE") {
			return plain(s)
		}
		return s, true
	case map[string]any:
		key := "value"
		if _, has := v["display_value"]; shown && has {
			key = "display_value"
		}
		inner, has := v[key]
		if _, nested := inner.(map[string]any); !has || nested {
			return "", false
		}
		return text(inner, shown)
	}
	return "", false
}

// plain writes a number without its exponent, and keeps every digit that a field
// can have.
func plain(s string) (string, bool) {
	at := strings.IndexAny(s, "eE")
	if exponent, err := strconv.Atoi(s[at+1:]); err != nil || exponent < -1000 || exponent > 100 || at > 1000 {
		return "", false // also keeps the server from writing out a million digits
	}
	n, ok := new(big.Rat).SetString(s)
	if !ok {
		return "", false
	}
	s = strings.TrimRight(strings.TrimRight(n.FloatString(30), "0"), ".")
	if s == "-0" {
		s = "0"
	}
	return s, true
}

func hasChoice(f *tables.Field, value string) bool {
	return slices.ContainsFunc(f.Choices, func(o tables.Option) bool { return o.Value == value })
}

// check reads a value that isn't empty for a field, and returns it the way the
// database reads it, or what is wrong with it.
func check(f *tables.Field, s string) (value, wrong string) {
	switch f.Type {
	case tables.Text:
		if utf8.RuneCountInString(s) > f.MaxLength {
			return "", fmt.Sprintf("Enter at most %d characters.", f.MaxLength)
		}
	case tables.Journal:
		if utf8.RuneCountInString(s) > maxEntry {
			return "", fmt.Sprintf("Enter at most %d characters.", maxEntry)
		}
	case tables.Number:
		whole, _, _ := strings.Cut(strings.TrimLeft(s, "-0"), ".")
		if !plainNumber.MatchString(s) {
			return "", "Enter a number."
		}
		if len(whole) > 18-f.Decimals {
			return "", fmt.Sprintf("Enter a number with at most %d digits before the point.", 18-f.Decimals)
		}
	case tables.Date:
		t, ok := parseDateTime(s)
		if !ok {
			return "", "Enter a date such as 2026-12-31."
		}
		return t.Format(time.DateOnly), ""
	case tables.DateTime:
		t, ok := parseDateTime(s)
		if !ok {
			return "", "Enter a time in UTC such as 2026-12-31 13:45:00."
		}
		return t.Format(time.RFC3339), ""
	case tables.YesNo:
		yes, ok := parseYesNo(s)
		if !ok {
			return "", "Enter true or false."
		}
		return strconv.FormatBool(yes), ""
	case tables.Choice:
		if !f.Possible(s) {
			return "", "This isn't one of the choices."
		}
	case tables.Reference:
		if _, ok := recordID(s); !ok {
			return "", "Enter the sys_id of a record, which has 32 digits."
		}
	}
	return s, ""
}
