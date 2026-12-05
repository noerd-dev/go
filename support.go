package noerd

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	yaml "go.yaml.in/yaml/v3"
)

// SourceDir is the directory of the Go file that calls it: a module finds its
// `app-configs` and `resources` next to its sources.
func SourceDir() string {
	_, file, _, _ := runtime.Caller(1)
	return filepath.Dir(file)
}

// ---------------------------------------------------------------- YAML

// ParseYAML decodes YAML into ordered values.
func ParseYAML(text []byte) (any, error) {
	var node yaml.Node
	if err := yaml.Unmarshal(text, &node); err != nil {
		return nil, err
	}
	if len(node.Content) == 0 {
		return nil, nil
	}
	return yamlValue(node.Content[0]), nil
}

func yamlValue(node *yaml.Node) any {
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) > 0 {
			return yamlValue(node.Content[0])
		}
		return nil
	case yaml.AliasNode:
		return yamlValue(node.Alias)
	case yaml.MappingNode:
		o := NewObj()
		for i := 0; i+1 < len(node.Content); i += 2 {
			o.Set(node.Content[i].Value, yamlValue(node.Content[i+1]))
		}
		return o
	case yaml.SequenceNode:
		list := []any{}
		for _, item := range node.Content {
			list = append(list, yamlValue(item))
		}
		return list
	case yaml.ScalarNode:
		switch node.ShortTag() {
		case "!!null":
			return nil
		case "!!bool":
			var b bool
			_ = node.Decode(&b)
			return b
		case "!!int":
			var i int64
			if err := node.Decode(&i); err == nil {
				return i
			}
			return node.Value
		case "!!float":
			var f float64
			if err := node.Decode(&f); err == nil {
				return f
			}
			return node.Value
		default:
			return node.Value
		}
	}
	return nil
}

// ---------------------------------------------------------------- App configs

type configRoot struct {
	name string
	fsys fs.FS
}

var (
	configRootsMu sync.RWMutex
	configRoots   = []configRoot{{"app-configs", os.DirFS("app-configs")}}
)

// AddConfigRoot adds a package's `app-configs` folder on disk (searched after the host's).
func AddConfigRoot(dir string) {
	AddConfigFS(dir, os.DirFS(dir))
}

// AddConfigFS adds a package's `app-configs` as a file system, usually embedded
// (searched after the host's). name keeps the same root from being added twice.
func AddConfigFS(name string, fsys fs.FS) {
	configRootsMu.Lock()
	defer configRootsMu.Unlock()
	for _, root := range configRoots {
		if root.name == name {
			return
		}
	}
	configRoots = append(configRoots, configRoot{name, fsys})
}

// ConfigRoots are the `app-configs` file systems, the host's first.
func ConfigRoots() []fs.FS {
	configRootsMu.RLock()
	defer configRootsMu.RUnlock()
	roots := make([]fs.FS, len(configRoots))
	for i, root := range configRoots {
		roots[i] = root.fsys
	}
	return roots
}

// LoadConfig reads `{app}/{subPath}` (`customer/lists/customers-list.yml`).
func LoadConfig(app, subPath string) (any, bool) {
	name := path.Join(strings.ToLower(app), filepath.ToSlash(subPath))
	for _, root := range ConfigRoots() {
		text, err := fs.ReadFile(root, name)
		if err != nil {
			continue
		}
		value, err := ParseYAML(text)
		if err != nil {
			slog.Warn("Invalid noerd app config", "path", name, "error", err)
			continue
		}
		return value, true
	}
	return nil, false
}

// SplitComponent turns `customer::customers-list` into (`customer`, `customers-list`).
func SplitComponent(component string) (string, string) {
	if app, name, ok := strings.Cut(component, "::"); ok {
		return app, name
	}
	return "noerd", component
}

func componentConfig(kind, component string) any {
	app, name := SplitComponent(component)
	sub := path.Join(kind, name+".yml")
	if config, ok := LoadConfig(app, sub); ok {
		return config
	}
	for _, root := range ConfigRoots() {
		entries, err := fs.ReadDir(root, ".")
		if err != nil {
			continue
		}
		var apps []string
		for _, entry := range entries {
			info, err := fs.Stat(root, path.Join(entry.Name(), sub))
			if err == nil && !info.IsDir() {
				apps = append(apps, entry.Name())
			}
		}
		sort.Strings(apps)
		if len(apps) > 0 {
			if config, ok := LoadConfig(apps[0], sub); ok {
				return config
			}
		}
	}
	return nil
}

