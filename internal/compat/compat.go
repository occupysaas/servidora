// Package compat implements ServiceNow-compatible REST APIs beyond the Table
// API: Attachment API (/api/now/attachment), Aggregate API (/api/now/stats),
// Import Set API (/api/now/import), and Service Catalog API (/api/sn_sc/servicecatalog).
package compat

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/requests"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	scBasePath = "/api/sn_sc"
)

// Service answers compatible API requests under /api/now and /api/sn_sc.
type Service struct {
	DB       *pgxpool.Pool
	Tables   *tables.Service
	Auth     *auth.Service
	Records  *records.Service
	Requests *requests.Service
}

// NowRoutes registers /api/now/* endpoints (Attachment, Aggregate, Import Set)
// onto the shared /api/now mux so they automatically inherit /v1 and /v2
// version stripping and X-HTTP-Method-Override handling.
func (s *Service) NowRoutes(mux *http.ServeMux) {
	// 1. Attachment API (/api/now/attachment)
	mux.HandleFunc("GET /api/now/attachment", s.handleJSON(s.listAttachments))
	mux.HandleFunc("POST /api/now/attachment/file", s.handleJSON(s.uploadAttachmentBinary))
	mux.HandleFunc("POST /api/now/attachment/upload", s.handleJSON(s.uploadAttachmentMultipart))
	mux.HandleFunc("GET /api/now/attachment/{sys_id}", s.handleJSON(s.getAttachment))
	mux.HandleFunc("GET /api/now/attachment/{sys_id}/file", s.handleAny(s.downloadAttachment))
	mux.HandleFunc("DELETE /api/now/attachment/{sys_id}", s.handleAny(s.deleteAttachment))

	// 2. Aggregate API (/api/now/stats/{table})
	mux.HandleFunc("GET /api/now/stats/{table}", s.handleJSON(s.aggregate))

	// 3. Import Set API (/api/now/import/{table})
	mux.HandleFunc("POST /api/now/import/{table}", s.handleJSON(s.importSingle))
	mux.HandleFunc("POST /api/now/import/{table}/insertMultiple", s.handleJSON(s.importMultiple))
	mux.HandleFunc("GET /api/now/import/{table}/{sys_id}", s.handleJSON(s.getImportRow))
}

// ServiceCatalogRoutes mounts /api/sn_sc/* (including /api/sn_sc/v1/*) onto site.
func (s *Service) ServiceCatalogRoutes(site *http.ServeMux) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sn_sc/servicecatalog/catalogs", s.handleJSON(s.listCatalogs))
	mux.HandleFunc("GET /api/sn_sc/servicecatalog/catalogs/{sys_id}", s.handleJSON(s.getCatalog))
	mux.HandleFunc("GET /api/sn_sc/servicecatalog/catalogs/{sys_id}/categories", s.handleJSON(s.listCatalogCategories))
	mux.HandleFunc("GET /api/sn_sc/servicecatalog/categories/{sys_id}", s.handleJSON(s.getCategory))
	mux.HandleFunc("GET /api/sn_sc/servicecatalog/items", s.handleJSON(s.listCatalogItems))
	mux.HandleFunc("GET /api/sn_sc/servicecatalog/items/{sys_id}", s.handleJSON(s.getCatalogItem))
	mux.HandleFunc("POST /api/sn_sc/servicecatalog/items/{sys_id}/order_now", s.handleJSON(s.orderNow))
	mux.HandleFunc("POST /api/sn_sc/servicecatalog/items/{sys_id}/add_to_cart", s.handleJSON(s.addToCart))
	mux.HandleFunc("GET /api/sn_sc/servicecatalog/cart", s.handleJSON(s.getCart))
	mux.HandleFunc("POST /api/sn_sc/servicecatalog/cart/submit_order", s.handleJSON(s.submitCartOrder))
	mux.HandleFunc("DELETE /api/sn_sc/servicecatalog/cart/{cart_id}/empty", s.handleJSON(s.emptyCart))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		records.Refuse(w, r, httpapi.Fail(http.StatusNotFound, "There is nothing at this address."))
	})

	site.HandleFunc(scBasePath+"/", func(w http.ResponseWriter, r *http.Request) {
		origPath := r.URL.Path
		u := *r.URL
		if rest, ok := strings.CutPrefix(u.Path, scBasePath+"/v1/"); ok {
			u.Path, u.RawPath = scBasePath+"/"+rest, ""
		}
		r = r.WithContext(context.WithValue(r.Context(), scPathKey{}, origPath))
		r.URL = &u
		mux.ServeHTTP(w, r)
	})
}

type scPathKey struct{}

func requestedPath(r *http.Request) string {
	if p, ok := r.Context().Value(scPathKey{}).(string); ok && p != "" {
		return p
	}
	return records.RequestedPath(r)
}

func (s *Service) handleJSON(h func(http.ResponseWriter, *http.Request, access.Person) error) http.HandlerFunc {
	return s.handle(true, h)
}

func (s *Service) handleAny(h func(http.ResponseWriter, *http.Request, access.Person) error) http.HandlerFunc {
	return s.handle(false, h)
}

func (s *Service) handle(jsonOnly bool, h func(http.ResponseWriter, *http.Request, access.Person) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := func() error {
			user, err := s.Auth.Identify(w, r)
			if err != nil {
				return err
			}
			person, err := access.Load(r.Context(), s.DB, user)
			if err != nil {
				return err
			}
			if jsonOnly {
				if a := r.Header.Get("Accept"); a != "" && !strings.Contains(a, "application/json") && !strings.Contains(a, "*/*") && !strings.Contains(a, "application/*") {
					return httpapi.Fail(http.StatusNotAcceptable, "Servidora answers with application/json only.")
				}
			}
			if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
				return httpapi.Fail(http.StatusBadRequest, "The parameters in the address are not valid.")
			}
			return h(w, r, person)
		}()
		if err != nil {
			records.Refuse(w, r, err)
		}
	}
}

func parseWholeNumber(q url.Values, name string, otherwise, most int) (int, error) {
	raw := q.Get(name)
	if raw == "" {
		return otherwise, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > most {
		return 0, httpapi.Fail(http.StatusBadRequest, name+" must be a whole number from 0 to "+strconv.Itoa(most)+".")
	}
	return n, nil
}

func (s *Service) paginationLinks(r *http.Request, params url.Values, offset, limit, total int) string {
	if limit == 0 {
		return ""
	}
	base := s.Auth.Origin(r) + requestedPath(r) + "?"
	var all []string
	add := func(rel string, to int) {
		q := maps.Clone(params)
		q.Set("sysparm_offset", strconv.Itoa(to))
		q.Set("sysparm_limit", strconv.Itoa(limit))
		all = append(all, "<"+base+q.Encode()+`>;rel="`+rel+`"`)
	}
	add("first", 0)
	if offset > 0 {
		add("prev", max(offset-limit, 0))
	}
	if offset+limit < total {
		add("next", offset+limit)
	}
	if total >= 0 {
		add("last", max(total-1, 0)/limit*limit)
	}
	return strings.Join(all, ",")
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
