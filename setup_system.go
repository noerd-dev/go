package noerd

import (
	"strings"

	"go.laravel.com/db"
)

// Setup → System settings and Setup → Apps (PHP `SystemSettingsPage`, `TenantAppsPage`).

// Currencies a tenant can keep its books in.
var Currencies = [][2]string{{"EUR", "Euro (€)"}, {"USD", "US Dollar ($)"}, {"GBP", "British Pound (£)"}, {"CHF", "Swiss Franc (CHF)"}, {"JPY", "Japanese Yen (¥)"}, {"PLN", "Polish Złoty (zł)"}}

func themeOptions() [][2]string {
	var out [][2]string
	for _, name := range []string{"default", "compact", "numbered", "display"} {
		if GetTheme(name).Name == name {
			out = append(out, [2]string{name, capitalize(name)})
		}
	}
	return out
}

func requireAdmin(cx *Cx) error {
	_, err := adminOf(cx)
	return err
}

// settingsRow is the settings row of the tenant, created when missing.
func settingsRow(cx *Cx, tenantID int64) (*Obj, error) {
	q := func() *db.Query { return db.Table("noerd_settings").WhereEq("tenant_id", tenantID) }
	row, err := FirstRow(cx.R, q())
	if err != nil || row != nil {
		return row, err
	}
	now := Now()
	if err := db.Table("noerd_settings").Insert(cx.R, db.Values{"tenant_id": tenantID, "created_at": now, "updated_at": now}); err != nil {
		return nil, err
	}
	return FirstRow(cx.R, q())
}

// settingsResource is the settings of the selected tenant as one record.
type settingsResource struct{}

func (settingsResource) Columns() []string                     { return nil }
func (settingsResource) List(*Cx, ListQuery) (ListPage, error) { return ListPage{}, nil }
func (settingsResource) Find(*Cx, int64) (*Obj, error)         { return nil, nil }
func (settingsResource) Blank(*Cx) *Obj                        { return NewObj() }
func (settingsResource) Delete(*Cx, int64) (string, error)     { return "", nil }

func (settingsResource) Save(cx *Cx, _ *int64, data *Obj) (Saved, error) {
	tenantID, err := RequireTenant(cx)
	if err != nil {
		return Saved{}, err
	}
	text := func(key string) string { return Scalar(data.Get(key)) }
	errors := NewObj()
	check := func(key string, allowed [][2]string) {
		value := text(key)
		label := strings.ReplaceAll(key, "_", " ")
		if value == "" {
			errors.Set("detailData."+key, []any{strings.ReplaceAll(cx.T("The :attribute field is required."), ":attribute", label)})
		} else if !hasOption(allowed, value) {
			errors.Set("detailData."+key, []any{strings.ReplaceAll(cx.T("The selected :attribute is invalid."), ":attribute", label)})
		}
	}
	check("currency", Currencies)
	check("locale", FormatLocales)
	check("default_language", UserLanguages)
	check("detail_theme", themeOptions())
	if errors.Len() > 0 {
		return Invalid(errors), nil
	}
	row, err := settingsRow(cx, tenantID)
	if err != nil {
		return Saved{}, err
	}
	id, _ := AsInt(row.Get("id"))
	_, err = db.Table("noerd_settings").WhereEq("id", id).Update(cx.R, db.Values{
		"currency": text("currency"), "locale": text("locale"), "default_language": text("default_language"),
		"detail_theme": text("detail_theme"), "detail_theme_enforced": Truthy(data.Get("detail_theme_enforced")), "updated_at": Now(),
	})
	return Stored(id), err
}

func registerSystem() {
	RegisterDetail("noerd::system-settings-page", settingsResource{}, DetailOptions{
		State: func(*Cx) *Obj { return O("settingsModels", O("detailData", `Noerd\Models\NoerdSettings`)) },
		Options: func(_ *Cx, method string) [][2]string {
			switch method {
			case "currencyOptions":
				return Currencies
			case "localeOptions":
				return FormatLocales
			case "languageOptions":
				return UserLanguages
			case "themeOptions":
				return themeOptions()
			}
			return nil
		},
		Loaded: func(cx *Cx) error {
			if err := requireAdmin(cx); err != nil {
				return err
			}
			if cx.TenantID == nil {
				return nil
			}
			row, err := settingsRow(cx, *cx.TenantID)
			if err != nil {
				return err
			}
			locale := StrAt(row, "locale")
			if !hasOption(FormatLocales, locale) {
				locale = "de-DE"
			}
			language := StrAt(row, "default_language")
			if language == "" {
				language = "en"
			}
			theme := StrAt(row, "detail_theme")
			if theme == "" {
				theme = "default"
			}
			cx.Set("detailData", O("tenant_id", *cx.TenantID, "currency", row.Get("currency"), "locale", locale, "default_language", language,
				"detail_theme", theme, "detail_theme_enforced", Truthy(row.Get("detail_theme_enforced"))))
			return nil
		},
		Call: func(cx *Cx, method string, _ []any) (bool, error) {
			if method != "store" {
				return false, nil
			}
			if err := requireAdmin(cx); err != nil {
				return true, err
			}
			saved, err := settingsResource{}.Save(cx, nil, cx.ObjectOf("detailData"))
			if err != nil {
				return true, err
			}
			if saved.Errors == nil {
				cx.Set("showSuccessIndicator", true)
			} else {
				for _, field := range saved.Errors.Keys() {
					for _, message := range AsList(saved.Errors.Get(field)) {
						cx.Error(field, Scalar(message))
					}
				}
			}
			return true, nil
		},
	})
	RegisterScreen("noerd::tenant-apps-page", tenantAppsPage{})
}

