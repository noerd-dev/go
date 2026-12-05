package noerd

import (
	"os"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/web"
)

const (
	navigationWidth    = "280px"
	appsWidth          = "80px"
	showSidebarKey     = "noerd.shell.show_sidebar"
	showAppbarKey      = "noerd.shell.show_appbar"
	navigationWidthKey = "noerd.shell.navigation_width"
	fullscreenKey      = "modal_fullscreen"
	// ModalOpenKey is the session flash of a routed modal reopened over a page.
	ModalOpenKey = "noerd-modal.open"
)

func registerShell() {
	RegisterScreen("noerd::auth.login", loginScreen{})
	RegisterScreen("noerd::layout.environment-banner", environmentBanner{})
	RegisterScreen("noerd::layout.impersonation-banner", impersonationBanner{})
	RegisterScreen("noerd::layout.banner", banner{})
	RegisterScreen("noerd::layout.sidebar", sidebar{})
	RegisterScreen("noerd::layout.app-bar", appBar{})
	RegisterScreen("noerd::layout.sidebar-navigation", sidebarNavigation{})
	RegisterScreen("noerd::layout.top-bar", topBar{})
	RegisterScreen("noerd::layout.quick-menu", quickMenu{})
	RegisterScreen("noerd::layout.dashboard-widgets", dashboardWidgets{})
	RegisterScreen("noerd::noerd-apps", noerdApps{})
}

func sessBool(cx *Cx, key string, def bool) bool {
	if v, ok := cx.Session().Value[bool](key); ok {
		return v
	}
	return def
}

// SelectedAppOf is the app the session works in.
func SelectedAppOf(cx *Cx) any {
	if app, ok := SessString(cx.Session(), SelectedApp); ok {
		return app
	}
	return nil
}

func navWidth(cx *Cx) string {
	if width, ok := SessString(cx.Session(), navigationWidthKey); ok {
		return width
	}
	return navigationWidth
}

func appArgument(cx *Cx) *Obj {
	return O("app", SelectedAppOf(cx))
}

func shellProps(cx *Cx) (any, error) {
	authenticated := cx.User != nil
	environment, err := cx.Child("environmentBanner", "noerd::layout.environment-banner", NewObj())
	if err != nil {
		return nil, err
	}
	if !authenticated {
		return O(
			"showSidebar", true, "showAppbar", true, "navigationWidth", navigationWidth, "appsWidth", appsWidth,
			"hasNavigation", false, "environmentBanner", environment, "impersonationBanner", nil,
			"banner", nil, "sidebar", nil, "topBar", nil,
		), nil
	}
	out := O(
		"showSidebar", sessBool(cx, showSidebarKey, true),
		"showAppbar", sessBool(cx, showAppbarKey, true),
		"navigationWidth", navWidth(cx),
		"appsWidth", appsWidth,
		"hasNavigation", SelectedAppOf(cx) != nil,
		"environmentBanner", environment,
	)
	for _, child := range []struct {
		key, name string
		params    *Obj
	}{
		{"impersonationBanner", "noerd::layout.impersonation-banner", NewObj()},
		{"banner", "noerd::layout.banner", NewObj()},
		{"sidebar", "noerd::layout.sidebar", appArgument(cx)},
		{"topBar", "noerd::layout.top-bar", NewObj()},
	} {
		payload, err := cx.Child(child.key, child.name, child.params)
		if err != nil {
			return nil, err
		}
		out.Set(child.key, payload)
	}
	return out, nil
}

func openApp(cx *Cx, name string) error {
	app, err := FindTenantApp(cx.R, name)
	if err != nil || app == nil {
		return err
	}
	cx.Session().Put(SelectedApp, app.Name)
	path, ok := RouteURL(app.Route, NewObj())
	if !ok {
		path = HomePath
	}
	cx.Redirect(cx.URL(path))
	return nil
}

func tenantAppsOf(cx *Cx) ([]any, error) {
	out := []any{}
	if cx.TenantID == nil {
		return out, nil
	}
	apps, err := TenantApps(cx.R, *cx.TenantID)
	if err != nil {
		return nil, err
	}
	for _, app := range apps {
		out = append(out, O("id", app.ID, "name", app.Name, "title", app.Title, "icon", app.Icon, "isActive", app.IsActive))
	}
	return out, nil
}

func isAdminCx(cx *Cx) (bool, error) {
	if cx.User == nil {
		return false, nil
	}
	if cx.TenantID != nil {
		return cx.User.IsAdminOf(cx.R, *cx.TenantID)
	}
	return cx.User.SuperAdmin, nil
}

type environmentBanner struct{ BaseScreen }

