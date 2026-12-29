package compat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/catalog"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/requests"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	// DefaultCatalogID is the deterministic sys_id of Servidora's single service catalog.
	DefaultCatalogID          = "00000000000000000000000000000001"
	defaultCatalogTitle       = "Service Catalog"
	defaultCatalogDescription = "Servidora Service Catalog"
	defaultCatalogPageLimit   = 60
	maxCatalogPageLimit       = 1000
	maxCatalogSearchRunes     = 200
	maxOrderQuantity          = 50
)

// Same item visibility rule as internal/catalog (Q1): active item, active or
// unset category, and item role unset or held by caller (or admin).
const visibleItemSQL = ` FROM records.sc_cat_item i LEFT JOIN records.sc_category c ON c.id = i.category
	WHERE i.active AND coalesce(c.active, true) AND ($2 OR i.role IS NULL OR i.role = ANY($1::text[]::uuid[]))`

type scCatalogSummary struct {
	SysID         string `json:"sys_id"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	HasCategories bool   `json:"has_categories"`
	HasItems      bool   `json:"has_items"`
}

type scCategorySummary struct {
	SysID       string `json:"sys_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Active      bool   `json:"active"`
	Catalog     string `json:"catalog"`
	ItemsCount  int    `json:"items_count"`
}

type scCategoryRef struct {
	SysID string `json:"sys_id"`
	Title string `json:"title"`
}

type scCatalogRef struct {
	SysID string `json:"sys_id"`
	Title string `json:"title"`
}

type scVariableChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type scVariable struct {
	Name         string             `json:"name"`
	Label        string             `json:"label"`
	QuestionText string             `json:"question_text"`
	HelpText     string             `json:"help_text,omitempty"`
	Type         tables.Type        `json:"type"`
	FriendlyType tables.Type        `json:"friendly_type"`
	Mandatory    bool               `json:"mandatory"`
	MaxLength    int                `json:"max_length,omitempty"`
	Decimals     int                `json:"decimals,omitempty"`
	Reference    string             `json:"reference,omitempty"`
	Choices      []scVariableChoice `json:"choices,omitempty"`
}

type scItemSummary struct {
	SysID            string         `json:"sys_id"`
	Name             string         `json:"name"`
	ShortDescription string         `json:"short_description"`
	Description      string         `json:"description"`
	Active           bool           `json:"active"`
	Category         *scCategoryRef `json:"category,omitempty"`
	Catalogs         []scCatalogRef `json:"catalogs"`
}

type scItemDetail struct {
	scItemSummary
	Variables []scVariable `json:"variables"`
}

func (s *Service) catalogSummary(r *http.Request, p access.Person) (scCatalogSummary, error) {
	var catCount, itemCount int
	err := s.DB.QueryRow(r.Context(), `SELECT count(DISTINCT c.id), count(*)`+visibleItemSQL, p.Roles(), p.Everything()).Scan(&catCount, &itemCount)
	if err != nil {
		return scCatalogSummary{}, err
	}
	return scCatalogSummary{
		SysID:         DefaultCatalogID,
		Title:         defaultCatalogTitle,
		Description:   defaultCatalogDescription,
		HasCategories: catCount > 0,
		HasItems:      itemCount > 0,
	}, nil
}

func (s *Service) listCatalogs(w http.ResponseWriter, r *http.Request, p access.Person) error {
	q := r.URL.Query()
	limit, err := parseWholeNumber(q, "sysparm_limit", defaultCatalogPageLimit, maxCatalogPageLimit)
	if err != nil {
		return err
	}
	offset, err := parseWholeNumber(q, "sysparm_offset", 0, 1<<30)
	if err != nil {
		return err
	}
	cat, err := s.catalogSummary(r, p)
	if err != nil {
		return err
	}
	out := []scCatalogSummary{}
	if offset == 0 && limit > 0 {
		out = append(out, cat)
	}
	w.Header().Set("X-Total-Count", "1")
	httpapi.JSON(w, http.StatusOK, map[string]any{"result": out})
	return nil
}

