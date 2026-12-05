package noerd

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"sync"

	"go.laravel.com/inertia"
	"go.laravel.com/routing"
	"go.laravel.com/session"
	"go.laravel.com/web"
)

// FramePath is the URL prefix of screen frames: `/noerd/screen/{name}`.
const FramePath = "/noerd/screen"

// PageURLKey is the session key of the last full page visited.
const PageURLKey = "noerd.page_url"

// Screen is a stateful view the noerd client renders by its name. The state
// lives in the browser and comes back with every action.
type Screen interface {
	// Layout is `app` (the shell), `auth`, `guest` or `none`.
	Layout() string
	// Writable are the state roots the browser may post back.
	Writable() []string
	// Sensitive are state roots that never leave the server filled.
	Sensitive() []string
	// URLBindings are the state roots mirrored in the query string.
	URLBindings(cx *Cx) *Obj
	// Listeners are the bus events the screen answers.
	Listeners(cx *Cx) []string
	// Title of the screen, nil without one.
	Title(cx *Cx) any
	// Mount fills the initial state from the mount arguments.
	Mount(cx *Cx) error
	// Present returns the props of the view.
	Present(cx *Cx) (any, error)
	// Call runs the action method.
	Call(cx *Cx, method string, params []any) error
	// Updated runs after the browser changed the state root.
	Updated(cx *Cx, root string) error
}

// BaseScreen holds the defaults of a screen.
type BaseScreen struct{}

func (BaseScreen) Layout() string            { return "app" }
func (BaseScreen) Writable() []string        { return nil }
func (BaseScreen) Sensitive() []string       { return nil }
func (BaseScreen) URLBindings(*Cx) *Obj      { return NewObj() }
func (BaseScreen) Listeners(*Cx) []string    { return nil }
func (BaseScreen) Title(*Cx) any             { return nil }
func (BaseScreen) Mount(*Cx) error           { return nil }
func (BaseScreen) Present(*Cx) (any, error)  { return []any{}, nil }
func (BaseScreen) Updated(*Cx, string) error { return nil }
func (BaseScreen) Call(_ *Cx, method string, _ []any) error {
	return Fail(404, "Unknown screen action [%s].", method)
}

// ScreenRoute is a route that renders a screen as a page.
type ScreenRoute struct {
	Name   string
	URI    string
	Screen string
	App    string
}

var (
	registryMu     sync.RWMutex
	screenRegistry = map[string]Screen{}
	screenRoutes   []ScreenRoute
)

// RegisterScreen registers screen under its client name (`customer::customers-list`).
func RegisterScreen(name string, screen Screen) {
	registryMu.Lock()
	defer registryMu.Unlock()
	screenRegistry[name] = screen
}

func screenNamed(name string) (Screen, error) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	if screen, ok := screenRegistry[name]; ok {
		return screen, nil
	}
	return nil, Fail(404, "Unknown screen [%s].", name)
}

// ScreenExists reports whether a screen is registered under name.
func ScreenExists(name string) bool {
	registryMu.RLock()
	defer registryMu.RUnlock()
	_, ok := screenRegistry[name]
	return ok
}

// RouteNamed is the page route named name.
func RouteNamed(name string) (ScreenRoute, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	for _, route := range screenRoutes {
		if route.Name == name {
			return route, true
		}
	}
	return ScreenRoute{}, false
}

// RouteURL is the URL of the page route name, its parameters taken from params.
func RouteURL(name string, params *Obj) (string, bool) {
	route, ok := RouteNamed(name)
	if !ok {
		return "", false
	}
	return fillURI(route.URI, params), true
}

// RouteForScreen is the URL of the first page route that shows screen.
func RouteForScreen(screen string) (string, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	for _, route := range screenRoutes {
		if route.Screen == screen {
			return fillURI(route.URI, NewObj()), true
		}
	}
	return "", false
}

