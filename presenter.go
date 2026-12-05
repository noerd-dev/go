package noerd

import (
	"strconv"
	"strings"
)

// The chrome of a page or detail — page bar, tabs, form blocks, fields,
// actions, embedded lists and widgets — as plain data for the client
// (PHP `DetailPresenter`).

func textOf(v any, key string) string {
	s, _ := TextOf(v, key)
	return s
}

func cleanPath(path string) string {
	var b strings.Builder
	for _, c := range path {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// Conditions are the structured `showIf` / `showIfNot` of an entry.
func Conditions(entry any) any {
	var out []any
	for _, pair := range []struct {
		key    string
		negate bool
	}{{"showIf", false}, {"showIfNot", true}} {
		switch x := Get(entry, pair.key).(type) {
		case string:
			if x != "" {
				out = append(out, O("path", cleanPath(x), "value", nil, "negate", pair.negate))
			}
		case *Obj:
			if x.Has("field") {
				out = append(out, O("path", cleanPath(Scalar(x.Get("field"))), "value", Scalar(x.Get("value")), "negate", pair.negate))
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ResolveArguments resolves the YAML `$modelId` / `$property` placeholders of arguments.
func ResolveArguments(cx *Cx, arguments any, modelID any) *Obj {
	out := NewObj()
	args := AsObj(arguments)
	for _, key := range args.Keys() {
		value := args.Get(key)
		if s, ok := value.(string); ok && strings.HasPrefix(s, "$") {
			property := s[1:]
			if property == "modelId" {
				value = modelID
			} else if v, ok := cx.State.Lookup(property); ok {
				value = v
			}
		}
		out.Set(key, value)
	}
	return out
}

func tabRenders(tab any, modelID any) bool {
	if IsTrue(tab, "requiresId") && Blank(modelID) {
		return false
	}
	if view, ok := Get(tab, "viewExists").(string); ok && !ScreenExists(view) {
		return false
	}
	return true
}

func modalRouteOf(config any) string {
	route := textOf(config, "modalRoute")
	if _, ok := RouteNamed(route); route != "" && ok {
		return route
	}
	return ""
}

type presenter struct {
	cx          *Cx
	options     func(cx *Cx, method string) [][2]string
	childKeys   map[string]int
	writeDenied bool
}

func newPresenter(cx *Cx) *presenter {
	return &presenter{cx: cx, childKeys: map[string]int{}}
}

func (p *presenter) t(key string) string { return p.cx.T(key) }

func tenantSettings(cx *Cx) (TenantSettings, bool) {
	if cx.TenantID == nil {
		return TenantSettings{}, false
	}
	settings, err := SettingsFor(cx.R, *cx.TenantID)
	return settings, err == nil
}

type abilities struct {
	canSave, canDelete, hasStore, hasDelete, listHost bool
}

func (p *presenter) chrome(layout any, ab abilities) *Obj {
	cx := p.cx
	readBlocked := cx.Bool("objectReadBlocked")
	shortcuts := NewObj()
	if ab.hasStore && ab.canSave && !readBlocked {
		shortcuts.Set("save", "ctrl+enter")
	}
	if !readBlocked {
		shortcuts.Set("delete", "ctrl+backspace")
	}
	theme := GetTheme(ThemeOfLayout(layout))
	modelID := cx.Get("modelId")
	quick, embedded := cx.Bool("quickCreate"), cx.Bool("embedded")
	actions := []any{}
	if !readBlocked && !quick && !embedded {
		actions = p.actions(layout, modelID)
	}
	currency, locale := "EUR", any("en-US")
	if settings, ok := tenantSettings(cx); ok {
		if settings.Currency != "" {
			currency = settings.Currency
		}
		if settings.Locale != nil {
			locale = *settings.Locale
		}
	}
	return O(
		"id", cx.ID,
		"embedded", embedded,
		"disableModal", cx.Bool("disableModal"),
		"objectReadBlocked", readBlocked,
		"quickCreate", quick,
		"modelId", modelID,
		"canSave", ab.canSave,
		"canDelete", ab.canDelete,
		"canWrite", true,
		"canCreate", true,
		"shortcuts", shortcuts,
		"deleteMessage", p.t("Are you sure you want to delete this entry?"),
		"theme", theme.Name,
		"buttonClasses", theme.ButtonClasses,
		"modalTitle", p.t(textOf(layout, "title")),
		"bodyPadding", !ab.listHost,
		"hasCurrentTab", cx.State.Has("currentTab"),
		"positions", O("theme", theme.Positions(), "currency", currency, "locale", locale),
		"showDelete", !Blank(modelID),
		"showSave", true,
		"deleteLabel", nil,
		"actions", actions,
	)
}

// CurrencyConfig is what the form formats amounts with.
func CurrencyConfig(code string) *Obj {
	symbol := code
	switch code {
	case "EUR":
		symbol = "€"
	case "USD":
		symbol = "$"
	case "GBP":
		symbol = "£"
	}
	return O("code", code, "symbol", symbol, "decimal_separator", ".", "thousands_separator", ",", "symbol_position", "before")
}

func (p *presenter) form(layout any, modelID any, quick bool) (*Obj, error) {
	currency := "EUR"
	if settings, ok := tenantSettings(p.cx); ok && settings.Currency != "" {
		currency = settings.Currency
	}
	form := O("quickCreate", quick, "tabs", []any{}, "panels", []any{}, "quickBlock", nil, "currency", CurrencyConfig(currency), "language", SelectedLanguage(p.cx))
	fields := AsList(Get(layout, "fields"))

	if quick {
		var quickFields []any
		for _, f := range fields {
			if IsTrue(f, "required") || IsTrue(f, "quickCreate") {
				c := ObjectOf(Clone(f))
				c.Set("colspan", 12)
				quickFields = append(quickFields, c)
			}
		}
		ql := ObjectOf(Clone(layout))
		ql.Set("fields", Or(Norm(quickFields), []any{}))
		ql.Set("cols", 12)
		for _, key := range []string{"tabs", "title", "description"} {
			ql.Del(key)
		}
		block, err := p.block(ql, modelID, "")
		if err != nil {
			return nil, err
		}
		form.Set("quickBlock", block)
		return form, nil
	}

	form.Set("tabs", p.tabs(layout, modelID))
	tabs := AsList(Get(layout, "tabs"))
	if len(tabs) == 0 {
		tabs = []any{O("number", 1)}
	}
	panels := []any{}
	for _, tab := range tabs {
		if HasPath(tab, "modalRoute") || HasPath(tab, "modalComponent") || !HasPath(tab, "number") || !tabRenders(tab, modelID) {
			continue
		}
		number, _ := AsInt(Get(tab, "number"))
		tabFields := []any{}
		for _, f := range fields {
			n, ok := AsInt(Get(f, "tab"))
			if !ok {
				n = 1
			}
			if n == number {
				tabFields = append(tabFields, f)
			}
		}
		tl := ObjectOf(Clone(layout))
		tl.Set("fields", tabFields)
		if number != 1 {
			tl.Del("title")
			tl.Del("description")
		}
		block, err := p.block(tl, modelID, "")
		if err != nil {
			return nil, err
		}
		panels = append(panels, O("number", number, "show", Conditions(tab), "block", block))
	}
	form.Set("panels", panels)
	return form, nil
}

func (p *presenter) tabs(layout any, modelID any) []any {
	cx := p.cx
	out := []any{}
	for _, tab := range AsList(Get(layout, "tabs")) {
		if !tabRenders(tab, modelID) {
			continue
		}
		entry := O("label", p.t(textOf(tab, "label")), "show", Conditions(tab))
		args := ResolveArguments(cx, Get(tab, "arguments"), modelID)
		if HasPath(tab, "modalRoute") || HasPath(tab, "modalComponent") {
			route := modalRouteOf(tab)
			component := textOf(tab, "modalComponent")
			if route == "" && component == "" {
				continue
			}
			routeParams := NewObj()
			if params := AsObj(Get(tab, "routeParameters")); params != nil {
				routeParams = ResolveArguments(cx, params, modelID)
			} else if args.Has("modelId") {
				routeParams.Set("modelId", args.Get("modelId"))
			}
			var href any
			if route != "" {
				if url, ok := RouteURL(route, routeParams); ok {
					href = cx.URL(url)
				}
			}
			entry.Set("kind", "modal")
			entry.Set("modalRoute", nilIfEmpty(route))
			entry.Set("modalComponent", nilIfEmpty(component))
			entry.Set("arguments", MapValue(args))
			entry.Set("href", href)
		} else if route := textOf(tab, "route"); route != "" {
			var href any
			active := false
			if url, ok := RouteURL(route, NewObj()); ok {
				href = cx.URL(url)
			}
			if r, ok := RouteNamed(route); ok {
				active = strings.TrimSuffix(r.URI, "/") == strings.TrimSuffix(cx.PagePath, "/")
			}
			entry.Set("kind", "route")
			entry.Set("href", href)
			entry.Set("active", active)
		} else if number, ok := AsInt(Get(tab, "number")); ok {
			entry.Set("kind", "panel")
			entry.Set("number", number)
		} else {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func (p *presenter) stateValue(name string) any {
	root, rest, _ := strings.Cut(name, ".")
	value := p.cx.Get(root)
	if rest == "" {
		return value
	}
	return DataGet(value, rest)
}

func (p *presenter) block(layout any, modelID any, inherited string) (*Obj, error) {
	themeName := textOf(layout, "theme")
	if themeName == "" {
		themeName = inherited
	}
	themeName = GetTheme(themeName).Name
	definition := GetTheme(themeName)
	cols := "12"
	if c, ok := Lookup(layout, "cols"); ok {
		cols = Scalar(c)
	}
	numbered := 0
	fields := []any{}

	for index, raw := range AsList(Get(layout, "fields")) {
		field := AsObj(raw)
		if field == nil {
			continue
		}
		if show, ok := field.Lookup("show"); ok && !AsBool(show) {
			continue
		}
		if view, ok := field.Get("viewExists").(string); ok && !ScreenExists(view) {
			continue
		}
		if StrAt(field, "type") == "block" {
			nested := O("title", field.Get("title"), "description", field.Get("description"), "fields", GetOr(field, "fields", []any{}), "cols", GetOr(field, "cols", cols), "theme", GetOr(field, "theme", themeName))
			var span any = "full"
			if !definition.FullWidthRows {
				n, ok := AsInt(field.Get("colspan"))
				if !ok {
					n = 12
				}
				span = n
			}
			block, err := p.block(nested, modelID, "")
			if err != nil {
				return nil, err
			}
			fields = append(fields, O("kind", "block", "key", "block-"+strconv.Itoa(index), "span", span, "show", Conditions(field), "block", block))
			continue
		}
		fieldThemeName := StrAt(field, "theme")
		if fieldThemeName == "" {
			fieldThemeName = themeName
		}
		fieldTheme := GetTheme(fieldThemeName)
		if IsTrue(field, "hideIfEmpty") && fieldTheme.TextOnly && Blank(p.stateValue(StrAt(field, "name"))) {
			continue
		}
		field = ObjectOf(Clone(field))
		field.Set("theme", fieldTheme.Name)
		if fieldTheme.NumbersRows && StrAt(field, "type") != "spacer" {
			numbered++
			if !field.Has("number") {
				field.Set("number", numbered)
			}
		}
		if p.writeDenied {
			field.Set("readonly", true)
		}
		entry, err := p.field(field, fieldTheme, modelID, strconv.Itoa(index))
		if err != nil {
			return nil, err
		}
		fields = append(fields, entry)
	}

	var title, description any
	if t := Get(layout, "title"); t != nil {
		title = p.t(Scalar(t))
	}
	if d := Get(layout, "description"); d != nil {
		description = p.t(Scalar(d))
	}
	return O("title", title, "description", description, "theme", themeName, "gridClasses", definition.GridClasses, "cols", cols, "headerActions", []any{}, "fields", fields), nil
}

func (p *presenter) actions(layout any, modelID any) []any {
	cx := p.cx
	buttonClasses := GetTheme(ThemeOfLayout(layout)).ButtonClasses
	out := []any{}
	for _, action := range AsList(Get(layout, "actions")) {
		if AsObj(action) == nil {
			continue
		}
		if Blank(modelID) && !IsFalse(action, "requiresId") {
			continue
		}
		if view, ok := Get(action, "viewExists").(string); ok && !ScreenExists(view) {
			continue
		}
		if StrAt(action, "modalComponent") == "noerd::audit-modal" {
			continue
		}
		declaresModal := HasPath(action, "modalRoute") || HasPath(action, "modalComponent")
		route := modalRouteOf(action)
		component := textOf(action, "modalComponent")
		opens := route != "" || component != ""
		if declaresModal {
			if !opens {
				continue
			}
		} else if !HasPath(action, "url") && Blank(Get(action, "action")) {
			continue
		}
		var url any
		if u := textOf(action, "url"); u != "" && (strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "/")) {
			url = u
		}
		if HasPath(action, "url") && !declaresModal && url == nil {
			continue
		}
		args := ResolveArguments(cx, Get(action, "arguments"), modelID)
		var modal any
		if opens {
			modal = O("route", nilIfEmpty(route), "component", nilIfEmpty(component), "arguments", MapValue(args))
		}
		var method any
		params := []any{}
		if modal == nil && url == nil {
			if name, ps, ok := ParseCall(textOf(action, "action")); ok {
				method, params = name, ps
			}
		}
		var confirm, loading any
		if c := textOf(action, "confirm"); c != "" {
			confirm = p.t(c)
		}
		if l := textOf(action, "loading"); l != "" && method != nil {
			loading = p.t(l)
		}
		newTab := true
		if b, ok := BoolAt(action, "newTab"); ok {
			newTab = b
		}
		var shownURL any
		if modal == nil {
			shownURL = url
		}
		out = append(out, O(
			"label", p.t(textOf(action, "label")),
			"heroicon", Get(action, "heroicon"),
			"show", Conditions(action),
			"url", shownURL,
			"newTab", newTab,
			"modal", modal,
			"method", method,
			"params", params,
			"confirm", confirm,
			"loading", loading,
			"buttonClasses", buttonClasses,
		))
	}
	return out
}

func (p *presenter) lists(layout any, modelID any) []any {
	out := []any{}
	if Blank(modelID) {
		return out
	}
	for _, list := range AsList(Get(layout, "lists")) {
		component := textOf(list, "component")
		if component == "" {
			continue
		}
		params := ResolveArguments(p.cx, Get(list, "arguments"), modelID)
		params.Set("disableModal", true)
		params.Set("compact", true)
		var title, description any
		if t := textOf(list, "title"); t != "" {
			title = p.t(t)
		}
		if d := textOf(list, "description"); d != "" {
			description = p.t(d)
		}
		out = append(out, O("key", "detail-list-"+component+"-"+Scalar(modelID), "title", title, "description", description, "component", component, "params", params))
	}
	return out
}

func (p *presenter) widgets(layout any, modelID any) []any {
	out := []any{}
	if Blank(modelID) {
		return out
	}
	for _, widget := range AsList(Get(layout, "widgets")) {
		component := textOf(widget, "component")
		if component == "" {
			continue
		}
		args := ResolveArguments(p.cx, Get(widget, "arguments"), modelID)
		params := args.Copy()
		params.Set("disableModal", true)
		params.Set("minimal", true)
		params.Set("minimalColumns", GetOr(widget, "columns", []any{}))
		showMore := textOf(widget, "showMoreModalComponent")
		if showMore == "" {
			showMore = component
		}
		params.Set("showMoreComponent", showMore)
		params.Set("showMoreRoute", nilIfEmpty(textOf(widget, "showMoreModalRoute")))
		params.Set("showMoreArguments", MapValue(args))
		var title any
		if t := textOf(widget, "title"); t != "" {
			title = p.t(t)
		}
		out = append(out, O("key", "detail-widget-"+component+"-"+Scalar(modelID), "title", title, "component", component, "params", params))
	}
	return out
}

func (p *presenter) child(key, name string, params *Obj) (any, error) {
	p.childKeys[key]++
	if count := p.childKeys[key]; count > 1 {
		key = key + "#" + strconv.Itoa(count)
	}
	return p.cx.Child(key, name, params)
}

func (p *presenter) field(field *Obj, theme *Theme, modelID any, index string) (*Obj, error) {
	fieldType := StrAt(field, "type")
	name, hasName := TextOf(field, "name")
	highlighted := IsTrue(field, "highlight")
	var help any
	if h := textOf(field, "helpText"); strings.TrimSpace(h) != "" {
		help = p.t(h)
	}
	keyBase := fieldType
	if hasName {
		keyBase = name
	}
	var span any = "full"
	if !theme.FullWidthRows {
		n, ok := AsInt(field.Get("colspan"))
		if !ok {
			n = 3
		}
		span = n
	}
	var previous any
	if pv, ok := field.Lookup("previousValue"); ok {
		if Blank(pv) {
			previous = "—"
		} else {
			previous = Scalar(pv)
		}
	}
	entry := O(
		"kind", "field",
		"key", keyBase+"-"+index,
		"type", fieldType,
		"name", nilIfEmpty(name),
		"theme", theme.Name,
		"span", span,
		"highlighted", highlighted,
		"show", Conditions(field),
		"hasPreviousValue", field.Has("previousValue"),
		"previousValue", previous,
		"context", O("helpText", help, "translatable", strings.HasPrefix(fieldType, "translatable"), "highlighted", highlighted),
		"renderer", "include",
		"target", nil,
		"element", nil,
		"chrome", "none",
		"field", field,
		"extra", []any{},
		"child", nil,
	)
	if label := textOf(field, "label"); label != "" {
		field.Set("label", p.t(label))
	}

	kind, ok := fieldTypeOf(fieldType)
	switch {
	case !ok:
		if fieldType == "relation" || strings.HasSuffix(fieldType, "Relation") {
			return nil, Fail(500, "Relation field type [%s] is not registered.", fieldType)
		}
		target, found := ResolveElement("input", theme.Name)
		if !found {
			target = "themes::default.input"
		}
		element := target[strings.LastIndex(target, ".")+1:]
		entry.Set("field", p.enrich(field, element, theme))
		entry.Set("target", target)
		entry.Set("element", element)
	case kind.Screen != "":
		params := kind.Props(field, p.cx, modelID)
		idPart := "new"
		if !Blank(modelID) {
			idPart = Scalar(modelID)
		}
		keyName := name
		if !hasName {
			keyName = "relation"
		}
		child, err := p.child(fieldType+"-"+keyName+"-"+idPart, kind.Screen, params)
		if err != nil {
			return nil, err
		}
		element := kind.Screen
		if at := strings.LastIndex(element, "::"); at >= 0 {
			element = element[at+2:]
		}
		entry.Set("renderer", "screen")
		entry.Set("target", kind.Screen)
		entry.Set("element", element)
		entry.Set("field", field)
		entry.Set("child", child)
	default:
		if fieldType == "select" {
			if method := textOf(field, "optionsMethod"); method != "" {
				field.Set("options", p.optionRows(method))
			}
		}
		target := kind.Include
		element := target[strings.LastIndex(target, ".")+1:]
		resolved, found := ResolveElement(element, theme.Name)
		if !found {
			resolved = target
		}
		element = resolved[strings.LastIndex(resolved, ".")+1:]
		usesTheme := strings.HasPrefix(resolved, "themes::"+theme.Name+".") || fieldType == "spacer" || fieldType == "checkbox"
		chrome := "none"
		if !usesTheme && theme.NumbersRows {
			chrome = "numbered"
		} else if !usesTheme && theme.Name == "compact" {
			chrome = "compact"
		}
		entry.Set("target", resolved)
		entry.Set("element", element)
		entry.Set("chrome", chrome)
		entry.Set("field", p.enrich(field, element, theme))
	}
	return entry, nil
}

func (p *presenter) enrich(field *Obj, element string, theme *Theme) *Obj {
	fieldType := StrAt(field, "type")
	resolved := NewObj()
	if fieldType == "picklist" || element == "picklist" {
		resolved.Set("options", p.optionRows(textOf(field, "picklistField")))
	}
	if fieldType == "belongsToMany" {
		resolved.Set("options", p.optionRows(textOf(field, "optionsMethod")))
	}
	if fieldType == "setupCollectionSelect" || element == "setup-collection-select" {
		display := textOf(field, "displayField")
		if display == "" {
			display = "name"
		}
		resolved.Set("options", SelectOptions(p.cx, textOf(field, "collectionKey"), display, textOf(field, "valueField")))
	}
	if fieldType == "image" {
		var preview any
		if url, ok := p.stateValue(StrAt(field, "name")).(string); ok && url != "" {
			preview = url
		}
		resolved.Set("previewUrl", preview)
		resolved.Set("mediaAvailable", false)
	}
	if fieldType == "file" || fieldType == "image" {
		resolved.Set("uploadChunk", O("files", 20, "bytes", 8*1024*1024))
	}
	if fieldType == "spacer" || element == "spacer" {
		resolved.Set("spacerClass", theme.SpacerClass)
	}
	var step any
	if fieldType == "number" {
		if s := field.Get("step"); !Blank(s) {
			step = Scalar(s)
		}
	}
	resolved.Set("step", step)
	if fieldType == "button" {
		method := ""
		if !IsTrue(field, "readonly") {
			for _, c := range StrAt(field, "name") {
				if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' {
					method += string(c)
				}
			}
		}
		resolved.Set("method", method)
	}
	if theme.TextOnly {
		value := p.stateValue(StrAt(field, "name"))
		format := "text"
		switch fieldType {
		case "currency":
			format = "currency"
		case "checkbox":
			format = "boolean"
		case "select", "picklist", "setupCollectionSelect":
			format = "select"
		case "textarea":
			format = "multiline"
		case "phone", "email", "date", "number":
			format = fieldType
		case "datetime", "datetime-local":
			format = "datetime"
		}
		text := Scalar(value)
		switch format {
		case "boolean":
			text = "No"
			if AsBool(value) {
				text = "Yes"
			}
		case "select":
			options := Or(resolved.Get("options"), field.Get("options"))
			for _, option := range AsList(options) {
				if Scalar(Get(option, "value")) == text {
					text = Scalar(Get(option, "label"))
					break
				}
			}
		}
		phone := ""
		if format == "phone" {
			digits := ""
			for _, c := range text {
				if c >= '0' && c <= '9' {
					digits += string(c)
				}
			}
			if digits != "" {
				if strings.HasPrefix(strings.TrimSpace(text), "+") {
					phone = "+"
				}
				phone += digits
			}
		}
		resolved.Set("display", O("format", format, "text", text, "phone", phone))
	}
	resolved.Set("controlClasses", theme.ControlClasses)
	field.Set("resolved", resolved)
	return field
}

// ParseCall splits a YAML `action:` (`runResourceAction('close')`) into name and params.
func ParseCall(expression string) (string, []any, bool) {
	expression = strings.TrimSpace(expression)
	name, args := expression, ""
	if before, rest, ok := strings.Cut(expression, "("); ok {
		name = strings.TrimSpace(before)
		args = strings.TrimSpace(strings.TrimSuffix(rest, ")"))
	}
	if name == "" {
		return "", nil, false
	}
	for i, c := range name {
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
		if !letter && (i == 0 || c < '0' || c > '9') {
			return "", nil, false
		}
	}
	params := []any{}
	if args != "" {
		for _, arg := range strings.Split(args, ",") {
			arg = strings.TrimSpace(arg)
			if i, err := strconv.ParseInt(arg, 10, 64); err == nil {
				params = append(params, i)
			} else if f, err := strconv.ParseFloat(arg, 64); err == nil {
				params = append(params, f)
			} else {
				switch arg {
				case "true":
					params = append(params, true)
				case "false":
					params = append(params, false)
				case "null":
					params = append(params, nil)
				default:
					params = append(params, strings.Trim(arg, `"'`))
				}
			}
		}
	}
	return name, params, true
}

func (p *presenter) optionRows(method string) []any {
	out := []any{}
	if p.options == nil || method == "" {
		return out
	}
	for _, pair := range p.options(p.cx, method) {
		out = append(out, O("value", pair[0], "label", pair[1]))
	}
	return out
}