func (s *Service) getCatalog(w http.ResponseWriter, r *http.Request, p access.Person) error {
	if strings.ToLower(r.PathValue("sys_id")) != DefaultCatalogID {
		return httpapi.Fail(http.StatusNotFound, "There is no such catalog.")
	}
	cat, err := s.catalogSummary(r, p)
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"result": cat})
	return nil
}

func (s *Service) listCatalogCategories(w http.ResponseWriter, r *http.Request, p access.Person) error {
	if strings.ToLower(r.PathValue("sys_id")) != DefaultCatalogID {
		return httpapi.Fail(http.StatusNotFound, "There is no such catalog.")
	}
	q := r.URL.Query()
	limit, err := parseWholeNumber(q, "sysparm_limit", defaultCatalogPageLimit, maxCatalogPageLimit)
	if err != nil {
		return err
	}
	offset, err := parseWholeNumber(q, "sysparm_offset", 0, 1<<30)
	if err != nil {
		return err
	}
	text := strings.TrimSpace(q.Get("sysparm_text"))
	if utf8.RuneCountInString(text) > maxCatalogSearchRunes {
		return httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("sysparm_text can have at most %d characters.", maxCatalogSearchRunes))
	}

	const base = visibleItemSQL + ` AND c.id IS NOT NULL AND ($3::text = '' OR strpos(lower(coalesce(c.name, '')), lower($3)) > 0 OR strpos(lower(coalesce(c.description, '')), lower($3)) > 0)`
	var total int
	if err := s.DB.QueryRow(r.Context(), "SELECT count(DISTINCT c.id)"+base, p.Roles(), p.Everything(), text).Scan(&total); err != nil {
		return err
	}
	rows, err := s.DB.Query(r.Context(), `SELECT replace(c.id::text, '-', ''), coalesce(c.name, ''), coalesce(c.description, ''), c.active, count(*)`+base+
		` GROUP BY c.id ORDER BY lower(c.name), c.id LIMIT $4 OFFSET $5`, p.Roles(), p.Everything(), text, limit, offset)
	if err != nil {
		return err
	}
	cats := []scCategorySummary{}
	var cat scCategorySummary
	_, err = pgx.ForEachRow(rows, []any{&cat.SysID, &cat.Title, &cat.Description, &cat.Active, &cat.ItemsCount}, func() error {
		cat.Catalog = DefaultCatalogID
		cats = append(cats, cat)
		return nil
	})
	if err != nil {
		return err
	}
	w.Header().Set("X-Total-Count", strconv.Itoa(total))
	httpapi.JSON(w, http.StatusOK, map[string]any{"result": cats})
	return nil
}

func (s *Service) getCategory(w http.ResponseWriter, r *http.Request, p access.Person) error {
	id := strings.ToLower(r.PathValue("sys_id"))
	if !records.IsID(id) {
		return httpapi.Fail(http.StatusNotFound, "There is no such category.")
	}
	var cat scCategorySummary
	err := s.DB.QueryRow(r.Context(), `SELECT replace(c.id::text, '-', ''), coalesce(c.name, ''), coalesce(c.description, ''), c.active,
		(SELECT count(*) FROM records.sc_cat_item i WHERE i.category = c.id AND i.active AND ($2 OR i.role IS NULL OR i.role = ANY($1::text[]::uuid[])))
		FROM records.sc_category c WHERE c.id = $3::uuid AND c.active AND ($2 OR EXISTS (SELECT 1`+visibleItemSQL+` AND i.category = $3::uuid))`,
		p.Roles(), p.Everything(), id).Scan(&cat.SysID, &cat.Title, &cat.Description, &cat.Active, &cat.ItemsCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.Fail(http.StatusNotFound, "There is no such category.")
	}
	if err != nil {
		return err
	}
	cat.Catalog = DefaultCatalogID
	httpapi.JSON(w, http.StatusOK, map[string]any{"result": cat})
	return nil
}