// ListConfig is the list config of a namespaced component.
func ListConfig(name string) any { return componentConfig("lists", name) }

// DetailConfig is the detail config of a namespaced component.
func DetailConfig(name string) any { return componentConfig("details", name) }

// PageConfig is a page config (`pages/{name}.yml`).
func PageConfig(name string) any { return componentConfig("pages", name) }

// SettingsConfig is a settings page config (`settings/{name}.yml`).
func SettingsConfig(name string) any { return componentConfig("settings", name) }

// ResourceConfig is a resource definition (`resources/{key}.yml`).
func ResourceConfig(key string) any { return componentConfig("resources", key) }

// NavigationConfig is the `navigation.yml` of an app.
func NavigationConfig(app string) any {
	config, _ := LoadConfig(app, "navigation.yml")
	return config
}

// ---------------------------------------------------------------- Options

func flag(key string, def bool) bool {
	value, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// TenantsMultiple is `noerd.tenants.multiple`.
func TenantsMultiple() bool { return flag("NOERD_MULTIPLE_TENANTS", true) }

// NewTenantFeature is `noerd.features.new_tenant`.
func NewTenantFeature() bool { return flag("NOERD_FEATURE_NEW_TENANT", true) }

// ConfigEnabled is a boolean option by its config key, as navigation YAML names it.
func ConfigEnabled(key string) bool {
	switch key {
	case "noerd.tenants.multiple":
		return TenantsMultiple()
	case "noerd.features.new_tenant":
		return NewTenantFeature()
	}
	name := "NOERD_" + strings.ToUpper(strings.ReplaceAll(strings.TrimPrefix(key, "noerd."), ".", "_"))
	return flag(name, false)
}

// ---------------------------------------------------------------- Translations

// LocaleKey is the session key of the reader's language.
const LocaleKey = "noerd.locale"

var (
	catalogueMu sync.RWMutex
	catalogues  = map[string][]*Obj{}
)

// AddTranslations adds a package's translations from disk: AddTranslations("de", path).
func AddTranslations(locale, file string) {
	text, err := os.ReadFile(file)
	if err != nil {
		return
	}
	addCatalogue(locale, text)
}

// AddTranslationsFS adds a package's translations from a file system, usually embedded.
func AddTranslationsFS(locale string, fsys fs.FS, name string) {
	text, err := fs.ReadFile(fsys, name)
	if err != nil {
		return
	}
	addCatalogue(locale, text)
}

func addCatalogue(locale string, text []byte) {
	value, err := ParseJSON(text)
	if err != nil {
		return
	}
	if o, ok := value.(*Obj); ok {
		catalogueMu.Lock()
		catalogues[locale] = append(catalogues[locale], o)
		catalogueMu.Unlock()
	}
}

// Catalogue is every translation of locale (English needs none: keys are English).
func Catalogue(locale string) *Obj {
	merged := NewObj()
	catalogueMu.RLock()
	defer catalogueMu.RUnlock()
	for _, entries := range catalogues[locale] {
		merged.Extend(entries)
	}
	return merged
}

// TranslateIn is key in locale.
func TranslateIn(locale, key string) string {
	if locale == "en" {
		return key
	}
	catalogueMu.RLock()
	defer catalogueMu.RUnlock()
	list := catalogues[locale]
	for i := len(list) - 1; i >= 0; i-- {
		if text, ok := list[i].Get(key).(string); ok {
			return text
		}
	}
	return key
}

// ---------------------------------------------------------------- Themes

const fallbackTheme = "default"

const defaultControl = "w-full border rounded-lg block appearance-none text-base sm:text-sm py-2 h-10 leading-[1.375rem] ps-3 pe-3 bg-white text-zinc-700 placeholder-zinc-400 shadow-xs border-zinc-200 border-b-zinc-300/80 focus:outline-none focus:ring-2 focus:ring-brand-border focus:ring-offset-2 disabled:text-zinc-500 disabled:bg-zinc-50 disabled:shadow-none"

// Theme is a field theme of a detail form (`default`, `compact`, …).
type Theme struct {
	Name            string
	TextOnly        bool
	GridClasses     string
	FullWidthRows   bool
	NumbersRows     bool
	SpacerClass     string
	ControlClasses  string
	TableClasses    string
	HeadCellClasses string
	CellClasses     string
	RowClasses      string
	SectionPadding  string
	TotalsPadding   string
	ControlSize     string
	ButtonClasses   any
	elements        []string
}

var (
	themesOnce sync.Once
	themes     map[string]*Theme
)

// manifestTheme is a theme of `resources/themes.json`, a copy of the themes
// manifest of @noerd/vue (`fields/themes/themes.json`): its `theme.yml` and the
// field elements it ships.
type manifestTheme struct {
	Config   string   `json:"config"`
	Elements []string `json:"elements"`
}

func loadThemes() {
	themes = map[string]*Theme{}
	var manifest map[string]manifestTheme
	if text, err := fs.ReadFile(files, "resources/themes.json"); err == nil {
		if err := json.Unmarshal(text, &manifest); err != nil {
			slog.Warn("Invalid noerd themes manifest", "error", err)
		}
	}
	for name, entry := range manifest {
		config, _ := ParseYAML([]byte(entry.Config))
		str := func(key, def string) string {
			if s, ok := Get(config, key).(string); ok {
				return s
			}
			return def
		}
		elements := append([]string(nil), entry.Elements...)
		sort.Strings(elements)
		var buttons any
		if s, ok := Get(config, "buttonClasses").(string); ok {
			buttons = s
		}
		themes[name] = &Theme{
			Name:            name,
			TextOnly:        IsTrue(config, "textOnly"),
			GridClasses:     str("gridClasses", "pt-4 gap-6"),
			FullWidthRows:   IsTrue(config, "fullWidthRows"),
			NumbersRows:     IsTrue(config, "numbersRows"),
			SpacerClass:     str("spacerClass", "h-16"),
			ControlClasses:  str("controlClasses", defaultControl),
			TableClasses:    str("tableClasses", "table table-sm w-full"),
			HeadCellClasses: str("headCellClasses", "pr-3 pb-1"),
			CellClasses:     str("cellClasses", "pr-3 pt-2 align-middle"),
			RowClasses:      str("rowClasses", "w-full"),
			SectionPadding:  str("sectionPadding", "py-8"),
			TotalsPadding:   str("totalsPadding", "pt-6"),
			ControlSize:     str("controlSize", "md"),
			ButtonClasses:   buttons,
			elements:        elements,
		}
	}
	if _, ok := themes[fallbackTheme]; !ok {
		themes[fallbackTheme] = &Theme{Name: fallbackTheme, GridClasses: "pt-4 gap-6", SpacerClass: "h-16", ControlClasses: defaultControl, TableClasses: "table table-sm w-full", HeadCellClasses: "pr-3 pb-1", CellClasses: "pr-3 pt-2 align-middle", RowClasses: "w-full", SectionPadding: "py-8", TotalsPadding: "pt-6", ControlSize: "md"}
	}
}

// GetTheme is the theme name, the default one when no such theme exists.
func GetTheme(name string) *Theme {
	themesOnce.Do(loadThemes)
	if theme, ok := themes[name]; ok {
		return theme
	}
	return themes[fallbackTheme]
}

// ThemeOfLayout is the theme a layout names (`theme: compact`), normalized.
func ThemeOfLayout(layout any) string {
	name, _ := Get(layout, "theme").(string)
	return GetTheme(name).Name
}

// ResolveElement is `themes::{theme}.{element}` of the first theme of theme and `default` that ships element.
func ResolveElement(element, theme string) (string, bool) {
	for _, candidate := range []string{theme, fallbackTheme} {
		t := GetTheme(candidate)
		if t.Name != candidate {
			continue
		}
		for _, e := range t.elements {
			if e == element {
				return "themes::" + candidate + "." + element, true
			}
		}
	}
	return "", false
}

// Positions is what a position table and the page chrome style with.
func (t *Theme) Positions() *Obj {
	textHeight := "h-10"
	for _, class := range strings.Fields(t.ControlClasses) {
		if size, ok := strings.CutPrefix(class, "h-"); ok && size != "" && isDigits(size) {
			textHeight = class
			break
		}
	}
	return O(
		"name", t.Name,
		"numbersRows", t.NumbersRows,
		"controlClasses", t.ControlClasses,
		"controlSize", t.ControlSize,
		"buttonClasses", t.ButtonClasses,
		"cellClasses", t.CellClasses,
		"rowClasses", t.RowClasses,
		"tableClasses", t.TableClasses,
		"headCellClasses", t.HeadCellClasses,
		"sectionPadding", t.SectionPadding,
		"totalsPadding", t.TotalsPadding,
		"textHeight", textHeight,
	)
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

// ---------------------------------------------------------------- Formatting

func symbols(locale string) (string, string) {
	lang := strings.FieldsFunc(locale, func(r rune) bool { return r == '-' || r == '_' })
	first := "en"
	if len(lang) > 0 {
		first = lang[0]
	}
	switch first {
	case "de", "nl", "it", "es", "da", "pt", "tr", "id":
		return ",", "."
	case "fr", "pl", "cs", "sv", "fi", "nb", "ru", "uk":
		return ",", " "
	}
	return ".", ","
}

func language(locale string) string {
	parts := strings.FieldsFunc(locale, func(r rune) bool { return r == '-' || r == '_' })
	if len(parts) == 0 {
		return "en"
	}
	return parts[0]
}

func group(digits, separator string) string {
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteString(separator)
		}
		b.WriteRune(d)
	}
	return b.String()
}