func fillURI(uri string, params *Obj) string {
	var b strings.Builder
	for _, segment := range strings.Split(uri, "/") {
		if segment == "" {
			continue
		}
		b.WriteString("/")
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			param := strings.TrimSuffix(segment[1:len(segment)-1], "?")
			b.WriteString(Scalar(params.Get(param)))
		} else {
			b.WriteString(segment)
		}
	}
	if b.Len() == 0 {
		return "/"
	}
	return b.String()
}

func uriParams(uri string) []string {
	var params []string
	for _, segment := range strings.Split(uri, "/") {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			params = append(params, strings.TrimSuffix(segment[1:len(segment)-1], "?"))
		}
	}
	return params
}

// Screens adds the page routes of a package.
type Screens struct {
	router *routing.Router
	app    string
}

// NewScreens starts the page routes on router.
func NewScreens(router *routing.Router) *Screens {
	return &Screens{router: router}
}

// App names the app (`CUSTOMER`) the following pages belong to.
func (s *Screens) App(app string) *Screens {
	s.app = app
	return s
}

// Page renders screen at uri, with its action route, under the name name.
func (s *Screens) Page(name, uri, screen string) *Screens {
	route := ScreenRoute{Name: name, URI: uri, Screen: screen, App: s.app}
	registryMu.Lock()
	screenRoutes = append(screenRoutes, route)
	registryMu.Unlock()

	s.router.Get(uri, func(r *web.Request) *web.Response { return respond(renderPage(route, r)) })
	action := strings.TrimSuffix(uri, "/") + "/_action/{method}"
	s.router.Post(action, func(r *web.Request) *web.Response { return respond(runPageAction(route, r)) })
	return s
}

func respond(res *web.Response, err error) *web.Response {
	if err != nil {
		return web.Fail(err)
	}
	return res
}

// ShortHash is the client half of a screen's identity: a stable short hash.
func ShortHash(input string) string {
	sum := sha256.Sum256([]byte(input))
	return hex.EncodeToString(sum[:])[:20]
}

func instanceID(name, path string) string {
	return ShortHash(name + "|" + path)
}

func flashKey(name, id string) string {
	return "noerd.screens." + strings.NewReplacer(".", "_", ":", "_").Replace(name) + ".instances." + id
}

// ---------------------------------------------------------------- Session values

// SessGet reads a JSON value the noerd screens stored in the session.
func SessGet(s *session.Session, key string) any {
	text, ok := s.Get(key).(string)
	if !ok {
		return nil
	}
	value, err := ParseJSON([]byte(text))
	if err != nil {
		return nil
	}
	return value
}

// SessPut stores a JSON value in the session, keeping the order of its objects.
func SessPut(s *session.Session, key string, value any) {
	s.Put(key, JSON(value))
}

// SessFlash flashes a JSON value.
func SessFlash(s *session.Session, key string, value any) {
	s.Flash(key, JSON(value))
}

// SessString reads a string of the session.
func SessString(s *session.Session, key string) (string, bool) {
	return s.Value[string](key)
}

// ---------------------------------------------------------------- Cx

// Cx is what a screen sees while it mounts, presents and acts.
type Cx struct {
	Name      string
	ID        string
	Path      string
	Query     *Obj
	Frame     bool
	Params    *Obj
	State     *Obj
	Errors    *Obj
	Events    []any
	redirect  *string
	R         *web.Request
	User      *NoerdUser
	TenantID  *int64
	Origin    string
	PagePath  string
	ParentID  string
	Parent    string
	HasParent bool
	mount     *string
	// Before holds the root's value before the browser's change while an Updated hook runs.
	Before    any
	HasBefore bool
}

// Session is the request's session.
func (cx *Cx) Session() *session.Session {
	return cx.R.Session()
}

// Get reads the state root key.
func (cx *Cx) Get(key string) any {
	return cx.State.Get(key)
}

// String reads the state root key as text.
func (cx *Cx) String(key string) string {
	switch v := cx.Get(key).(type) {
	case string:
		return v
	case nil:
		return ""
	default:
		return JSON(v)
	}
}

// Int reads the state root key as an integer.
func (cx *Cx) Int(key string) (int64, bool) {
	return AsInt(cx.Get(key))
}