// tenantAppsPage is `noerd::tenant-apps-page`: which apps a tenant uses, their order and visibility.
type tenantAppsPage struct{ BaseScreen }

func (tenantAppsPage) Writable() []string { return []string{"assignedApps", "availableApps"} }

func (tenantAppsPage) load(cx *Cx) error {
	if cx.TenantID == nil {
		return nil
	}
	pivots, err := Rows(cx.R, db.Table("tenant_app").WhereEq("tenant_id", *cx.TenantID).OrderBy("sort_order").OrderBy("tenant_app_id"))
	if err != nil {
		return err
	}
	assigned := []any{}
	var assignedIDs []int64
	for _, pivot := range pivots {
		id, _ := AsInt(pivot.Get("tenant_app_id"))
		app, err := FirstRow(cx.R, db.Table("tenant_apps").WhereEq("id", id))
		if err != nil {
			return err
		}
		if app == nil {
			continue
		}
		assignedIDs = append(assignedIDs, id)
		assigned = append(assigned, O("id", app.Get("id"), "title", app.Get("title"), "icon", app.Get("icon"), "name", app.Get("name"), "is_hidden", Truthy(pivot.Get("is_hidden"))))
	}
	available := []any{}
	if superAdmin(cx) {
		apps, err := Rows(cx.R, db.Table("tenant_apps").WhereEq("is_active", true).OrderBy("title"))
		if err != nil {
			return err
		}
		for _, app := range apps {
			id, _ := AsInt(app.Get("id"))
			if contains64(assignedIDs, id) {
				continue
			}
			available = append(available, O("id", app.Get("id"), "title", app.Get("title"), "icon", app.Get("icon"), "name", app.Get("name")))
		}
	}
	cx.Set("assignedApps", assigned)
	cx.Set("availableApps", available)
	return nil
}

func (s tenantAppsPage) Mount(cx *Cx) error {
	if err := requireAdmin(cx); err != nil {
		return err
	}
	cx.State = O("assignedApps", []any{}, "availableApps", []any{})
	return s.load(cx)
}

func (s tenantAppsPage) Call(cx *Cx, method string, params []any) error {
	if err := requireAdmin(cx); err != nil {
		return err
	}
	if cx.TenantID == nil {
		return nil
	}
	tenantID := *cx.TenantID
	appID, _ := AsInt(At(params, 0))
	now := Now()
	pivot := func() *db.Query { return db.Table("tenant_app").WhereEq("tenant_id", tenantID) }
	switch method {
	case "toggleApp":
		if !superAdmin(cx) {
			return Fail(403, "Forbidden")
		}
		exists, err := pivot().WhereEq("tenant_app_id", appID).Exists(cx.R)
		if err != nil {
			return err
		}
		if exists {
			_, err = pivot().WhereEq("tenant_app_id", appID).Delete(cx.R)
		} else {
			_, err = db.Table("tenant_app").InsertOrIgnore(cx.R, db.Values{"tenant_app_id": appID, "tenant_id": tenantID, "is_hidden": false, "sort_order": 0, "created_at": now, "updated_at": now})
		}
		if err != nil {
			return err
		}
	case "toggleHidden":
		row, err := FirstRow(cx.R, pivot().WhereEq("tenant_app_id", appID))
		if err != nil {
			return err
		}
		if row != nil {
			if _, err := pivot().WhereEq("tenant_app_id", appID).Update(cx.R, db.Values{"is_hidden": !Truthy(row.Get("is_hidden")), "updated_at": now}); err != nil {
				return err
			}
		}
	case "appSort":
		position, _ := AsInt(At(params, 1))
		ids, err := pivot().OrderBy("sort_order").OrderBy("tenant_app_id").Pluck[int64](cx.R, "tenant_app_id")
		if err != nil {
			return err
		}
		slot := int64(0)
		for _, id := range ids {
			if slot == position {
				slot++
			}
			order := position
			if id != appID {
				order = slot
				slot++
			}
			if _, err := pivot().WhereEq("tenant_app_id", id).Update(cx.R, db.Values{"sort_order": order, "updated_at": now}); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	return s.load(cx)
}

func (tenantAppsPage) Present(cx *Cx) (any, error) {
	return O("canAssignApps", superAdmin(cx)), nil
}
