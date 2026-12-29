package httpapi

import (
	"net/http"
	"strconv"
	"strings"
)

// MaxPage is how many entries of a list one answer has at most.
const MaxPage = 100

// Page is the part of a list that a request asks for.
type Page struct {
	Search        string
	Offset, Limit int
}

// ReadPage reads the search, offset and limit parameters.
func ReadPage(r *http.Request) (Page, error) {
	q := r.URL.Query()
	p := Page{Search: strings.TrimSpace(q.Get("search")), Limit: MaxPage}
	wrong := map[string]string{}
	if strings.ContainsRune(p.Search, 0) || len(p.Search) > 1000 {
		wrong["search"] = "Enter a shorter text without special characters."
	}
	for _, n := range []struct {
		name        string
		to          *int
		least, most int
	}{{"offset", &p.Offset, 0, 1 << 30}, {"limit", &p.Limit, 1, MaxPage}} {
		if !q.Has(n.name) {
			continue
		}
		v, err := strconv.Atoi(q.Get(n.name))
		if err != nil || v < n.least || v > n.most {
			wrong[n.name] = "Enter a whole number from " + strconv.Itoa(n.least) + " to " + strconv.Itoa(n.most) + "."
			continue
		}
		*n.to = v
	}
	if len(wrong) > 0 {
		return p, Invalid(wrong)
	}
	return p, nil
}
