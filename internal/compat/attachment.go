package compat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/journal"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	defaultAttachmentLimit = 1000
	maxAttachmentLimit     = 10_000
	maxAttachmentConds     = 200
	maxAttachmentOrder     = 10
	snTimeLayout           = "2006-01-02 15:04:05"
)

type attachmentMeta struct {
	SysID          string `json:"sys_id"`
	FileName       string `json:"file_name"`
	TableName      string `json:"table_name"`
	TableSysID     string `json:"table_sys_id"`
	ContentType    string `json:"content_type"`
	SizeBytes      string `json:"size_bytes"`
	SizeCompressed string `json:"size_compressed"`
	Compressed     string `json:"compressed"`
	State          string `json:"state"`
	Hash           string `json:"hash"`
	DownloadLink   string `json:"download_link"`
	SysCreatedBy   string `json:"sys_created_by"`
	SysCreatedOn   string `json:"sys_created_on"`
	SysUpdatedBy   string `json:"sys_updated_by"`
	SysUpdatedOn   string `json:"sys_updated_on"`
}

func (s *Service) makeAttachmentMeta(r *http.Request, id, fileName, tableName, recordID, contentType string, size int64, hash string, at time.Time, by string) attachmentMeta {
	ts := at.UTC().Format(snTimeLayout)
	sizeStr := strconv.FormatInt(size, 10)
	return attachmentMeta{
		SysID:          id,
		FileName:       fileName,
		TableName:      tableName,
		TableSysID:     recordID,
		ContentType:    contentType,
		SizeBytes:      sizeStr,
		SizeCompressed: sizeStr,
		Compressed:     "false",
		State:          "available",
		Hash:           hash,
		DownloadLink:   s.Auth.Origin(r) + "/api/now/attachment/" + id + "/file",
		SysCreatedBy:   by,
		SysCreatedOn:   ts,
		SysUpdatedBy:   by,
		SysUpdatedOn:   ts,
	}
}

type attColumn struct {
	sql  string
	kind string // "uuid", "text", "bigint", "timestamptz"
}

var attColumns = map[string]attColumn{
	"sys_id":         {sql: "att.id", kind: "uuid"},
	"table_name":     {sql: "tbl.name", kind: "text"},
	"table_sys_id":   {sql: "att.record_id", kind: "uuid"},
	"file_name":      {sql: "att.file_name", kind: "text"},
	"content_type":   {sql: "att.content_type", kind: "text"},
	"size_bytes":     {sql: "att.size_bytes", kind: "bigint"},
	"sys_created_by": {sql: "att.created_by", kind: "text"},
	"sys_created_on": {sql: "att.created_at", kind: "timestamptz"},
	"sys_updated_by": {sql: "att.created_by", kind: "text"},
	"sys_updated_on": {sql: "att.created_at", kind: "timestamptz"},
}

var attFieldName = regexp.MustCompile(`^[a-z0-9_]+`)

var attOperators = []string{
	"STARTSWITH", "ENDSWITH", "ISNOTEMPTY", "ISEMPTY", "EMPTYSTRING", "ANYTHING",
	"NOT LIKE", "NOT IN", "LIKE", "IN",
	"!=", "<=", ">=", "!*", "=", "<", ">", "*", "%",
}

type attCondition struct {
	field, op, value string
}

type attOrder struct {
	field string
	desc  bool
}

type attQuery struct {
	groups [][][]attCondition
	order  []attOrder
}

