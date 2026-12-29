package journal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	// MaxFileBytes is the largest file that can be attached to a record (10 MiB).
	MaxFileBytes         = 10 << 20
	maxMultipartOverhead = 1 << 20
	maxFilesPerRecord    = 100
	maxFileNameRunes     = 255
)

// Attachment is the metadata of a file attached to a record.
type Attachment struct {
	ID          string    `json:"id"`
	FileName    string    `json:"fileName"`
	ContentType string    `json:"contentType"`
	Size        int64     `json:"size"`
	SHA256      string    `json:"sha256"`
	Internal    bool      `json:"internal"`
	At          time.Time `json:"at"`
	By          string    `json:"by"`
	ByName      string    `json:"byName"`
	CanDelete   bool      `json:"canDelete"`
}

// blockedExtensions are active web and executable file types refused on upload.
var blockedExtensions = map[string]bool{
	".asp": true, ".aspx": true, ".bash": true, ".bat": true,
	".cjs": true, ".cmd": true, ".com": true, ".cpl": true,
	".dll": true, ".exe": true, ".hta": true, ".htm": true,
	".html": true, ".jar": true, ".js": true, ".jse": true,
	".jsp": true, ".lnk": true, ".mjs": true, ".msi": true,
	".php": true, ".pif": true, ".ps1": true, ".psm1": true,
	".reg": true, ".scr": true, ".sh": true, ".shtml": true,
	".svg": true, ".svgz": true, ".swf": true, ".vbe": true,
	".vbs": true, ".xhtml": true, ".zsh": true,
}

// blockedMIMEs are active or executable media types refused regardless of extension.
var blockedMIMEs = map[string]bool{
	"application/javascript":    true,
	"application/x-dosexec":     true,
	"application/x-executable":  true,
	"application/x-javascript":  true,
	"application/x-mach-binary": true,
	"application/x-msdownload":  true,
	"application/x-sh":          true,
	"application/x-sharedlib":   true,
	"application/xhtml+xml":     true,
	"image/svg+xml":             true,
	"text/html":                 true,
	"text/javascript":           true,
}

// expectedMIMEByExt requires sniffed magic bytes to match for formats whose
// signatures http.DetectContentType reliably identifies.
var expectedMIMEByExt = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".pdf":  "application/pdf",
}

// safeExtMIME refines generic sniffed types (text/plain, application/octet-stream,
// application/zip) for well-known safe document and data extensions.
var safeExtMIME = map[string]string{
	".conf": "text/plain",
	".csv":  "text/csv",
	".doc":  "application/msword",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".eml":  "message/rfc822",
	".gz":   "application/gzip",
	".ini":  "text/plain",
	".json": "application/json",
	".log":  "text/plain",
	".md":   "text/plain",
	".ods":  "application/vnd.oasis.opendocument.spreadsheet",
	".odt":  "application/vnd.oasis.opendocument.text",
	".ppt":  "application/vnd.ms-powerpoint",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".tar":  "application/x-tar",
	".txt":  "text/plain",
	".xls":  "application/vnd.ms-excel",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".xml":  "application/xml",
	".yaml": "text/plain",
	".yml":  "text/plain",
	".zip":  "application/zip",
}

// rawPartFileName extracts the unsanitized filename from Content-Disposition so
// path-traversal attempts like "../etc/passwd" are explicitly rejected instead
// of being silently rewritten to their basename by multipart.Part.FileName.
func rawPartFileName(part *multipart.Part) string {
	if _, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition")); err == nil {
		if name, ok := params["filename"]; ok {
			return name
		}
	}
	return part.FileName()
}