// Bool reads the state root key as a truth value.
func (cx *Cx) Bool(key string) bool {
	return AsBool(cx.Get(key))
}

// Set sets the state root key.
func (cx *Cx) Set(key string, value any) {
	cx.State.Set(key, value)
}

// Param is the mount argument key, nil when missing or null.
func (cx *Cx) Param(key string) any {
	return cx.Params.Get(key)
}

// ParamInt reads the mount argument key as an integer.
func (cx *Cx) ParamInt(key string) (int64, bool) {
	return AsInt(cx.Param(key))
}

// ParamString reads the mount argument key as text.
func (cx *Cx) ParamString(key string) (string, bool) {
	v := cx.Param(key)
	if v == nil {
		return "", false
	}
	return Scalar(v), true
}

// Dispatch sends the bus event name to the client after the action.
func (cx *Cx) Dispatch(name string, params any) {
	cx.Events = append(cx.Events, O("name", name, "params", params))
}

// Error adds a validation message for the field path field.
func (cx *Cx) Error(field, message string) {
	list, _ := cx.Errors.Get(field).([]any)
	cx.Errors.Set(field, append(list, message))
}

// ErrorT adds the message key, translated, to field.
func (cx *Cx) ErrorT(field, key string) {
	cx.Error(field, cx.T(key))
}

// HasErrors reports whether an action left messages.
func (cx *Cx) HasErrors() bool {
	return cx.Errors.Len() > 0
}

// ObjectOf is the object under the state root key; PHP's `[]` counts as `{}`.
func (cx *Cx) ObjectOf(key string) *Obj {
	return ObjectOf(cx.Get(key))
}

// Redirect ends the action with a visit of url instead of the screen itself.
func (cx *Cx) Redirect(url string) {
	cx.redirect = &url
}

// URL is the absolute URL of path.
func (cx *Cx) URL(path string) string {
	return cx.Origin + path
}

// Locale is the reader's language.
func (cx *Cx) Locale() string {
	if locale, ok := SessString(cx.Session(), LocaleKey); ok && locale != "" {
		return locale
	}
	return "en"
}

// T is key in the reader's language.
func (cx *Cx) T(key string) string {
	return TranslateIn(cx.Locale(), key)
}

// Child mounts a screen nested in this one and returns its payload.
func (cx *Cx) Child(key, name string, params *Obj) (any, error) {
	screen, err := screenNamed(name)
	if err != nil {
		return nil, err
	}
	mount := ShortHash(cx.Name + "|" + key + "|" + name + "|" + JSON(params))
	child := &Cx{
		Name:      name,
		ID:        ShortHash(cx.ID + "|" + key),
		Path:      FramePath + "/" + name,
		Query:     params.Copy(),
		Frame:     true,
		Params:    params.Copy(),
		State:     NewObj(),
		Errors:    NewObj(),
		R:         cx.R,
		User:      cx.User,
		TenantID:  cx.TenantID,
		Origin:    cx.Origin,
		PagePath:  cx.PagePath,
		ParentID:  cx.ID,
		Parent:    cx.Name,
		HasParent: true,
		mount:     &mount,
	}
	if err := screen.Mount(child); err != nil {
		return nil, err
	}
	return payload(screen, child)
}

func selectedTenant(r *web.Request) *int64 {
	if id, ok := r.Session().Value[int64](SelectedTenant); ok {
		return &id
	}
	return nil
}

func newCx(r *web.Request, name, path string, params, query *Obj, frame bool) *Cx {
	pagePath := path
	if frame {
		if referer := r.Header.Get("Referer"); referer != "" {
			if _, rest, ok := strings.Cut(referer, "://"); ok {
				if at := strings.Index(rest, "/"); at >= 0 {
					pagePath, _, _ = strings.Cut(rest[at:], "?")
				}
			}
		}
	}
	return &Cx{
		Name:     name,
		ID:       instanceID(name, path),
		Path:     path,
		Query:    query,
		Frame:    frame,
		Params:   params,
		State:    NewObj(),
		Errors:   NewObj(),
		R:        r,
		User:     r.User[NoerdUser](),
		TenantID: selectedTenant(r),
		Origin:   r.Root(),
		PagePath: pagePath,
	}
}

