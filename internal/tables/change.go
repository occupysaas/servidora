package tables

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
)

// Limits. docs/superpowers/specs/2026-12-28-t1-tables-fields-design.md says why.
const (
	maxTables  = 1000
	maxFields  = 400
	maxChain   = 800 // fields of a table and those that it extends
	maxDepth   = 5   // tables above another
	maxChoices = 1000
	// For all tables together, because every server keeps them in memory.
	allFields   = 20_000
	allChoices  = 100_000
	maxName     = 80
	maxLabel    = 100
	maxValue    = 100
	maxText     = 100_000
	defaultText = 255
	digits      = 18
	maxDecimals = 9
)

var (
	validName   = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	validPrefix = regexp.MustCompile(`^[A-Z]{1,10}$`)
)

// Create adds a table with its first fields, and returns it. Like the other
// changes, it goes into the administration log with who made it.
func (s *Service) Create(ctx context.Context, by string, t Table) (*Table, error) {
	t.Label = strings.TrimSpace(t.Label)
	wrong := map[string]string{}
	checkName(wrong, t.Name)
	checkLabel(wrong, t.Label)
	if t.Prefix != "" && !validPrefix.MatchString(t.Prefix) {
		wrong["numberPrefix"] = "Use 1 to 10 capital letters A to Z."
	}
	if len(wrong) > 0 {
		return nil, httpapi.Invalid(wrong)
	}
	return s.change(ctx, t.Name, func(tx *edit, c *Catalog) error {
		if c.Table(t.Name) != nil {
			return httpapi.Invalid(map[string]string{"name": "Another table has this name."})
		}
		if len(c.Tables) >= maxTables {
			return httpapi.Fail(http.StatusConflict, fmt.Sprintf("There can't be more than %d tables.", maxTables))
		}
		made := &Table{Name: t.Name, Label: t.Label, Prefix: t.Prefix, parent: c.Table(t.Extends)}
		var parent *int
		if t.Extends != "" {
			if made.parent == nil {
				return httpapi.Invalid(map[string]string{"extends": "There is no table with this name."})
			}
			if made.parent.Chain()[0].storage == "public.users" {
				// Whoever signs in would have to be one of several kinds of people.
				return httpapi.Invalid(map[string]string{"extends": "People can't have other kinds yet."})
			}
			if len(made.Chain()) > maxDepth+1 {
				return httpapi.Invalid(map[string]string{"extends": fmt.Sprintf("There can't be more than %d tables above another.", maxDepth)})
			}
			parent = &made.parent.ID
		}
		if err := tx.QueryRow(ctx, "INSERT INTO tables (name, label, parent, prefix) VALUES ($1, $2, $3, nullif($4, '')) RETURNING id", t.Name, t.Label, parent, t.Prefix).Scan(&made.ID); err != nil {
			return err
		}
		if parent != nil {
			// What every record has is in the topmost table.
			if err := tx.alter(ctx, "CREATE TABLE "+made.SQL()+" (id uuid PRIMARY KEY REFERENCES "+made.parent.SQL()+" ON DELETE CASCADE)"); err != nil {
				return err
			}
		} else if _, err := tx.Exec(ctx, `CREATE TABLE `+made.SQL()+` (
			id uuid PRIMARY KEY DEFAULT uuidv7(),
			class integer NOT NULL REFERENCES tables,
			version integer NOT NULL DEFAULT 0,
			created_at timestamptz NOT NULL DEFAULT now(),
			created_by text NOT NULL,
			updated_at timestamptz NOT NULL DEFAULT now(),
			updated_by text NOT NULL)`); err != nil {
			return err
		}
		c.byName[made.Name] = made // so that a field can point to its own table
		for i, f := range t.Fields {
			if err := addField(ctx, tx, c, made, f); err != nil {
				return within(err, fmt.Sprintf("fields.%d.", i))
			}
		}
		names := []string{}
		for _, f := range made.Fields {
			names = append(names, f.Name)
		}
		if err := history.Log(ctx, tx, by, history.TableCreated, t.Name, "", map[string]any{"label": t.Label, "extends": t.Extends, "fields": names}); err != nil {
			return err
		}
		if t.Prefix == "" {
			return nil
		}
		if f := made.Field("number"); f == nil || f.Type != Text || f.MaxLength < 30 {
			return httpapi.Invalid(map[string]string{"numberPrefix": "This needs a text field called number with a length of 30 or more."})
		}
		_, err := tx.Exec(ctx, "CREATE SEQUENCE "+made.Sequence())
		return err
	})
}

