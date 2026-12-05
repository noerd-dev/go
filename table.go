package noerd

import (
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
)

// A resource over one table, described by its resource YAML
// (`resources/{key}.yml`): the fields, what a list searches and sorts by,
// and the write rules a field declares. What a module adds goes into TableHooks.

// Field is one field of a resource definition.
type Field struct {
	Name       string
	Kind       string
	Required   bool
	Nullable   bool
	Searchable bool
	Sortable   bool
	Filterable bool
	ReadOnly   bool
	CreateOnly bool
	Max, Min   *float64
	Size       *int
	Format     string
	Values     []string
	Children   []Field
}

// IsColumn reports whether the field is a column of the table.
func (f Field) IsColumn() bool {
	return f.Kind != "object" && f.Kind != "list" && !f.ReadOnly
}

func parseField(name string, config any) Field {
	kind := StrAt(config, "type")
	if kind == "" {
		kind = "string"
	}
	f := Field{Name: name, Kind: kind, Required: IsTrue(config, "required"), Nullable: IsTrue(config, "nullable"),
		Searchable: IsTrue(config, "searchable"), Sortable: IsTrue(config, "sortable"), Filterable: IsTrue(config, "filterable"),
		ReadOnly: IsTrue(config, "readOnly"), CreateOnly: IsTrue(config, "createOnly"), Format: StrAt(config, "format"),
		Children: fieldsOf(Get(config, "fields"))}
	if v, ok := AsFloat(Get(config, "max")); ok {
		f.Max = &v
	}
	if v, ok := AsFloat(Get(config, "min")); ok {
		f.Min = &v
	}
	if v, ok := AsInt(Get(config, "size")); ok {
		n := int(v)
		f.Size = &n
	}
	for _, v := range AsList(Get(config, "values")) {
		f.Values = append(f.Values, Scalar(v))
	}
	return f
}

func fieldsOf(config any) []Field {
	var out []Field
	o := AsObj(config)
	for _, name := range o.Keys() {
		out = append(out, parseField(name, o.Get(name)))
	}
	return out
}

// Definition is a resource YAML.
type Definition struct {
	Key          string
	Fields       []Field
	Title        []string
	TenantColumn string // "" = shared between the tenants
	Search       []string
	Sort         []string
}

var (
	definitionsMu sync.Mutex
	definitions   = map[string]*Definition{}
)

// ResourceDefinition is the definition of the resource key, read once.
func ResourceDefinition(key string) *Definition {
	definitionsMu.Lock()
	defer definitionsMu.Unlock()
	if d, ok := definitions[key]; ok {
		return d
	}
	config := ResourceConfig(key)
	fields := fieldsOf(Get(config, "fields"))
	flagged := func(flag func(Field) bool) []string {
		var paths []string
		for _, f := range fields {
			if flag(f) {
				paths = append(paths, f.Name)
			}
			if f.Kind == "object" {
				for _, c := range f.Children {
					if flag(c) {
						paths = append(paths, f.Name+"."+c.Name)
					}
				}
			}
		}
		return paths
	}
	list := func(key string) ([]string, bool) {
		items, ok := Get(config, key).([]any)
		if !ok {
			return nil, false
		}
		var out []string
		for _, item := range items {
			out = append(out, Scalar(item))
		}
		return out, true
	}
	d := &Definition{Key: key, Fields: fields, TenantColumn: "tenant_id"}
	if title, ok := list("title"); ok {
		d.Title = title
	} else {
		d.Title = []string{"name", "title", "label", "number"}
	}
	if v, ok := Lookup(config, "tenantColumn"); ok {
		d.TenantColumn, _ = v.(string)
	}
	if search, ok := list("search"); ok {
		d.Search = search
	} else {
		d.Search = flagged(func(f Field) bool { return f.Searchable })
	}
	if sort, ok := list("sort"); ok {
		d.Sort = sort
	} else {
		d.Sort = flagged(func(f Field) bool { return f.Sortable })
	}
	definitions[key] = d
	return d
}

// Field is the field name of the definition.
func (d *Definition) Field(name string) (Field, bool) {
	for _, f := range d.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return Field{}, false
}

