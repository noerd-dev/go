// Package noerd is the server half of the noerd Vue frontend for Laravel for Go,
// a port of the noerd crate for Laravel for Rust.
//
// Screens exchange JSON with the client, and the client relies on the order of
// object keys (the order a YAML lists fields, options or columns). Values are
// therefore plain Go values with one ordered object type: nil, bool, int64,
// float64, string, []any and *Obj.
package noerd

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/web"
)

// Obj is a JSON object that keeps the order of its keys.
type Obj struct {
	keys []string
	vals map[string]any
}

// NewObj returns an empty object.
func NewObj() *Obj {
	return &Obj{vals: map[string]any{}}
}

// O builds an object from key/value pairs: O("a", 1, "b", "x").
func O(pairs ...any) *Obj {
	o := NewObj()
	for i := 0; i+1 < len(pairs); i += 2 {
		o.Set(pairs[i].(string), pairs[i+1])
	}
	return o
}

// Len is the number of keys.
func (o *Obj) Len() int {
	if o == nil {
		return 0
	}
	return len(o.keys)
}

// Keys returns the keys in order.
func (o *Obj) Keys() []string {
	if o == nil {
		return nil
	}
	return append([]string(nil), o.keys...)
}

// Get returns the value of key, nil when missing.
func (o *Obj) Get(key string) any {
	if o == nil {
		return nil
	}
	return o.vals[key]
}

// Lookup returns the value of key and whether the key exists.
func (o *Obj) Lookup(key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.vals[key]
	return v, ok
}

// Has reports whether key exists.
func (o *Obj) Has(key string) bool {
	_, ok := o.Lookup(key)
	return ok
}

// Set sets key, keeping its place when it exists already.
func (o *Obj) Set(key string, value any) *Obj {
	if o.vals == nil {
		o.vals = map[string]any{}
	}
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = Norm(value)
	return o
}

// Del removes key.
func (o *Obj) Del(key string) {
	if o == nil {
		return
	}
	if _, ok := o.vals[key]; !ok {
		return
	}
	delete(o.vals, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

// Extend sets every key of other, in its order.
func (o *Obj) Extend(other *Obj) *Obj {
	for _, k := range other.Keys() {
		o.Set(k, other.vals[k])
	}
	return o
}

// Copy is a shallow copy.
func (o *Obj) Copy() *Obj {
	c := NewObj()
	for _, k := range o.Keys() {
		c.Set(k, o.vals[k])
	}
	return c
}

// Retain keeps the keys keep accepts.
func (o *Obj) Retain(keep func(key string, value any) bool) {
	for _, k := range o.Keys() {
		if !keep(k, o.vals[k]) {
			o.Del(k)
		}
	}
}

// MarshalJSON writes the object in key order.
func (o *Obj) MarshalJSON() ([]byte, error) {
	if o == nil {
		return []byte("null"), nil
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, err := marshal(k)
		if err != nil {
			return nil, err
		}
		buf.Write(key)
		buf.WriteByte(':')
		val, err := marshal(o.vals[k])
		if err != nil {
			return nil, err
		}
		buf.Write(val)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// UnmarshalJSON reads an object keeping its key order.
func (o *Obj) UnmarshalJSON(data []byte) error {
	v, err := ParseJSON(data)
	if err != nil {
		return err
	}
	parsed, ok := v.(*Obj)
	if !ok {
		*o = Obj{vals: map[string]any{}}
		return nil
	}
	*o = *parsed
	return nil
}

func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// JSON encodes v.
func JSON(v any) string {
	b, err := marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

// ParseJSON decodes JSON into ordered values.
func ParseJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := NewObj()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := kt.(string)
				v, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				o.Set(key, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return o, nil
		case '[':
			list := []any{}
			for dec.More() {
				v, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return list, nil
		}
	case json.Number:
		return numberOf(string(t)), nil
	}
	return tok, nil
}

func numberOf(text string) any {
	if i, err := strconv.ParseInt(text, 10, 64); err == nil {
		return i
	}
	f, _ := strconv.ParseFloat(text, 64)
	return f
}

// Norm turns Go values into the JSON value shapes this package works with.
func Norm(v any) any {
	switch x := v.(type) {
	case nil, bool, int64, float64, string, []any, *Obj:
		return v
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case int16:
		return int64(x)
	case int8:
		return int64(x)
	case uint:
		return int64(x)
	case uint32:
		return int64(x)
	case uint64:
		return int64(x)
	case uint8:
		return int64(x)
	case float32:
		return float64(x)
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case []int64:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case []*Obj:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case *string:
		if x == nil {
			return nil
		}
		return *x
	case *int64:
		if x == nil {
			return nil
		}
		return *x
	case *bool:
		if x == nil {
			return nil
		}
		return *x
	case *time.Time:
		if x == nil {
			return nil
		}
		return x.UTC().Format("2006-01-02T15:04:05.000000Z")
	case time.Time:
		return x.UTC().Format("2006-01-02T15:04:05.000000Z")
	case json.Number:
		return numberOf(string(x))
	case map[string]any:
		o := NewObj()
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			o.Set(k, x[k])
		}
		return o
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil
		}
		parsed, err := ParseJSON(b)
		if err != nil {
			return nil
		}
		return parsed
	}
}

// Clone copies a value deeply.
func Clone(v any) any {
	switch x := v.(type) {
	case *Obj:
		if x == nil {
			return nil
		}
		c := NewObj()
		for _, k := range x.keys {
			c.Set(k, Clone(x.vals[k]))
		}
		return c
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = Clone(item)
		}
		return out
	default:
		return v
	}
}

// Equal compares values the way serde_json compares them (object key order aside).
func Equal(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case *Obj:
		y, ok := b.(*Obj)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for _, k := range x.keys {
			yv, ok := y.Lookup(k)
			if !ok || !Equal(x.vals[k], yv) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !Equal(x[i], y[i]) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}

// AsObj returns v as an object, nil otherwise.
func AsObj(v any) *Obj {
	o, _ := v.(*Obj)
	return o
}

// AsList returns v as a list, nil otherwise.
func AsList(v any) []any {
	l, _ := v.([]any)
	return l
}

// Str returns v as a string.
func Str(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// Get reads key of an object or an index of a list.
func Get(v any, key string) any {
	switch x := v.(type) {
	case *Obj:
		return x.Get(key)
	case []any:
		if i, err := strconv.Atoi(key); err == nil && i >= 0 && i < len(x) {
			return x[i]
		}
	}
	return nil
}

// Lookup reads key of an object and reports whether it exists.
func Lookup(v any, key string) (any, bool) {
	if o, ok := v.(*Obj); ok {
		return o.Lookup(key)
	}
	return nil, false
}

// At reads the index i of a list.
func At(v any, i int) any {
	if l, ok := v.([]any); ok && i >= 0 && i < len(l) {
		return l[i]
	}
	return nil
}

// TextOf returns the non-empty string at key.
func TextOf(v any, key string) (string, bool) {
	s, ok := Get(v, key).(string)
	if !ok || s == "" {
		return "", false
	}
	return s, true
}

// StrAt returns the string at key, "" otherwise.
func StrAt(v any, key string) string {
	s, _ := Get(v, key).(string)
	return s
}

// BoolAt returns the boolean at key and whether it is one.
func BoolAt(v any, key string) (bool, bool) {
	b, ok := Get(v, key).(bool)
	return b, ok
}

// IsTrue reports whether key holds the boolean true.
func IsTrue(v any, key string) bool {
	b, ok := BoolAt(v, key)
	return ok && b
}

// IsFalse reports whether key holds the boolean false.
func IsFalse(v any, key string) bool {
	b, ok := BoolAt(v, key)
	return ok && !b
}

// Or returns v, else def when v is nil.
func Or(v, def any) any {
	if v == nil {
		return def
	}
	return v
}

// OrNull returns the value at key, or def when the key is missing.
func GetOr(v any, key string, def any) any {
	if val, ok := Lookup(v, key); ok {
		return val
	}
	if l, ok := v.([]any); ok {
		if i, err := strconv.Atoi(key); err == nil && i >= 0 && i < len(l) {
			return l[i]
		}
	}
	return def
}

// AsInt reads an integer from a number, a numeric string or a boolean.
func AsInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case float64:
		return int64(x), true
	case string:
		i, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return i, err == nil
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// AsFloat reads a float from a number.
func AsFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

// AsBool reads a truth value the way a PHP form would.
func AsBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != "" && x != "0" && x != "false"
	case nil:
		return false
	}
	return true
}

// Scalar is a value as the text of a URL segment or a query parameter.
func Scalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	case bool:
		if x {
			return "1"
		}
		return "0"
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return floatText(x)
	}
	return JSON(v)
}