func renderNumber(value float64, minDecimals, maxDecimals int, locale string) string {
	decimal, separator := symbols(locale)
	fixed := strconv.FormatFloat(math.Abs(value), 'f', maxDecimals, 64)
	whole, fraction, _ := strings.Cut(fixed, ".")
	for len(fraction) > minDecimals && strings.HasSuffix(fraction, "0") {
		fraction = fraction[:len(fraction)-1]
	}
	negative := value < 0 && (whole != "0" || strings.Trim(fraction, "0") != "")
	var b strings.Builder
	if negative {
		b.WriteString("-")
	}
	b.WriteString(group(whole, separator))
	if fraction != "" {
		b.WriteString(decimal)
		b.WriteString(fraction)
	}
	return b.String()
}

// FormatNumber is value with at most maxDecimals decimals.
func FormatNumber(value float64, maxDecimals int, locale string) string {
	return renderNumber(value, 0, maxDecimals, locale)
}

// FormatDecimal is value with exactly decimals decimals.
func FormatDecimal(value float64, decimals int, locale string) string {
	return renderNumber(value, decimals, decimals, locale)
}

// CurrencySymbol is the symbol of the currency code.
func CurrencySymbol(code string) string {
	switch code {
	case "EUR":
		return "€"
	case "USD":
		return "$"
	case "GBP":
		return "£"
	case "JPY":
		return "¥"
	}
	return code
}