func (environmentBanner) Mount(cx *Cx) error {
	env := string(config.From(cx.R).App.Env)
	local := env != "production" && env != "prod"
	if local && os.Getenv("NOERD_ENVIRONMENT_BANNER") == "true" {
		cx.State = O("environment", env, "label", strings.ToUpper(env), "bgClass", "bg-amber-500")
	} else {
		cx.State = O("environment", nil, "label", "", "bgClass", "")
	}
	return nil
}

type impersonationBanner struct{ BaseScreen }

func (impersonationBanner) Mount(cx *Cx) error {
	active := ImpersonationActive(cx)
	name := ""
	if active && cx.User != nil {
		name = cx.User.Name
	}
	cx.State = O("isImpersonating", active, "userName", name)
	return nil
}

func (impersonationBanner) Call(cx *Cx, method string, _ []any) error {
	if method == "stopImpersonating" {
		if err := StopImpersonation(cx); err != nil {
			return err
		}
		cx.Redirect(cx.URL("/noerd/setup/users"))
	}
	return nil
}

type banner struct{ BaseScreen }

func (banner) Writable() []string { return []string{"dismissedBanners"} }
func (banner) Mount(cx *Cx) error {
	cx.State = O("banners", []any{}, "dismissedBanners", []any{})
	return nil
}
func (banner) Present(*Cx) (any, error) { return O("activeBanner", nil), nil }

type sidebar struct{ BaseScreen }

func (sidebar) Call(cx *Cx, method string, params []any) error {
	switch method {
	case "openHome":
		cx.Redirect(cx.URL(HomePath))
	case "toggleAppbar":
		cx.Session().Put(showAppbarKey, !sessBool(cx, showAppbarKey, true))
	case "saveSidebarWidth":
		if width, ok := At(params, 0).(string); ok {
			cx.Session().Put(navigationWidthKey, width)
		}
	}
	return nil
}

func (sidebar) Present(cx *Cx) (any, error) {
	bar, err := cx.Child("appBar", "noerd::layout.app-bar", appArgument(cx))
	if err != nil {
		return nil, err
	}
	nav, err := cx.Child("navigation", "noerd::layout.sidebar-navigation", appArgument(cx))
	if err != nil {
		return nil, err
	}
	return O("hasNavigation", SelectedAppOf(cx) != nil, "navigationWidth", navWidth(cx), "appBar", bar, "navigation", nav), nil
}

type appBar struct{ BaseScreen }

func (appBar) Call(cx *Cx, method string, params []any) error {
	switch method {
	case "openApp":
		return openApp(cx, Scalar(At(params, 0)))
	case "openHome":
		cx.Redirect(cx.URL(HomePath))
	}
	return nil
}

func (appBar) Present(cx *Cx) (any, error) {
	apps, err := tenantAppsOf(cx)
	if err != nil {
		return nil, err
	}
	return O("authenticated", cx.User != nil, "homeApp", "noerd-apps", "selectedApp", SelectedAppOf(cx), "apps", apps, "appVersion", ""), nil
}

type sidebarNavigation struct{ BaseScreen }

func (sidebarNavigation) Writable() []string { return []string{"expanded"} }

func (sidebarNavigation) Mount(cx *Cx) error {
	navigations := []any{}
	if app, ok := SelectedAppOf(cx).(string); ok {
		config := NavigationConfig(app)
		if menus := AsList(Get(At(config, 0), "blockMenus")); menus != nil {
			for _, raw := range menus {
				menu := ObjectOf(Clone(raw))
				if kind, ok := menu.Lookup("dynamic"); ok {
					menu.Del("dynamic")
					menu.Set("navigations", dynamicNavigation(Scalar(kind)))
				}
				if entries := AsList(menu.Get("navigations")); entries != nil {
					kept := []any{}
					for _, entry := range entries {
						if key, ok := Get(entry, "config").(string); ok && !ConfigEnabled(key) {
							continue
						}
						kept = append(kept, entry)
					}
					menu.Set("navigations", kept)
				}
				menu.Set("show", true)
				navigations = append(navigations, menu)
			}
		}
	}
	expanded, blocks := []any{}, []any{}
	for i, menu := range navigations {
		expanded = append(expanded, true)
		blocks = append(blocks, navigationBlock(cx, i, menu))
	}
	cx.State = O("expanded", expanded, "navigations", navigations, "openSubmenu", nil, "blocks", blocks)
	return nil
}

func dynamicNavigation(kind string) []any {
	out := []any{}
	if kind == "setup-collections" {
		for _, definition := range SetupCollections() {
			out = append(out, O("title", definition.Get("titleList"), "link", "/noerd/setup/collections?key="+StrAt(definition, "key"), "heroicon", "archive-box"))
		}
	}
	return out
}