func floatText(f float64) string {
	if math.Trunc(f) == f && math.Abs(f) < 1e16 {
		return strconv.FormatFloat(f, 'f', 1, 64)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// IsString reports whether v is a string.
func IsString(v any) bool {
	_, ok := v.(string)
	return ok
}

// IsNumber reports whether v is a number.
func IsNumber(v any) bool {
	switch v.(type) {
	case int64, float64:
		return true
	}
	return false
}

// MapValue is the object, the empty one as `[]` (what PHP sends for an empty array).
func MapValue(o *Obj) any {
	if o.Len() == 0 {
		return []any{}
	}
	return o
}

// ObjectOf is v as an object, an empty object otherwise (PHP's `[]` included).
func ObjectOf(v any) *Obj {
	if o, ok := v.(*Obj); ok && o != nil {
		return o.Copy()
	}
	return NewObj()
}

// Blank reports an empty value: null, blank text, an empty list or object.
func Blank(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case []any:
		return len(x) == 0
	case *Obj:
		return x.Len() == 0
	}
	return false
}

// DataGet reads the dotted path of data (`billingAddress.country_code`).
func DataGet(data any, path string) any {
	current := data
	for _, key := range strings.Split(path, ".") {
		switch x := current.(type) {
		case *Obj:
			v, ok := x.Lookup(key)
			if !ok {
				return nil
			}
			current = v
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(x) {
				return nil
			}
			current = x[i]
		default:
			return nil
		}
	}
	return current
}

// DataSet sets the dotted path of data, creating objects on the way.
func DataSet(data *Obj, path string, value any) {
	keys := strings.Split(path, ".")
	current := data
	for i, key := range keys {
		if i == len(keys)-1 {
			current.Set(key, value)
			return
		}
		next, ok := current.Get(key).(*Obj)
		if !ok || next == nil {
			next = NewObj()
			current.Set(key, next)
		}
		current = next
	}
}

// HasPath reports whether every segment of path exists in data.
func HasPath(data any, path string) bool {
	current := data
	for _, segment := range strings.Split(path, ".") {
		v, ok := Lookup(current, segment)
		if !ok {
			return false
		}
		current = v
	}
	return true
}

// Fail returns an error with an HTTP status and a message.
func Fail(status int, format string, args ...any) error {
	return web.Errorf(status, format, args...)
}