func (s *Service) listCatalogItems(w http.ResponseWriter, r *http.Request, p access.Person) error {
	q := r.URL.Query()
	limit, err := parseWholeNumber(q, "sysparm_limit", defaultCatalogPageLimit, maxCatalogPageLimit)
	if err != nil {
		return err
	}
	offset, err := parseWholeNumber(q, "sysparm_offset", 0, 1<<30)
	if err != nil {
		return err
	}
	text := strings.TrimSpace(q.Get("sysparm_text"))
	if utf8.RuneCountInString(text) > maxCatalogSearchRunes {
		return httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("sysparm_text can have at most %d characters.", maxCatalogSearchRunes))
	}
	catID := strings.ToLower(strings.TrimSpace(q.Get("sysparm_category")))
	if catID != "" && !records.IsID(catID) {
		return httpapi.Fail(http.StatusBadRequest, "sysparm_category must be a 32-character sys_id.")
	}
	if catalogFilter := strings.ToLower(strings.TrimSpace(q.Get("sysparm_catalog"))); catalogFilter != "" && catalogFilter != DefaultCatalogID {
		w.Header().Set("X-Total-Count", "0")
		httpapi.JSON(w, http.StatusOK, map[string]any{"result": []scItemSummary{}})
		return nil
	}

	const where = visibleItemSQL + ` AND ($3::text = '' OR i.category = nullif($3, '')::uuid)
		AND ($4::text = '' OR strpos(lower(coalesce(i.name, '')), lower($4)) > 0 OR strpos(lower(coalesce(i.short_description, '')), lower($4)) > 0)`
	var total int
	if err := s.DB.QueryRow(r.Context(), "SELECT count(*)"+where, p.Roles(), p.Everything(), catID, text).Scan(&total); err != nil {
		return err
	}
	rows, err := s.DB.Query(r.Context(), `SELECT replace(i.id::text, '-', ''), coalesce(i.name, ''), coalesce(i.short_description, ''),
		coalesce(i.description, ''), i.active, coalesce(replace(c.id::text, '-', ''), ''), coalesce(c.name, '')`+where+
		" ORDER BY lower(i.name), i.id LIMIT $5 OFFSET $6", p.Roles(), p.Everything(), catID, text, limit, offset)
	if err != nil {
		return err
	}
	items := []scItemSummary{}
	var it scItemSummary
	var cID, cName string
	_, err = pgx.ForEachRow(rows, []any{&it.SysID, &it.Name, &it.ShortDescription, &it.Description, &it.Active, &cID, &cName}, func() error {
		it.Catalogs = []scCatalogRef{{SysID: DefaultCatalogID, Title: defaultCatalogTitle}}
		if cID != "" {
			it.Category = &scCategoryRef{SysID: cID, Title: cName}
		} else {
			it.Category = nil
		}
		items = append(items, it)
		return nil
	})
	if err != nil {
		return err
	}
	w.Header().Set("X-Total-Count", strconv.Itoa(total))
	httpapi.JSON(w, http.StatusOK, map[string]any{"result": items})
	return nil
}

func mapQuestionsToVariables(questions []catalog.Question) []scVariable {
	vars := make([]scVariable, 0, len(questions))
	for _, q := range questions {
		v := scVariable{
			Name:         q.Name,
			Label:        q.Label,
			QuestionText: q.Label,
			HelpText:     q.Hint,
			Type:         q.Type,
			FriendlyType: q.Type,
			Mandatory:    q.Mandatory,
			MaxLength:    q.MaxLength,
			Decimals:     q.Decimals,
			Reference:    q.Table,
		}
		for _, ch := range q.Choices {
			if ch.Active {
				v.Choices = append(v.Choices, scVariableChoice{Value: ch.Value, Label: ch.Label})
			}
		}
		vars = append(vars, v)
	}
	return vars
}