func navigationBlock(cx *Cx, index int, menu any) *Obj {
	title := StrAt(menu, "title")
	entries := []any{}
	for _, entry := range AsList(Get(menu, "navigations")) {
		entries = append(entries, navigationEntry(cx, entry))
	}
	return O("key", index, "title", cx.T(title), "rawTitle", title, "heroicon", Get(menu, "heroicon"), "style", "list", "isSubmenu", false, "entries", entries, "entry", nil)
}

func navigationEntry(cx *Cx, entry any) *Obj {
	text := func(key string) (string, bool) {
		s, ok := Get(entry, key).(string)
		return s, ok
	}
	routeName, hasRoute := text("route")
	link, hasLink := text("link")
	external := hasLink && !strings.HasPrefix(link, "/")

	path, hasPath := "", false
	if hasRoute {
		path, hasPath = RouteURL(routeName, NewObj())
	}
	if !hasPath && hasLink && strings.HasPrefix(link, "/") {
		path, hasPath = link, true
	}
	var href any
	if external {
		href = link
	} else if hasPath {
		href = cx.URL(path)
	}
	active := false
	if hasPath {
		if page, query, ok := strings.Cut(path, "?"); ok {
			active = page == cx.PagePath
			for _, pair := range strings.Split(query, "&") {
				key, value, ok := strings.Cut(pair, "=")
				if !ok || cx.Query.Get(key) == nil || Scalar(cx.Query.Get(key)) != value {
					active = false
				}
			}
		} else {
			active = path == cx.PagePath
		}
	}
	title, _ := text("title")
	key := routeName
	if !hasRoute {
		key = title
	}
	return O(
		"title", cx.T(title),
		"heroicon", Get(entry, "heroicon"),
		"external", external,
		"hasTarget", href != nil || HasPath(entry, "modalComponent"),
		"isActive", active,
		"href", href,
		"isLink", false,
		"modalRoute", Get(entry, "modalRoute"),
		"modalComponent", Get(entry, "modalComponent"),
		"arguments", GetOr(entry, "arguments", []any{}),
		"newRoute", Get(entry, "newRoute"),
		"newComponent", Get(entry, "newComponent"),
		"newArguments", GetOr(entry, "newArguments", []any{}),
		"newSize", Get(entry, "newSize"),
		"key", key,
	)
}

type topBar struct{ BaseScreen }

func (topBar) Call(cx *Cx, method string, params []any) error {
	flag := len(params) == 0 || AsBool(params[0])
	switch method {
	case "setSidebarVisibility":
		cx.Session().Put(showSidebarKey, flag)
	case "setAppbarVisibility":
		cx.Session().Put(showAppbarKey, flag)
	case "logout":
		if err := auth.Logout(cx.R); err != nil {
			return err
		}
		cx.User = nil
		cx.Redirect(cx.URL(LoginPath))
	}
	return nil
}

func (topBar) Mount(cx *Cx) error {
	cx.State = O("topBarComponents", []any{})
	return nil
}

func (topBar) Present(cx *Cx) (any, error) {
	admin, err := isAdminCx(cx)
	if err != nil {
		return nil, err
	}
	initials := ""
	if cx.User != nil {
		initials = cx.User.Initials()
	}
	quick, err := cx.Child("quickMenu", "noerd::layout.quick-menu", NewObj())
	if err != nil {
		return nil, err
	}
	return O("hasNavigation", SelectedAppOf(cx) != nil, "isAdmin", admin, "initials", initials, "showProfile", true,
		"profileUrl", cx.URL("/noerd/user"), "setupUrl", cx.URL("/noerd/setup"), "quickMenu", quick, "slots", []any{}), nil
}

type quickMenu struct{ BaseScreen }

func (quickMenu) Mount(cx *Cx) error {
	cx.State = O("config", O("buttons", []any{}))
	return nil
}
func (quickMenu) Present(*Cx) (any, error) { return O("tenantSwitcher", nil, "buttons", []any{}), nil }

type dashboardWidgets struct{ BaseScreen }

func (dashboardWidgets) Mount(cx *Cx) error {
	cx.State = O("widgets", []any{})
	return nil
}
func (dashboardWidgets) Present(*Cx) (any, error) { return O("widgets", []any{}), nil }

type noerdApps struct{ BaseScreen }

func (noerdApps) Call(cx *Cx, method string, params []any) error {
	switch method {
	case "openApp":
		return openApp(cx, Scalar(At(params, 0)))
	case "openHome":
		cx.Redirect(cx.URL(HomePath))
	}
	return nil
}

