package compat

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseAttachmentQuery(t *testing.T) {
	t.Parallel()

	q, err := parseAttachmentQuery("table_name=incident^file_nameSTARTSWITHlog^ORcontent_type=text/plain^ORDERBYDESCsize_bytes")
	if err != nil {
		t.Fatalf("parseAttachmentQuery: %v", err)
	}
	if len(q.groups) != 1 || len(q.groups[0]) != 2 {
		t.Fatalf("unexpected groups: %+v", q.groups)
	}
	if len(q.groups[0][1]) != 2 {
		t.Fatalf("expected OR pair, got %+v", q.groups[0][1])
	}
	if len(q.order) != 1 || q.order[0].field != "size_bytes" || !q.order[0].desc {
		t.Fatalf("unexpected order: %+v", q.order)
	}

	whereSQL, orderSQL, args, err := buildAttachmentFilter(q, nil)
	if err != nil {
		t.Fatalf("buildAttachmentFilter: %v", err)
	}
	if !strings.Contains(whereSQL, "tbl.name = $1::text") || !strings.Contains(whereSQL, "starts_with(att.file_name, $2::text)") {
		t.Fatalf("unexpected whereSQL: %s", whereSQL)
	}
	if len(args) != 3 {
		t.Fatalf("got %d args, want 3", len(args))
	}
	if !strings.Contains(orderSQL, "att.size_bytes DESC NULLS LAST") {
		t.Fatalf("unexpected orderSQL: %s", orderSQL)
	}

	// Unsupported script/RLQUERY terms must be rejected cleanly.
	for _, bad := range []string{"RLQUERYtask.parent,>=1", "javascript:gs.getUserID()", "table_nameBOGUSval"} {
		if _, err := parseAttachmentQuery(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestParseHaving(t *testing.T) {
	t.Parallel()

	clauses, err := parseHaving("count^priority^>^2, avg^cost^>=^10.5")
	if err != nil {
		t.Fatalf("parseHaving: %v", err)
	}
	if len(clauses) != 2 {
		t.Fatalf("len = %d, want 2", len(clauses))
	}
	if clauses[0].Aggregate != "count" || clauses[0].Field != "priority" || clauses[0].Operator != ">" || clauses[0].Value != "2" {
		t.Fatalf("unexpected clause[0]: %+v", clauses[0])
	}
	if clauses[1].Aggregate != "avg" || clauses[1].Field != "cost" || clauses[1].Operator != ">=" || clauses[1].Value != "10.5" {
		t.Fatalf("unexpected clause[1]: %+v", clauses[1])
	}

	if _, err := parseHaving("count^priority^>"); err == nil {
		t.Error("expected error for malformed having clause")
	}
}

func TestParseOrderQuantityAndVariables(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		in   any
		want int
		fail bool
	}{
		{nil, 1, false},
		{"", 1, false},
		{"3", 3, false},
		{json.Number("5"), 5, false},
		{float64(2), 2, false},
		{"0", 0, true},
		{"51", 0, true},
		{"abc", 0, true},
		{float64(1.5), 0, true},
	} {
		got, err := parseOrderQuantity(tc.in)
		if tc.fail && err == nil {
			t.Errorf("parseOrderQuantity(%v): expected error", tc.in)
		}
		if !tc.fail && (err != nil || got != tc.want) {
			t.Errorf("parseOrderQuantity(%v) = (%d, %v), want (%d, nil)", tc.in, got, err, tc.want)
		}
	}

	vars, err := coerceVariables(map[string]any{
		"text":   "hello",
		"count":  json.Number("42"),
		"urgent": true,
		"empty":  nil,
	})
	if err != nil {
		t.Fatalf("coerceVariables: %v", err)
	}
	if vars["text"] != "hello" || vars["count"] != "42" || vars["urgent"] != "true" || vars["empty"] != "" {
		t.Fatalf("unexpected vars: %+v", vars)
	}
	if _, err := coerceVariables(map[string]any{"bad": []any{1, 2}}); err == nil {
		t.Error("expected error for non-scalar variable")
	}
}