// validateFileName rejects path traversal, directory separators, NUL or control
// characters, empty names, and excessively long filenames.
func validateFileName(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", httpapi.Invalid(map[string]string{"file": "The file name is not valid UTF-8."})
	}
	name := strings.TrimSpace(raw)
	if name == "" || name == "." || name == ".." {
		return "", httpapi.Invalid(map[string]string{"file": "The file name is not valid."})
	}
	if utf8.RuneCountInString(name) > maxFileNameRunes {
		return "", httpapi.Invalid(map[string]string{"file": fmt.Sprintf("The file name must be at most %d characters.", maxFileNameRunes)})
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return "", httpapi.Invalid(map[string]string{"file": "The file name can't contain path segments."})
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || r == 0x200e || r == 0x200f {
			return "", httpapi.Invalid(map[string]string{"file": "The file name contains invalid characters."})
		}
	}
	return name, nil
}

// isExecutableBinary inspects raw magic bytes for ELF, Mach-O, and PE binaries.
func isExecutableBinary(data []byte) bool {
	if len(data) >= 4 {
		// ELF
		if bytes.Equal(data[:4], []byte{0x7f, 'E', 'L', 'F'}) {
			return true
		}
		// Mach-O (32/64-bit, big/little endian)
		switch string(data[:4]) {
		case "\xfe\xed\xfa\xce", "\xfe\xed\xfa\xcf", "\xce\xfa\xed\xfe", "\xcf\xfa\xed\xfe":
			return true
		}
	}
	// PE (Windows EXE/DLL): MZ header with valid PE\0\0 signature at e_lfanew.
	if len(data) >= 64 && data[0] == 'M' && data[1] == 'Z' {
		peOff := binary.LittleEndian.Uint32(data[60:64])
		if peOff >= 64 && uint64(peOff)+4 <= uint64(len(data)) && bytes.Equal(data[peOff:peOff+4], []byte{'P', 'E', 0, 0}) {
			return true
		}
	}
	return false
}