// RowTitle is the title of a row: its first non-empty title attribute, else `#id`.
func (d *Definition) RowTitle(row *Obj) string {
	for _, attribute := range d.Title {
		if v, ok := row.Lookup(attribute); ok {
			if text := Scalar(v); text != "" {
				return text
			}
		}
	}
	return "#" + Scalar(row.Get("id"))
}

// VersionOf is `2026-12-05 00:43:32` as an ATOM timestamp in UTC.
func VersionOf(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if len(text) < 19 {
		return "", false
	}
	t, err := time.Parse("2006-01-02 15:04:05", strings.Replace(text[:19], "T", " ", 1))
	if err != nil {
		return "", false
	}
	return t.Format("2006-01-02T15:04:05") + "+00:00", true
}

// FieldErrorBag collects the messages per `detailData.` field.
type FieldErrorBag struct{ Obj *Obj }

// NewErrorBag starts an empty bag.
func NewErrorBag() *FieldErrorBag { return &FieldErrorBag{Obj: NewObj()} }

// Add adds a message to field.
func (e *FieldErrorBag) Add(field, message string) {
	key := field
	if !strings.HasPrefix(key, "detailData.") {
		key = "detailData." + key
	}
	list, _ := e.Obj.Get(key).([]any)
	e.Obj.Set(key, append(list, message))
}

// Empty reports no messages.
func (e *FieldErrorBag) Empty() bool { return e.Obj.Len() == 0 }

func attributeName(name string) string {
	if at := strings.LastIndex(name, "."); at >= 0 {
		name = name[at+1:]
	}
	return strings.ReplaceAll(name, "_", " ")
}

func floatText2(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// ValidateField checks value against the rules of field.
func ValidateField(cx *Cx, f Field, value any, creating bool, path string, errors *FieldErrorBag) {
	t := func(key string) string { return strings.ReplaceAll(cx.T(key), ":attribute", attributeName(f.Name)) }
	s, isString := value.(string)
	if value == nil || isString && strings.TrimSpace(s) == "" {
		if f.Required && (creating || !f.CreateOnly) {
			errors.Add(path, t("The :attribute field is required."))
		}
		return
	}
	text := Scalar(value)
	switch f.Kind {
	case "string", "text":
		if !isString && !IsNumber(value) {
			errors.Add(path, t("The :attribute field must be a string."))
			return
		}
		length := float64(utf8.RuneCountInString(text))
		if f.Max != nil && length > *f.Max {
			errors.Add(path, strings.ReplaceAll(t("The :attribute field must not be greater than :max characters."), ":max", floatText2(*f.Max)))
		}
		if f.Min != nil && length < *f.Min {
			errors.Add(path, strings.ReplaceAll(t("The :attribute field must be at least :min characters."), ":min", floatText2(*f.Min)))
		}
		if f.Size != nil && int(length) != *f.Size {
			errors.Add(path, strings.ReplaceAll(t("The :attribute field must be :size characters."), ":size", strconv.Itoa(*f.Size)))
		}
		if f.Format == "email" {
			local, domain, ok := strings.Cut(strings.TrimSpace(text), "@")
			if !ok || local == "" || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.ContainsAny(text, " \t\n") {
				errors.Add(path, t("The :attribute field must be a valid email address."))
			}
		}
	case "integer", "reference":
		if _, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64); err != nil {
			errors.Add(path, t("The :attribute field must be an integer."))
		}
	case "number", "decimal":
		n, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(text), ",", "."), 64)
		if err != nil {
			errors.Add(path, t("The :attribute field must be a number."))
		} else {
			if f.Max != nil && n > *f.Max {
				errors.Add(path, strings.ReplaceAll(t("The :attribute field must not be greater than :max."), ":max", floatText2(*f.Max)))
			}
			if f.Min != nil && n < *f.Min {
				errors.Add(path, strings.ReplaceAll(t("The :attribute field must be at least :min."), ":min", floatText2(*f.Min)))
			}
		}
	case "enum":
		if len(f.Values) > 0 && !contains(f.Values, text) {
			errors.Add(path, t("The selected :attribute is invalid."))
		}
	case "date", "datetime":
		if len(text) < 10 {
			errors.Add(path, t("The :attribute field must be a valid date."))
		} else if _, err := time.Parse("2006-01-02", text[:10]); err != nil {
			errors.Add(path, t("The :attribute field must be a valid date."))
		}
	}
}