func parseAttachmentQuery(encoded string) (attQuery, error) {
	q := attQuery{groups: [][][]attCondition{nil}}
	count := 0
	for _, term := range strings.Split(encoded, "^") {
		if name, ok := strings.CutPrefix(term, "ORDERBYDESC"); ok {
			q.order = append(q.order, attOrder{field: name, desc: true})
			continue
		}
		if name, ok := strings.CutPrefix(term, "ORDERBY"); ok {
			q.order = append(q.order, attOrder{field: name, desc: false})
			continue
		}
		if strings.HasPrefix(term, "RLQUERY") || strings.HasPrefix(term, "javascript:") {
			return q, httpapi.Fail(http.StatusBadRequest, "Servidora can't do this in an attachment query: "+term)
		}
		if rest, ok := strings.CutPrefix(term, "NQ"); ok {
			q.groups = append(q.groups, nil)
			term = rest
		}
		term, or := strings.CutPrefix(term, "OR")
		name := attFieldName.FindString(term)
		if name == "" {
			continue
		}
		c := attCondition{field: name}
		for _, op := range attOperators {
			if value, ok := strings.CutPrefix(term[len(name):], op); ok {
				c.op, c.value = op, value
				break
			}
		}
		if c.op == "" {
			return q, httpapi.Fail(http.StatusBadRequest, "Servidora can't do this in an attachment query: "+term)
		}
		count++
		if count > maxAttachmentConds {
			return q, httpapi.Fail(http.StatusBadRequest, "The query has too many conditions.")
		}
		last := &q.groups[len(q.groups)-1]
		if or && len(*last) > 0 {
			(*last)[len(*last)-1] = append((*last)[len(*last)-1], c)
		} else {
			*last = append(*last, []attCondition{c})
		}
	}
	if len(q.order) > maxAttachmentOrder {
		return q, httpapi.Fail(http.StatusBadRequest, "The query sorts by too many fields.")
	}
	return q, nil
}

func buildAttachmentFilter(q attQuery, args []any) (whereSQL string, orderSQL string, outArgs []any, err error) {
	outArgs = args
	addArg := func(v any) string {
		outArgs = append(outArgs, v)
		return fmt.Sprintf("$%d", len(outArgs))
	}
	parseVal := func(col attColumn, raw string) (any, bool) {
		switch col.kind {
		case "uuid":
			low := strings.ToLower(strings.TrimSpace(raw))
			if !records.IsID(low) {
				return nil, false
			}
			return low, true
		case "bigint":
			n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
			if err != nil {
				return nil, false
			}
			return n, true
		case "timestamptz":
			for _, layout := range []string{snTimeLayout, time.RFC3339, time.DateOnly} {
				if t, err := time.Parse(layout, strings.TrimSpace(raw)); err == nil {
					return t.UTC(), true
				}
			}
			return nil, false
		default:
			return raw, true
		}
	}

	var groupSQLs []string
	for _, grp := range q.groups {
		var partSQLs []string
		for _, part := range grp {
			var anySQLs []string
			for _, c := range part {
				col, ok := attColumns[c.field]
				if !ok {
					continue // Decision 12: conditions on unknown fields are ignored
				}
				switch c.op {
				case "ISEMPTY", "EMPTYSTRING":
					anySQLs = append(anySQLs, col.sql+" IS NULL")
				case "ISNOTEMPTY":
					anySQLs = append(anySQLs, col.sql+" IS NOT NULL")
				case "ANYTHING":
					anySQLs = append(anySQLs, "TRUE")
				case "LIKE", "*", "NOT LIKE", "!*", "STARTSWITH", "ENDSWITH", "%":
					textExpr := col.sql
					if col.kind == "uuid" {
						textExpr = "replace(" + col.sql + "::text, '-', '')"
					} else if col.kind != "text" {
						textExpr = col.sql + "::text"
					}
					p := addArg(c.value) + "::text"
					switch c.op {
					case "LIKE", "*":
						anySQLs = append(anySQLs, "strpos("+textExpr+", "+p+") > 0")
					case "NOT LIKE", "!*":
						anySQLs = append(anySQLs, "strpos("+textExpr+", "+p+") = 0")
					case "STARTSWITH":
						anySQLs = append(anySQLs, "starts_with("+textExpr+", "+p+")")
					default:
						anySQLs = append(anySQLs, "right("+textExpr+", length("+p+")) = "+p)
					}
				case "IN", "NOT IN":
					var vals []string
					for _, piece := range strings.Split(c.value, ",") {
						v, ok := parseVal(col, piece)
						if !ok {
							continue
						}
						switch tv := v.(type) {
						case string:
							vals = append(vals, tv)
						case int64:
							vals = append(vals, strconv.FormatInt(tv, 10))
						case time.Time:
							vals = append(vals, tv.Format(time.RFC3339))
						}
					}
					if len(vals) == 0 {
						if c.op == "IN" {
							anySQLs = append(anySQLs, "FALSE")
						} else {
							anySQLs = append(anySQLs, col.sql+" IS NOT NULL")
						}
						continue
					}
					arr := addArg(vals) + "::text[]::" + col.kind + "[]"
					if c.op == "IN" {
						anySQLs = append(anySQLs, col.sql+" = ANY("+arr+")")
					} else {
						anySQLs = append(anySQLs, col.sql+" <> ALL("+arr+") AND "+col.sql+" IS NOT NULL")
					}
				case "=", "!=", "<", "<=", ">", ">=":
					if c.value == "" && (c.op == "=" || c.op == "!=") {
						if c.op == "=" {
							anySQLs = append(anySQLs, col.sql+" IS NULL")
						} else {
							anySQLs = append(anySQLs, col.sql+" IS NOT NULL")
						}
						continue
					}
					v, ok := parseVal(col, c.value)
					if !ok {
						if c.op == "!=" {
							anySQLs = append(anySQLs, col.sql+" IS NOT NULL")
						} else {
							anySQLs = append(anySQLs, "FALSE")
						}
						continue
					}
					sqlOp := c.op
					if sqlOp == "!=" {
						sqlOp = "<>"
					}
					anySQLs = append(anySQLs, col.sql+" "+sqlOp+" "+addArg(v)+"::"+col.kind)
				}
			}
			if len(anySQLs) > 0 {
				partSQLs = append(partSQLs, "("+strings.Join(anySQLs, " OR ")+")")
			}
		}
		if len(partSQLs) > 0 {
			groupSQLs = append(groupSQLs, "("+strings.Join(partSQLs, " AND ")+")")
		}
	}
	if len(groupSQLs) > 0 {
		whereSQL = strings.Join(groupSQLs, " OR ")
	} else {
		whereSQL = "TRUE"
	}

	var orderParts []string
	for _, o := range q.order {
		col, ok := attColumns[o.field]
		if !ok {
			continue
		}
		part := col.sql
		if o.desc {
			part += " DESC NULLS LAST"
		}
		orderParts = append(orderParts, part)
	}
	orderParts = append(orderParts, "att.created_at DESC", "att.id DESC")
	orderSQL = " ORDER BY " + strings.Join(orderParts, ", ")
	return whereSQL, orderSQL, outArgs, nil
}