func (s *Service) getCatalogItem(w http.ResponseWriter, r *http.Request, p access.Person) error {
	id := strings.ToLower(r.PathValue("sys_id"))
	if !records.IsID(id) {
		return httpapi.Fail(http.StatusNotFound, "This item doesn't exist, or you can't see it.")
	}
	var detail scItemDetail
	var cID, cName string
	var questions []catalog.Question
	err := s.DB.QueryRow(r.Context(), `SELECT replace(i.id::text, '-', ''), coalesce(i.name, ''), coalesce(i.short_description, ''),
		coalesce(i.description, ''), i.active, coalesce(replace(c.id::text, '-', ''), ''), coalesce(c.name, ''),
		coalesce((SELECT questions FROM catalog_questions WHERE item_id = i.id), '[]')`+visibleItemSQL+` AND i.id = $3::uuid`,
		p.Roles(), p.Everything(), id).
		Scan(&detail.SysID, &detail.Name, &detail.ShortDescription, &detail.Description, &detail.Active, &cID, &cName, &questions)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.Fail(http.StatusNotFound, "This item doesn't exist, or you can't see it.")
	}
	if err != nil {
		return err
	}
	detail.Catalogs = []scCatalogRef{{SysID: DefaultCatalogID, Title: defaultCatalogTitle}}
	if cID != "" {
		detail.Category = &scCategoryRef{SysID: cID, Title: cName}
	}
	detail.Variables = mapQuestionsToVariables(questions)
	httpapi.JSON(w, http.StatusOK, map[string]any{"result": detail})
	return nil
}

type orderPayload struct {
	Quantity     any            `json:"sysparm_quantity"`
	RequestedFor string         `json:"sysparm_requested_for"`
	Variables    map[string]any `json:"variables"`
}

func parseOrderQuantity(raw any) (int, error) {
	if raw == nil {
		return 1, nil
	}
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 1, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxOrderQuantity {
			return 0, httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("sysparm_quantity must be a whole number from 1 to %d.", maxOrderQuantity))
		}
		return n, nil
	case json.Number:
		n, err := v.Int64()
		if err != nil || n < 1 || n > maxOrderQuantity {
			return 0, httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("sysparm_quantity must be a whole number from 1 to %d.", maxOrderQuantity))
		}
		return int(n), nil
	case float64:
		n := int(v)
		if float64(n) != v || n < 1 || n > maxOrderQuantity {
			return 0, httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("sysparm_quantity must be a whole number from 1 to %d.", maxOrderQuantity))
		}
		return n, nil
	default:
		return 0, httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("sysparm_quantity must be a whole number from 1 to %d.", maxOrderQuantity))
	}
}

func coerceVariables(raw map[string]any) (map[string]string, error) {
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		switch tv := v.(type) {
		case nil:
			out[k] = ""
		case string:
			out[k] = tv
		case bool:
			out[k] = strconv.FormatBool(tv)
		case json.Number:
			out[k] = tv.String()
		case float64:
			out[k] = strconv.FormatFloat(tv, 'f', -1, 64)
		default:
			return nil, httpapi.Invalid(map[string]string{"variables." + k: "Send text, a number, or true/false."})
		}
	}
	return out, nil
}