// TableHooks is what a module adds to a table resource. Every func is optional.
type TableHooks struct {
	// ListScope narrows a list; false gives an empty page.
	ListScope func(cx *Cx, q *db.Query, list ListQuery) (*db.Query, bool, error)
	// Rows adds computed columns to the rows of a list.
	Rows func(cx *Cx, rows []*Obj) error
	// Values adds to the `detailData` of one record.
	Values func(cx *Cx, values *Obj, row *Obj) (*Obj, error)
	// Blank presets a new record.
	Blank func(cx *Cx, data *Obj)
	// Validate adds rules beyond the YAML.
	Validate func(cx *Cx, id *int64, data *Obj, errors *FieldErrorBag) error
	// Saved runs after the record id was written.
	Saved func(cx *Cx, id int64, created bool, data *Obj) error
	// DeletionBlocker is why the record may not be deleted.
	DeletionBlocker func(cx *Cx, id int64) (string, error)
	// Columns replaces the columns a list may sort and filter by.
	Columns func(columns []string) []string
}

// TableResource is a resource over the table Table described by the resource YAML Key.
type TableResource struct {
	Key, Table   string
	SoftDeletes  bool
	NoTimestamps bool
	Hooks        TableHooks
}

func (r *TableResource) definition() *Definition { return ResourceDefinition(r.Key) }

func (r *TableResource) column(name string) string { return r.Table + "." + name }

// Query is the records of the tenant.
func (r *TableResource) Query(cx *Cx) *db.Query {
	q := db.Table(r.Table)
	if column := r.definition().TenantColumn; column != "" && cx.TenantID != nil {
		q = q.WhereEq(r.column(column), *cx.TenantID)
	}
	if r.SoftDeletes {
		q = q.WhereNull(r.column("deleted_at"))
	}
	return q
}

// Row is the record id of the tenant as its raw columns.
func (r *TableResource) Row(cx *Cx, id int64) (*Obj, error) {
	return FirstRow(cx.R, r.Query(cx).WhereEq(r.column("id"), id))
}

func (r *TableResource) valuesOf(row *Obj) *Obj {
	values := O("id", row.Get("id"))
	if !r.NoTimestamps {
		if updated, ok := row.Get("updated_at").(string); ok {
			if version, ok := VersionOf(updated); ok {
				values.Set("version", version)
			}
		}
	}
	for _, f := range r.definition().Fields {
		if f.Kind == "object" {
			child := NewObj()
			for _, c := range f.Children {
				child.Set(c.Name, nil)
			}
			values.Set(f.Name, child)
			continue
		}
		v, ok := row.Lookup(f.Name)
		if f.CreateOnly || !ok {
			continue
		}
		switch f.Kind {
		case "map", "mixed", "list":
			if s, ok := v.(string); ok {
				if parsed, err := ParseJSON([]byte(s)); err == nil {
					v = parsed
				}
			}
		case "boolean":
			if n, ok := v.(int64); ok {
				v = n == 1
			}
		case "date":
			if s, ok := v.(string); ok && len(s) >= 10 {
				v = s[:10]
			}
		}
		values.Set(f.Name, v)
	}
	return values
}

func (r *TableResource) ColumnType(field string) string {
	switch field {
	case "created_at", "updated_at", "deleted_at":
		return "datetime"
	}
	f, ok := r.definition().Field(field)
	if !ok || (!f.IsColumn() && !f.Filterable) {
		return ""
	}
	switch f.Kind {
	case "integer", "number", "decimal", "float":
		return "number"
	case "boolean":
		return "bool"
	case "date":
		return "date"
	case "datetime", "timestamp":
		return "datetime"
	case "time":
		return "time"
	}
	return ""
}

func isTimestamp(name string) bool {
	return name == "created_at" || name == "updated_at" || name == "deleted_at"
}

func (r *TableResource) Columns() []string {
	d := r.definition()
	names := append([]string{}, d.Sort...)
	for _, f := range d.Fields {
		stored := f.IsColumn() || isTimestamp(f.Name)
		if (f.Filterable || f.Searchable || f.Sortable || stored) && !contains(names, f.Name) && f.Kind != "object" {
			names = append(names, f.Name)
		}
	}
	if r.Hooks.Columns != nil {
		return r.Hooks.Columns(names)
	}
	return names
}

