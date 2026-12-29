package imports

import (
	"fmt"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, c := range []struct{ format, content, want string }{
		{"csv", "a,b\n1\n\"x\ny\",2\n", `[a b] [[1] [x\ny 2]]`},
		{"csv", "\"a; b; c\",d\n1,2", `[a; b; c d] [[1 2]]`},
		{"csv", "a\tb\n1\t2", `[a b] [[1 2]]`},
		{"csv", "a,\n1,2", `[a Column 2] [[1 2]]`},
		{"json", `[{"b":1000000,"a":{"value":"x","link":"y"}},{"c":true,"a":null}]`, `[a b c] [[x 1000000 ] [  true]]`},
	} {
		f, err := parse(c.format, c.content)
		if got := strings.ReplaceAll(fmt.Sprint(f.columns, " ", f.rows), "\n", `\n`); err != nil || got != c.want {
			t.Errorf("%q: got %s, %v", c.content, got, err)
		}
	}
	// Refused before every row gets every column.
	var sparse strings.Builder
	for i := range 50_000 {
		fmt.Fprintf(&sparse, `,{"c%d":1}`, i)
	}
	if _, err := parse("json", "["+sparse.String()[1:]+"]"); err != errColumns {
		t.Errorf("got %v", err)
	}
	if _, err := parse("csv", strings.Repeat("a,", 100_000)+"\n1"); err != errColumns {
		t.Errorf("got %v", err)
	}
}