func decodeOrderPayload(w http.ResponseWriter, r *http.Request) (int, string, map[string]string, error) {
	if r.Body == nil || r.ContentLength == 0 {
		return 1, "", map[string]string{}, nil
	}
	body, err := decodeJSONBody(w, r, 1<<20)
	if err != nil {
		return 0, "", nil, err
	}
	obj, ok := body.(map[string]any)
	if !ok {
		return 0, "", nil, httpapi.Fail(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	qty, err := parseOrderQuantity(obj["sysparm_quantity"])
	if err != nil {
		return 0, "", nil, err
	}
	reqFor := ""
	if rawFor, exists := obj["sysparm_requested_for"]; exists && rawFor != nil {
		s, ok := rawFor.(string)
		if !ok {
			return 0, "", nil, httpapi.Invalid(map[string]string{"sysparm_requested_for": "Send a user sys_id."})
		}
		reqFor = strings.ToLower(strings.TrimSpace(s))
	}
	var vars map[string]string
	if rawVars, exists := obj["variables"]; exists && rawVars != nil {
		m, ok := rawVars.(map[string]any)
		if !ok {
			return 0, "", nil, httpapi.Invalid(map[string]string{"variables": "Variables must be a JSON object."})
		}
		vars, err = coerceVariables(m)
		if err != nil {
			return 0, "", nil, err
		}
	} else {
		vars = map[string]string{}
	}
	return qty, reqFor, vars, nil
}

func (s *Service) orderNow(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	itemID := strings.ToLower(r.PathValue("sys_id"))
	if !records.IsID(itemID) {
		return httpapi.Fail(http.StatusNotFound, "This item doesn't exist, or you can't see it.")
	}
	qty, reqFor, vars, err := decodeOrderPayload(w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}

	items := make([]requests.OrderItem, qty)
	for i := range qty {
		items[i] = requests.OrderItem{Item: itemID, Answers: vars}
	}

	var placed requests.Placed
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		// Verify the item exists and is visible first so an invisible item
		// returns 404 (matching ServiceNow Service Catalog API).
		if _, err := catalog.Ask(ctx, tx, p, itemID); err != nil {
			return err
		}
		var err error
		placed, err = s.Requests.Place(ctx, tx, c, p, reqFor, items)
		return err
	})
	if err != nil {
		return err
	}
	res := map[string]any{
		"sys_id":         placed.ID,
		"number":         placed.Number,
		"request_id":     placed.ID,
		"request_number": placed.Number,
		"table":          "sc_request",
	}
	if len(placed.ItemIDs) > 0 {
		res["request_item_id"] = placed.ItemIDs[0]
		res["request_item_number"] = placed.ItemNumbers[0]
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"result": res})
	return nil
}

type cartItemView struct {
	CartItemID string            `json:"cart_item_id"`
	ItemID     string            `json:"item_id"`
	ItemName   string            `json:"item_name"`
	Quantity   int               `json:"quantity"`
	Variables  map[string]string `json:"variables"`
}

func (s *Service) addToCart(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	itemID := strings.ToLower(r.PathValue("sys_id"))
	if !records.IsID(itemID) {
		return httpapi.Fail(http.StatusNotFound, "This item doesn't exist, or you can't see it.")
	}
	qty, reqFor, vars, err := decodeOrderPayload(w, r)
	if err != nil {
		return err
	}
	if reqFor != "" && !records.IsID(reqFor) {
		return httpapi.Invalid(map[string]string{"sysparm_requested_for": "Send a user sys_id."})
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}

	var cartItemID string
	var items []cartItemView
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := requests.ValidateItemAnswers(ctx, tx, c, p, itemID, vars); err != nil {
			return err
		}
		if reqFor != "" {
			if yes, err := records.Readable(ctx, tx, c, "sys_user", reqFor, p); err != nil {
				return err
			} else if !yes {
				return httpapi.Invalid(map[string]string{"sysparm_requested_for": "There is no such person."})
			}
		}
		if err := lockCart(ctx, tx, p.ID); err != nil {
			return err
		}
		var existingQty int
		if err := tx.QueryRow(ctx, "SELECT coalesce(sum(quantity), 0) FROM compat_catalog_cart WHERE user_id = $1::uuid", p.ID).Scan(&existingQty); err != nil {
			return err
		}
		if existingQty+qty > maxOrderQuantity {
			return httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("Your cart can hold at most %d items.", maxOrderQuantity))
		}
		if err := tx.QueryRow(ctx, `INSERT INTO compat_catalog_cart (user_id, item_id, quantity, answers, requested_for)
			VALUES ($1::uuid, $2::uuid, $3, $4, (SELECT requested_for FROM compat_catalog_cart WHERE user_id = $1::uuid LIMIT 1)) RETURNING replace(id::text, '-', '')`,
			p.ID, itemID, qty, vars).Scan(&cartItemID); err != nil {
			return err
		}
		if reqFor != "" {
			// A cart becomes one request, so it is for one person.
			if _, err := tx.Exec(ctx, "UPDATE compat_catalog_cart SET requested_for = $2::uuid WHERE user_id = $1::uuid", p.ID, reqFor); err != nil {
				return err
			}
		}
		items, err = readCartItems(ctx, tx, p)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"result": map[string]any{
			"cart_id":      p.ID,
			"cart_item_id": cartItemID,
			"items":        items,
		},
	})
	return nil
}

