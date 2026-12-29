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
	if tooWide(content, r.Comma) {
		return f, errColumns
	}
	cells := 0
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
			if cells += len(row); cells > maxCells {
				return f, errCells
			}
			continue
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
	for _, c := range strings.TrimLeft(content, "\r\n") {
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

// tooWide says whether a line has more columns than a file can have. It finds
// that out without taking the line apart, which takes far more memory.
func tooWide(content string, comma rune) bool {
	columns, quoted := 1, false
	for _, c := range content {
		switch {
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '\n':
			columns = 1
		case c == comma:
			if columns++; columns > maxColumns {
				return true
			}
		}
	}
	return false
}

var errJSON = errors.New("The file isn't a JSON list of records.")

// parseJSON reads a list of records, also as the Table API answers with it.
func parseJSON(content string) (file, error) {
	var f file
	data := []byte(content)
	if strings.HasPrefix(strings.TrimSpace(content), "{") {
		var wrapped map[string]json.RawMessage
		if err := json.Unmarshal(data, &wrapped); err != nil {
			return f, errJSON
		}
		if data = wrapped["result"]; data == nil {
			data = wrapped["records"]
		}
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if start, err := d.Token(); err != nil || start != json.Delim('[') {
		return f, errJSON
	}
	at, cells := map[string]int{}, 0
	for d.More() {
		if len(f.rows) == maxRows {
			return f, errRows
		}
		row, err := f.record(d, at)
		if err != nil {
			return f, err
		}
		if cells += len(row); cells > maxCells {
			return f, errCells
		}
		f.rows = append(f.rows, row)
	}
	if _, err := d.Token(); err != nil {
		return f, errJSON
	}
	if _, err := d.Token(); err != io.EOF {
		return f, errJSON
	}
	return f, nil
}

// record reads the next object. at has the places of the columns so far.
func (f *file) record(d *json.Decoder, at map[string]int) ([]string, error) {
	n := len(f.rows) + 1
	start, err := d.Token()
	if err != nil {
		return nil, errJSON
	}
	if start == nil {
		return nil, fmt.Errorf("Record %d is empty.", n)
	}
	if start != json.Delim('{') {
		return nil, errJSON
	}
	row, seen := make([]string, len(f.columns)), map[string]bool{}
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		if err != nil || !ok {
			return nil, errJSON
		}
		if seen[name] {
			return nil, fmt.Errorf("Record %d has %q twice.", n, name)
		}
		seen[name] = true
		var value any
		if err := d.Decode(&value); err != nil {
			return nil, errJSON
		}
		column, ok := at[name]
		if !ok {
			if len(f.columns) == maxColumns {
				return nil, errColumns
			}
			column = len(f.columns)
			at[name], f.columns, row = column, append(f.columns, name), append(row, "")
		}
		// A reference is an object with a value.
		if object, ok := value.(map[string]any); ok {
			if value, ok = object["value"]; !ok {
				return nil, fmt.Errorf("Record %d has an object without a value in %q.", n, name)
			}
		}
		switch v := value.(type) {
		case nil:
		case string:
			row[column] = v
		case json.Number, bool:
			row[column] = fmt.Sprint(v)
		default:
			return nil, fmt.Errorf("Record %d has a list or an object in %q.", n, name)
		}
	}
	if _, err := d.Token(); err != nil {
		return nil, errJSON
	}
	return row, nil
}