// looksActiveMarkup checks the leading bytes for HTML, SVG, or script markup
// that could be disguised under a benign extension.
func looksActiveMarkup(data []byte) bool {
	head := data
	if len(head) > 1024 {
		head = head[:1024]
	}
	lower := strings.ToLower(string(bytes.TrimSpace(head)))
	for _, marker := range []string{"<!doctype html", "<html", "<script", "<svg"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// ValidateAttachment checks a filename and payload using S5's file safety
// rules (size, path-traversal, blocked extensions, executable magic bytes,
// active HTML/SVG markup, and extension-vs-MIME matching).
func ValidateAttachment(rawName string, data []byte) (fileName, contentType, digest string, err error) {
	fileName, err = validateFileName(rawName)
	if err != nil {
		return "", "", "", err
	}
	if len(data) == 0 {
		return "", "", "", httpapi.Invalid(map[string]string{"file": "The file is empty."})
	}
	if int64(len(data)) > MaxFileBytes {
		return "", "", "", httpapi.Fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("Files can be at most %d MB.", MaxFileBytes>>20))
	}
	contentType, err = detectSafeMIME(fileName, data)
	if err != nil {
		return "", "", "", err
	}
	sum := sha256.Sum256(data)
	return fileName, contentType, hex.EncodeToString(sum[:]), nil
}

// SaveAttachment stores a previously validated attachment on a record within
// tx, enforcing the per-record file limit.
func SaveAttachment(ctx context.Context, tx pgx.Tx, own *tables.Table, recordID, fileName, contentType, digest string, data []byte, internal bool, byEmail, uploaderID string) (Attachment, error) {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('record_attachments' || $1, 0))", recordID); err != nil {
		return Attachment{}, err
	}
	var count int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM record_attachments WHERE record_id = $1::uuid", recordID).Scan(&count); err != nil {
		return Attachment{}, err
	}
	if count >= maxFilesPerRecord {
		return Attachment{}, httpapi.Fail(http.StatusConflict, fmt.Sprintf("A record can have at most %d files. Delete one first.", maxFilesPerRecord))
	}
	created := Attachment{
		FileName:    fileName,
		ContentType: contentType,
		Size:        int64(len(data)),
		SHA256:      digest,
		Internal:    internal,
		By:          byEmail,
		CanDelete:   true,
	}
	if err := tx.QueryRow(ctx, `INSERT INTO record_attachments (record_id, table_id, file_name, content_type, size_bytes, sha256, internal, created_by, uploader_id)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, nullif($9, '')::uuid)
		RETURNING replace(id::text, '-', ''), created_at`,
		recordID, own.ID, fileName, contentType, int64(len(data)), digest, internal, byEmail, uploaderID).Scan(&created.ID, &created.At); err != nil {
		return Attachment{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO record_attachment_data (attachment_id, content) VALUES ($1::uuid, $2)`, created.ID, data); err != nil {
		return Attachment{}, err
	}
	return created, nil
}

// detectSafeMIME sniffs the file bytes and validates them against blocked
// extensions, executable magic headers, active web markup, and extension
// spoofing. It returns the canonical MIME type to store and serve.
func detectSafeMIME(fileName string, data []byte) (string, error) {
	ext := strings.ToLower(path.Ext(fileName))
	if blockedExtensions[ext] {
		return "", httpapi.Fail(http.StatusUnsupportedMediaType, "This kind of file can't be attached.")
	}
	if isExecutableBinary(data) {
		return "", httpapi.Fail(http.StatusUnsupportedMediaType, "Executable files can't be attached.")
	}
	sniffed := http.DetectContentType(data)
	baseMIME, _, _ := strings.Cut(sniffed, ";")
	baseMIME = strings.ToLower(strings.TrimSpace(baseMIME))
	if blockedMIMEs[baseMIME] || looksActiveMarkup(data) {
		return "", httpapi.Fail(http.StatusUnsupportedMediaType, "This kind of file can't be attached.")
	}
	if want, strict := expectedMIMEByExt[ext]; strict && baseMIME != want {
		return "", httpapi.Fail(http.StatusUnsupportedMediaType, "The file content doesn't match its file extension.")
	}
	switch baseMIME {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf", "application/gzip":
		return baseMIME, nil
	}
	if known, ok := safeExtMIME[ext]; ok {
		return known, nil
	}
	if baseMIME == "text/plain" {
		return "text/plain", nil
	}
	return "application/octet-stream", nil
}

func (s *Service) listFiles(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	c, t, id, err := s.tableAndID(r)
	if err != nil {
		return err
	}
	files := []Attachment{}
	var allowUpload, allowInternalUpload bool

	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		own, err := resolveRecord(ctx, tx, c, t, id, p, false)
		if err != nil {
			return err
		}
		writable, err := records.Writable(ctx, tx, c, t.Name, id, p)
		if err != nil {
			return err
		}
		readInternal := canReadInternal(own, writable, p)
		writeInternal := canWriteInternal(own, writable, p)
		allowUpload = canUploadFiles(own, writable, p)
		allowInternalUpload = writeInternal

		sql := `SELECT replace(a.id::text, '-', ''), a.file_name, a.content_type, a.size_bytes, a.sha256,
				a.internal, a.created_at, a.created_by, coalesce(u.name, a.created_by), coalesce(replace(a.uploader_id::text, '-', ''), '')
			FROM record_attachments a
			LEFT JOIN users u ON u.id = a.uploader_id
			WHERE a.record_id = $1::uuid`
		if !readInternal {
			sql += " AND NOT a.internal"
		}
		sql += " ORDER BY a.created_at DESC, a.id DESC"

		rows, err := tx.Query(ctx, sql, id)
		if err != nil {
			return err
		}
		var a Attachment
		var uploaderID string
		_, err = pgx.ForEachRow(rows, []any{&a.ID, &a.FileName, &a.ContentType, &a.Size, &a.SHA256, &a.Internal, &a.At, &a.By, &a.ByName, &uploaderID}, func() error {
			if a.Internal {
				a.CanDelete = writeInternal
			} else {
				a.CanDelete = (writable && (!own.Protected() || p.Everything())) || (allowUpload && uploaderID != "" && uploaderID == p.ID)
			}
			files = append(files, a)
			return nil
		})
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"files":             files,
		"canUpload":         allowUpload,
		"canUploadInternal": allowInternalUpload,
		"maxBytes":          MaxFileBytes,
	})
	return nil
}

func (s *Service) uploadFile(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	c, t, id, err := s.tableAndID(r)
	if err != nil {
		return err
	}
	// Check record visibility and upload permission before buffering the upload
	// body so unauthorized callers cannot force large reads. The transaction
	// below re-checks under a row lock to avoid races.
	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		own, err := resolveRecord(ctx, tx, c, t, id, p, false)
		if err != nil {
			return err
		}
		writable, err := records.Writable(ctx, tx, c, t.Name, id, p)
		if err != nil {
			return err
		}
		if !canUploadFiles(own, writable, p) && !canWriteInternal(own, writable, p) {
			return httpapi.Fail(http.StatusForbidden, "You can't attach files to this record.")
		}
		return nil
	})
	if err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxFileBytes+maxMultipartOverhead)
	reader, err := r.MultipartReader()
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return httpapi.Fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("Files can be at most %d MB.", MaxFileBytes>>20))
		}
		return httpapi.Fail(http.StatusBadRequest, "Send the file as multipart/form-data.")
	}

	var rawName string
	var data []byte
	var gotFile bool
	var internal bool

	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				return httpapi.Fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("Files can be at most %d MB.", MaxFileBytes>>20))
			}
			return httpapi.Fail(http.StatusBadRequest, "The uploaded form couldn't be read.")
		}
		switch part.FormName() {
		case "internal":
			val, err := io.ReadAll(io.LimitReader(part, 32))
			_ = part.Close()
			if err != nil {
				return httpapi.Fail(http.StatusBadRequest, "The uploaded form couldn't be read.")
			}
			switch strings.TrimSpace(string(val)) {
			case "", "false", "0":
				internal = false
			case "true", "1":
				internal = true
			default:
				return httpapi.Invalid(map[string]string{"internal": "Enter true or false."})
			}
		case "file":
			if gotFile {
				_ = part.Close()
				return httpapi.Invalid(map[string]string{"file": "Send one file at a time."})
			}
			gotFile = true
			rawName = rawPartFileName(part)
			// Read up to MaxFileBytes+1 to detect oversized files reliably.
			buf, err := io.ReadAll(io.LimitReader(part, MaxFileBytes+1))
			_ = part.Close()
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					return httpapi.Fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("Files can be at most %d MB.", MaxFileBytes>>20))
				}
				return httpapi.Fail(http.StatusBadRequest, "The uploaded file couldn't be read.")
			}
			if int64(len(buf)) > MaxFileBytes {
				return httpapi.Fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("Files can be at most %d MB.", MaxFileBytes>>20))
			}
			data = buf
		default:
			_ = part.Close()
		}
	}

	if !gotFile {
		return httpapi.Invalid(map[string]string{"file": "Choose a file to attach."})
	}
	fileName, err := validateFileName(rawName)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return httpapi.Invalid(map[string]string{"file": "The file is empty."})
	}
	contentType, err := detectSafeMIME(fileName, data)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])

	var created Attachment
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		own, err := resolveRecord(ctx, tx, c, t, id, p, true)
		if err != nil {
			return err
		}
		writable, err := records.Writable(ctx, tx, c, t.Name, id, p)
		if err != nil {
			return err
		}
		if internal {
			if !canWriteInternal(own, writable, p) {
				return httpapi.Fail(http.StatusForbidden, "You can't attach internal files to this record.")
			}
		} else {
			if !canUploadFiles(own, writable, p) {
				return httpapi.Fail(http.StatusForbidden, "You can't attach files to this record.")
			}
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('record_attachments' || $1, 0))", id); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM record_attachments WHERE record_id = $1::uuid", id).Scan(&count); err != nil {
			return err
		}
		if count >= maxFilesPerRecord {
			return httpapi.Fail(http.StatusConflict, fmt.Sprintf("A record can have at most %d files. Delete one first.", maxFilesPerRecord))
		}

		created = Attachment{
			FileName:    fileName,
			ContentType: contentType,
			Size:        int64(len(data)),
			SHA256:      digest,
			Internal:    internal,
			By:          p.Email,
			ByName:      p.Name,
			CanDelete:   true,
		}
		if created.ByName == "" {
			created.ByName = p.Email
		}
		if err := tx.QueryRow(ctx, `INSERT INTO record_attachments (record_id, table_id, file_name, content_type, size_bytes, sha256, internal, created_by, uploader_id)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, nullif($9, '')::uuid)
			RETURNING replace(id::text, '-', ''), created_at`,
			id, own.ID, fileName, contentType, int64(len(data)), digest, internal, p.Email, p.ID).Scan(&created.ID, &created.At); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO record_attachment_data (attachment_id, content) VALUES ($1::uuid, $2)`, created.ID, data); err != nil {
			return err
		}
		return bumpRecord(ctx, tx, own, id, p.Email)
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, created)
	return nil
}