// lockCart keeps two requests from changing the same cart at once: one could
// otherwise empty it with something in it that the other just added.
func lockCart(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('compat_catalog_cart' || $1, 0))", userID)
	return err
}

// readCartItems leaves out the names of items that the person can't see any more.
func readCartItems(ctx context.Context, tx pgx.Tx, p access.Person) ([]cartItemView, error) {
	rows, err := tx.Query(ctx, `SELECT replace(e.id::text, '-', ''), replace(e.item_id::text, '-', ''),
		coalesce((SELECT i.name`+visibleItemSQL+` AND i.id = e.item_id), ''), e.quantity, e.answers
		FROM compat_catalog_cart e
		WHERE e.user_id = $3::uuid
		ORDER BY e.created_at, e.id`, p.Roles(), p.Everything(), p.ID)
	if err != nil {
		return nil, err
	}
	items := []cartItemView{}
	var it cartItemView
	_, err = pgx.ForEachRow(rows, []any{&it.CartItemID, &it.ItemID, &it.ItemName, &it.Quantity, &it.Variables}, func() error {
		if it.Variables == nil {
			it.Variables = map[string]string{}
		}
		items = append(items, it)
		return nil
	})
	return items, err
}

func (s *Service) getCart(w http.ResponseWriter, r *http.Request, p access.Person) error {
	var items []cartItemView
	err := pgx.BeginTxFunc(r.Context(), s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		items, err = readCartItems(r.Context(), tx, p)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"result": map[string]any{
			"cart_id": p.ID,
			"items":   items,
		},
	})
	return nil
}

func (s *Service) submitCartOrder(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	_, reqFor, _, err := decodeOrderPayload(w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}

	var placed requests.Placed
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		if err := lockCart(ctx, tx, p.ID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT replace(item_id::text, '-', ''), quantity, answers, coalesce(replace(requested_for::text, '-', ''), '')
			FROM compat_catalog_cart WHERE user_id = $1::uuid ORDER BY created_at, id`, p.ID)
		if err != nil {
			return err
		}
		var orderItems []requests.OrderItem
		var itemID string
		var qty int
		var answers map[string]string
		var cartFor string
		_, err = pgx.ForEachRow(rows, []any{&itemID, &qty, &answers, &cartFor}, func() error {
			for range qty {
				orderItems = append(orderItems, requests.OrderItem{Item: itemID, Answers: answers})
			}
			return nil
		})
		if err != nil {
			return err
		}
		if len(orderItems) == 0 {
			return httpapi.Fail(http.StatusBadRequest, "Your cart is empty.")
		}
		if reqFor != "" {
			cartFor = reqFor
		}
		placed, err = s.Requests.Place(ctx, tx, c, p, cartFor, orderItems)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "DELETE FROM compat_catalog_cart WHERE user_id = $1::uuid", p.ID)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"result": map[string]any{
			"sys_id":         placed.ID,
			"number":         placed.Number,
			"request_id":     placed.ID,
			"request_number": placed.Number,
			"table":          "sc_request",
		},
	})
	return nil
}

func (s *Service) emptyCart(w http.ResponseWriter, r *http.Request, p access.Person) error {
	cartID := strings.ToLower(strings.TrimSpace(r.PathValue("cart_id")))
	if cartID != p.ID && cartID != "default" {
		return httpapi.Fail(http.StatusNotFound, "There is no such cart.")
	}
	if _, err := s.DB.Exec(r.Context(), "DELETE FROM compat_catalog_cart WHERE user_id = $1::uuid", p.ID); err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"result": map[string]any{"cart_id": p.ID, "items": []cartItemView{}}})
	return nil
}