func (s *Service) listAttachments(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	params := r.URL.Query()
	limit, err := parseWholeNumber(params, "sysparm_limit", defaultAttachmentLimit, maxAttachmentLimit)
	if err != nil {
		return err
	}
	offset, err := parseWholeNumber(params, "sysparm_offset", 0, 1<<30)
	if err != nil {
		return err
	}
	q, err := parseAttachmentQuery(params.Get("sysparm_query"))
	if err != nil {
		return err
	}
	if !params.Has("sysparm_query") {
		for _, name := range slices.Sorted(maps.Keys(params)) {
			if strings.HasPrefix(name, "sysparm_") {
				continue
			}
			for _, value := range params[name] {
				if len(q.groups[0]) >= maxAttachmentConds {
					return httpapi.Fail(http.StatusBadRequest, "The query has too many conditions.")
				}
				q.groups[0] = append(q.groups[0], []attCondition{{field: name, op: "=", value: value}})
			}
		}
	}

	results := []attachmentMeta{}
	total := 0
	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '60s'"); err != nil {
			return err
		}
		// Find the distinct tables that currently have attachments so we only
		// build ACL predicates for populated tables.
		tRows, err := tx.Query(ctx, "SELECT DISTINCT table_id FROM record_attachments ORDER BY table_id")
		if err != nil {
			return err
		}
		tableIDs, err := pgx.CollectRows(tRows, pgx.RowTo[int])
		if err != nil {
			return err
		}
		if len(tableIDs) == 0 {
			return nil
		}

		var args []any
		var visBranches []string
		for _, tid := range tableIDs {
			own := c.OfID(tid)
			if own == nil {
				continue
			}
			readPred, nextArgs, err := records.PermitSQL(c, own, p, tables.Read, "att.record_id", args)
			if err != nil {
				return err
			}
			if readPred == "FALSE" {
				continue
			}
			args = nextArgs

			// Internal attachments follow S5's exact visibility rule:
			// admin -> allowed; table with work_notes -> work_notes read ACL;
			// otherwise -> record write ACL.
			internalCond := "NOT att.internal"
			if p.Everything() {
				internalCond = "TRUE"
			} else if wn := own.Field("work_notes"); wn != nil && wn.Type == tables.Journal {
				if p.Field(wn, tables.Read) {
					internalCond = "TRUE"
				}
			} else {
				writePred, wArgs, err := records.PermitSQL(c, own, p, tables.Write, "att.record_id", args)
				if err != nil {
					return err
				}
				if writePred != "FALSE" {
					args = wArgs
					internalCond = "(NOT att.internal OR " + writePred + ")"
				}
			}

			args = append(args, tid)
			tidArg := fmt.Sprintf("$%d", len(args))
			visBranches = append(visBranches, fmt.Sprintf("(att.table_id = %s AND %s AND %s)", tidArg, readPred, internalCond))
		}
		if len(visBranches) == 0 {
			return nil
		}

		filterSQL, orderSQL, finalArgs, err := buildAttachmentFilter(q, args)
		if err != nil {
			return err
		}
		fromWhere := " FROM record_attachments att JOIN tables tbl ON tbl.id = att.table_id WHERE (" +
			strings.Join(visBranches, " OR ") + ") AND (" + filterSQL + ")"

		if err := tx.QueryRow(ctx, "SELECT count(*)"+fromWhere, finalArgs...).Scan(&total); err != nil {
			return err
		}
		if total == 0 || limit == 0 {
			return nil
		}

		rows, err := tx.Query(ctx, `SELECT replace(att.id::text, '-', ''), att.file_name, tbl.name,
			replace(att.record_id::text, '-', ''), att.content_type, att.size_bytes, att.sha256,
			att.created_at, att.created_by`+fromWhere+orderSQL+
			" LIMIT "+strconv.Itoa(limit)+" OFFSET "+strconv.Itoa(offset), finalArgs...)
		if err != nil {
			return err
		}
		var id, fileName, tableName, recID, contentType, hash, createdBy string
		var size int64
		var createdAt time.Time
		_, err = pgx.ForEachRow(rows, []any{&id, &fileName, &tableName, &recID, &contentType, &size, &hash, &createdAt, &createdBy}, func() error {
			results = append(results, s.makeAttachmentMeta(r, id, fileName, tableName, recID, contentType, size, hash, createdAt, createdBy))
			return nil
		})
		return err
	})
	if err != nil {
		return err
	}

	w.Header().Set("X-Total-Count", strconv.Itoa(total))
	if links := s.paginationLinks(r, params, offset, limit, total); links != "" && !strings.EqualFold(params.Get("sysparm_suppress_pagination_header"), "true") {
		w.Header().Set("Link", links)
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"result": results})
	return nil
}