// TableChange is what can change about a table. Nil leaves a part as it is.
type TableChange struct {
	Label  *string `json:"label"`
	Hidden *bool   `json:"hidden"`
}

// ChangeTable changes a table itself. Its name stays, because programs rely on it.
func (s *Service) ChangeTable(ctx context.Context, by, table string, change TableChange) (*Table, error) {
	return s.change(ctx, table, func(tx *edit, c *Catalog) error {
		t := c.Table(table)
		if t == nil {
			return errNoTable
		}
		label, hidden := t.Label, t.Hidden
		if change.Label != nil {
			label = strings.TrimSpace(*change.Label)
			wrong := map[string]string{}
			if checkLabel(wrong, label); len(wrong) > 0 {
				return httpapi.Invalid(wrong)
			}
		}
		if change.Hidden != nil {
			hidden = *change.Hidden
		}
		old, now := map[string]any{}, map[string]any{}
		if label != t.Label {
			old["label"], now["label"] = t.Label, label
		}
		if hidden != t.Hidden {
			old["hidden"], now["hidden"] = t.Hidden, hidden
		}
		if len(now) == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, "UPDATE tables SET label = $2, hidden = $3 WHERE id = $1", t.ID, label, hidden); err != nil {
			return err
		}
		return history.Log(ctx, tx, by, history.TableChanged, table, "", map[string]any{"old": old, "new": now})
	})
}

// AddField adds a field to a table that may have records already.
func (s *Service) AddField(ctx context.Context, by, table string, f Field) (*Table, error) {
	return s.change(ctx, table, func(tx *edit, c *Catalog) error {
		t := c.Table(table)
		if t == nil {
			return errNoTable
		}
		if err := addField(ctx, tx, c, t, f); err != nil {
			return err
		}
		return history.Log(ctx, tx, by, history.FieldAdded, table, "", map[string]any{"field": f.Name, "new": t.Fields[len(t.Fields)-1]})
	})
}

// FieldChange is what can change about a field. Nil leaves a part as it is.
type FieldChange struct {
	Label     *string   `json:"label"`
	Mandatory *bool     `json:"mandatory"`
	Hidden    *bool     `json:"hidden"`
	MaxLength *int      `json:"maxLength"`
	Choices   *[]Option `json:"choices"`
}

