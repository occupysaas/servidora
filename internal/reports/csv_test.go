package reports

import (
	"strings"
	"testing"

	"github.com/occupysaas/servidora/internal/records"
)

func TestExportCSVCountAndFormulaInjection(t *testing.T) {
	t.Parallel()
	res := &records.ReportResult{
		Table:        "incident",
		TableLabel:   "Incident",
		Aggregate:    "count",
		GroupBy:      "short_description",
		GroupByLabel: "Short description",
		Bucket:       "value",
		TotalRecords: 4,
		SummaryValue: "4",
		Rows: []records.ReportRow{
			{Key: "=cmd|' /C calc'!A0", Label: "=cmd|' /C calc'!A0", Count: 1, Value: "1", Share: 25},
			{Key: "+SUM(A1:A2)", Label: "+SUM(A1:A2)", Count: 1, Value: "1", Share: 25},
			{Key: "@evil", Label: "@evil", Count: 1, Value: "1", Share: 25},
			{Key: "", Label: "", Count: 1, Value: "1", Share: 25},
		},
	}
	data, err := ExportCSV(res)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{
		"Short description,Count,Share (%)\n",
		"'=cmd|' /C calc'!A0,1,25\n",
		"'+SUM(A1:A2),1,25\n",
		"'@evil,1,25\n",
		"(Empty),1,25\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("CSV missing %q\ngot:\n%s", want, got)
		}
	}
}

func TestExportCSVPercentAndAge(t *testing.T) {
	t.Parallel()
	summary, err := ExportCSV(&records.ReportResult{
		Table:        "task_sla",
		TableLabel:   "Service level target",
		Aggregate:    "percent",
		TotalRecords: 10,
		TotalMatched: 9,
		SummaryValue: "90",
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "Table,Matched,Records,Percent\nService level target,9,10,90\n"; string(summary) != want {
		t.Errorf("summary CSV = %q, want %q", string(summary), want)
	}

	ageCSV, err := ExportCSV(&records.ReportResult{
		Table:        "task",
		TableLabel:   "Task",
		Aggregate:    "count",
		GroupBy:      "opened_at",
		GroupByLabel: "Opened",
		Bucket:       "age",
		TotalRecords: 3,
		Rows: []records.ReportRow{
			{Key: "lt_24h", Label: "lt_24h", Count: 2, Value: "2", Share: 66.7},
			{Key: "gt_30d", Label: "gt_30d", Count: 1, Value: "1", Share: 33.3},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "Opened,Count,Share (%)\n< 24 hours,2,66.7\n> 30 days,1,33.3\n"; string(ageCSV) != want {
		t.Errorf("age CSV = %q, want %q", string(ageCSV), want)
	}
}

func TestSafeFilename(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"Open Work by Priority": "open-work-by-priority.csv",
		"../../../etc/passwd":   "etc-passwd.csv",
		"   ":                   "report.csv",
		"Targets Met (%) 2026":  "targets-met-2026.csv",
	} {
		if got := SafeFilename(in); got != want {
			t.Errorf("SafeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}
