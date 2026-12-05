package noerd

import (
	"crypto/md5"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// PreselectKey is the session key of the list preselections (`listFilters`).
const PreselectKey = "listFilters"

// DetailOptions say how a detail or page relates to the rest of its app.
type DetailOptions struct {
	// List is refreshed after a change; the paired list by default.
	List string
	// URLAlias is the `modelId` alias in the URL (`customerId`).
	URLAlias string
	// RememberAs is a session key that remembers the open record.
	RememberAs string
	// NotDeletable keeps records from being deleted on the screen.
	NotDeletable bool
	// DefaultModelID is the record opened without an id (the tenant detail opens the current tenant).
	DefaultModelID func(cx *Cx) *int64
	// Layout is the layout when it is not the screen's YAML (a setup collection's).
	Layout func(cx *Cx) any
	// State adds state roots after the generic detail roots' head.
	State func(cx *Cx) *Obj
	// Writable are extra writable state roots.
	Writable []string
	// Listeners are extra bus events.
	Listeners []string
	// Loaded runs once the record (or a new record's defaults) is in `detailData`.
	Loaded func(cx *Cx) error
	// Call runs an action first; true when it handled it.
	Call func(cx *Cx, method string, params []any) (bool, error)
	// Present adds to the props of the view.
	Present func(cx *Cx, props *Obj) error
	// Options are the option rows of a YAML `optionsMethod`.
	Options func(cx *Cx, method string) [][2]string
	// EmbeddedArguments are the mount arguments a page hands its embedded detail.
	EmbeddedArguments func(cx *Cx) *Obj
}

// RegisterDetail registers the detail screen name over resource (nil: a form only).
func RegisterDetail(name string, resource Resource, options DetailOptions) {
	RegisterScreen(name, &detailScreen{name: name, resource: resource, options: options})
}

// RegisterPage registers the page name (`pages/{name}.yml`) over resource.
func RegisterPage(name string, resource Resource, options DetailOptions) {
	RegisterScreen(name, &detailScreen{name: name, page: true, resource: resource, options: options})
}

type detailScreen struct {
	BaseScreen
	name     string
	page     bool
	resource Resource
	options  DetailOptions
}

// ModelIDOf is nil for a new record (`new`, empty), else the id.
func ModelIDOf(value any) *int64 {
	if s, ok := value.(string); ok && (s == "new" || s == "") {
		return nil
	}
	if id, ok := AsInt(value); ok {
		return &id
	}
	return nil
}

func md5Hex(value any) string {
	sum := md5.Sum([]byte(JSON(value)))
	return hex.EncodeToString(sum[:])
}

func fingerprints(data any) any {
	o := AsObj(data)
	if o.Len() == 0 {
		return []any{}
	}
	out := NewObj()
	for _, key := range o.Keys() {
		out.Set(key, md5Hex(o.Get(key)))
	}
	return out
}

func (s *detailScreen) config() any {
	if s.page {
		return PageConfig(s.name)
	}
	if detail := DetailConfig(s.name); detail != nil {
		return detail
	}
	// A settings page lays its fields out in the settings theme.
	settings := Clone(SettingsConfig(s.name))
	if o := AsObj(settings); o != nil && !o.Has("theme") {
		o.Set("theme", "settings")
	}
	return settings
}

func (s *detailScreen) list() string {
	if s.options.List != "" {
		return s.options.List
	}
	return PairedList(s.name)
}

func prefixFields(fields []any) {
	for _, raw := range fields {
		field := AsObj(raw)
		if field == nil {
			continue
		}
		if name, ok := field.Get("name").(string); ok && !strings.HasPrefix(name, "detailData.") {
			field.Set("name", "detailData."+name)
		}
		prefixFields(AsList(field.Get("fields")))
	}
}

func (s *detailScreen) pageLayout() any {
	layout := Clone(s.config())
	o := AsObj(layout)
	if o == nil {
		return layout
	}
	if !s.page {
		prefixFields(AsList(o.Get("fields")))
	}
	// A detail or page YAML takes a theme and the quick-create switch; a settings page keeps its own.
	if (!s.page && DetailConfig(s.name) != nil) || s.page {
		o.Set("theme", ThemeOfLayout(o))
		if !o.Has("quickCreate") {
			o.Set("quickCreate", false)
		}
	}
	return layout
}

func embeddedDetail(cx *Cx) string {
	return textOf(cx.Get("pageLayout"), "detail")
}

func modelID(cx *Cx) *int64 { return ModelIDOf(cx.Get("modelId")) }

func (s *detailScreen) load(cx *Cx) (bool, error) {
	if s.resource != nil {
		var data *Obj
		if id := modelID(cx); id != nil {
			found, err := s.resource.Find(cx, *id)
			if err != nil {
				return false, err
			}
			if found == nil {
				if cx.Frame || cx.HasParent {
					cx.Set("modelId", nil)
					cx.Dispatch("closeTopModal", []any{})
					return false, nil
				}
				return false, Fail(404, "Not Found")
			}
			data = found
			if s.options.RememberAs != "" {
				cx.Session().Put(s.options.RememberAs, *id)
			}
		} else {
			data = s.resource.Blank(cx)
		}
		cx.Set("detailData", MapValue(data))
		if !s.page && modelID(cx) != nil {
			cx.Set("detailFingerprints", fingerprints(cx.Get("detailData")))
		}
	}
	if s.options.Loaded != nil {
		if err := s.options.Loaded(cx); err != nil {
			return false, err
		}
	}
	if !s.page && s.resource != nil {
		applyLayoutDefaults(cx)
	}
	return true, nil
}

func collectFields(fields any, out *[]any) {
	for _, field := range AsList(fields) {
		if HasPath(field, "fields") {
			collectFields(Get(field, "fields"), out)
		} else {
			*out = append(*out, field)
		}
	}
}

func applyLayoutDefaults(cx *Cx) {
	var fields []any
	collectFields(Get(cx.Get("pageLayout"), "fields"), &fields)
	isNew := modelID(cx) == nil
	data := cx.ObjectOf("detailData")
	for _, field := range fields {
		key := strings.TrimPrefix(StrAt(field, "name"), "detailData.")
		if key == "" || !strings.HasPrefix(StrAt(field, "name"), "detailData.") {
			continue
		}
		var def any
		var has bool
		if d, ok := Lookup(field, "default"); ok {
			def, has = defaultToken(d), true
		} else {
			def, has = firstSelectOption(field)
		}
		if !has || DataGet(data, key) != nil {
			continue
		}
		if !isNew && !HasPath(data, key) {
			continue
		}
		DataSet(data, key, def)
	}
	if attributes, ok := data.Lookup("custom_attributes"); ok && AsObj(attributes) == nil && AsList(attributes) == nil {
		data.Set("custom_attributes", []any{})
	}
	cx.Set("detailData", MapValue(data))
}

func defaultToken(def any) any {
	token, ok := def.(string)
	if !ok {
		return def
	}
	token = strings.TrimSpace(token)
	now := time.Now()
	switch token {
	case "today":
		return now.Format("2006-01-02")
	case "now":
		return now.Format("2006-01-02 15:04:05")
	}
	sign := 0
	switch {
	case strings.HasPrefix(token, "+"):
		sign = 1
	case strings.HasPrefix(token, "-"):
		sign = -1
	default:
		return def
	}
	parts := strings.Fields(token[1:])
	if len(parts) != 2 {
		return def
	}
	amount, err := strconv.Atoi(parts[0])
	if err != nil {
		return def
	}
	amount *= sign
	switch strings.TrimSuffix(strings.ToLower(parts[1]), "s") {
	case "day":
		return now.AddDate(0, 0, amount).Format("2006-01-02")
	case "week":
		return now.AddDate(0, 0, 7*amount).Format("2006-01-02")
	case "month":
		return now.AddDate(0, amount, 0).Format("2006-01-02")
	case "year":
		return now.AddDate(amount, 0, 0).Format("2006-01-02")
	}
	return def
}

func firstSelectOption(field any) (any, bool) {
	if StrAt(field, "type") != "select" {
		return nil, false
	}
	set := func(key string) bool {
		v := Get(field, key)
		return v != nil && v != false && v != ""
	}
	if set("placeholder") || set("optionsMethod") {
		return nil, false
	}
	first := At(Get(field, "options"), 0)
	if first == nil {
		return nil, false
	}
	value := first
	if o := AsObj(first); o != nil {
		value = o.Get("value")
	}
	if IsString(value) || IsNumber(value) {
		return value, true
	}
	return nil, false
}

func (s *detailScreen) required(cx *Cx, config any) {
	data := cx.Get("detailData")
	isNew := modelID(cx) == nil
	var fields []any
	for _, field := range AsList(Get(config, "fields")) {
		if StrAt(field, "type") == "block" {
			fields = append(fields, AsList(Get(field, "fields"))...)
		} else {
			fields = append(fields, field)
		}
	}
	for _, field := range fields {
		if !IsTrue(field, "required") {
			continue
		}
		tab, ok := AsInt(Get(field, "tab"))
		if !ok {
			tab = 1
		}
		tabRequiresID := false
		for _, entry := range AsList(Get(config, "tabs")) {
			if n, ok := AsInt(Get(entry, "number")); ok && n == tab && IsTrue(entry, "requiresId") {
				tabRequiresID = true
			}
		}
		if tabRequiresID && isNew {
			continue
		}
		key := strings.TrimPrefix(StrAt(field, "name"), "detailData.")
		value := DataGet(data, key)
		if s, ok := value.(string); value == nil || ok && strings.TrimSpace(s) == "" {
			label := StrAt(field, "label")
			if label == "" {
				label = key
			}
			cx.Error("detailData."+key, "The "+cx.T(label)+" field is required.")
		}
	}
}

func errorTabs(cx *Cx, config any) []any {
	seen := map[int64]bool{}
	var tabs []int64
	for _, field := range AsList(Get(config, "fields")) {
		name := StrAt(field, "name")
		if !strings.HasPrefix(name, "detailData.") {
			name = "detailData." + name
		}
		hit := false
		for _, key := range cx.Errors.Keys() {
			if key == name || strings.HasPrefix(key, name+".") {
				hit = true
			}
		}
		if !hit {
			continue
		}
		tab, ok := AsInt(Get(field, "tab"))
		if !ok {
			tab = 1
		}
		if !seen[tab] {
			seen[tab] = true
			tabs = append(tabs, tab)
		}
	}
	if len(tabs) == 0 {
		tabs = []int64{1}
	}
	out := make([]any, len(tabs))
	for i, t := range tabs {
		out[i] = t
	}
	return out
}

func (s *detailScreen) store(cx *Cx) error {
	if s.page {
		if detail := embeddedDetail(cx); detail != "" {
			cx.Dispatch("storeDetail-"+detail, O("host", cx.ID))
		}
		return nil
	}
	if s.resource == nil {
		return nil
	}
	config := cx.Get("pageLayout")
	if AsObj(config) == nil {
		config = s.pageLayout()
	}
	s.required(cx, config)
	if !cx.HasErrors() {
		data := cx.ObjectOf("detailData")
		wasNew := modelID(cx) == nil
		saved, err := s.resource.Save(cx, modelID(cx), data)
		if err != nil {
			return err
		}
		if saved.Errors == nil {
			cx.Set("modelId", saved.ID)
			if _, err := s.load(cx); err != nil {
				return err
			}
			cx.Set("showSuccessIndicator", true)
			if wasNew && cx.Bool("quickCreate") {
				cx.Set("quickCreate", false)
				if layout := AsObj(cx.Get("pageLayout")); layout != nil {
					layout.Set("quickCreate", false)
				}
			}
			cx.Dispatch("detailStored-"+s.name, O("modelId", saved.ID, "host", cx.Get("hostId")))
			cx.Dispatch("noerdRecordStored", O("source", cx.ID))
			cx.Dispatch("noerd-validation-passed", []any{})
			cx.Dispatch("refreshList-"+s.list(), []any{})
			return nil
		}
		for _, field := range saved.Errors.Keys() {
			for _, message := range AsList(saved.Errors.Get(field)) {
				cx.Error(field, Scalar(message))
			}
		}
	}
	cx.Dispatch("noerd-validation-failed", O("tabs", errorTabs(cx, config)))
	return nil
}

func (s *detailScreen) delete(cx *Cx) error {
	id := modelID(cx)
	if s.options.NotDeletable || id == nil || s.resource == nil {
		return nil
	}
	reason, err := s.resource.Delete(cx, *id)
	if err != nil {
		return err
	}
	if reason != "" {
		cx.Error("delete", reason)
		return nil
	}
	cx.Set("modelId", nil)
	cx.Set("detailData", []any{})
	s.closeModal(cx)
	if !cx.Frame && !cx.HasParent {
		back, ok := RouteForScreen(s.list())
		if !ok {
			back = HomePath
		}
		cx.Redirect(cx.URL(back))
	}
	return nil
}

func (s *detailScreen) closeModal(cx *Cx) {
	cx.Set("currentTab", 1)
	cx.Dispatch("closeTopModal", []any{})
	cx.Dispatch("refreshList-"+s.list(), []any{})
}

func setFieldValue(cx *Cx, params any) {
	get := func(key string, index int) any {
		if v, ok := Lookup(params, key); ok {
			return v
		}
		return At(params, index)
	}
	field := Scalar(get("field", 0))
	owner := get("owner", 3)
	key, ok := strings.CutPrefix(field, "detailData.")
	if !ok {
		return
	}
	if owner != nil && owner != cx.ID {
		return
	}
	data := cx.ObjectOf("detailData")
	DataSet(data, key, get("value", 1))
	cx.Set("detailData", data)
	if title := get("relationTitle", 2); title != nil {
		titles := cx.ObjectOf("relationTitles")
		titles.Set(key, title)
		cx.Set("relationTitles", titles)
	}
}

func (s *detailScreen) resync(cx *Cx) error {
	if s.resource == nil {
		return nil
	}
	id := modelID(cx)
	prints := AsObj(cx.Get("detailFingerprints"))
	if id == nil || prints == nil {
		return nil
	}
	prints = prints.Copy()
	stored, err := s.resource.Find(cx, *id)
	if err != nil || stored == nil {
		return err
	}
	data := cx.ObjectOf("detailData")
	conflict := false
	for _, key := range stored.Keys() {
		loaded, ok := prints.Lookup(key)
		if !ok || key == "version" {
			continue
		}
		storedHash, formHash := md5Hex(stored.Get(key)), md5Hex(data.Get(key))
		switch {
		case storedHash == loaded || storedHash == formHash:
			if storedHash == formHash {
				prints.Set(key, storedHash)
			}
		case formHash == loaded:
			data.Set(key, stored.Get(key))
			prints.Set(key, storedHash)
		default:
			conflict = true
		}
	}
	if version, ok := stored.Lookup("version"); ok && !conflict {
		data.Set("version", version)
		prints.Set("version", md5Hex(version))
	}
	cx.Set("detailData", data)
	cx.Set("detailFingerprints", prints)
	return nil
}

// embeddedStored: a page adopts the record its embedded detail stored.
func (s *detailScreen) embeddedStored(cx *Cx, params any) error {
	get := func(key string, index int) any {
		if v, ok := Lookup(params, key); ok {
			return v
		}
		return At(params, index)
	}
	if host := get("host", 1); host != nil && host != cx.ID {
		return nil
	}
	id, ok := AsInt(get("modelId", 0))
	if !ok {
		return nil
	}
	if current := modelID(cx); current != nil && *current != id {
		return nil
	}
	cx.Set("modelId", id)
	if _, err := s.load(cx); err != nil {
		return err
	}
	cx.Set("showSuccessIndicator", true)
	cx.Set("quickCreate", false)
	if layout := AsObj(cx.Get("pageLayout")); layout != nil {
		layout.Set("quickCreate", false)
	}
	return nil
}

func (s *detailScreen) Writable() []string {
	writable := append([]string{}, s.options.Writable...)
	if !s.page {
		writable = append(writable, "relationTitles", "computedValues", "detailFingerprints")
	}
	return append(writable, "showSuccessIndicator", "modelId", "currentTab", "detailData")
}

func (s *detailScreen) URLBindings(cx *Cx) *Obj {
	bindings := O("currentTab", O("as", "tab", "keep", false, "except", 1))
	if s.options.URLAlias != "" && !cx.Bool("embedded") {
		bindings.Set("modelId", O("as", s.options.URLAlias, "keep", false, "except", ""))
	}
	return bindings
}

func (s *detailScreen) Listeners(cx *Cx) []string {
	listeners := append([]string{}, s.options.Listeners...)
	if !s.page {
		return append(listeners, "setFieldValue", "refreshList-"+s.name, "storeDetail-"+s.name, "noerdRecordStored")
	}
	listeners = append(listeners, "refreshList-"+s.name)
	if detail := embeddedDetail(cx); detail != "" {
		listeners = append(listeners, "detailStored-"+detail, "detailDataUpdated-"+detail)
	}
	return listeners
}

func (s *detailScreen) Mount(cx *Cx) error {
	raw := cx.Param("modelId")
	if raw == nil && s.options.URLAlias != "" {
		raw = cx.Param(s.options.URLAlias)
	}
	var id any
	if parsed := ModelIDOf(raw); parsed != nil {
		id = *parsed
	} else if raw == nil && s.options.DefaultModelID != nil {
		if def := s.options.DefaultModelID(cx); def != nil {
			id = *def
		}
	}
	embedded := AsBool(cx.Param("embedded"))
	var host any
	if embedded {
		if cx.HasParent {
			host = cx.ParentID
		} else if h, ok := cx.Param("hostId").(string); ok {
			host = h
		}
	}
	var layout any
	if s.options.Layout != nil {
		layout = Clone(s.options.Layout(cx))
		if o := AsObj(layout); o != nil {
			prefixFields(AsList(o.Get("fields")))
		}
	} else {
		layout = s.pageLayout()
	}
	quick := id == nil && IsTrue(layout, "quickCreate")
	if o := AsObj(layout); o != nil && o.Has("quickCreate") {
		o.Set("quickCreate", quick)
	}
	tab := int64(1)
	if !embedded {
		if t, ok := cx.ParamInt("tab"); ok {
			tab = t
		}
	}
	state := NewObj()
	if s.options.State != nil {
		state.Extend(s.options.State(cx))
	}
	if !s.page {
		state.Set("relationTitles", []any{})
		state.Set("computedValues", []any{})
		state.Set("detailFingerprints", []any{})
	}
	state.Extend(O(
		"showSuccessIndicator", false,
		"modelId", id,
		"currentTab", tab,
		"pageLayout", layout,
		"embedded", embedded,
		"hostId", host,
		"quickCreate", quick,
		"detailData", []any{},
		"objectReadBlocked", false,
		"disableModal", AsBool(cx.Param("disableModal")),
	))
	cx.State = state
	_, err := s.load(cx)
	return err
}

func (s *detailScreen) Call(cx *Cx, method string, params []any) error {
	if s.options.Call != nil {
		handled, err := s.options.Call(cx, method, params)
		if err != nil || handled {
			return err
		}
	}
	first := At(params, 0)
	switch {
	case method == "store":
		return s.store(cx)
	case method == "delete":
		return s.delete(cx)
	case method == "closeModal":
		s.closeModal(cx)
	case method == "setFieldValue":
		setFieldValue(cx, first)
	case method == "noerdRecordStored":
		if StrAt(first, "source") != cx.ID {
			return s.resync(cx)
		}
	case method == "storeDetail-"+s.name:
		if host := Get(first, "host"); host != nil && !Equal(host, cx.Get("hostId")) {
			return nil
		}
		return s.store(cx)
	case strings.HasPrefix(method, "refreshList-"):
		_, err := s.load(cx)
		return err
	case strings.HasPrefix(method, "detailStored-"):
		return s.embeddedStored(cx, first)
	case strings.HasPrefix(method, "detailDataUpdated-"):
		if host := Get(first, "host"); host != nil && host != cx.ID {
			return nil
		}
		if update := AsObj(Get(first, "detailData")); update != nil {
			data := cx.ObjectOf("detailData")
			data.Extend(update)
			cx.Set("detailData", data)
		}
	default:
		return Fail(404, "Unknown screen action [%s].", method)
	}
	return nil
}

func (s *detailScreen) Present(cx *Cx) (any, error) {
	layout := cx.Get("pageLayout")
	var id any
	if parsed := modelID(cx); parsed != nil {
		id = *parsed
	}
	p := newPresenter(cx)
	p.options = s.options.Options
	page := p.chrome(layout, abilities{canSave: true, canDelete: !s.options.NotDeletable, hasStore: true, hasDelete: s.resource != nil})
	var form any
	if !s.page || len(AsList(Get(layout, "fields"))) > 0 || len(AsList(Get(layout, "tabs"))) > 0 {
		f, err := p.form(layout, id, cx.Bool("quickCreate"))
		if err != nil {
			return nil, err
		}
		form = f
	}
	var embedded any
	if detail := embeddedDetail(cx); s.page && detail != "" {
		params := NewObj()
		if s.options.EmbeddedArguments != nil {
			params = s.options.EmbeddedArguments(cx)
		}
		params.Set("modelId", id)
		params.Set("embedded", true)
		params.Set("hostId", cx.ID)
		child, err := p.child("embedded-detail", detail, params)
		if err != nil {
			return nil, err
		}
		embedded = child
	}
	props := O(
		"page", page,
		"form", form,
		"lists", p.lists(layout, id),
		"widgets", p.widgets(layout, id),
		"relationBox", nil,
		"embeddedDetail", embedded,
	)
	if !s.page {
		props.Set("isDetail", true)
		props.Set("relationTitles", cx.Get("relationTitles"))
	}
	if s.options.Present != nil {
		if err := s.options.Present(cx, props); err != nil {
			return nil, err
		}
	}
	return props, nil
}