// FormatCurrency is value as an amount of code.
func FormatCurrency(value float64, code, locale string) string {
	amount := FormatDecimal(math.Abs(value), 2, locale)
	symbol := CurrencySymbol(code)
	sign := ""
	if value < 0 && strings.ContainsAny(amount, "123456789") {
		sign = "-"
	}
	if decimal, _ := symbols(locale); decimal == "," {
		return sign + amount + " " + symbol
	}
	return sign + symbol + amount
}

type dateParts struct {
	year, month, day string
	hour             int
	minute           string
	hasTime          bool
}

func partsOf(value any) (dateParts, bool) {
	text, ok := value.(string)
	if !ok {
		return dateParts{}, false
	}
	text = strings.TrimSpace(text)
	if len(text) < 10 {
		return dateParts{}, false
	}
	p := dateParts{year: text[0:4], month: text[5:7], day: text[8:10]}
	if !isDigits(p.year + p.month + p.day) {
		return dateParts{}, false
	}
	if len(text) >= 16 {
		if h, m, ok := strings.Cut(text[11:16], ":"); ok {
			if hour, err := strconv.Atoi(h); err == nil {
				p.hour, p.minute, p.hasTime = hour, m, true
			}
		}
	}
	return p, true
}

// FormatDate is a date the reader's way.
func FormatDate(value any, locale string) string {
	p, ok := partsOf(value)
	if !ok {
		return ""
	}
	if language(locale) == "en" {
		return p.month + "/" + p.day + "/" + p.year
	}
	return p.day + "." + p.month + "." + p.year
}