// RootCx is a context outside any screen (the shell around a page).
func RootCx(r *web.Request) *Cx {
	path := r.URL.Path
	return &Cx{
		ID:       ShortHash(path),
		Path:     path,
		Query:    NewObj(),
		Params:   NewObj(),
		State:    NewObj(),
		Errors:   NewObj(),
		R:        r,
		User:     r.User[NoerdUser](),
		TenantID: selectedTenant(r),
		Origin:   r.Root(),
		PagePath: path,
	}
}

func (cx *Cx) payloadPath() string {
	if cx.Query.Len() == 0 {
		return cx.Path
	}
	return cx.Path + "?" + BuildQuery(cx.Query)
}

func contains(list []string, item string) bool {
	for _, entry := range list {
		if entry == item {
			return true
		}
	}
	return false
}

// payload is the screen as `runtime/screen.ts` reads it.
func payload(screen Screen, cx *Cx) (any, error) {
	props, err := screen.Present(cx)
	if err != nil {
		return nil, err
	}
	state := cx.State.Copy()
	for _, root := range screen.Sensitive() {
		if state.Has(root) {
			state.Set(root, "")
		}
	}
	var title any
	if t := screen.Title(cx); t != nil {
		title = t
	}
	writable := []any{}
	for _, root := range screen.Writable() {
		writable = append(writable, root)
	}
	listeners := []any{}
	for _, event := range screen.Listeners(cx) {
		listeners = append(listeners, event)
	}
	events := cx.Events
	if events == nil {
		events = []any{}
	}
	out := O(
		"id", cx.ID,
		"name", cx.Name,
		"view", cx.Name,
		"layout", screen.Layout(),
		"title", title,
		"path", cx.payloadPath(),
		"state", MapValue(state),
		"props", props,
		"errors", cx.Errors,
		"events", events,
		"listeners", listeners,
		"writable", writable,
		"url", MapValue(screen.URLBindings(cx)),
	)
	if cx.mount != nil {
		out.Set("mount", *cx.mount)
	}
	return out, nil
}

func restoreFlash(screen Screen, cx *Cx) {
	outcome := SessGet(cx.Session(), flashKey(cx.Name, cx.ID))
	if outcome == nil {
		return
	}
	writable := screen.Writable()
	if state := AsObj(Get(outcome, "state")); state != nil {
		for _, root := range state.Keys() {
			if contains(writable, root) {
				cx.State.Set(root, state.Get(root))
			}
		}
	}
	if errors := AsObj(Get(outcome, "errors")); errors != nil {
		cx.Errors = errors
	}
	if events := AsList(Get(outcome, "events")); events != nil {
		cx.Events = append(cx.Events, events...)
	}
}

func requestQuery(r *web.Request) *Obj {
	return ParseQuery(r.URL.RawQuery)
}

func renderPage(route ScreenRoute, r *web.Request) (*web.Response, error) {
	screen, err := screenNamed(route.Screen)
	if err != nil {
		return nil, err
	}
	session := r.Session()
	if route.App != "" {
		session.Put(SelectedApp, route.App)
	}
	query := requestQuery(r)
	params := query.Copy()
	for _, name := range uriParams(route.URI) {
		if value := r.PathValue(name); value != "" {
			params.Set(name, value)
		}
	}
	path := r.URL.Path
	full := path
	if r.URL.RawQuery != "" {
		full = path + "?" + r.URL.RawQuery
	}
	asModal := false
	if modal := query.Get("modal"); modal != nil {
		asModal = Scalar(modal) == "true" || Scalar(modal) == "1"
	}

	// The URL a routed modal writes, loaded as a page: reopen the record as a
	// modal over the last page of the session.
	if asModal {
		if previous, ok := SessString(session, PageURLKey); ok && previous != full {
			arguments := NewObj()
			for _, name := range uriParams(route.URI) {
				value := r.PathValue(name)
				if value != "" && value != "new" {
					arguments.Set(name, value)
				} else {
					arguments.Set(name, nil)
				}
			}
			session.Reflash()
			SessFlash(session, ModalOpenKey, O("component", route.Screen, "arguments", arguments, "url", full, "route", route.Name))
			return web.Redirect(previous), nil
		}
	}

	cx := newCx(r, route.Screen, path, params, query, false)
	if err := screen.Mount(cx); err != nil {
		return nil, err
	}
	restoreFlash(screen, cx)
	body, err := payload(screen, cx)
	if err != nil {
		return nil, err
	}
	if !asModal {
		session.Put(PageURLKey, full)
	}
	return inertia.Render("noerd/Screen", inertia.Props{"screen": body}), nil
}