func (noerdApps) Mount(cx *Cx) error {
	cx.State = O("overviewComponents", []any{})
	return nil
}

func (noerdApps) Present(cx *Cx) (any, error) {
	apps, err := tenantAppsOf(cx)
	if err != nil {
		return nil, err
	}
	widgets, err := cx.Child("dashboardWidgets", "noerd::layout.dashboard-widgets", NewObj())
	if err != nil {
		return nil, err
	}
	return O("apps", apps, "selectedApp", SelectedAppOf(cx), "overview", []any{}, "dashboardWidgets", widgets), nil
}

// ---------------------------------------------------------------- Modal stack

func modalSharedState(cx *Cx) *Obj {
	var open any
	if flashed := SessGet(cx.Session(), ModalOpenKey); flashed != nil {
		open = flashedModal(flashed)
	}
	return O("open", open, "fullscreen", sessBool(cx, fullscreenKey, false), "position", "center")
}

func flashedModal(flashed any) any {
	component, ok := Get(flashed, "component").(string)
	if !ok || !ScreenExists(component) {
		return nil
	}
	arguments := any([]any{})
	if args := AsObj(Get(flashed, "arguments")); args.Len() > 0 {
		arguments = args
	}
	url := Get(flashed, "url")
	var route any
	if url != nil {
		route = Get(flashed, "route")
	}
	return O("id", ShortHash(component+time.Now().String()), "component", component, "arguments", arguments,
		"position", "center", "size", "default", "url", url, "route", route, "urlParameters", []any{},
		"forceFullscreen", false, "source", nil)
}

var urlNeutralArguments = []string{"quickCreate", "embedded", "disableModal", "source", "context"}

func modalOpen(r *web.Request) *web.Response {
	body := NewObj()
	if raw, err := readBody(r); err == nil && len(raw) > 0 {
		parsed, err := ParseJSON(raw)
		if err != nil {
			return web.Fail(Fail(400, "Invalid modal request: %s", err))
		}
		body = ObjectOf(parsed)
	}
	arguments := NewObj()
	switch x := body.Get("arguments").(type) {
	case *Obj:
		arguments = x
	case nil:
	case []any:
		if len(x) > 0 {
			arguments.Set("modelId", x)
		}
	default:
		arguments.Set("modelId", x)
	}
	component, _ := body.Get("modalComponent").(string)
	var url, routeName any
	if name, ok := body.Get("route").(string); ok {
		if route, found := RouteNamed(name); found {
			rewrite := true
			if b, ok := body.Get("rewriteUrl").(bool); ok {
				rewrite = b
			}
			if rewrite && urlIsTruthful(route.URI, arguments) {
				params := arguments.Copy()
				if id := params.Get("modelId"); (id == nil || id == "") && strings.Contains(route.URI, "{modelId}") {
					params.Set("modelId", "new")
				}
				url = fillURI(route.URI, params) + "?modal=true"
				routeName = route.Name
			}
			component = route.Screen
		}
	}
	if component == "" {
		return web.JSON(O("modal", nil))
	}
	position, size := "center", "default"
	if s, ok := body.Get("position").(string); ok {
		position = s
	}
	if s, ok := body.Get("size").(string); ok {
		size = s
	}
	return web.JSON(O("modal", O(
		"component", component, "arguments", MapValue(arguments), "position", position, "size", size,
		"url", url, "route", routeName, "urlParameters", []any{}, "forceFullscreen", false, "source", body.Get("source"),
	)))
}

func urlIsTruthful(uri string, arguments *Obj) bool {
	for _, key := range arguments.Keys() {
		value := arguments.Get(key)
		empty := value == nil || value == false || value == "" || (AsList(value) != nil && len(AsList(value)) == 0)
		if !empty && !strings.Contains(uri, "{"+key+"}") && !contains(urlNeutralArguments, key) {
			return false
		}
	}
	return true
}

func modalFullscreen(r *web.Request) *web.Response {
	s := r.Session()
	on := true
	if v, ok := s.Value[bool](fullscreenKey); ok {
		on = !v
	}
	s.Put(fullscreenKey, on)
	return web.JSON(O("fullscreen", on))
}

// OpenModal opens a modal from a screen action (`Noerd::modalFor`): the route
// as a modal when there is one, else the component.
func OpenModal(cx *Cx, route, component any, arguments any) {
	rewrite := !cx.HasParent && !cx.Frame
	cx.Dispatch("noerdModal", O("route", route, "modalComponent", component, "arguments", arguments,
		"position", nil, "size", nil, "rewriteUrl", rewrite && route != nil, "source", cx.Name))
}