// ChangeField changes a field. Its name and type stay, because programs and
// records rely on them.
func (s *Service) ChangeField(ctx context.Context, by, table, field string, change FieldChange) (*Table, error) {
	return s.change(ctx, table, func(tx *edit, c *Catalog) error {
		t := c.Table(table)
		if t == nil {
			return errNoTable
		}
		old := t.Field(field)
		if old == nil {
			return errNoField
		}
		if old.owner != t {
			return httpapi.Fail(http.StatusConflict, fmt.Sprintf("The field belongs to the table %q. Change it there.", old.owner.Name))
		}
		f, wrong := *old, map[string]string{}
		if change.Label != nil {
			f.Label = strings.TrimSpace(*change.Label)
			checkLabel(wrong, f.Label)
		}
		if change.Mandatory != nil {
			f.Mandatory = *change.Mandatory
			checkMandatory(wrong, f)
		}
		if change.Hidden != nil {
			f.Hidden = *change.Hidden
		}
		if f.Hidden && f.Mandatory {
			wrong["hidden"] = "A field that needs a value can't be hidden."
		}
		if change.MaxLength != nil {
			f.MaxLength = *change.MaxLength
			switch {
			case f.Type != Text:
				wrong["maxLength"] = "Only text has a length."
			case f.MaxLength == old.MaxLength:
			case t.storage == "public.users" && old.storage != "":
				wrong["maxLength"] = "This length can't change."
			case f.MaxLength < old.MaxLength:
				// Records may already have longer values.
				wrong["maxLength"] = fmt.Sprintf("The length can only grow. It is %d now.", old.MaxLength)
			case f.MaxLength > maxText:
				wrong["maxLength"] = badLength
			}
		}
		if change.Choices != nil {
			f.Choices = *change.Choices
			if f.Type != Choice {
				wrong["choices"] = "Only a choice field has choices."
			} else {
				f.Choices = checkChoices(wrong, f.Choices)
				for _, o := range old.Choices {
					if !has(f.Choices, o.Value) {
						// Records may have it. An inactive one can't be chosen any more.
						wrong["choices"] = fmt.Sprintf("%q can't be taken away. Make it inactive instead.", o.Value)
					}
				}
			}
		}
		checkChoosable(wrong, f)
		if len(wrong) > 0 {
			return httpapi.Invalid(wrong)
		}
		if _, err := tx.Exec(ctx, "UPDATE fields SET label = $2, mandatory = $3, max_length = nullif($4, 0), hidden = $5 WHERE id = $1", f.ID, f.Label, f.Mandatory, f.MaxLength, f.Hidden); err != nil {
			return err
		}
		if f.MaxLength > old.MaxLength {
			// Longer needs no look at the records.
			if err := tx.alter(ctx, fmt.Sprintf("ALTER TABLE %s ALTER %s TYPE varchar(%d)", t.SQL(), f.Column(), f.MaxLength)); err != nil {
				return err
			}
		}
		if change.Choices != nil {
			if err := saveChoices(ctx, tx, c, old, f); err != nil {
				return err
			}
		}
		if reflect.DeepEqual(*old, f) {
			return nil
		}
		return history.Log(ctx, tx, by, history.FieldChanged, table, "", map[string]any{"field": f.Name, "old": *old, "new": f})
	})
}

var (
	errNoTable = httpapi.Fail(http.StatusNotFound, "There is no table with this name.")
	errNoField = httpapi.Fail(http.StatusNotFound, "The table has no field with this name.")
	errBusy    = httpapi.Fail(http.StatusConflict, "The table is busy. Try again in a moment.")
	badLength  = fmt.Sprintf("Enter a whole number from 1 to %d.", maxText)
)

