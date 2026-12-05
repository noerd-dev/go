package noerd

import (
	"crypto/rand"
	"math"
	"strconv"
	"strings"
)

// The list screen: a YAML list config (`lists/{name}.yml`) over a resource
// (PHP `NoerdList` + `NoerdListPresentation`).

var perPageOptions = []any{int64(10), int64(25), int64(50), int64(100), int64(200)}

const maxPerPage = 200

// ListOptions say how a list opens its records.
type ListOptions struct {
	DetailRoute     string
	DetailComponent string
	// Relations are mount arguments handed to the resource as constraints (`customerId`).
	Relations []string
	// SessionRelations take a relation from the session when the list was opened without it.
	SessionRelations [][2]string
	SelectEvent      string
	ExposeDetail     bool
	// State adds state roots, placed before `perPage`.
	State func(cx *Cx) *Obj
	// Writable are extra writable state roots.
	Writable []string
	// URLBindings are state roots the page URL carries besides the list's own.
	URLBindings *Obj
	// Call runs an action first; true when it handled it.
	Call func(cx *Cx, method string, params []any) (bool, error)
	// Filters are the header filters of the list.
	Filters func(cx *Cx) ([]ListFilter, error)
	// Config is the YAML config of the list (`lists/{name}.yml` by default).
	Config func(cx *Cx, name string) any
}

// ListFilter is a header filter: a picklist or a date range over a column.
type ListFilter struct {
	Label   string
	Column  string
	Kind    string
	Options [][2]string
	Default *string
}

func (s *listScreen) filters(cx *Cx) ([]ListFilter, error) {
	if s.options.Filters == nil {
		return nil, nil
	}
	return s.options.Filters(cx)
}

// RegisterList registers the list screen name over resource.
func RegisterList(name string, resource Resource, options ListOptions) {
	RegisterScreen(name, &listScreen{name: name, resource: resource, options: options})
}

type listScreen struct {
	BaseScreen
	name     string
	resource Resource
	options  ListOptions
}

func picklistOptions(layout any, out *Obj) {
	for _, field := range AsList(Get(layout, "fields")) {
		if HasPath(field, "fields") {
			picklistOptions(field, out)
			continue
		}
		name, ok := Get(field, "name").(string)
		if !ok {
			continue
		}
		if StrAt(field, "type") == "select" && len(AsList(Get(field, "options"))) > 0 {
			out.Set(strings.TrimPrefix(name, "detailData."), Get(field, "options"))
		}
	}
}