func (s *Service) downloadFile(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	c, t, id, err := s.tableAndID(r)
	if err != nil {
		return err
	}
	fileID := r.PathValue("fileId")
	if !records.IsID(fileID) {
		return errNoFile
	}

	var fileName, contentType string
	var content []byte
	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		own, err := resolveRecord(ctx, tx, c, t, id, p, false)
		if err != nil {
			return err
		}
		writable, err := records.Writable(ctx, tx, c, t.Name, id, p)
		if err != nil {
			return err
		}
		readInternal := canReadInternal(own, writable, p)

		var internal bool
		err = tx.QueryRow(ctx, `SELECT a.file_name, a.content_type, a.internal, d.content
			FROM record_attachments a
			JOIN record_attachment_data d ON d.attachment_id = a.id
			WHERE a.id = $1::uuid AND a.record_id = $2::uuid`, fileID, id).Scan(&fileName, &contentType, &internal, &content)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoFile
		}
		if err != nil {
			return err
		}
		if internal && !readInternal {
			return errNoFile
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

func (s *Service) deleteFile(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	c, t, id, err := s.tableAndID(r)
	if err != nil {
		return err
	}
	fileID := r.PathValue("fileId")
	if !records.IsID(fileID) {
		return errNoFile
	}

	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		own, err := resolveRecord(ctx, tx, c, t, id, p, true)
		if err != nil {
			return err
		}
		writable, err := records.Writable(ctx, tx, c, t.Name, id, p)
		if err != nil {
			return err
		}
		readInternal := canReadInternal(own, writable, p)
		writeInternal := canWriteInternal(own, writable, p)
		allowUpload := canUploadFiles(own, writable, p)

		var internal bool
		var uploaderID string
		err = tx.QueryRow(ctx, `SELECT internal, coalesce(replace(uploader_id::text, '-', ''), '')
			FROM record_attachments
			WHERE id = $1::uuid AND record_id = $2::uuid
			FOR UPDATE`, fileID, id).Scan(&internal, &uploaderID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoFile
		}
		if err != nil {
			return err
		}
		if internal && !readInternal {
			return errNoFile
		}
		if own.Protected() && !p.Everything() {
			return httpapi.Fail(http.StatusForbidden, "You can't delete files on this record.")
		}
		canDelete := false
		if internal {
			canDelete = writeInternal
		} else {
			canDelete = writable || (allowUpload && uploaderID != "" && uploaderID == p.ID)
		}
		if !canDelete {
			return httpapi.Fail(http.StatusForbidden, "You can't delete this file.")
		}
		if _, err := tx.Exec(ctx, "DELETE FROM record_attachments WHERE id = $1::uuid AND record_id = $2::uuid", fileID, id); err != nil {
			return err
		}
		return bumpRecord(ctx, tx, own, id, p.Email)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
