package imports

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

// file is an exported file: its columns, and its rows in the same order. A row
// can be shorter.
type file struct {
	columns []string
	rows    [][]string
}

const (
	maxRows    = 50_000
	maxColumns = 300
	maxCells   = 2_000_000
)

var (
	errColumns = fmt.Errorf("Import at most %d columns at once.", maxColumns)
	errRows    = fmt.Errorf("Import at most %d rows at once.", maxRows)
	errCells   = errors.New("The file has too many rows and columns. Split it.")
)

// value is one trimmed value of a row.
func value(row []string, column int) string {
	if column >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[column])
}

// parse reads a file. Its errors are for people.
func parse(format, content string) (file, error) {
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return file{}, errors.New("The file isn't text in UTF-8.")
	}
	content = strings.TrimPrefix(content, "\ufeff")
	var f file
	var err error
	switch format {
	case "csv":
		f, err = parseCSV(content)
	case "json":
		f, err = parseJSON(content)
	default:
		return file{}, errors.New("Choose csv or json.")
	}
	if err == nil && len(f.rows) == 0 {
		err = errors.New("The file has no rows.")
	}
	return f, err
}

func parseCSV(content string) (file, error) {
	r := csv.NewReader(strings.NewReader(content))
	r.FieldsPerRecord = -1
	// Spreadsheets in some languages write semicolons.
	r.Comma = separator(content)
	var f file
	for {
		row, err := r.Read()
		if err == io.EOF {
			return f, nil
		}
		if err != nil {
			return f, fmt.Errorf("The file can't be read as CSV: %w.", err)
		}
		if f.columns != nil {
			if len(row) > len(f.columns) {
				line, _ := r.FieldPos(0)
				return f, fmt.Errorf("Line %d has more values than there are columns.", line)
			}
			f.rows = append(f.rows, row)
			if len(f.rows) > maxRows {
				return f, errRows
			}
			continue
		}
		if len(row) > maxColumns {
			return f, errColumns
		}
		for i, name := range row {
			if name = strings.TrimSpace(name); name == "" {
				name = fmt.Sprintf("Column %d", i+1)
			}
			if slices.Contains(f.columns, name) {
				return f, fmt.Errorf("Two columns are called %q.", name)
			}
			f.columns = append(f.columns, name)
		}
	}
}

// separator is what stands most often between the names of the columns.
func separator(content string) rune {
	counts, quoted := map[rune]int{}, false
	for _, c := range content {
		if c == '"' {
			quoted = !quoted
		} else if !quoted && c == '\n' {
			break
		} else if !quoted {
			counts[c]++
		}
	}
	best := ','
	for _, c := range []rune{';', '\t'} {
		if counts[c] > counts[best] {
			best = c
		}
	}
	return best
}

// parseJSON reads a list of records, also as the Table API answers with it.
func parseJSON(content string) (file, error) {
	var f file
	wrong := errors.New("The file isn't a JSON list of records.")
	decode := func(data []byte, into any) error {
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		if err := d.Decode(into); err != nil {
			return wrong
		}
		if _, err := d.Token(); err != io.EOF {
			return wrong
		}
		return nil
	}
	data := []byte(content)
	if strings.HasPrefix(strings.TrimSpace(content), "{") {
		var wrapped map[string]json.RawMessage
		if err := decode(data, &wrapped); err != nil {
			return f, err
		}
		if data = wrapped["result"]; data == nil {
			data = wrapped["records"]
		}
	}
	var records []map[string]any
	if err := decode(data, &records); err != nil {
		return f, err
	}
	if len(records) > maxRows {
		return f, errRows
	}
	at := map[string]int{}
	for i, record := range records {
		if record == nil {
			return f, fmt.Errorf("Record %d is empty.", i+1)
		}
		for name := range record {
			if _, ok := at[name]; !ok {
				at[name] = 0
				f.columns = append(f.columns, name)
			}
		}
		if len(f.columns) > maxColumns {
			return f, errColumns
		}
	}
	if len(records)*len(f.columns) > maxCells {
		return f, errCells
	}
	slices.Sort(f.columns)
	for i, name := range f.columns {
		at[name] = i
	}
	for i, record := range records {
		row := make([]string, len(f.columns))
		for name, value := range record {
			// A reference is an object with a value.
			if object, ok := value.(map[string]any); ok {
				if value, ok = object["value"]; !ok {
					return f, fmt.Errorf("Record %d has an object without a value in %q.", i+1, name)
				}
			}
			switch v := value.(type) {
			case nil:
			case string:
				row[at[name]] = v
			case json.Number, bool:
				row[at[name]] = fmt.Sprint(v)
			default:
				return f, fmt.Errorf("Record %d has a list or an object in %q.", i+1, name)
			}
		}
		f.rows = append(f.rows, row)
	}
	return f, nil
}
