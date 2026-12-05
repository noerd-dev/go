package noerd

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

const (
	// LoginPath is the login page.
	LoginPath = "/noerd/login"
	// HomePath is the apps overview.
	HomePath = "/noerd/apps"
	// SelectedTenant is the session key of the tenant the session works in.
	SelectedTenant = "noerd.selected_tenant_id"
	// SelectedApp is the session key of the app the session works in.
	SelectedApp = "noerd.selected_app"
	// IntendedURL is where a guest was going before the login.
	IntendedURL = "url.intended"
	// Impersonator is the session key of the administrator behind an impersonation.
	Impersonator = "noerd.impersonator"
)

// Authenticate sends guests to the login page, remembering where they were going.
var Authenticate = web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
	if r.User[NoerdUser]() != nil {
		return next(r)
	}
	if r.Method == http.MethodGet && r.Header.Get("X-Noerd-Frame") == "" {
		r.Session().Put(IntendedURL, r.FullURL())
	}
	if r.Header.Get("X-Inertia") != "" {
		return inertia.Location(LoginPath)
	}
	return web.Redirect(LoginPath)
})

// RedirectIfAuthenticated sends signed-in users away from the guest pages.
var RedirectIfAuthenticated = web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
	if r.User[NoerdUser]() != nil {
		return web.Redirect(HomePath)
	}
	return next(r)
})

// EnsureTenantMembership selects a tenant the user is a member of: the one of
// their settings, else their first. A user without a tenant gets a 403.
var EnsureTenantMembership = web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
	user := r.User[NoerdUser]()
	if user == nil {
		return next(r)
	}
	session := r.Session()
	valid := false
	if tenantID, ok := session.Value[int64](SelectedTenant); ok {
		member, err := user.IsMemberOf(r, tenantID)
		if err != nil {
			return web.Fail(err)
		}
		valid = member
	}
	if !valid {
		settings, err := user.Settings(r)
		if err != nil {
			return web.Fail(err)
		}
		tenants, err := user.TenantIDs(r)
		if err != nil {
			return web.Fail(err)
		}
		var chosen *int64
		if settings.SelectedTenantID != nil && contains64(tenants, *settings.SelectedTenantID) {
			chosen = settings.SelectedTenantID
		} else if len(tenants) > 0 {
			chosen = &tenants[0]
		}
		if chosen == nil {
			return web.Abortf(http.StatusForbidden, "You are not a member of any tenant.")
		}
		session.Put(SelectedTenant, *chosen)
	}
	return next(r)
})

// RequireAdmin lets only administrators enter the setup app.
var RequireAdmin = web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
	user := r.User[NoerdUser]()
	if user == nil {
		return web.Abort(http.StatusForbidden)
	}
	admin, err := user.IsAdmin(r)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return web.Abort(http.StatusForbidden)
	}
	return next(r)
})

func contains64(list []int64, item int64) bool {
	for _, entry := range list {
		if entry == item {
			return true
		}
	}
	return false
}

// loginScreen is `noerd::auth.login`.
type loginScreen struct{ BaseScreen }

func (loginScreen) Layout() string      { return "auth" }
func (loginScreen) Writable() []string  { return []string{"login", "password", "remember"} }
func (loginScreen) Sensitive() []string { return []string{"password"} }

func (loginScreen) Mount(cx *Cx) error {
	cx.State = O("login", "", "password", "", "remember", false)
	return nil
}

func (loginScreen) Present(cx *Cx) (any, error) {
	var status any
	if text, ok := SessString(cx.Session(), "status"); ok {
		status = text
	}
	return O(
		"title", cx.T("Log in to your account"),
		"description", cx.T("Enter your email and password below to log in"),
		"loginLabel", cx.T("Email address"),
		"status", status,
		"loginComponents", []any{},
		"passwordLogin", true,
		"usernameLogin", false,
		"forgotPasswordUrl", cx.URL("/noerd/forgot-password"),
	), nil
}