// change runs one change to the catalog and returns the table called name as it
// is afterwards. Changes run one after another.
func (s *Service) change(ctx context.Context, name string, do func(*edit, *Catalog) error) (*Table, error) {
	err := s.alone(ctx, func(conn *pgxpool.Conn) error {
		if err := changeOnce(ctx, conn, do); err != nil {
			return err
		}
		// The change is saved. A missing index only makes things slower, and the
		// server tries again later.
		if err := addIndexes(ctx, conn); err != nil {
			slog.Error("add indexes", "error", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	c, err := s.Load(ctx)
	if err != nil {
		return nil, err
	}
	return c.Table(name), nil
}

// patience is how long one try waits for busy tables, all of them together.
// Meanwhile it may hold up people who save records in the ones it got already.
const patience = time.Second

// edit is the transaction of one try.
type edit struct {
	pgx.Tx
	end time.Time
}

// alter runs statements that each may wait for a busy table.
func (e *edit) alter(ctx context.Context, statements ...string) error {
	for _, sql := range statements {
		left := max(time.Until(e.end).Milliseconds(), 1)
		if _, err := e.Exec(ctx, fmt.Sprintf("SET LOCAL lock_timeout = %d", left)); err != nil {
			return err
		}
		if _, err := e.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}

// changeOnce gives up on a busy table after a second and tries again, so that
// nobody's save waits longer than that.
func changeOnce(ctx context.Context, conn *pgxpool.Conn, do func(*edit, *Catalog) error) error {
	for try := 1; ; try++ {
		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			c, err := read(ctx, tx)
			if err != nil {
				return err
			}
			if err := do(&edit{Tx: tx, end: time.Now().Add(patience)}, c); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "UPDATE tables_revision SET revision = revision + 1")
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "55P03" && pg.Code != "40P01" {
			return err
		}
		if try == 5 {
			return errBusy
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func addField(ctx context.Context, tx *edit, c *Catalog, t *Table, f Field) error {
	f.Label = strings.TrimSpace(f.Label)
	f.Default, f.Hidden, f.owner = "", false, t
	column, err := checkField(c, t, &f)
	if err != nil {
		return err
	}
	if len(t.Fields) >= maxFields {
		return httpapi.Fail(http.StatusConflict, fmt.Sprintf("A table can't have more than %d fields.", maxFields))
	}
	fields := 0
	for _, other := range c.byName {
		fields += len(other.Fields)
		if slices.Contains(other.Chain(), t) && len(other.All()) >= maxChain {
			return httpapi.Fail(http.StatusConflict, fmt.Sprintf("The table %q can't have more than %d fields together with those that it extends.", other.Name, maxChain))
		}
	}
	if fields >= allFields {
		return httpapi.Fail(http.StatusConflict, fmt.Sprintf("All tables together can't have more than %d fields.", allFields))
	}
	var length, decimals, target *int
	switch f.Type {
	case Text:
		length = &f.MaxLength
	case Number:
		decimals = &f.Decimals
	case Reference:
		target = &c.Table(f.Table).ID
	}
	err = tx.QueryRow(ctx, `INSERT INTO fields (table_id, name, label, type, mandatory, max_length, decimals, target)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, t.ID, f.Name, f.Label, f.Type, f.Mandatory, length, decimals, target).Scan(&f.ID)
	if err != nil {
		return err
	}
	if f.Type == Reference {
		// Adding the field takes this lock too, but then it would wait for two
		// tables in one statement.
		if err := tx.alter(ctx, "LOCK TABLE "+c.Table(f.Table).SQL()+" IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
	}
	if column != "" {
		if err := tx.alter(ctx, "ALTER TABLE "+t.SQL()+" ADD "+f.Column()+" "+column); err != nil {
			return err
		}
	}
	if err := saveChoices(ctx, tx, c, &Field{}, f); err != nil {
		return err
	}
	t.Fields = append(t.Fields, f)
	return nil
}

// checkField fills in what f leaves out, and returns the type of its column.
// The types never make PostgreSQL write the records again.
func checkField(c *Catalog, t *Table, f *Field) (string, error) {
	wrong := map[string]string{}
	checkName(wrong, f.Name)
	checkLabel(wrong, f.Label)
	checkMandatory(wrong, *f)
	if t.Field(f.Name) != nil {
		wrong["name"] = "The table already has a field with this name."
	}
	// Below t too: a name means one field in every record.
	for _, other := range c.byName {
		if slices.Contains(other.Chain(), t) && other.Field(f.Name) != nil && wrong["name"] == "" {
			wrong["name"] = fmt.Sprintf("The table %q, which extends this one, already has a field with this name.", other.Name)
		}
	}
	column := ""
	switch f.Type {
	case Text:
		if f.MaxLength == 0 {
			f.MaxLength = defaultText
		}
		if f.MaxLength < 1 || f.MaxLength > maxText {
			wrong["maxLength"] = badLength
		}
		column = fmt.Sprintf("varchar(%d)", f.MaxLength)
	case Number:
		if f.Decimals < 0 || f.Decimals > maxDecimals {
			wrong["decimals"] = fmt.Sprintf("Enter a whole number from 0 to %d.", maxDecimals)
		}
		column = fmt.Sprintf("numeric(%d,%d)", digits, f.Decimals)
	case Date:
		column = "date"
	case DateTime:
		column = "timestamptz"
	case YesNo:
		column = "boolean NOT NULL DEFAULT false"
	case Choice:
		f.Choices = checkChoices(wrong, f.Choices)
		checkChoosable(wrong, *f)
		column = fmt.Sprintf("varchar(%d)", maxValue)
	case Reference:
		target := c.Table(f.Table)
		if target == nil {
			wrong["table"] = "There is no table with this name."
			break
		}
		// Deleting a record empties the fields that point to it.
		column = "uuid REFERENCES " + target.SQL() + " ON DELETE SET NULL"
	case Journal:
	default:
		wrong["type"] = "Choose text, number, date, date_time, yes_no, choice, reference or journal."
	}
	for _, part := range []struct {
		name string
		set  bool
		of   Type
	}{
		{"maxLength", f.MaxLength != 0, Text}, {"decimals", f.Decimals != 0, Number},
		{"table", f.Table != "", Reference}, {"choices", len(f.Choices) > 0, Choice},
	} {
		if part.set && f.Type != part.of && wrong["type"] == "" {
			wrong[part.name] = fmt.Sprintf("This is only for fields of the type %s.", part.of)
		}
	}
	if len(wrong) > 0 {
		return "", httpapi.Invalid(wrong)
	}
	return column, nil
}

func checkName(wrong map[string]string, name string) {
	switch {
	case !validName.MatchString(name) || len(name) > maxName:
		wrong["name"] = fmt.Sprintf("Use up to %d small letters a to z, digits and _, and start with a letter.", maxName)
	case strings.HasPrefix(name, "sys_"):
		wrong["name"] = "Names that start with sys_ are kept for Servidora itself."
	}
}

func checkLabel(wrong map[string]string, label string) {
	if !line(label, maxLabel) {
		wrong["label"] = fmt.Sprintf("Enter a label of up to %d characters.", maxLabel)
	}
}

func checkMandatory(wrong map[string]string, f Field) {
	if f.Mandatory && f.Type == YesNo {
		wrong["mandatory"] = "A yes or no field always has a value."
	}
}

// checkChoosable keeps a field from needing a value that nobody can choose.
func checkChoosable(wrong map[string]string, f Field) {
	if f.Mandatory && f.Type == Choice && wrong["choices"] == "" && !slices.ContainsFunc(f.Choices, func(o Option) bool { return o.Active }) {
		wrong["choices"] = "A field that needs a value needs an active choice."
	}
}

func checkChoices(wrong map[string]string, choices []Option) []Option {
	if len(choices) < 1 || len(choices) > maxChoices {
		wrong["choices"] = fmt.Sprintf("Enter 1 to %d choices.", maxChoices)
		return nil
	}
	clean := make([]Option, 0, len(choices))
	for _, o := range choices {
		o.Value, o.Label = strings.TrimSpace(o.Value), strings.TrimSpace(o.Label)
		if !line(o.Value, maxValue) || !line(o.Label, maxLabel) {
			wrong["choices"] = fmt.Sprintf("Every choice needs a value and a label of up to %d characters.", maxValue)
		} else if has(clean, o.Value) {
			wrong["choices"] = fmt.Sprintf("%q is there twice.", o.Value)
		}
		clean = append(clean, o)
	}
	return clean
}

// line says whether text is one line of 1 to max characters.
func line(text string, max int) bool {
	return text != "" && utf8.ValidString(text) && utf8.RuneCountInString(text) <= max && !strings.ContainsFunc(text, unicode.IsControl)
}

func has(choices []Option, value string) bool {
	for _, o := range choices {
		if o.Value == value {
			return true
		}
	}
	return false
}

// saveChoices replaces the choices of old, which c still has, with those of f.
func saveChoices(ctx context.Context, tx *edit, c *Catalog, old *Field, f Field) error {
	all := len(f.Choices) - len(old.Choices)
	for _, t := range c.byName {
		for i := range t.Fields {
			all += len(t.Fields[i].Choices)
		}
	}
	if len(f.Choices) > len(old.Choices) && all > allChoices {
		return httpapi.Fail(http.StatusConflict, fmt.Sprintf("All fields together can't have more than %d choices.", allChoices))
	}
	batch := &pgx.Batch{}
	batch.Queue("DELETE FROM field_choices WHERE field_id = $1", f.ID)
	for i, o := range f.Choices {
		batch.Queue("INSERT INTO field_choices (field_id, value, label, active, position) VALUES ($1, $2, $3, $4, $5)", f.ID, o.Value, o.Label, o.Active, i)
	}
	return tx.SendBatch(ctx, batch).Close()
}

// within says in which part of a larger form the wrong fields are.
func within(err error, part string) error {
	var known *httpapi.Error
	if !errors.As(err, &known) || len(known.Fields) == 0 {
		return err
	}
	fields := map[string]string{}
	for name, text := range known.Fields {
		fields[part+name] = text
	}
	return httpapi.Invalid(fields)
}
