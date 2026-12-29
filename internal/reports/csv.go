package reports

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"

	"github.com/occupysaas/servidora/internal/records"
)

var ageLabels = map[string]string{
	"lt_24h": "< 24 hours",
	"1_3d":   "1-3 days",
	"3_7d":   "3-7 days",
	"7_30d":  "7-30 days",
	"gt_30d": "> 30 days",
	"future": "Upcoming",
	"empty":  "(Empty)",
}

// ExportCSV encodes an AggregateResult as RFC 4180 CSV with spreadsheet
// formula-injection neutralization on text cells.
func ExportCSV(res *records.AggregateResult) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	if res.GroupBy == "" {
		header := []string{"Table", "Records", "Value"}
		row := []string{
			safeCSVCell(res.TableLabel),
			strconv.FormatInt(res.TotalRecords, 10),
			formatFloat(res.SummaryValue),
		}
		if res.Aggregate == "percent" {
			header = []string{"Table", "Matched", "Records", "Percent"}
			row = []string{
				safeCSVCell(res.TableLabel),
				strconv.FormatInt(res.TotalMatched, 10),
				strconv.FormatInt(res.TotalRecords, 10),
				formatFloat(res.SummaryValue),
			}
		}
		if err := w.Write(header); err != nil {
			return nil, err
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
		w.Flush()
		return buf.Bytes(), w.Error()
	}

	groupHeader := res.GroupByLabel
	if groupHeader == "" {
		groupHeader = res.GroupBy
	}
	var header []string
	switch res.Aggregate {
	case "percent":
		header = []string{safeCSVCell(groupHeader), "Matched", "Records", "Percent", "Share (%)"}
	case "count":
		header = []string{safeCSVCell(groupHeader), "Count", "Share (%)"}
	default:
		metricHeader := res.MetricLabel
		if metricHeader == "" {
			metricHeader = res.Aggregate
		}
		header = []string{safeCSVCell(groupHeader), "Records", safeCSVCell(fmt.Sprintf("%s (%s)", metricHeader, res.Aggregate)), "Share (%)"}
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	for _, r := range res.Rows {
		label := displayBucketLabel(res.Bucket, r.Key, r.Label)
		var line []string
		switch res.Aggregate {
		case "percent":
			line = []string{
				safeCSVCell(label),
				strconv.FormatInt(r.Matched, 10),
				strconv.FormatInt(r.Count, 10),
				formatFloat(r.Value),
				formatFloat(r.Share),
			}
		case "count":
			line = []string{
				safeCSVCell(label),
				strconv.FormatInt(r.Count, 10),
				formatFloat(r.Share),
			}
		default:
			line = []string{
				safeCSVCell(label),
				strconv.FormatInt(r.Count, 10),
				formatFloat(r.Value),
				formatFloat(r.Share),
			}
		}
		if err := w.Write(line); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

func displayBucketLabel(bucket, key, label string) string {
	if bucket == "age" {
		if text, ok := ageLabels[key]; ok {
			return text
		}
	}
	if label == "" {
		return "(Empty)"
	}
	return label
}

// safeCSVCell neutralizes spreadsheet formula injection (OWASP CSV Injection)
// when a text cell begins with '=', '+', '-', '@', tab, or CR.
func safeCSVCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// SafeFilename turns a report title into an ASCII download filename ending in .csv.
func SafeFilename(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	prevDash := false
	for _, r := range name {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case !prevDash && b.Len() > 0:
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 60 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "report"
	}
	return slug + ".csv"
}