// FilterColumns are the stored columns a list header may filter by.
func (r *TableResource) FilterColumns() []string {
	var names []string
	for _, f := range r.definition().Fields {
		if f.IsColumn() || (f.Filterable && f.Kind != "object") || isTimestamp(f.Name) {
			names = append(names, f.Name)
		}
	}
	return names
}

// ColumnFilter applies a list column filter (`=v`, `!=v`, `>0`, `<=10`, `=` empty, `!=` not empty, else contains).
func ColumnFilter(q *db.Query, column, filter, kind string) *db.Query {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return q
	}
	textual := kind == "string" || kind == "enum"
	switch filter {
	case "=", "empty":
		if textual {
			return q.WhereGroup(func(g *db.Query) *db.Query { return g.WhereNull(column).OrWhereEq(column, "") })
		}
		return q.WhereNull(column)
	case "!=", "!empty", "notempty":
		if textual {
			return q.WhereNotNull(column).WhereNe(column, "")
		}
		return q.WhereNotNull(column)
	}
	for _, operator := range []string{">=", "<=", "!=", ">", "<", "="} {
		if rest, ok := strings.CutPrefix(filter, operator); ok {
			op := operator
			if op == "!=" {
				op = "<>"
			}
			return q.Where(column, op, strings.TrimSpace(rest))
		}
	}
	switch kind {
	case "boolean", "bool":
		return q.WhereEq(column, Truthy(filter))
	case "integer", "number", "reference":
		return q.WhereEq(column, filter)
	}
	return q.Where(column, "like", "%"+filter+"%")
}

func (r *TableResource) List(cx *Cx, list ListQuery) (ListPage, error) {
	d := r.definition()
	q := r.Query(cx)
	if term := strings.TrimSpace(list.Search); term != "" {
		var columns []string
		for _, c := range d.Search {
			if !strings.Contains(c, ".") {
				columns = append(columns, c)
			}
		}
		if len(columns) > 0 {
			q = q.WhereGroup(func(g *db.Query) *db.Query {
				for i, c := range columns {
					if i == 0 {
						g = g.Where(r.column(c), "like", "%"+term+"%")
					} else {
						g = g.OrWhere(r.column(c), "like", "%"+term+"%")
					}
				}
				return g
			})
		}
	}
	for _, column := range list.ColumnFilters.Keys() {
		f, ok := d.Field(column)
		if !ok || (f.ReadOnly && !f.Sortable) {
			continue
		}
		q = ColumnFilter(q, r.column(column), Scalar(list.ColumnFilters.Get(column)), f.Kind)
	}
	for _, column := range list.Filters.Keys() {
		if f, ok := d.Field(column); ok && f.Filterable {
			q = q.WhereEq(r.column(column), list.Filters.Get(column))
		}
	}
	if r.Hooks.ListScope != nil {
		scoped, ok, err := r.Hooks.ListScope(cx, q, list)
		if err != nil {
			return ListPage{}, err
		}
		if !ok {
			return ListPage{}, nil
		}
		q = scoped
	}
	total, err := q.Count(cx.R)
	if err != nil {
		return ListPage{}, err
	}
	if contains(d.Sort, list.SortField) && !strings.Contains(list.SortField, ".") {
		if list.SortAsc {
			q = q.OrderBy(r.column(list.SortField))
		} else {
			q = q.OrderByDesc(r.column(list.SortField))
		}
		q = q.OrderBy(r.column("id"))
	} else {
		q = q.OrderByDesc(r.column("id"))
	}
	page := max(list.Page, 1)
	rows, err := Rows(cx.R, q.Select(r.Table+".*").Offset(int((page-1)*list.PerPage)).Limit(int(list.PerPage)))
	if err != nil {
		return ListPage{}, err
	}
	if r.Hooks.Rows != nil {
		if err := r.Hooks.Rows(cx, rows); err != nil {
			return ListPage{}, err
		}
	}
	return ListPage{Rows: rows, Total: int64(total)}, nil
}

