package inbound

import (
	"regexp"
	"slices"
	"strings"
)

// Anyone can write any From address. Only the mail server that took the message
// from the internet can tell whether it is right, and says so in the
// Authentication-Results header (RFC 8601).

// verified says whether the mail server named server found that the message comes
// from the domain of its From address: by DMARC, or by a DKIM signature of
// exactly that domain.
func verified(msg *Parsed, server string) bool {
	_, domain, ok := strings.Cut(msg.From, "@")
	if !ok || domain == "" || server == "" {
		return false
	}
	// The newest header is on top. Whatever is below may come from the sender.
	for _, header := range msg.Headers["Authentication-Results"] {
		name, results, ok := authResults(header)
		if !ok || !strings.EqualFold(name, server) {
			continue
		}
		signed := false
		for _, r := range results {
			switch r.method {
			case "dmarc":
				return r.result == "pass" && slices.Contains(r.props["header.from"], domain)
			case "dkim":
				signed = signed || r.result == "pass" && slices.Contains(r.props["header.d"], domain)
			}
		}
		return signed
	}
	return false
}

var signRe = regexp.MustCompile(`\s*([=/])\s*`)

type authResult struct {
	method, result string
	props          map[string][]string
}

// authResults takes such a header apart: the name of the server and what it found.
func authResults(header string) (server string, results []authResult, ok bool) {
	plain, ok := withoutComments(header)
	if !ok {
		return "", nil, false
	}
	// There may be spaces around the signs.
	parts := strings.Split(signRe.ReplaceAllString(plain, "$1"), ";")
	names := strings.Fields(parts[0])
	if len(names) == 0 || strings.Contains(names[0], "=") {
		return "", nil, false
	}
	for _, part := range parts[1:] {
		fields := strings.Fields(strings.ToLower(part))
		if len(fields) == 0 {
			continue
		}
		method, result, _ := strings.Cut(fields[0], "=")
		method, _, _ = strings.Cut(method, "/")
		r := authResult{method: method, result: result, props: map[string][]string{}}
		for _, f := range fields[1:] {
			if key, value, ok := strings.Cut(f, "="); ok {
				r.props[key] = append(r.props[key], value)
			}
		}
		results = append(results, r)
	}
	return names[0], results, true
}

// withoutComments removes comments in parentheses, and what has a meaning outside
// of quotes from quoted text, because the sender chooses some of it.
func withoutComments(s string) (string, bool) {
	var out strings.Builder
	depth, quoted, escaped := 0, false, false
	for _, r := range s {
		switch {
		case escaped:
			escaped = false
			if depth == 0 {
				out.WriteByte('_')
			}
		case r == '\\' && (quoted || depth > 0):
			escaped = true
		case quoted:
			if r == '"' {
				quoted = false
			} else if strings.ContainsRune("; =\t\r\n", r) {
				out.WriteByte('_')
			} else {
				out.WriteRune(r)
			}
		case r == '(':
			depth++
			out.WriteByte(' ')
		case r == ')':
			if depth--; depth < 0 {
				return "", false
			}
		case depth > 0:
		case r == '"':
			quoted = true
		default:
			out.WriteRune(r)
		}
	}
	return out.String(), depth == 0 && !quoted && !escaped
}
