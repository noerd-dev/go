package noerd

import (
	"context"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
)

// Rows runs q and returns every row with its columns as JSON values.
func Rows(ctx context.Context, q *db.Query) ([]*Obj, error) {
	sqlText, args, err := q.ToSQL(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.From(ctx).QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	types, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	var out []*Obj
	for rows.Next() {
		values := make([]any, len(types))
		pointers := make([]any, len(types))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		row := NewObj()
		for i, column := range types {
			row.Set(column.Name(), columnValue(values[i], strings.ToUpper(column.DatabaseTypeName())))
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// FirstRow is the first row of q, nil without one.
func FirstRow(ctx context.Context, q *db.Query) (*Obj, error) {
	rows, err := Rows(ctx, q.Limit(1))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func columnValue(value any, kind string) any {
	switch x := value.(type) {
	case nil:
		return nil
	case int64:
		return x
	case int32:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		return x
	case float32:
		return float64(x)
	case bool:
		return x
	case time.Time:
		switch kind {
		case "DATE":
			return x.Format("2006-01-02")
		case "TIME":
			return x.Format("15:04:05")
		}
		return x.UTC().Format("2006-01-02 15:04:05")
	case []byte:
		text := string(x)
		switch kind {
		case "JSON":
			if parsed, err := ParseJSON(x); err == nil {
				return parsed
			}
			return text
		case "INT", "BIGINT", "SMALLINT", "TINYINT", "MEDIUMINT", "UNSIGNED INT", "UNSIGNED BIGINT", "UNSIGNED TINYINT", "UNSIGNED SMALLINT", "UNSIGNED MEDIUMINT", "YEAR":
			if i, err := strconv.ParseInt(text, 10, 64); err == nil {
				return i
			}
		case "FLOAT", "DOUBLE":
			if f, err := strconv.ParseFloat(text, 64); err == nil {
				return f
			}
		}
		return text
	case string:
		return x
	}
	return Norm(value)
}

// Now is the current time as the database stores it.
func Now() time.Time {
	return time.Now().UTC()
}
