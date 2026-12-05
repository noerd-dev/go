package noerd

import (
	"context"
	"strings"
	"time"
	"unicode"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// NoerdUser is a person who signs in to noerd (table `noerd_users`). The
// e-mail address is optional because an installation may allow username
// logins instead.
type NoerdUser struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	Email         *string    `json:"email"`
	Username      *string    `json:"username"`
	Password      string     `json:"-"`
	RememberToken *string    `json:"-"`
	SuperAdmin    bool       `json:"super_admin"`
	CreatedAt     *time.Time `json:"created_at"`
	UpdatedAt     *time.Time `json:"updated_at"`
}

// TableName is `noerd_users`.
func (NoerdUser) TableName() string { return "noerd_users" }

// Users finds the users who sign in: by e-mail address or username.
type Users struct {
	auth.ModelUsers[NoerdUser]
}

// FindForLogin finds the user whose e-mail address or username is login.
func (Users) FindForLogin(ctx context.Context, login string) (*NoerdUser, error) {
	user, err := model.Query[NoerdUser]().WhereGroup(func(q *model.Builder[NoerdUser]) *model.Builder[NoerdUser] {
		return q.Where("email", "=", login).OrWhere("username", "=", login)
	}).First(ctx)
	return auth.Found(&user, err)
}

// Initials are the two letters of the avatar in the top bar.
func (u *NoerdUser) Initials() string {
	var out []rune
	for _, part := range strings.Fields(u.Name) {
		r := []rune(part)
		out = append(out, unicode.ToUpper(r[0]))
		if len(out) == 2 {
			break
		}
	}
	return string(out)
}

// TenantIDs are the tenants the user is a member of.
func (u *NoerdUser) TenantIDs(ctx context.Context) ([]int64, error) {
	return db.Table("users_tenants").WhereEq("user_id", u.ID).OrderBy("tenant_id").Pluck[int64](ctx, "tenant_id")
}

// IsMemberOf reports whether the user is a member of tenantID.
func (u *NoerdUser) IsMemberOf(ctx context.Context, tenantID int64) (bool, error) {
	return db.Table("users_tenants").WhereEq("user_id", u.ID).WhereEq("tenant_id", tenantID).Exists(ctx)
}

// ProfileIn is the profile the user holds in a tenant (`ADMIN`, `USER`, …).
func (u *NoerdUser) ProfileIn(ctx context.Context, tenantID int64) (string, error) {
	profile, err := db.Table("users_tenants").WhereEq("user_id", u.ID).WhereEq("tenant_id", tenantID).Value[*string](ctx, "profile_key")
	if err != nil {
		if db.IsNotFound(err) {
			return "", nil
		}
		return "", err
	}
	if profile == nil {
		return "", nil
	}
	return *profile, nil
}

// IsAdminOf reports whether the user administers tenantID.
func (u *NoerdUser) IsAdminOf(ctx context.Context, tenantID int64) (bool, error) {
	if u.SuperAdmin {
		return true, nil
	}
	profile, err := u.ProfileIn(ctx, tenantID)
	return profile == "ADMIN", err
}

// IsAdmin reports whether the user administers any tenant.
func (u *NoerdUser) IsAdmin(ctx context.Context) (bool, error) {
	if u.SuperAdmin {
		return true, nil
	}
	return db.Table("users_tenants").WhereEq("user_id", u.ID).WhereEq("profile_key", "ADMIN").Exists(ctx)
}

// UserSettings are the selected tenant and the interface language.
type UserSettings struct {
	SelectedTenantID *int64
	Locale           string
}

// Settings reads the user's settings, creating them when missing.
func (u *NoerdUser) Settings(ctx context.Context) (UserSettings, error) {
	row, err := FirstRow(ctx, db.Table("noerd_user_settings").WhereEq("user_id", u.ID))
	if err != nil {
		return UserSettings{}, err
	}
	if row == nil {
		now := Now()
		if err := db.Table("noerd_user_settings").Insert(ctx, db.Values{"user_id": u.ID, "locale": "en", "created_at": now, "updated_at": now}); err != nil {
			return UserSettings{}, err
		}
		return UserSettings{Locale: "en"}, nil
	}
	settings := UserSettings{Locale: StrAt(row, "locale")}
	if settings.Locale == "" {
		settings.Locale = "en"
	}
	if id, ok := AsInt(row.Get("selected_tenant_id")); ok {
		settings.SelectedTenantID = &id
	}
	return settings, nil
}