func renderFrame(r *web.Request) (*web.Response, error) {
	name := r.PathValue("name")
	screen, err := screenNamed(name)
	if err != nil {
		return nil, err
	}
	query := requestQuery(r)
	cx := newCx(r, name, FramePath+"/"+name, query.Copy(), query, true)
	if err := screen.Mount(cx); err != nil {
		return nil, err
	}
	restoreFlash(screen, cx)
	body, err := payload(screen, cx)
	if err != nil {
		return nil, err
	}
	return inertia.Render("noerd/Screen", inertia.Props{"screen": body}), nil
}

func runFrameAction(r *web.Request) (*web.Response, error) {
	name := r.PathValue("name")
	query := requestQuery(r)
	cx := newCx(r, name, FramePath+"/"+name, query.Copy(), query, true)
	return runAction(cx, r, nil)
}

func runPageAction(route ScreenRoute, r *web.Request) (*web.Response, error) {
	query := requestQuery(r)
	params := query.Copy()
	for _, name := range uriParams(route.URI) {
		if value := r.PathValue(name); value != "" {
			params.Set(name, value)
		}
	}
	path := r.URL.Path
	if at := strings.LastIndex(path, "/_action/"); at >= 0 {
		path = path[:at]
	}
	cx := newCx(r, route.Screen, path, params, query, false)
	return runAction(cx, r, &route)
}

func runAction(cx *Cx, r *web.Request, route *ScreenRoute) (*web.Response, error) {
	screen, err := screenNamed(cx.Name)
	if err != nil {
		return nil, err
	}
	method := r.PathValue("method")

	bodyState, touched, params := NewObj(), []string{}, []any{}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, Fail(400, "Invalid screen action body: %s", err)
	}
	if len(raw) > 0 {
		parsed, err := ParseJSON(raw)
		if err != nil {
			return nil, Fail(400, "Invalid screen action body: %s", err)
		}
		if state := AsObj(Get(parsed, "state")); state != nil {
			bodyState = state
		}
		for _, root := range AsList(Get(parsed, "touched")) {
			if s, ok := root.(string); ok {
				touched = append(touched, s)
			}
		}
		if list := AsList(Get(parsed, "params")); list != nil {
			params = list
		}
	}

	if err := screen.Mount(cx); err != nil {
		return nil, err
	}

	writable := screen.Writable()
	for _, root := range bodyState.Keys() {
		if contains(writable, root) && !contains(touched, root) {
			cx.State.Set(root, bodyState.Get(root))
		}
	}
	for _, root := range touched {
		if !contains(writable, root) {
			continue
		}
		value, ok := bodyState.Lookup(root)
		if !ok {
			continue
		}
		before, had := cx.State.Lookup(root)
		changed := !had || !Equal(before, value)
		cx.State.Set(root, value)
		if changed {
			cx.Before, cx.HasBefore = before, had
			if err := screen.Updated(cx, root); err != nil {
				return nil, err
			}
			cx.Before, cx.HasBefore = nil, false
		}
	}

	switch method {
	case "$refresh":
	case "__dispatch":
		event := Scalar(At(params, 0))
		payloadValue := At(params, 1)
		if contains(screen.Listeners(cx), event) {
			if err := screen.Call(cx, event, []any{payloadValue}); err != nil {
				return nil, err
			}
		}
	default:
		if err := screen.Call(cx, method, params); err != nil {
			return nil, err
		}
	}

	target := ""
	if cx.redirect != nil {
		target = *cx.redirect
	} else {
		target = targetURL(screen, cx, route)
	}
	targetPath, _, _ := strings.Cut(target, "?")
	targetPath = strings.TrimPrefix(targetPath, cx.Origin)

	events := cx.Events
	if events == nil {
		events = []any{}
	}
	outcome := O("state", flashedState(screen, cx), "errors", cx.Errors, "events", events)
	SessFlash(cx.Session(), flashKey(cx.Name, instanceID(cx.Name, targetPath)), outcome)

	if route != nil && cx.redirect == nil {
		if back, ok := routedModalReturn(r, targetPath); ok {
			target = back
		}
	}
	return web.Redirect(target).WithStatus(http.StatusSeeOther), nil
}