func (loginScreen) Call(cx *Cx, method string, _ []any) error {
	if method != "authenticate" {
		return nil
	}
	login := strings.TrimSpace(cx.String("login"))
	password := cx.String("password")
	if login == "" {
		cx.Error("login", cx.T("The email address field is required."))
	}
	if password == "" {
		cx.Error("password", cx.T("The password field is required."))
	}
	if cx.HasErrors() {
		return nil
	}

	user, err := auth.Validate[NoerdUser](cx.R, login, password)
	if err != nil {
		return err
	}
	if user == nil {
		cx.Error("login", cx.T("These credentials do not match our records."))
		return nil
	}
	if err := auth.Login(cx.R, user, cx.Bool("remember")); err != nil {
		return err
	}
	cx.User = user

	settings, err := user.Settings(cx.R)
	if err != nil {
		return err
	}
	cx.Session().Put(LocaleKey, settings.Locale)
	if settings.SelectedTenantID != nil {
		cx.Session().Put(SelectedTenant, *settings.SelectedTenantID)
	}
	if intended, ok := cx.Session().Pull[string](IntendedURL); ok && intended != "" {
		cx.Redirect(intended)
	} else {
		cx.Redirect(cx.URL(HomePath))
	}
	return nil
}

// ImpersonationActive reports whether the session impersonates a user.
func ImpersonationActive(cx *Cx) bool {
	_, ok := cx.Session().Value[int64](Impersonator)
	return ok
}

// StartImpersonation signs in as target, remembering the signed-in administrator.
func StartImpersonation(cx *Cx, target *NoerdUser) error {
	admin := cx.User
	if admin == nil {
		return Fail(http.StatusForbidden, "Forbidden")
	}
	if !ImpersonationActive(cx) {
		cx.Session().Put(Impersonator, admin.ID)
	}
	if err := auth.Login(cx.R, target, false); err != nil {
		return err
	}
	now := Now()
	if err := db.Table("noerd_logins").Insert(cx.R, db.Values{"user_id": target.ID, "impersonated_by_id": admin.ID, "remember": false, "created_at": now}); err != nil {
		return err
	}
	settings, err := target.Settings(cx.R)
	if err != nil {
		return err
	}
	cx.Session().Put(LocaleKey, settings.Locale)
	cx.User = target
	return nil
}

// StopImpersonation signs back in as the administrator.
func StopImpersonation(cx *Cx) error {
	adminID, ok := cx.Session().Pull[int64](Impersonator)
	if !ok {
		return nil
	}
	admin, err := FindUser(cx.R, adminID)
	if err != nil || admin == nil {
		return err
	}
	if err := auth.Login(cx.R, admin, false); err != nil {
		return err
	}
	settings, err := admin.Settings(cx.R)
	if err != nil {
		return err
	}
	cx.Session().Put(LocaleKey, settings.Locale)
	cx.User = admin
	return nil
}

// SharedProps are the props noerd shares with every page: `noerd` and
// `noerdTranslations`. Call it from the application's inertia middleware.
func SharedProps(r *web.Request) (inertia.Props, error) {
	return inertia.Props{
		"errors": NewObj(),
		"noerd": inertia.Lazy(func(ctx context.Context) (any, error) {
			return sharedNoerd(RootCx(r))
		}),
		"noerdTranslations": inertia.Once(func(ctx context.Context) (any, error) {
			return Catalogue(RootCx(r).Locale()), nil
		}),
	}, nil
}

func sharedNoerd(cx *Cx) (any, error) {
	shell, err := shellProps(cx)
	if err != nil {
		return nil, err
	}
	return O(
		"locale", cx.Locale(),
		"authenticated", cx.User != nil,
		"appName", config.From(cx.R).App.Name,
		"branding", O("logo", nil, "authBackgroundImage", nil, "authBackgroundVideo", nil, "authBackgroundVideoType", nil),
		"shell", shell,
		"shortcuts", O(
			"search_focus", O("shortcut", "s", "badge", "s"),
			"new_entry", O("shortcut", "n", "badge", "n"),
			"save", O("shortcut", "ctrl+enter", "badge", "Ctrl+↵"),
			"delete", O("shortcut", "ctrl+backspace", "badge", "Ctrl+⌫"),
		),
		"modal", modalSharedState(cx),
		"upload", O("maxFileSize", 102400),
		"paths", O("screen", FramePath),
	), nil
}