func identifier(text string) string {
	var b strings.Builder
	for _, c := range text {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// CellText is the text of an untyped cell value.
func CellText(value any) string {
	switch x := value.(type) {
	case nil:
		return ""
	case bool:
		if x {
			return "1"
		}
		return ""
	case []any:
		var parts []string
		for _, item := range x {
			switch item.(type) {
			case nil, []any, *Obj:
				continue
			}
			if item == false || item == "" {
				continue
			}
			parts = append(parts, Scalar(item))
		}
		return strings.Join(parts, ", ")
	case *Obj:
		var parts []string
		for _, key := range x.Keys() {
			item := x.Get(key)
			if IsString(item) || IsNumber(item) {
				if text := Scalar(item); text != "" {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, ", ")
	}
	return Scalar(value)
}

// Truthy reports whether a raw column value reads as true.
func Truthy(value any) bool {
	switch x := value.(type) {
	case bool:
		return x
	case int64:
		return x == 1
	case float64:
		return x == 1
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "1", "true", "yes", "on":
			return true
		}
	}
	return false
}

func badgeWithText(value any) *Obj {
	if o, ok := value.(*Obj); ok {
		variant := StrAt(o, "variant")
		if variant == "" {
			variant = "primary"
		}
		return O("badge", CellText(o.Get("badge")), "variant", variant, "text", CellText(o.Get("text")))
	}
	return O("badge", "", "variant", "primary", "text", CellText(value))
}

func coloredText(value any) *Obj {
	o, styled := value.(*Obj)
	get := func(key string) any {
		if styled {
			return o.Get(key)
		}
		if key == "text" {
			return value
		}
		return nil
	}
	iconClass := StrAt(o, "iconClass")
	if iconClass == "" {
		iconClass = "text-gray-500"
	}
	return O("text", CellText(get("text")), "class", Scalar(get("class")), "prefix", CellText(get("prefix")), "prefixClass", Scalar(get("prefixClass")),
		"icon", nilIfEmpty(Scalar(get("icon"))), "iconClass", iconClass, "styled", styled)
}

func previewOf(value any) any {
	if s, ok := value.(string); ok {
		value = O("url", s)
	}
	url, icon := textOf(value, "url"), textOf(value, "icon")
	if url == "" && icon == "" {
		return nil
	}
	class := textOf(value, "class")
	if class == "" {
		class = "bg-gray-100 text-gray-500"
	}
	return O("url", nilIfEmpty(url), "icon", nilIfEmpty(icon), "class", class, "label", textOf(value, "label"))
}

func badgeLabel(value, options any) string {
	text := CellText(value)
	switch x := options.(type) {
	case []any:
		for _, option := range x {
			if row := AsObj(option); row != nil && Scalar(row.Get("value")) == text {
				return CellText(Or(row.Get("label"), row.Get("value")))
			}
		}
	case *Obj:
		if v, ok := x.Lookup(text); ok {
			return CellText(v)
		}
	}
	return text
}

// FormatCell is the display text of value for a column.
func FormatCell(cx *Cx, value, column any) string {
	locale := cx.Locale()
	kind := StrAt(column, "type")
	if kind == "" {
		kind = "text"
	}
	switch kind {
	case "currency":
		if amount, ok := Numeric(value); ok {
			return FormatCurrency(amount, "EUR", locale)
		}
		return CellText(value)
	case "date":
		return FormatDate(value, locale)
	case "datetime":
		return FormatDateTime(value, locale)
	case "time":
		return FormatTime(value, locale)
	case "number":
		if n, ok := Numeric(value); ok {
			return FormatNumber(n, 2, locale)
		}
		return CellText(value)
	case "bool":
		if Truthy(value) {
			return cx.T("Yes")
		}
		return cx.T("No")
	case "boolCheck":
		if Truthy(value) {
			return cx.T("Yes")
		}
		return ""
	case "badge":
		return cx.T(badgeLabel(value, Get(column, "options")))
	case "badgeWithText":
		b := badgeWithText(value)
		return joinNonEmpty(StrAt(b, "badge"), StrAt(b, "text"))
	case "coloredText":
		c := coloredText(value)
		return joinNonEmpty(strings.TrimSpace(StrAt(c, "prefix")), StrAt(c, "text"))
	case "preview":
		return StrAt(previewOf(value), "url")
	}
	return CellText(value)
}

func joinNonEmpty(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " ")
}

func (s *listScreen) pairedDetail() (string, bool) {
	if strings.HasSuffix(s.options.DetailComponent, "-detail") {
		return s.options.DetailComponent, true
	}
	return PairedDetail(s.name)
}

func (s *listScreen) config(cx *Cx) any {
	var config any
	if s.options.Config != nil {
		config = Clone(s.options.Config(cx, s.name))
	} else {
		config = Clone(ListConfig(s.name))
	}
	picklists := NewObj()
	if detail, ok := s.pairedDetail(); ok {
		picklistOptions(DetailConfig(detail), picklists)
	}
	for _, raw := range AsList(Get(config, "columns")) {
		column := AsObj(raw)
		if column == nil {
			continue
		}
		field := StrAt(column, "field")
		if options, ok := picklists.Lookup(field); ok && !column.Has("options") && (StrAt(column, "type") == "" || StrAt(column, "type") == "text") && !column.Has("method") {
			column.Set("type", "badge")
			column.Set("options", options)
		}
		if !column.Has("type") {
			if typer, ok := s.resource.(ColumnTyper); ok {
				if kind := typer.ColumnType(field); kind != "" {
					column.Set("type", kind)
				}
			}
		}
		if !column.Has("align") && (StrAt(column, "type") == "number" || StrAt(column, "type") == "currency") {
			column.Set("align", "right")
		}
	}
	return config
}

func listColumns(config any) []*Obj {
	var out []*Obj
	for _, raw := range AsList(Get(config, "columns")) {
		if column := AsObj(raw); column != nil {
			out = append(out, column)
		}
	}
	return out
}

func (s *listScreen) sortKey() string { return "listSort." + s.name }

func (s *listScreen) notSortable(config any) []string {
	allowed := s.resource.Columns()
	var fields []string
	for _, f := range AsList(Get(config, "notSortableColumns")) {
		fields = append(fields, Scalar(f))
	}
	for _, column := range listColumns(config) {
		field := StrAt(column, "field")
		if !contains(allowed, field) || StrAt(column, "type") == "preview" {
			fields = append(fields, field)
		}
	}
	return fields
}

func isSortable(field string, notSortable []string) bool {
	return field != "action" && !strings.Contains(field, ".") && !contains(notSortable, field)
}

// FilterColumner names the columns a list header may filter by when they are not all of Columns.
type FilterColumner interface {
	FilterColumns() []string
}

func (s *listScreen) filterable(config any) []string {
	allowed := s.resource.Columns()
	if f, ok := s.resource.(FilterColumner); ok {
		allowed = f.FilterColumns()
	}
	var out []string
	for _, column := range listColumns(config) {
		field := StrAt(column, "field")
		if field != "" && field != "action" && contains(allowed, field) {
			out = append(out, field)
		}
	}
	return out
}

func (s *listScreen) relations(cx *Cx) *Obj {
	relations := NewObj()
	if given := AsObj(cx.Param("relations")); given != nil {
		relations.Extend(given)
	}
	for _, key := range s.options.Relations {
		value := cx.Param(key)
		if value == nil {
			value = cx.Get(key)
		}
		if value != nil {
			relations.Set(key, value)
		}
	}
	for _, pair := range s.options.SessionRelations {
		if !relations.Has(pair[0]) {
			if value := cx.Session().Get(pair[1]); value != nil {
				relations.Set(pair[0], Norm(value))
			}
		}
	}
	return relations
}

func (s *listScreen) query(cx *Cx) ListQuery {
	perPage, ok := cx.Int("perPage")
	if !ok {
		perPage = 50
	}
	perPage = min(max(perPage, 1), maxPerPage)
	if cx.Bool("minimal") {
		limit, ok := cx.Int("minimalLimit")
		if !ok {
			limit = 5
		}
		perPage = max(limit, 1)
	}
	filters := NewObj()
	given := AsObj(cx.Get("listFilters"))
	for _, key := range given.Keys() {
		if v := given.Get(key); v != nil && v != "" {
			filters.Set(key, v)
		}
	}
	page, ok := cx.Int("currentPage")
	if !ok {
		page = 1
	}
	if cx.Bool("minimal") {
		page = 1
	}
	columnFilters := AsObj(cx.Get("listColumnFilters"))
	if columnFilters == nil {
		columnFilters = NewObj()
	}
	return ListQuery{
		TenantID:      cx.TenantID,
		Search:        cx.String("search"),
		SortField:     cx.String("sortField"),
		SortAsc:       cx.Bool("sortAsc"),
		Page:          max(page, 1),
		PerPage:       perPage,
		ColumnFilters: columnFilters,
		Relations:     s.relations(cx),
		Filters:       filters,
		Locale:        cx.Locale(),
	}
}

func (s *listScreen) openRecord(cx *Cx, id any) {
	if cx.String("listActionMethod") == "selectAction" {
		s.selectRecord(cx, id)
		return
	}
	if id == nil && s.options.DetailRoute == "" && s.options.DetailComponent == "" {
		return
	}
	arguments := O("modelId", id)
	if relations := s.relations(cx); relations.Len() > 0 {
		arguments.Set("relations", relations)
	}
	var route, component any
	if _, ok := RouteNamed(s.options.DetailRoute); s.options.DetailRoute != "" && ok {
		route = s.options.DetailRoute
	} else {
		component = nilIfEmpty(s.options.DetailComponent)
	}
	OpenModal(cx, route, component, arguments)
}

func (s *listScreen) selectRecord(cx *Cx, id any) {
	context := cx.String("context")
	if text, ok := id.(string); ok {
		if n, err := strconv.ParseInt(text, 10, 64); err == nil {
			id = n
		}
	}
	cx.Dispatch("noerdRelationSelected", []any{id, context})
	if s.options.SelectEvent != "" {
		cx.Dispatch(s.options.SelectEvent, []any{id, context})
	}
	cx.Dispatch("closeTopModal", []any{})
}

func (s *listScreen) rememberSort(cx *Cx) {
	SessPut(cx.Session(), s.sortKey(), O("field", cx.String("sortField"), "asc", cx.Bool("sortAsc")))
}

func (s *listScreen) pageURL(cx *Cx, page int64) string {
	query := NewObj()
	if search := cx.String("search"); search != "" {
		query.Set("search", search)
	}
	query.Set("page", page)
	return cx.URL(cx.Path + "?" + BuildQuery(query))
}

func (s *listScreen) visibleIDs(cx *Cx) ([]any, error) {
	page, err := s.resource.List(cx, s.query(cx))
	if err != nil {
		return nil, err
	}
	var ids []any
	for _, row := range page.Rows {
		if id, ok := row.Lookup("id"); ok {
			if n, ok := AsInt(id); ok {
				id = n
			}
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (s *listScreen) deleteSelected(cx *Cx) error {
	declared := false
	for _, action := range AsList(Get(s.config(cx), "bulkActions")) {
		if StrAt(action, "action") == "deleteSelected" {
			declared = true
		}
	}
	if !declared {
		return nil
	}
	refused := []any{}
	for _, id := range AsList(cx.Get("selectedRecordIds")) {
		n, ok := AsInt(id)
		if !ok {
			continue
		}
		reason, err := s.resource.Delete(cx, n)
		if err != nil {
			return err
		}
		if reason != "" {
			refused = append(refused, id)
			cx.Error("delete", reason)
		}
	}
	cx.Set("selectedRecordIds", refused)
	cx.Dispatch("refreshList-"+s.name, []any{})
	return nil
}

func presentColumnFilter(cx *Cx, column *Obj, value string) *Obj {
	kind := StrAt(column, "type")
	if kind == "" {
		kind = "text"
	}
	options := []any{}
	for _, option := range AsList(column.Get("options")) {
		if row := AsObj(option); row != nil {
			options = append(options, O("value", Scalar(row.Get("value")), "label", cx.T(Scalar(Or(row.Get("label"), row.Get("value"))))))
		} else {
			options = append(options, O("value", Scalar(option), "label", cx.T(Scalar(option))))
		}
	}
	var emptiness any
	switch strings.TrimSpace(value) {
	case "=", "empty":
		emptiness = "empty"
	case "!=", "!empty", "notempty":
		emptiness = "notEmpty"
	}
	filterKind := "text"
	if kind == "bool" || kind == "boolCheck" {
		filterKind = "bool"
	} else if len(options) > 0 {
		filterKind = "options"
	}
	placeholder := "e.g. =value or text"
	switch kind {
	case "number", "currency":
		placeholder = "e.g. >0 or <=10"
	case "date", "datetime":
		placeholder = "e.g. >=2026-01-01"
	}
	return O("kind", filterKind, "value", value, "active", value != "", "emptiness", emptiness, "options", options, "placeholder", cx.T(placeholder))
}

func presentTarget(config any, arguments *Obj) any {
	route := textOf(config, "modalRoute")
	if _, ok := RouteNamed(route); route != "" && ok {
		return O("kind", "route", "route", route, "component", nilIfEmpty(textOf(config, "modalComponent")), "arguments", MapValue(arguments))
	}
	if component := textOf(config, "modalComponent"); component != "" {
		return O("kind", "component", "component", component, "arguments", MapValue(arguments))
	}
	return nil
}

func declaresModal(config any) bool {
	return HasPath(config, "modalRoute") || HasPath(config, "modalComponent")
}

func presentHeaderAction(cx *Cx, action any, index any) *Obj {
	target := presentTarget(action, ObjectOf(Get(action, "arguments")))
	if target == nil {
		method := identifier(StrAt(action, "action"))
		if method == "" {
			return nil
		}
		target = O("kind", "method", "method", method, "params", []any{nil, []any{}})
	}
	return O("index", index, "label", cx.T(StrAt(action, "label")), "heroicon", Get(action, "heroicon"), "target", target)
}

func presentRowActions(cx *Cx, actions any, id string) any {
	list := AsList(actions)
	if len(list) == 0 {
		return nil
	}
	out := []any{}
	for _, action := range list {
		if AsObj(action) == nil {
			continue
		}
		target := presentTarget(action, O("modelId", id))
		if declaresModal(action) && target == nil {
			continue
		}
		if target == nil {
			target = O("kind", "method", "method", identifier(StrAt(action, "action")), "params", []any{id})
		}
		var confirm any
		if c, ok := Get(action, "confirm").(string); ok {
			confirm = cx.T(c)
		}
		out = append(out, O("label", cx.T(StrAt(action, "label")), "heroicon", Get(action, "heroicon"), "target", target, "confirm", confirm))
	}
	return out
}

func presentCell(cx *Cx, column *Obj, row *Obj, id string) *Obj {
	field := StrAt(column, "field")
	kind := StrAt(column, "type")
	if kind == "" {
		kind = "text"
	}
	value := DataGet(row, field)
	action := identifier(StrAt(column, "action"))
	if action == "" {
		action = "openListRow"
	}
	switch field {
	case "action":
		return O("kind", "rowActions", "actions", presentRowActions(cx, column.Get("actions"), id))
	case "selectAction", "deleteAction", "secondAction":
		return O("kind", field, "action", action, "label", cx.T(StrAt(column, "label")))
	}
	cell := O("kind", kind, "action", action)
	switch kind {
	case "bool", "boolCheck":
		cell.Set("truthy", Truthy(value))
	case "date", "datetime":
		text := ""
		if CellText(value) != "" {
			text = FormatCell(cx, value, column)
		}
		cell.Set("text", text)
	case "number", "currency", "badge", "relationBadge", "customAttribute":
		cell.Set("text", FormatCell(cx, value, column))
	case "checkbox":
		model := StrAt(column, "wireModel") + "." + id
		if f := StrAt(column, "wireModelField"); f != "" {
			model += "." + f
		}
		cell.Set("applicable", row.Has(field))
		cell.Set("model", model)
		cell.Set("live", IsTrue(column, "live"))
	case "badgeWithText":
		cell.Set("badgeWithText", badgeWithText(value))
	case "relationLink":
		idField := StrAt(column, "idField")
		if idField == "" {
			idField = "id"
		}
		param := StrAt(column, "idParam")
		if param == "" {
			param = "modelId"
		}
		cell.Set("text", CellText(value))
		cell.Set("target", presentTarget(column, O(param, DataGet(row, idField))))
	case "preview":
		cell.Set("preview", previewOf(value))
	case "coloredText":
		cell.Set("coloredText", coloredText(value))
		if method := StrAt(column, "wireClick"); method != "" {
			clickField := StrAt(column, "wireClickField")
			if clickField == "" {
				clickField = "id"
			}
			cell.Set("click", O("method", identifier(method), "param", DataGet(row, clickField)))
		}
	default:
		cell.Set("kind", "text")
		inputType := "text"
		switch kind {
		case "text", "email", "tel", "url":
			inputType = kind
		}
		cell.Set("inputType", inputType)
		cell.Set("text", CellText(value))
	}
	return cell
}

func pagesWindow(current, last int64) []any {
	var pages []any
	add := func(from, to int64) {
		for n := from; n <= to; n++ {
			pages = append(pages, n)
		}
	}
	switch {
	case last <= 13:
		add(1, last)
	case current <= 7:
		add(1, 10)
		pages = append(pages, nil)
		add(last-1, last)
	case current > last-7:
		pages = append(pages, int64(1), int64(2), nil)
		add(last-9, last)
	default:
		pages = append(pages, int64(1), int64(2), nil)
		add(current-3, current+3)
		pages = append(pages, nil)
		add(last-1, last)
	}
	return pages
}

func (s *listScreen) presentPagination(cx *Cx, query ListQuery, total int64, count int) *Obj {
	locale := cx.Locale()
	offset := (query.Page - 1) * query.PerPage
	last := max(int64(math.Ceil(float64(total)/float64(query.PerPage))), 1)
	current := query.Page
	var from, to any
	if count > 0 {
		from, to = offset+1, offset+int64(count)
	}
	prev := func() (any, any) {
		if current > 1 {
			return s.pageURL(cx, current-1), current - 1
		}
		return nil, nil
	}
	prevURL, prevPage := prev()
	links := []any{O("url", prevURL, "label", "« Previous", "page", prevPage, "active", false)}
	for _, n := range pagesWindow(current, last) {
		if n == nil {
			links = append(links, O("url", nil, "label", "...", "page", nil, "active", false))
			continue
		}
		page := n.(int64)
		links = append(links, O("url", s.pageURL(cx, page), "label", strconv.FormatInt(page, 10), "page", page, "active", page == current))
	}
	var nextURL, nextPage any
	if current < last {
		nextURL, nextPage = s.pageURL(cx, current+1), current+1
	}
	links = append(links, O("url", nextURL, "label", "Next »", "page", nextPage, "active", false))
	number := func(v any) string {
		f, _ := AsFloat(v)
		return FormatNumber(f, 0, locale)
	}
	summary := cx.T(":from-:to of :total")
	summary = strings.ReplaceAll(summary, ":from", number(from))
	summary = strings.ReplaceAll(summary, ":total", number(total))
	summary = strings.ReplaceAll(summary, ":to", number(to))
	return O(
		"pageName", "page", "currentPage", current, "lastPage", last, "perPage", query.PerPage, "total", total, "count", count,
		"from", from, "to", to, "onFirstPage", current <= 1, "hasMorePages", current < last, "summary", summary, "links", links,
		"perPageOptions", perPageOptions,
	)
}

func presentBulkActions(cx *Cx, config any) []any {
	out := []any{}
	for _, action := range AsList(Get(config, "bulkActions")) {
		if AsObj(action) == nil {
			continue
		}
		method, params := identifier(StrAt(action, "action")), []any{}
		if name := StrAt(action, "resourceAction"); name != "" && identifier(name) == name {
			method, params = "runResourceBulkAction", []any{name}
		}
		if method == "" {
			continue
		}
		variant := textOf(action, "style")
		if variant == "" {
			variant = "primary"
		}
		var confirm any
		if c := textOf(action, "confirm"); c != "" {
			confirm = cx.T(c)
		}
		out = append(out, O("label", cx.T(StrAt(action, "label")), "variant", variant, "heroicon", Get(action, "heroicon"), "method", method, "params", params, "confirm", confirm))
	}
	return out
}

func presentGridCards(cx *Cx, columns []*Obj, rows []*Obj) []any {
	out := []any{}
	for position, row := range rows {
		cells := []any{}
		var picture any
		for _, column := range columns {
			field := StrAt(column, "field")
			if field == "action" {
				continue
			}
			if StrAt(column, "type") == "preview" {
				if picture == nil {
					picture = previewOf(DataGet(row, field))
				}
				continue
			}
			if text := FormatCell(cx, DataGet(row, field), column); text != "" {
				kind := StrAt(column, "type")
				cells = append(cells, O("text", text, "isBadge", kind == "badge" || kind == "relationBadge"))
			}
		}
		id := CellText(DataGet(row, "id"))
		key := id
		if key == "" {
			key = strconv.Itoa(position)
		}
		out = append(out, O("key", key, "position", position, "id", id, "preview", picture, "cells", cells))
	}
	return out
}

func (s *listScreen) presentMinimal(cx *Cx, columns []*Obj, rows []*Obj, total int64) *Obj {
	table := columns
	if wanted := AsList(cx.Get("minimalColumns")); len(wanted) > 0 {
		table = nil
		for _, field := range wanted {
			for _, column := range columns {
				if StrAt(column, "field") == Scalar(field) {
					table = append(table, column)
					break
				}
			}
		}
	}
	presented := []any{}
	for position, row := range rows {
		cells := []any{}
		for _, column := range table {
			value := DataGet(row, StrAt(column, "field"))
			kind := StrAt(column, "type")
			cell := O("text", FormatCell(cx, value, column), "isBadge", kind == "badge" || kind == "relationBadge")
			if kind == "preview" {
				cell.Set("preview", previewOf(value))
			}
			cells = append(cells, cell)
		}
		presented = append(presented, O("position", position, "cells", cells))
	}
	var route any
	if r, ok := cx.Get("showMoreRoute").(string); ok {
		if _, found := RouteNamed(r); found {
			route = r
		}
	}
	component := cx.Get("showMoreComponent")
	var showMore any
	if total > int64(len(rows)) && (route != nil || component != nil) {
		showMore = O("route", route, "component", component, "arguments", ObjectOf(cx.Get("showMoreArguments")))
	}
	tableColumns := []any{}
	for _, column := range table {
		align := StrAt(column, "align")
		if align == "" {
			align = "left"
		}
		tableColumns = append(tableColumns, O("label", cx.T(StrAt(column, "label")), "align", align))
	}
	return O("columns", tableColumns, "rows", presented, "showMore", showMore)
}

func (s *listScreen) presentHeader(cx *Cx, config any, total int64, filters []ListFilter) *Obj {
	isPicker := cx.Bool("returnsSelection")
	search := !IsTrue(config, "disableSearch")
	type indexed struct {
		index  int
		action any
	}
	var actions []indexed
	if !isPicker {
		for index, action := range AsList(Get(config, "actions")) {
			opens := presentTarget(action, NewObj()) != nil
			if opens || (!declaresModal(action) && StrAt(action, "action") != "") {
				actions = append(actions, indexed{index, action})
			}
		}
	}
	present := func(secondary bool) []any {
		out := []any{}
		for _, entry := range actions {
			if (StrAt(entry.action, "style") == "secondary") != secondary {
				continue
			}
			presented := presentHeaderAction(cx, entry.action, entry.index)
			if presented == nil {
				continue
			}
			var shortcut any
			if key, ok := Get(entry.action, "shortcut").(string); ok {
				shortcut = O("shortcut", key, "badge", key)
			} else if entry.index == 0 {
				shortcut = O("shortcut", "n", "badge", "n")
			}
			presented.Set("shortcut", shortcut)
			out = append(out, presented)
		}
		return out
	}
	primary, secondary := present(false), present(true)
	selected := ObjectOf(cx.Get("listFilters"))
	headerFilters := []any{}
	for _, filter := range filters {
		value := Scalar(selected.Get(filter.Column))
		isDate := filter.Kind != "picklist"
		label, found := "", false
		options := []any{}
		for _, option := range filter.Options {
			options = append(options, O("value", option[0], "label", option[1]))
			if option[0] == value {
				label, found = option[1], true
			}
		}
		valueLabel := ""
		if value != "" {
			valueLabel = value
			if found {
				valueLabel = label
			}
		}
		kind := "picklist"
		if isDate {
			kind = "date"
		}
		headerFilters = append(headerFilters, O("label", filter.Label, "column", filter.Column, "kind", kind, "value", value, "options", options,
			"valueLabel", valueLabel, "isCustomDate", isDate && value != "" && !found))
	}
	chips := []any{}
	columnFilters := AsObj(cx.Get("listColumnFilters"))
	for _, field := range columnFilters.Keys() {
		value, ok := columnFilters.Get(field).(string)
		if !ok || strings.TrimSpace(value) == "" {
			continue
		}
		label := field
		for _, column := range listColumns(config) {
			if StrAt(column, "field") == field {
				if l, ok := column.Get("label").(string); ok {
					label = cx.T(l)
				}
			}
		}
		chips = append(chips, O("field", field, "label", label, "value", value))
	}
	hasFilters := len(headerFilters) > 0 || len(chips) > 0
	hasCollapsible := search || len(secondary) > 0
	clearAll := len(chips) > 1
	for _, key := range selected.Keys() {
		if v := selected.Get(key); v != nil && v != "" && v != false {
			clearAll = true
		}
	}
	var searchShortcut any
	if search {
		searchShortcut = O("shortcut", "s", "badge", "s")
	}
	return O(
		"total", total,
		"totalFormatted", FormatNumber(float64(total), 0, cx.Locale()),
		"views", []any{},
		"search", searchShortcut,
		"csv", cx.Bool("enableCsvExport"),
		"secondary", secondary,
		"primary", primary,
		"registry", []any{},
		"filters", headerFilters,
		"chips", chips,
		"hasClearAll", clearAll,
		"hasFilters", hasFilters,
		"hasFilterRow", search || hasFilters,
		"hasCollapsibleControls", hasCollapsible,
		"hasControls", hasCollapsible || len(primary) > 0,
	)
}

func (s *listScreen) Writable() []string {
	return append(append([]string{}, s.options.Writable...), "perPage", "search", "sortField", "sortAsc", "listViewParam", "filter", "listFilters", "listColumnFilters",
		"selectedRecordIds", "minimalColumns", "showMoreArguments", "currentPage", "paginators")
}

func (s *listScreen) URLBindings(*Cx) *Obj {
	bindings := O(
		"search", O("as", "search", "keep", false, "except", ""),
		"listViewParam", O("as", "view", "keep", false, "except", nil),
		"filter", O("as", "filter", "keep", false, "except", nil),
		"listColumnFilters", O("as", "cf", "keep", false, "except", nil),
		"currentPage", O("as", "page", "keep", false, "except", 1),
	)
	if s.options.URLBindings != nil {
		bindings.Extend(s.options.URLBindings)
	}
	return bindings
}

func (s *listScreen) Listeners(*Cx) []string { return []string{"refreshList-" + s.name} }

func randomID(n int) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

func (s *listScreen) Mount(cx *Cx) error {
	config := s.config(cx)
	remembered := SessGet(cx.Session(), s.sortKey())
	defaultSort := Get(config, "defaultSort")
	sortField := "id"
	if f, ok := Get(remembered, "field").(string); ok {
		sortField = f
	} else if f, ok := Get(defaultSort, "field").(string); ok {
		sortField = f
	}
	sortAsc := strings.EqualFold(StrAt(defaultSort, "direction"), "asc")
	if b, ok := BoolAt(remembered, "asc"); ok {
		sortAsc = b
	}
	text := func(key string) string {
		v, _ := cx.ParamString(key)
		return v
	}
	flag := func(key string) bool { return AsBool(cx.Param(key)) }
	paramOr := func(key string, def any) any {
		if v := cx.Param(key); v != nil {
			return v
		}
		return def
	}
	listAction := "listAction"
	if v, ok := cx.ParamString("listActionMethod"); ok {
		listAction = v
	}
	var view any
	if v, ok := cx.ParamString("view"); ok {
		view = v
	}
	minimalLimit, ok := cx.ParamInt("minimalLimit")
	if !ok {
		minimalLimit = 5
	}
	page, ok := cx.ParamInt("page")
	if !ok {
		page = 1
	}

	filterValues := NewObj()
	sessionFilters := ObjectOf(SessGet(cx.Session(), PreselectKey))
	filters, err := s.filters(cx)
	if err != nil {
		return err
	}
	for _, filter := range filters {
		var value any
		if v, ok := sessionFilters.Lookup(filter.Column); ok {
			value = v
		} else if filter.Default != nil {
			value = *filter.Default
		}
		filterValues.Set(filter.Column, value)
	}

	state := NewObj()
	if s.options.ExposeDetail {
		state.Set("detailRoute", nilIfEmpty(s.options.DetailRoute))
		state.Set("detailComponent", nilIfEmpty(s.options.DetailComponent))
	}
	if s.options.State != nil {
		state.Extend(s.options.State(cx))
	}
	state.Extend(O(
		"perPage", 50,
		"search", text("search"),
		"sortField", sortField,
		"sortAsc", sortAsc,
		"listActionMethod", listAction,
		"listView", nil,
		"listViewApp", nil,
		"listViewParam", view,
		"listId", randomID(16),
		"filter", cx.Param("filter"),
		"listFilters", MapValue(filterValues),
		"listColumnFilters", paramOr("cf", []any{}),
		"context", text("context"),
		"compact", flag("compact"),
		"multiSelect", flag("multiSelect"),
		"selectedRecordIds", paramOr("selectedRecordIds", []any{}),
		"showLineNumbers", flag("showLineNumbers"),
		"returnsSelection", flag("returnsSelection"),
		"minimal", flag("minimal"),
		"minimalColumns", paramOr("minimalColumns", []any{}),
		"minimalLimit", minimalLimit,
		"showMoreComponent", cx.Param("showMoreComponent"),
		"showMoreRoute", cx.Param("showMoreRoute"),
		"showMoreArguments", paramOr("showMoreArguments", []any{}),
		"enableCsvExport", flag("enableCsvExport"),
		"disableModal", flag("disableModal"),
		"currentPage", max(page, 1),
		"paginators", []any{},
	))
	for _, key := range s.options.Relations {
		if v := cx.Param(key); v != nil && !state.Has(key) {
			state.Set(key, v)
		}
	}
	cx.State = state
	return nil
}

func (s *listScreen) Updated(cx *Cx, root string) error {
	switch root {
	case "search", "listColumnFilters", "filter", "listFilters":
		cx.Set("currentPage", 1)
	case "perPage":
		perPage, ok := cx.Int("perPage")
		if !ok {
			perPage = 50
		}
		cx.Set("perPage", min(max(perPage, 1), maxPerPage))
		cx.Set("currentPage", 1)
	case "sortField", "sortAsc":
		s.rememberSort(cx)
	}
	return nil
}

func (s *listScreen) hookCall(cx *Cx, method string, params []any) (bool, error) {
	if s.options.Call == nil {
		return false, nil
	}
	return s.options.Call(cx, method, params)
}

func (s *listScreen) Call(cx *Cx, method string, params []any) error {
	if handled, err := s.hookCall(cx, method, params); err != nil || handled {
		return err
	}
	first := At(params, 0)
	switch method {
	case "openListRow", "listAction", "findListAction":
		if m := identifier(cx.String("listActionMethod")); m != "listAction" && m != "selectAction" && m != "" {
			if handled, err := s.hookCall(cx, m, params); err != nil || handled {
				return err
			}
		}
		s.openRecord(cx, first)
	case "selectAction":
		s.selectRecord(cx, first)
	case "sortBy":
		field := Scalar(first)
		config := s.config(cx)
		listed := false
		for _, column := range listColumns(config) {
			if StrAt(column, "field") == field {
				listed = true
			}
		}
		if !listed || !isSortable(field, s.notSortable(config)) {
			return nil
		}
		asc := true
		if cx.String("sortField") == field {
			asc = !cx.Bool("sortAsc")
		}
		cx.Set("sortField", field)
		cx.Set("sortAsc", asc)
		s.rememberSort(cx)
	case "setSortDirection":
		cx.Set("sortAsc", AsBool(first))
		s.rememberSort(cx)
	case "switchListView":
		cx.Set("listViewParam", Scalar(first))
	case "setColumnFilter", "clearColumnFilter":
		filters := cx.ObjectOf("listColumnFilters")
		value := At(params, 1)
		if method == "clearColumnFilter" || strings.TrimSpace(Scalar(value)) == "" {
			filters.Del(Scalar(first))
		} else {
			filters.Set(Scalar(first), value)
		}
		cx.Set("listColumnFilters", MapValue(filters))
		cx.Set("currentPage", 1)
	case "storeActiveListFilters":
		stored := ObjectOf(SessGet(cx.Session(), PreselectKey))
		stored.Extend(cx.ObjectOf("listFilters"))
		SessPut(cx.Session(), PreselectKey, stored)
		cx.Set("currentPage", 1)
	case "clearAllListFilters":
		filters := NewObj()
		declared, err := s.filters(cx)
		if err != nil {
			return err
		}
		for _, filter := range declared {
			if filter.Default != nil {
				filters.Set(filter.Column, "")
			}
		}
		stored := ObjectOf(SessGet(cx.Session(), PreselectKey))
		for _, key := range cx.ObjectOf("listFilters").Keys() {
			stored.Del(key)
		}
		stored.Extend(filters)
		SessPut(cx.Session(), PreselectKey, stored)
		cx.Set("listFilters", MapValue(filters))
		cx.Set("listColumnFilters", []any{})
		cx.Set("filter", nil)
		cx.Set("search", "")
		cx.Set("currentPage", 1)
	case "toggleRecordSelection":
		selected := AsList(cx.Get("selectedRecordIds"))
		id := first
		if n, ok := AsInt(first); ok {
			id = n
		}
		at := -1
		for i, entry := range selected {
			if Scalar(entry) == Scalar(id) {
				at = i
			}
		}
		if at >= 0 {
			selected = append(selected[:at:at], selected[at+1:]...)
		} else {
			selected = append(selected, id)
		}
		cx.Set("selectedRecordIds", Or(Norm(selected), []any{}))
	case "toggleSelectAllVisible":
		ids, err := s.visibleIDs(cx)
		if err != nil || len(ids) == 0 {
			return err
		}
		selected := AsList(cx.Get("selectedRecordIds"))
		has := func(list []any, id any) bool {
			for _, entry := range list {
				if Scalar(entry) == Scalar(id) {
					return true
				}
			}
			return false
		}
		all := true
		for _, id := range ids {
			if !has(selected, id) {
				all = false
			}
		}
		out := []any{}
		if all {
			for _, entry := range selected {
				if !has(ids, entry) {
					out = append(out, entry)
				}
			}
		} else {
			out = append(out, selected...)
			for _, id := range ids {
				if !has(out, id) {
					out = append(out, id)
				}
			}
		}
		cx.Set("selectedRecordIds", out)
	case "confirmRecordSelection":
		cx.Dispatch("recordsSelected", O("ids", cx.Get("selectedRecordIds"), "context", cx.Get("context")))
		cx.Dispatch("closeTopModal", []any{})
	case "deleteSelected":
		return s.deleteSelected(cx)
	case "nextPage":
		page, _ := cx.Int("currentPage")
		cx.Set("currentPage", max(page, 1)+1)
	case "previousPage":
		page, _ := cx.Int("currentPage")
		cx.Set("currentPage", max(page-1, 1))
	case "gotoPage", "setPage":
		page, ok := AsInt(first)
		if !ok {
			page = 1
		}
		cx.Set("currentPage", max(page, 1))
	case "refreshList-" + s.name:
	default:
		return Fail(404, "Unknown screen action [%s].", method)
	}
	return nil
}

func round2(value float64) any {
	rounded := math.Round(value*100) / 100
	if rounded == math.Trunc(rounded) {
		return int64(rounded)
	}
	return rounded
}

func (s *listScreen) Present(cx *Cx) (any, error) {
	config := s.config(cx)
	columns := listColumns(config)
	query := s.query(cx)
	page, err := s.resource.List(cx, query)
	if err != nil {
		return nil, err
	}
	rows := page.Rows
	compact, minimal := cx.Bool("compact"), cx.Bool("minimal")
	list := O("listId", cx.Get("listId"), "disableModal", cx.Bool("disableModal"), "objectAccessDenied", false, "compact", compact, "tabsTopPadding", !compact && !minimal)

	if minimal {
		list.Set("mode", "minimal")
		list.Set("minimal", s.presentMinimal(cx, columns, rows, page.Total))
		return O("list", list), nil
	}

	grid := StrAt(config, "displayMode") == "grid"
	notSortable := s.notSortable(config)
	var filterable []string
	if !compact {
		filterable = s.filterable(config)
	}
	totalWeight := 0.0
	for _, column := range columns {
		w, ok := AsFloat(column.Get("width"))
		if !ok {
			w = 1
		}
		totalWeight += w
	}
	if totalWeight == 0 {
		totalWeight = 1
	}
	presentedColumns := []any{}
	for _, column := range columns {
		field := StrAt(column, "field")
		w, ok := AsFloat(column.Get("width"))
		if !ok {
			w = 1
		}
		kind := StrAt(column, "type")
		if kind == "" {
			kind = "text"
		}
		align := StrAt(column, "align")
		if align == "" {
			align = "left"
		}
		var filter any
		if contains(filterable, field) {
			filter = presentColumnFilter(cx, column, Scalar(query.ColumnFilters.Get(field)))
		}
		presentedColumns = append(presentedColumns, O(
			"field", field, "label", cx.T(StrAt(column, "label")), "type", kind, "align", align,
			"widthPercent", round2(w/totalWeight*100), "minWidth", column.Get("minWidth"),
			"sortable", isSortable(field, notSortable), "translatable", IsTrue(column, "translatable"), "filter", filter,
		))
	}

	var presentedRows []any
	if grid {
		presentedRows = presentGridCards(cx, columns, rows)
	} else {
		presentedRows = []any{}
		for position, row := range rows {
			id := CellText(DataGet(row, "id"))
			cells := []any{}
			for _, column := range columns {
				cells = append(cells, presentCell(cx, column, row, id))
			}
			key := id
			if key == "" {
				key = strconv.Itoa(position)
			}
			presentedRows = append(presentedRows, O("key", key, "position", position, "id", id, "cells", cells))
		}
	}

	multiSelect := !compact && (cx.Bool("multiSelect") || cx.Bool("returnsSelection") || IsTrue(config, "multiSelect"))
	var emptyAction any
	if first := At(Get(config, "actions"), 0); first != nil {
		if a := presentHeaderAction(cx, first, nil); a != nil {
			emptyAction = a
		}
	}
	filters, err := s.filters(cx)
	if err != nil {
		return nil, err
	}
	var header any
	if !compact {
		header = s.presentHeader(cx, config, page.Total, filters)
	}
	var gridControls any
	if grid {
		classes := "grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4"
		n, _ := AsInt(Get(config, "gridColumns"))
		switch n {
		case 1:
			classes = "grid-cols-1"
		case 2:
			classes = "grid-cols-1 sm:grid-cols-2"
		case 3:
			classes = "grid-cols-1 sm:grid-cols-2 lg:grid-cols-3"
		case 5:
			classes = "grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-5"
		case 6:
			classes = "grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-6"
		}
		gridFilters, sortColumns := []any{}, []any{}
		if !compact {
			for _, column := range columns {
				field := StrAt(column, "field")
				label := StrAt(column, "label")
				if label == "" {
					label = field
				}
				label = cx.T(label)
				if field != "action" && contains(filterable, field) {
					gridFilters = append(gridFilters, O("field", field, "label", label, "filter", presentColumnFilter(cx, column, Scalar(query.ColumnFilters.Get(field)))))
				}
				if isSortable(field, notSortable) {
					sortColumns = append(sortColumns, O("field", field, "label", label))
				}
			}
		}
		gridControls = O("class", classes, "filters", gridFilters, "sortColumns", sortColumns)
	}
	var description any
	if d := textOf(config, "description"); d != "" {
		description = cx.T(d)
	}
	bulk := []any{}
	if multiSelect {
		bulk = presentBulkActions(cx, config)
	}
	mode := "table"
	if grid {
		mode = "grid"
	}
	list.Extend(O(
		"mode", mode,
		"title", cx.T(StrAt(config, "title")),
		"description", description,
		"sortField", query.SortField,
		"sortAsc", query.SortAsc,
		"columns", presentedColumns,
		"rows", presentedRows,
		"rowCount", len(rows),
		"emptyAction", emptyAction,
		"multiSelect", multiSelect,
		"returnsSelection", cx.Bool("returnsSelection"),
		"showLineNumbers", cx.Bool("showLineNumbers") || IsTrue(config, "showLineNumbers"),
		"bulkActions", bulk,
		"pagination", s.presentPagination(cx, query, page.Total, len(rows)),
		"summary", nil,
		"header", header,
		"grid", gridControls,
	))
	return O("list", list), nil
}
