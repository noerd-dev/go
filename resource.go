package noerd

import (
	"strings"

	"go.laravel.com/db"
)

// ListQuery is what a list asks a resource for.
type ListQuery struct {
	TenantID      *int64
	Search        string
	SortField     string
	SortAsc       bool
	Page          int64
	PerPage       int64
	ColumnFilters *Obj
	Relations     *Obj
	Filters       *Obj
	Locale        string
}

// ListPage is one page of records.
type ListPage struct {
	Rows  []*Obj
	Total int64
}

// Saved is the outcome of saving a record: its id, or the messages per field.
type Saved struct {
	ID     int64
	Errors *Obj
}

// Stored is a saved record.
func Stored(id int64) Saved { return Saved{ID: id} }

// Invalid is a refused save.
func Invalid(errors *Obj) Saved { return Saved{Errors: errors} }

// Resource is the records behind a list and a detail screen.
type Resource interface {
	Columns() []string
	List(cx *Cx, query ListQuery) (ListPage, error)
	Find(cx *Cx, id int64) (*Obj, error)
	Blank(cx *Cx) *Obj
	Save(cx *Cx, id *int64, data *Obj) (Saved, error)
	// Delete returns a reason when the domain refuses.
	Delete(cx *Cx, id int64) (string, error)
}

// ColumnTyper names the list column type of a field (`number`, `date`).
type ColumnTyper interface {
	ColumnType(field string) string
}

// Text is the trimmed text of key in data, "" when empty.
func Text(data *Obj, key string) string {
	s, _ := data.Get(key).(string)
	return strings.TrimSpace(s)
}

// TextOrNil is the trimmed text of key, nil when empty (a NULL column).
func TextOrNil(data *Obj, key string) any {
	if text := Text(data, key); text != "" {
		return text
	}
	return nil
}

// NullifyEmpty turns blank strings into null (a cleared input).
func NullifyEmpty(data *Obj) {
	for _, key := range data.Keys() {
		if s, ok := data.Get(key).(string); ok && strings.TrimSpace(s) == "" {
			data.Set(key, nil)
		}
	}
}

// FieldErrors builds the messages per `detailData.` field from (field, message) pairs.
func FieldErrors(pairs ...string) *Obj {
	out := NewObj()
	for i := 0; i+1 < len(pairs); i += 2 {
		key := "detailData." + pairs[i]
		list, _ := out.Get(key).([]any)
		out.Set(key, append(list, pairs[i+1]))
	}
	return out
}

// SearchCondition narrows q by the list's search term and its column filters.
func SearchCondition(q *db.Query, columns []string, query ListQuery, searchable []string) *db.Query {
	if term := strings.TrimSpace(query.Search); term != "" {
		q = q.WhereGroup(func(g *db.Query) *db.Query {
			for i, column := range searchable {
				if i == 0 {
					g = g.Where(column, "like", "%"+term+"%")
				} else {
					g = g.OrWhere(column, "like", "%"+term+"%")
				}
			}
			return g
		})
	}
	for _, column := range query.ColumnFilters.Keys() {
		if !contains(columns, column) {
			continue
		}
		text := strings.TrimSpace(Scalar(query.ColumnFilters.Get(column)))
		if text == "" {
			continue
		}
		if exact, ok := strings.CutPrefix(text, "="); ok {
			q = q.Where(column, "=", exact)
		} else {
			q = q.Where(column, "like", "%"+text+"%")
		}
	}
	return q
}

// SortColumn is the requested sort field when the resource allows it, else `id`.
func SortColumn(columns []string, query ListQuery) string {
	if contains(columns, query.SortField) {
		return query.SortField
	}
	return "id"
}

// Paginate runs the counted, sorted page of q.
func Paginate(cx *Cx, q *db.Query, columns []string, query ListQuery) (ListPage, error) {
	total, err := q.Count(cx.R)
	if err != nil {
		return ListPage{}, err
	}
	column := SortColumn(columns, query)
	sorted := q.OrderByDesc(column)
	if query.SortAsc {
		sorted = q.OrderBy(column)
	}
	page := max(query.Page, 1)
	rows, err := Rows(cx.R, sorted.Offset(int((page-1)*query.PerPage)).Limit(int(query.PerPage)))
	if err != nil {
		return ListPage{}, err
	}
	return ListPage{Rows: rows, Total: int64(total)}, nil
}

// RequireTenant is the selected tenant, a 403 without one.
func RequireTenant(cx *Cx) (int64, error) {
	if cx.TenantID == nil {
		return 0, Fail(403, "Forbidden")
	}
	return *cx.TenantID, nil
}