func routedModalReturn(r *web.Request, pagePath string) (string, bool) {
	referer := r.Header.Get("Referer")
	if referer == "" {
		return "", false
	}
	rest, ok := strings.CutPrefix(referer, r.Root())
	if !ok {
		return "", false
	}
	path, query, ok := strings.Cut(rest, "?")
	if !ok {
		return "", false
	}
	modal := Scalar(ParseQuery(query).Get("modal"))
	if (modal == "true" || modal == "1") && path != pagePath && strings.HasPrefix(path, "/") {
		return rest, true
	}
	return "", false
}

// targetURL is where an action ends: the screen's own URL, its route
// parameters and URL bindings taken from the state the action left.
func targetURL(screen Screen, cx *Cx, route *ScreenRoute) string {
	if route == nil {
		query := cx.Query.Copy()
		query.Retain(func(key string, _ any) bool {
			current, ok := cx.State.Lookup(key)
			return !ok || current != nil
		})
		for _, key := range query.Keys() {
			if current, ok := cx.State.Lookup(key); ok {
				query.Set(key, current)
			}
		}
		if query.Len() == 0 {
			return cx.Path
		}
		return cx.Path + "?" + BuildQuery(query)
	}

	routeParams := uriParams(route.URI)
	values := cx.Params.Copy()
	for _, name := range routeParams {
		if value := cx.State.Get(name); value != nil {
			values.Set(name, value)
		}
	}
	path := fillURI(route.URI, values)

	query := NewObj()
	bindings := screen.URLBindings(cx)
	for _, prop := range bindings.Keys() {
		if contains(routeParams, prop) {
			continue
		}
		binding := bindings.Get(prop)
		alias := prop
		if as, ok := Get(binding, "as").(string); ok {
			alias = as
		}
		value := cx.Get(prop)
		except := Get(binding, "except")
		if value == nil || Equal(value, except) || Equal(value, []any{}) || Equal(value, NewObj()) {
			continue
		}
		query.Set(alias, value)
	}
	if query.Len() == 0 {
		return path
	}
	return path + "?" + BuildQuery(query)
}

func flashedState(screen Screen, cx *Cx) *Obj {
	bound := screen.URLBindings(cx)
	sensitive := screen.Sensitive()
	out := NewObj()
	for _, root := range screen.Writable() {
		if bound.Has(root) || contains(sensitive, root) {
			continue
		}
		if value, ok := cx.State.Lookup(root); ok {
			out.Set(root, value)
		}
	}
	return out
}

// RegisterFrameRoutes adds the frame routes: `GET /noerd/screen/{name}` and its actions.
func RegisterFrameRoutes(route *routing.Router) {
	route.Get(FramePath+"/{name}", func(r *web.Request) *web.Response { return respond(renderFrame(r)) })
	route.Post(FramePath+"/{name}/_action/{method}", func(r *web.Request) *web.Response { return respond(runFrameAction(r)) })
}