func (r *TableResource) Find(cx *Cx, id int64) (*Obj, error) {
	row, err := r.Row(cx, id)
	if err != nil || row == nil {
		return nil, err
	}
	values := r.valuesOf(row)
	if r.Hooks.Values != nil {
		return r.Hooks.Values(cx, values, row)
	}
	return values, nil
}

func (r *TableResource) Blank(cx *Cx) *Obj {
	data := NewObj()
	if r.Hooks.Blank != nil {
		r.Hooks.Blank(cx, data)
	}
	return data
}

func (r *TableResource) Save(cx *Cx, id *int64, data *Obj) (Saved, error) {
	d := r.definition()
	creating := id == nil
	errors := NewErrorBag()
	for _, f := range d.Fields {
		if f.ReadOnly || (f.CreateOnly && !creating) {
			continue
		}
		if f.Kind == "object" {
			if object := AsObj(data.Get(f.Name)); object != nil {
				for _, c := range f.Children {
					ValidateField(cx, c, object.Get(c.Name), creating, f.Name+"."+c.Name, errors)
				}
			}
			continue
		}
		if !creating && !data.Has(f.Name) {
			continue
		}
		ValidateField(cx, f, data.Get(f.Name), creating, f.Name, errors)
	}
	if r.Hooks.Validate != nil {
		if err := r.Hooks.Validate(cx, id, data, errors); err != nil {
			return Saved{}, err
		}
	}
	if !errors.Empty() {
		return Invalid(errors.Obj), nil
	}
	if sent, ok := data.Get("version").(string); ok && id != nil && !r.NoTimestamps {
		row, err := r.Row(cx, *id)
		if err != nil {
			return Saved{}, err
		}
		current, hasCurrent := VersionOf(StrAt(row, "updated_at"))
		sentVersion, _ := VersionOf(strings.Replace(strings.TrimSuffix(sent, "+00:00"), "T", " ", 1))
		if hasCurrent && sentVersion != current {
			errors.Add("version", cx.T("The record was changed in the meantime. Load it again and repeat your change."))
			return Invalid(errors.Obj), nil
		}
	}
	values := db.Values{}
	for _, f := range d.Fields {
		if !f.IsColumn() || (f.CreateOnly && !creating) || strings.HasPrefix(f.Name, "initial_") {
			continue
		}
		v, ok := data.Lookup(f.Name)
		if !ok {
			continue
		}
		if s, isString := v.(string); isString {
			if strings.TrimSpace(s) == "" && f.Nullable {
				v = nil
			} else if f.Kind == "string" {
				v = strings.TrimSpace(s)
			}
		}
		switch f.Kind {
		case "boolean":
			if v != nil {
				v = Truthy(v)
			}
		case "map", "mixed", "json":
			if v != nil {
				v = JSON(v)
			}
		}
		values[f.Name] = v
	}
	now := Now()
	if !r.NoTimestamps {
		values["updated_at"] = now
	}
	var saved int64
	if id != nil {
		if _, err := r.Query(cx).WhereEq(r.column("id"), *id).Update(cx.R, values); err != nil {
			return Saved{}, err
		}
		saved = *id
	} else {
		if column := d.TenantColumn; column != "" && cx.TenantID != nil {
			if _, ok := values[column]; !ok {
				values[column] = *cx.TenantID
			}
		}
		if !r.NoTimestamps {
			values["created_at"] = now
		}
		var err error
		if saved, err = db.Table(r.Table).InsertGetID(cx.R, values); err != nil {
			return Saved{}, err
		}
	}
	if r.Hooks.Saved != nil {
		if err := r.Hooks.Saved(cx, saved, creating, data); err != nil {
			return Saved{}, err
		}
	}
	return Stored(saved), nil
}

func (r *TableResource) Delete(cx *Cx, id int64) (string, error) {
	row, err := r.Row(cx, id)
	if err != nil || row == nil {
		return "", err
	}
	if r.Hooks.DeletionBlocker != nil {
		if reason, err := r.Hooks.DeletionBlocker(cx, id); err != nil || reason != "" {
			return reason, err
		}
	}
	q := r.Query(cx).WhereEq(r.column("id"), id)
	if r.SoftDeletes {
		_, err = q.Update(cx.R, db.Values{"deleted_at": Now()})
	} else {
		_, err = q.Delete(cx.R)
	}
	return "", err
}
