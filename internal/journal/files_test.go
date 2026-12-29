package journal

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"strings"
	"testing"

	"github.com/occupysaas/servidora/internal/httpapi"
)

func TestValidateFileName(t *testing.T) {
	t.Parallel()
	valid := []struct {
		in, want string
	}{
		{"screenshot.png", "screenshot.png"},
		{"  report 2026-12-29.pdf  ", "report 2026-12-29.pdf"},
		{"日本語ファイル.txt", "日本語ファイル.txt"},
		{"archive.tar.gz", "archive.tar.gz"},
		{strings.Repeat("a", 251) + ".txt", strings.Repeat("a", 251) + ".txt"},
	}
	for _, tc := range valid {
		got, err := validateFileName(tc.in)
		if err != nil {
			t.Errorf("validateFileName(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("validateFileName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		".",
		"..",
		"../etc/passwd",
		"..\\windows\\system32\\config",
		"dir/file.txt",
		"dir\\file.txt",
		"/etc/passwd",
		"file..txt",
		"evil\x00.png",
		"line\nbreak.txt",
		"tab\tname.txt",
		"del\x7fname.txt",
		"invoice_\u202egnp.exe",
		"bidi\u2066spoof.txt",
		string([]byte{0xff, 0xfe, '.', 't', 'x', 't'}),
		strings.Repeat("a", 256) + ".txt",
	}
	for _, name := range invalid {
		if _, err := validateFileName(name); err == nil {
			t.Errorf("validateFileName(%q) succeeded, want error", name)
		}
	}
}

func makeMinimalPNG() []byte {
	return []byte{
		0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n',
		0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R',
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde,
	}
}

func makeMinimalPE() []byte {
	buf := make([]byte, 128)
	buf[0], buf[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(buf[60:64], 64)
	copy(buf[64:68], []byte{'P', 'E', 0, 0})
	return buf
}

func TestDetectSafeMIME(t *testing.T) {
	t.Parallel()
	allowed := []struct {
		name string
		data []byte
		want string
	}{
		{"screenshot.png", makeMinimalPNG(), "image/png"},
		{"report.pdf", []byte("%PDF-1.7\n1 0 obj\n<<>>\nendobj\n"), "application/pdf"},
		{"notes.txt", []byte("Printer shows paper jam on tray 2.\n"), "text/plain"},
		{"export.csv", []byte("id,status\n1,open\n"), "text/csv"},
		{"payload.json", []byte(`{"ok":true}`), "application/json"},
		{"mz-log.txt", []byte("MZ is just a user initial in a log line."), "text/plain"},
		{"bundle.bin", []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05}, "application/octet-stream"},
	}
	for _, tc := range allowed {
		got, err := detectSafeMIME(tc.name, tc.data)
		if err != nil {
			t.Errorf("detectSafeMIME(%q) unexpected error: %v", tc.name, err)
			continue
		}
		if got != tc.want {
			t.Errorf("detectSafeMIME(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}

	blocked := []struct {
		name string
		data []byte
	}{
		{"page.html", []byte("<html><body>hi</body></html>")},
		{"icon.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)},
		{"script.js", []byte("alert(1)")},
		{"installer.exe", makeMinimalPE()},
		{"script.sh", []byte("#!/bin/sh\necho hi\n")},
		// Spoofed extensions: dangerous payloads renamed to safe extensions.
		{"fake.png", []byte("<html><script>alert(1)</script></html>")},
		{"fake.pdf", []byte("not actually a pdf")},
		{"disguised-svg.xml", []byte(`<?xml version="1.0"?><svg onload="alert(1)"/>`)},
		{"disguised-elf.bin", append([]byte{0x7f, 'E', 'L', 'F'}, bytes.Repeat([]byte{0}, 32)...)},
		{"disguised-pe.txt", makeMinimalPE()},
		{"disguised-macho.dat", append([]byte{0xcf, 0xfa, 0xed, 0xfe}, bytes.Repeat([]byte{0}, 32)...)},
	}
	for _, tc := range blocked {
		got, err := detectSafeMIME(tc.name, tc.data)
		if err == nil {
			t.Errorf("detectSafeMIME(%q) = %q, want 415 error", tc.name, got)
			continue
		}
		var apiErr *httpapi.Error
		if !bytes.Contains([]byte(err.Error()), []byte("file")) {
			t.Errorf("detectSafeMIME(%q) error = %q, expected clear message", tc.name, err)
		}
		if e, ok := err.(*httpapi.Error); ok {
			apiErr = e
		}
		if apiErr == nil || apiErr.Status != http.StatusUnsupportedMediaType {
			t.Errorf("detectSafeMIME(%q) err = %#v, want 415", tc.name, err)
		}
	}
}