func (s *Service) checkCanUpload(ctx context.Context, c *tables.Catalog, tableName, recordID string, p access.Person) (*tables.Table, error) {
	t := c.Table(tableName)
	if t == nil {
		return nil, httpapi.Fail(http.StatusNotFound, "There is no such table.")
	}
	if !records.IsID(recordID) {
		return nil, httpapi.Fail(http.StatusNotFound, "There is no such record.")
	}
	err := pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		own, err := journal.ResolveRecord(ctx, tx, c, t, recordID, p, false)
		if err != nil {
			return err
		}
		writable, err := records.Writable(ctx, tx, c, t.Name, recordID, p)
		if err != nil {
			return err
		}
		if !journal.CanUploadFiles(own, writable, p) {
			return httpapi.Fail(http.StatusForbidden, "You can't attach files to this record.")
		}
		return nil
	})
	return t, err
}

func (s *Service) saveAttachment(ctx context.Context, r *http.Request, c *tables.Catalog, t *tables.Table, recordID, rawName string, data []byte, p access.Person) (attachmentMeta, error) {
	fileName, err := journal.ValidateFileName(rawName)
	if err != nil {
		return attachmentMeta{}, err
	}
	if len(data) == 0 {
		return attachmentMeta{}, httpapi.Invalid(map[string]string{"file": "The file is empty."})
	}
	contentType, err := journal.DetectSafeMIME(fileName, data)
	if err != nil {
		return attachmentMeta{}, err
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])

	var meta attachmentMeta
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		own, err := journal.ResolveRecord(ctx, tx, c, t, recordID, p, true)
		if err != nil {
			return err
		}
		writable, err := records.Writable(ctx, tx, c, t.Name, recordID, p)
		if err != nil {
			return err
		}
		if !journal.CanUploadFiles(own, writable, p) {
			return httpapi.Fail(http.StatusForbidden, "You can't attach files to this record.")
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('record_attachments' || $1, 0))", recordID); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM record_attachments WHERE record_id = $1::uuid", recordID).Scan(&count); err != nil {
			return err
		}
		if count >= journal.MaxFilesPerRecord {
			return httpapi.Fail(http.StatusConflict, fmt.Sprintf("A record can have at most %d files. Delete one first.", journal.MaxFilesPerRecord))
		}
		var attID string
		var createdAt time.Time
		if err := tx.QueryRow(ctx, `INSERT INTO record_attachments (record_id, table_id, file_name, content_type, size_bytes, sha256, internal, created_by, uploader_id)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, false, $7, nullif($8, '')::uuid)
			RETURNING replace(id::text, '-', ''), created_at`,
			recordID, own.ID, fileName, contentType, int64(len(data)), digest, p.Email, p.ID).Scan(&attID, &createdAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO record_attachment_data (attachment_id, content) VALUES ($1::uuid, $2)`, attID, data); err != nil {
			return err
		}
		if err := journal.BumpRecord(ctx, tx, own, recordID, p.Email); err != nil {
			return err
		}
		meta = s.makeAttachmentMeta(r, attID, fileName, own.Name, recordID, contentType, int64(len(data)), digest, createdAt, p.Email)
		return nil
	})
	return meta, err
}

func (s *Service) uploadAttachmentBinary(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	q := r.URL.Query()
	if strings.TrimSpace(q.Get("encryption_context")) != "" {
		return httpapi.Fail(http.StatusBadRequest, "Servidora doesn't support encryption contexts.")
	}
	tableName := strings.TrimSpace(q.Get("table_name"))
	recordID := strings.ToLower(strings.TrimSpace(q.Get("table_sys_id")))
	rawName := q.Get("file_name")
	wrong := map[string]string{}
	if tableName == "" {
		wrong["table_name"] = "Specify table_name."
	}
	if recordID == "" {
		wrong["table_sys_id"] = "Specify table_sys_id."
	}
	if strings.TrimSpace(rawName) == "" {
		wrong["file_name"] = "Specify file_name."
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}

	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	t, err := s.checkCanUpload(ctx, c, tableName, recordID, p)
	if err != nil {
		return err
	}

	r.Body = http.MaxBytesReader(w, r.Body, journal.MaxFileBytes+1)
	data, err := io.ReadAll(io.LimitReader(r.Body, journal.MaxFileBytes+1))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return httpapi.Fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("Files can be at most %d MB.", journal.MaxFileBytes>>20))
		}
		return httpapi.Fail(http.StatusBadRequest, "The uploaded file couldn't be read.")
	}
	if int64(len(data)) > journal.MaxFileBytes {
		return httpapi.Fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("Files can be at most %d MB.", journal.MaxFileBytes>>20))
	}

	meta, err := s.saveAttachment(ctx, r, c, t, recordID, rawName, data, p)
	if err != nil {
		return err
	}
	w.Header().Set("Location", s.Auth.Origin(r)+"/api/now/attachment/"+meta.SysID)
	httpapi.JSON(w, http.StatusCreated, map[string]any{"result": meta})
	return nil
}

func (s *Service) uploadAttachmentMultipart(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	q := r.URL.Query()
	r.Body = http.MaxBytesReader(w, r.Body, journal.MaxFileBytes+journal.MaxMultipartOverhead)
	reader, err := r.MultipartReader()
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return httpapi.Fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("Files can be at most %d MB.", journal.MaxFileBytes>>20))
		}
		return httpapi.Fail(http.StatusBadRequest, "Send the upload as multipart/form-data.")
	}

	tableName := strings.TrimSpace(q.Get("table_name"))
	recordID := strings.ToLower(strings.TrimSpace(q.Get("table_sys_id")))
	fileName := q.Get("file_name")
	encCtx := strings.TrimSpace(q.Get("encryption_context"))
	var partName string
	var data []byte
	var gotFile bool

	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				return httpapi.Fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("Files can be at most %d MB.", journal.MaxFileBytes>>20))
			}
			return httpapi.Fail(http.StatusBadRequest, "The uploaded form couldn't be read.")
		}
		switch part.FormName() {
		case "table_name":
			v, err := io.ReadAll(io.LimitReader(part, 256))
			_ = part.Close()
			if err != nil {
				return httpapi.Fail(http.StatusBadRequest, "The uploaded form couldn't be read.")
			}
			tableName = strings.TrimSpace(string(v))
		case "table_sys_id":
			v, err := io.ReadAll(io.LimitReader(part, 256))
			_ = part.Close()
			if err != nil {
				return httpapi.Fail(http.StatusBadRequest, "The uploaded form couldn't be read.")
			}
			recordID = strings.ToLower(strings.TrimSpace(string(v)))
		case "file_name":
			v, err := io.ReadAll(io.LimitReader(part, 1024))
			_ = part.Close()
			if err != nil {
				return httpapi.Fail(http.StatusBadRequest, "The uploaded form couldn't be read.")
			}
			fileName = string(v)
		case "encryption_context":
			v, err := io.ReadAll(io.LimitReader(part, 256))
			_ = part.Close()
			if err != nil {
				return httpapi.Fail(http.StatusBadRequest, "The uploaded form couldn't be read.")
			}
			encCtx = strings.TrimSpace(string(v))
		case "uploadFile", "file":
			if gotFile {
				_ = part.Close()
				return httpapi.Invalid(map[string]string{"uploadFile": "Send one file at a time."})
			}
			gotFile = true
			partName = journal.RawPartFileName(part)
			buf, err := io.ReadAll(io.LimitReader(part, journal.MaxFileBytes+1))
			_ = part.Close()
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					return httpapi.Fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("Files can be at most %d MB.", journal.MaxFileBytes>>20))
				}
				return httpapi.Fail(http.StatusBadRequest, "The uploaded file couldn't be read.")
			}
			if int64(len(buf)) > journal.MaxFileBytes {
				return httpapi.Fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("Files can be at most %d MB.", journal.MaxFileBytes>>20))
			}
			data = buf
		default:
			_ = part.Close()
		}
	}

	if encCtx != "" {
		return httpapi.Fail(http.StatusBadRequest, "Servidora doesn't support encryption contexts.")
	}
	wrong := map[string]string{}
	if tableName == "" {
		wrong["table_name"] = "Specify table_name."
	}
	if recordID == "" {
		wrong["table_sys_id"] = "Specify table_sys_id."
	}
	if !gotFile {
		wrong["uploadFile"] = "Attach a file in the uploadFile field."
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}
	if strings.TrimSpace(fileName) == "" {
		fileName = partName
	}

	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	t := c.Table(tableName)
	if t == nil {
		return httpapi.Fail(http.StatusNotFound, "There is no such table.")
	}
	if !records.IsID(recordID) {
		return httpapi.Fail(http.StatusNotFound, "There is no such record.")
	}

	meta, err := s.saveAttachment(ctx, r, c, t, recordID, fileName, data, p)
	if err != nil {
		return err
	}
	w.Header().Set("Location", s.Auth.Origin(r)+"/api/now/attachment/"+meta.SysID)
	httpapi.JSON(w, http.StatusCreated, map[string]any{"result": meta})
	return nil
}

func (s *Service) getAttachment(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	attID := strings.ToLower(r.PathValue("sys_id"))
	if !records.IsID(attID) {
		return journal.ErrNoFile
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}

	var meta attachmentMeta
	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var recordID, fileName, contentType, hash, createdBy string
		var tableID int
		var size int64
		var internal bool
		var createdAt time.Time
		err := tx.QueryRow(ctx, `SELECT replace(record_id::text, '-', ''), table_id, file_name, content_type,
			size_bytes, sha256, internal, created_at, created_by
			FROM record_attachments WHERE id = $1::uuid`, attID).
			Scan(&recordID, &tableID, &fileName, &contentType, &size, &hash, &internal, &createdAt, &createdBy)
		if errors.Is(err, pgx.ErrNoRows) {
			return journal.ErrNoFile
		}
		if err != nil {
			return err
		}
		own := c.OfID(tableID)
		if own == nil {
			return journal.ErrNoFile
		}
		resolved, err := journal.ResolveRecord(ctx, tx, c, own, recordID, p, false)
		if err != nil {
			return journal.ErrNoFile
		}
		writable, err := records.Writable(ctx, tx, c, resolved.Name, recordID, p)
		if err != nil {
			return err
		}
		if internal && !journal.CanReadInternal(resolved, writable, p) {
			return journal.ErrNoFile
		}
		meta = s.makeAttachmentMeta(r, attID, fileName, resolved.Name, recordID, contentType, size, hash, createdAt, createdBy)
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"result": meta})
	return nil
}

func (s *Service) downloadAttachment(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	attID := strings.ToLower(r.PathValue("sys_id"))
	if !records.IsID(attID) {
		return journal.ErrNoFile
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}

	var fileName, contentType string
	var content []byte
	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var recordID string
		var tableID int
		var internal bool
		err := tx.QueryRow(ctx, `SELECT replace(a.record_id::text, '-', ''), a.table_id, a.file_name, a.content_type, a.internal, d.content
			FROM record_attachments a
			JOIN record_attachment_data d ON d.attachment_id = a.id
			WHERE a.id = $1::uuid`, attID).
			Scan(&recordID, &tableID, &fileName, &contentType, &internal, &content)
		if errors.Is(err, pgx.ErrNoRows) {
			return journal.ErrNoFile
		}
		if err != nil {
			return err
		}
		own := c.OfID(tableID)
		if own == nil {
			return journal.ErrNoFile
		}
		resolved, err := journal.ResolveRecord(ctx, tx, c, own, recordID, p, false)
		if err != nil {
			return journal.ErrNoFile
		}
		writable, err := records.Writable(ctx, tx, c, resolved.Name, recordID, p)
		if err != nil {
			return err
		}
		if internal && !journal.CanReadInternal(resolved, writable, p) {
			return journal.ErrNoFile
		}
		return nil
	})
	if err != nil {
		return err
	}

	disp := mime.FormatMediaType("attachment", map[string]string{"filename": fileName})
	if disp == "" {
		disp = "attachment"
	}
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Disposition", disp)
	h.Set("Content-Length", strconv.Itoa(len(content)))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(content)
	return nil
}

func (s *Service) deleteAttachment(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	attID := strings.ToLower(r.PathValue("sys_id"))
	if !records.IsID(attID) {
		return journal.ErrNoFile
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}

	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		var recordID, uploaderID string
		var tableID int
		var internal bool
		err := tx.QueryRow(ctx, `SELECT replace(record_id::text, '-', ''), table_id, internal, coalesce(replace(uploader_id::text, '-', ''), '')
			FROM record_attachments WHERE id = $1::uuid FOR UPDATE`, attID).
			Scan(&recordID, &tableID, &internal, &uploaderID)
		if errors.Is(err, pgx.ErrNoRows) {
			return journal.ErrNoFile
		}
		if err != nil {
			return err
		}
		own := c.OfID(tableID)
		if own == nil {
			return journal.ErrNoFile
		}
		resolved, err := journal.ResolveRecord(ctx, tx, c, own, recordID, p, true)
		if err != nil {
			return journal.ErrNoFile
		}
		writable, err := records.Writable(ctx, tx, c, resolved.Name, recordID, p)
		if err != nil {
			return err
		}
		if internal && !journal.CanReadInternal(resolved, writable, p) {
			return journal.ErrNoFile
		}
		if resolved.Protected() && !p.Everything() {
			return httpapi.Fail(http.StatusForbidden, "You can't delete files on this record.")
		}
		canDelete := false
		if internal {
			canDelete = journal.CanWriteInternal(resolved, writable, p)
		} else {
			canDelete = writable || (journal.CanUploadFiles(resolved, writable, p) && uploaderID != "" && uploaderID == p.ID)
		}
		if !canDelete {
			return httpapi.Fail(http.StatusForbidden, "You can't delete this file.")
		}
		if _, err := tx.Exec(ctx, "DELETE FROM record_attachments WHERE id = $1::uuid", attID); err != nil {
			return err
		}
		return journal.BumpRecord(ctx, tx, resolved, recordID, p.Email)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