// SelectTenant remembers tenantID as the user's selected tenant.
func (u *NoerdUser) SelectTenant(ctx context.Context, tenantID *int64) error {
	if _, err := u.Settings(ctx); err != nil {
		return err
	}
	var value any
	if tenantID != nil {
		value = *tenantID
	}
	_, err := db.Table("noerd_user_settings").WhereEq("user_id", u.ID).Update(ctx, db.Values{"selected_tenant_id": value})
	return err
}

// FindUser is the user id, nil when missing.
func FindUser(ctx context.Context, id int64) (*NoerdUser, error) {
	user, err := model.Find[NoerdUser](ctx, id)
	return auth.Found(&user, err)
}

// TenantApp is an app of the installation (`CUSTOMER`, `SETUP`, …).
type TenantApp struct {
	ID       int64
	Title    string
	Name     string
	Icon     string
	Route    string
	IsActive bool
}

func tenantAppOf(row *Obj) TenantApp {
	id, _ := AsInt(row.Get("id"))
	return TenantApp{ID: id, Title: StrAt(row, "title"), Name: StrAt(row, "name"), Icon: StrAt(row, "icon"), Route: StrAt(row, "route"), IsActive: AsBool(row.Get("is_active"))}
}

// FindTenantApp is the app named name.
func FindTenantApp(ctx context.Context, name string) (*TenantApp, error) {
	row, err := FirstRow(ctx, db.Table("tenant_apps").WhereEq("name", name))
	if err != nil || row == nil {
		return nil, err
	}
	app := tenantAppOf(row)
	return &app, nil
}

// EnsureTenantApp is the app named name, created in its canonical shape when it is missing.
func EnsureTenantApp(ctx context.Context, name, title, icon, route string) (*TenantApp, error) {
	if app, err := FindTenantApp(ctx, name); err != nil || app != nil {
		return app, err
	}
	now := Now()
	id, err := db.Table("tenant_apps").InsertGetID(ctx, db.Values{"name": name, "title": title, "icon": icon, "route": route, "is_active": true, "created_at": now, "updated_at": now})
	if err != nil {
		return nil, err
	}
	return &TenantApp{ID: id, Title: title, Name: name, Icon: icon, Route: route, IsActive: true}, nil
}

// TenantApps are the active apps of the tenant in their sort order.
func TenantApps(ctx context.Context, tenantID int64) ([]TenantApp, error) {
	ids, err := db.Table("tenant_app").WhereEq("tenant_id", tenantID).WhereEq("is_hidden", false).OrderBy("sort_order").OrderBy("tenant_app_id").Pluck[int64](ctx, "tenant_app_id")
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	rows, err := Rows(ctx, db.Table("tenant_apps").WhereIn("id", ids).WhereEq("is_active", true))
	if err != nil {
		return nil, err
	}
	byID := map[int64]TenantApp{}
	for _, row := range rows {
		app := tenantAppOf(row)
		byID[app.ID] = app
	}
	var apps []TenantApp
	for _, id := range ids {
		if app, ok := byID[id]; ok {
			apps = append(apps, app)
		}
	}
	return apps, nil
}

// TenantExists reports whether the tenant exists.
func TenantExists(ctx context.Context, tenantID int64) (bool, error) {
	return db.Table("tenants").WhereEq("id", tenantID).Exists(ctx)
}

// AssignApp gives the tenant access to an app (the `tenant_app` pivot).
func AssignApp(ctx context.Context, tenantID int64, app *TenantApp) error {
	now := Now()
	_, err := db.Table("tenant_app").InsertOrIgnore(ctx, db.Values{"tenant_app_id": app.ID, "tenant_id": tenantID, "is_hidden": false, "sort_order": 0, "created_at": now, "updated_at": now})
	return err
}

// Settings of a tenant: currency and locale.
type TenantSettings struct {
	Currency string
	Locale   *string
}

// SettingsFor reads the settings of the tenant (a missing row reads as the defaults).
func SettingsFor(ctx context.Context, tenantID int64) (TenantSettings, error) {
	row, err := FirstRow(ctx, db.Table("noerd_settings").WhereEq("tenant_id", tenantID))
	if err != nil {
		return TenantSettings{}, err
	}
	if row == nil {
		return TenantSettings{Currency: "EUR"}, nil
	}
	settings := TenantSettings{Currency: StrAt(row, "currency")}
	if locale, ok := row.Get("locale").(string); ok {
		settings.Locale = &locale
	}
	return settings, nil
}