// FormatTime is a time the reader's way.
func FormatTime(value any, locale string) string {
	hour, minute, ok := 0, "", false
	if p, found := partsOf(value); found && p.hasTime {
		hour, minute, ok = p.hour, p.minute, true
	} else if text, isText := value.(string); isText && len(text) >= 5 {
		if h, m, cut := strings.Cut(text[0:5], ":"); cut {
			if parsed, err := strconv.Atoi(h); err == nil {
				hour, minute, ok = parsed, m, true
			}
		}
	}
	if !ok {
		return ""
	}
	if language(locale) == "en" {
		suffix := "AM"
		if hour >= 12 {
			suffix = "PM"
		}
		h := hour % 12
		if h == 0 {
			h = 12
		}
		return fmt.Sprintf("%d:%s %s", h, minute, suffix)
	}
	return fmt.Sprintf("%02d:%s", hour, minute)
}

// FormatDateTime is a date with time.
func FormatDateTime(value any, locale string) string {
	date := FormatDate(value, locale)
	if date == "" {
		return date
	}
	if t := FormatTime(value, locale); t != "" {
		return date + " " + t
	}
	return date
}

// Numeric is the number in value, `"12.5"` included.
func Numeric(value any) (float64, bool) {
	switch x := value.(type) {
	case int64:
		return float64(x), true
	case float64:
		return x, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

// ---------------------------------------------------------------- Query strings

// ParseQuery parses a query string into nested values (PHP bracket notation).
func ParseQuery(query string) *Obj {
	out := NewObj()
	for _, pair := range strings.Split(query, "&") {
		if pair == "" {
			continue
		}
		rawKey, rawValue, _ := strings.Cut(pair, "=")
		key, err := url.QueryUnescape(rawKey)
		if err != nil {
			key = rawKey
		}
		value, err := url.QueryUnescape(rawValue)
		if err != nil {
			value = rawValue
		}
		var segments []string
		head, rest := key, ""
		if at := strings.Index(key, "["); at >= 0 {
			head, rest = key[:at], key[at:]
		}
		segments = append(segments, head)
		for strings.HasPrefix(rest, "[") {
			end := strings.Index(rest, "]")
			if end < 0 {
				break
			}
			segments = append(segments, rest[1:end])
			rest = rest[end+1:]
		}
		insertQuery(out, segments, value)
	}
	return out
}

func insertQuery(target *Obj, segments []string, value any) {
	first, rest := segments[0], segments[1:]
	if len(rest) == 0 {
		target.Set(first, value)
		return
	}
	slot, ok := target.Lookup(first)
	if !ok {
		if rest[0] == "" {
			slot = []any{}
		} else {
			slot = NewObj()
		}
	}
	switch x := slot.(type) {
	case []any:
		if rest[0] == "" {
			if len(rest) == 1 {
				x = append(x, value)
			} else {
				nested := NewObj()
				insertQuery(nested, rest[1:], value)
				x = append(x, nested)
			}
			target.Set(first, x)
			return
		}
		m := NewObj()
		insertQuery(m, rest, value)
		target.Set(first, m)
	case *Obj:
		insertQuery(x, rest, value)
		target.Set(first, x)
	default:
		m := NewObj()
		insertQuery(m, rest, value)
		target.Set(first, m)
	}
}

// BuildQuery encodes values as a query string the way PHP's http_build_query does.
func BuildQuery(values *Obj) string {
	var pairs []string
	for _, key := range values.Keys() {
		appendQuery(&pairs, key, values.Get(key))
	}
	return strings.Join(pairs, "&")
}

func formEscape(s string) string {
	return url.QueryEscape(s)
}

func appendQuery(pairs *[]string, key string, value any) {
	switch x := value.(type) {
	case nil:
	case bool:
		v := "0"
		if x {
			v = "1"
		}
		*pairs = append(*pairs, formEscape(key)+"="+v)
	case int64, float64:
		*pairs = append(*pairs, formEscape(key)+"="+formEscape(JSON(x)))
	case string:
		*pairs = append(*pairs, formEscape(key)+"="+formEscape(x))
	case []any:
		for i, item := range x {
			appendQuery(pairs, fmt.Sprintf("%s[%d]", key, i), item)
		}
	case *Obj:
		for _, name := range x.Keys() {
			appendQuery(pairs, fmt.Sprintf("%s[%s]", key, name), x.Get(name))
		}
	}
}
