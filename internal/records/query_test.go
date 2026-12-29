package records

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/occupysaas/servidora/internal/tables"
)

func TestParse(t *testing.T) {
	t.Parallel()
	for encoded, want := range map[string]string{
		"":                               "[[]] []",
		"a=1":                            "[[[{a = 1 false}]]] []",
		"a=1^b!=2":                       "[[[{a = 1 false}] [{b != 2 false}]]] []",
		"a=1^ORb=2^c=3":                  "[[[{a = 1 false} {b = 2 false}] [{c = 3 false}]]] []",
		"a=1^NQb=2^ORc=3":                "[[[{a = 1 false}]] [[{b = 2 false} {c = 3 false}]]] []",
		"a=1^ORDERBYb^ORDERBYDESCc.d":    "[[[{a = 1 false}]]] [{b false} {c.d true}]",
		"^^a=1^":                         "[[[{a = 1 false}]]] []",
		"ORa=1":                          "[[[{a = 1 false}]]] []",
		"aNOT INx,y":                     "[[[{a NOT IN x,y false}]]] []",
		"aISNOTEMPTY^bISEMPTY":           "[[[{a ISNOTEMPTY  false}] [{b ISEMPTY  false}]]] []",
		"a>=1^b<=2^c<3":                  "[[[{a >= 1 false}] [{b <= 2 false}] [{c < 3 false}]]] []",
		"aNSAMEASb^cSAMEASd":             "[[[{a NSAMEAS b false}] [{c SAMEAS d false}]]] []",
		"a.b_c=x=y":                      "[[[{a.b_c = x=y false}]]] []",
		"aONToday@b@c^dIN_HIERARCHYx":    "[[[{a ON Today@b@c false}] [{d IN_HIERARCHY x false}]]] []",
		"aRELATIVEGT@hour@ago@1^Upper=1": "[[[{a   false}]]] []",
	} {
		q, err := parse(encoded)
		if got := fmt.Sprint(q.groups, q.order); err != nil || got != want {
			t.Errorf("%q = %s, %v, want %s", encoded, got, err, want)
		}
	}
	for _, encoded := range []string{"a=1^RLQUERYb.c,>=1^ENDRLQUERY", "javascript:'a=1'", strings.Repeat("a=1^", maxConditions+1), strings.Repeat("ORDERBYa^", maxOrder+1)} {
		if _, err := parse(encoded); err == nil {
			t.Errorf("%.40q is fine", encoded)
		}
	}
}

func TestScriptTime(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 3, 1, 14, 5, 6, 0, time.UTC)
	for script, want := range map[string]string{
		"javascript:gs.daysAgoStart(0)":     "2026-03-01 00:00:00",
		"javascript:gs.daysAgoEnd(1)":       "2026-02-28 23:59:59",
		"javascript:gs.beginningOfToday()":  "2026-03-01 00:00:00",
		"javascript:gs.endOfToday()":        "2026-03-01 23:59:59",
		"javascript:gs.getUserID()":         "",
		"javascript:gs.daysAgoStart(0);x()": "",
	} {
		got, ok := scriptTime(script, now)
		if ok != (want != "") || ok && got.Format(dateTimeLayout) != want {
			t.Errorf("%s = %s, %v", script, got, ok)
		}
	}
}

func TestText(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		`null`: "", `"a"`: "a", `true`: "true", `1.50`: "1.50", `12345678901234567890`: "12345678901234567890", `1e3`: "1000", `9007199254740993e0`: "9007199254740993", `-12.5E-1`: "-1.25", `1e-40`: "0", `1e999999999`: "refused",
		`{"value":"v","display_value":"d"}`: "v", `{"link":"x","value":2}`: "2", `[]`: "refused", `{}`: "refused", `{"value":{"value":1}}`: "refused",
	} {
		decoder := json.NewDecoder(strings.NewReader(in))
		decoder.UseNumber()
		var v any
		if err := decoder.Decode(&v); err != nil {
			t.Fatal(err)
		}
		got, ok := text(v, false)
		if !ok {
			got = "refused"
		}
		if got != want {
			t.Errorf("%s = %q, want %q", in, got, want)
		}
	}
	if got, _ := text(map[string]any{"value": "v", "display_value": "d"}, true); got != "d" {
		t.Errorf("the shown value is %q", got)
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()
	price := &tables.Field{Type: tables.Number, Decimals: 2}
	for _, tc := range []struct {
		field *tables.Field
		in    string
		want  string // empty if refused
	}{
		{price, "1.5", "1.5"}, {price, "-0001", "-0001"}, {price, "1234567890123456", "1234567890123456"},
		{price, "12345678901234567", ""}, {price, "1,5", ""}, {price, "NaN", ""}, {price, "-", ""}, {price, ".", ""},
		{&tables.Field{Type: tables.Text, MaxLength: 2}, "éé", "éé"}, {&tables.Field{Type: tables.Text, MaxLength: 2}, "abc", ""},
		{&tables.Field{Type: tables.Date}, "2026-02-28", "2026-02-28"}, {&tables.Field{Type: tables.Date}, "2026-02-30", ""},
		{&tables.Field{Type: tables.DateTime}, "2026-02-28 10:00:01", "2026-02-28T10:00:01Z"},
		{&tables.Field{Type: tables.DateTime}, "2026-02-28T10:00:01+02:00", "2026-02-28T08:00:01Z"},
		{&tables.Field{Type: tables.DateTime}, "0000-01-01", ""}, {&tables.Field{Type: tables.DateTime}, "soon", ""},
		{&tables.Field{Type: tables.YesNo}, "1", "true"}, {&tables.Field{Type: tables.YesNo}, "yes", ""},
		{&tables.Field{Type: tables.Reference}, strings.Repeat("a", 32), strings.Repeat("a", 32)}, {&tables.Field{Type: tables.Reference}, "x", ""},
	} {
		got, wrong := check(tc.field, tc.in)
		if got != tc.want || (wrong == "") != (tc.want != "") {
			t.Errorf("%s %q = %q, %q, want %q", tc.field.Type, tc.in, got, wrong, tc.want)
		}
	}
}
