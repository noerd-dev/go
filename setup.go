package noerd

import (
	"strings"

	"go.laravel.com/db"
)

// SetupApp is the name of the setup app (`tenant_apps.name`).
const SetupApp = "SETUP"

// SelectedLanguageKey is the session key of the language the setup screens edit.
const SelectedLanguageKey = "selectedLanguage"

func registerSetup() {
	RegisterScreen("noerd::noerd-relation-field", relationField{})
	registerLanguages()
	registerUsers()
	registerTenants()
	registerCollections()
	registerSystem()
	registerProfile()
}

// The setup routes (admins only).
func setupRoutes(s *Screens) {
	s.Page("noerd.setup", "/noerd/setup", "noerd::noerd-users-list").
		Page("noerd.tenant-apps", "/noerd/setup/tenant-apps", "noerd::tenant-apps-page").
		Page("noerd.users", "/noerd/setup/users", "noerd::noerd-users-list").
		Page("noerd.user.detail", "/noerd/setup/noerd-user/{modelId}", "noerd::noerd-user-page").
		Page("noerd.tenants", "/noerd/setup/tenants", "noerd::tenants-list").
		Page("noerd.tenant.detail", "/noerd/setup/tenant/{modelId}", "noerd::tenant-detail").
		Page("noerd.create-tenant", "/noerd/setup/create-tenant", "noerd::create-tenant").
		Page("noerd.setup-collections", "/noerd/setup/collections", "noerd::setup-collections-list").
		Page("noerd.setup-collection.detail", "/noerd/setup/collection/{modelId}", "noerd::setup-collection-detail").
		Page("noerd.setup-languages", "/noerd/setup/languages", "noerd::setup-languages-list").
		Page("noerd.setup-language.detail", "/noerd/setup/language/{modelId}", "noerd::setup-language-detail").
		Page("noerd.system-settings", "/noerd/setup/system-settings", "noerd::system-settings-page")
}

// The profile routes (every signed-in user).
func profileRoutes(s *Screens) {
	s.Page("noerd.profile", "/noerd/user", "noerd::profile-page").
		Page("noerd.profile.language", "/noerd/user/language", "noerd::profile-language-page").
		Page("noerd.profile.tenants", "/noerd/user/tenants", "noerd::profile-tenants-page").
		Page("noerd.profile.delete", "/noerd/user/delete-account", "noerd::profile-delete-page")
}

// DefaultLanguage is the tenant's default language code, `en` without one.
func DefaultLanguage(cx *Cx) string {
	if cx.TenantID == nil {
		return "en"
	}
	code, err := db.Table("setup_languages").WhereEq("tenant_id", *cx.TenantID).WhereEq("is_default", true).Value[string](cx.R, "code")
	if err != nil || code == "" {
		return "en"
	}
	return code
}

// SelectedLanguage is the language the setup screens edit: the switcher's choice, else the default.
func SelectedLanguage(cx *Cx) string {
	if code, ok := SessString(cx.Session(), SelectedLanguageKey); ok {
		return code
	}
	return DefaultLanguage(cx)
}

// SelectOptions are the entries of the tenant's collection key as `{value, label}` rows.
func SelectOptions(cx *Cx, key, displayField, valueField string) []any {
	out := []any{}
	if cx.TenantID == nil {
		return out
	}
	id, err := db.Table("setup_collections").WhereEq("tenant_id", *cx.TenantID).WhereEq("collection_key", key).Value[int64](cx.R, "id")
	if err != nil {
		return out
	}
	entries, err := Rows(cx.R, db.Table("setup_collection_entries").WhereEq("setup_collection_id", id).OrderBy("sort").OrderBy("id"))
	if err != nil {
		return out
	}
	locale, def := SelectedLanguage(cx), DefaultLanguage(cx)
	for _, entry := range entries {
		data := entry.Get("data")
		if s, ok := data.(string); ok {
			data, _ = ParseJSON([]byte(s))
		}
		label := ""
		switch x := Get(data, displayField).(type) {
		case *Obj:
			for _, code := range []string{locale, def} {
				if v, ok := x.Lookup(code); ok {
					label = Scalar(v)
					break
				}
			}
			if label == "" && x.Len() > 0 {
				label = Scalar(x.Get(x.Keys()[0]))
			}
		case nil:
		default:
			label = Scalar(x)
		}
		value := Scalar(entry.Get("id"))
		if valueField != "" {
			value = Scalar(Get(data, valueField))
		}
		out = append(out, O("value", value, "label", label))
	}
	return out
}

func isLanguageTag(code string) bool {
	language, region, hasRegion := strings.Cut(code, "-")
	if len(language) < 2 || len(language) > 3 || strings.Contains(region, "-") {
		return false
	}
	for _, c := range language {
		if c < 'a' || c > 'z' {
			return false
		}
	}
	if hasRegion {
		if len(region) != 2 {
			return false
		}
		for _, c := range region {
			if c < 'A' || c > 'Z' {
				return false
			}
		}
	}
	return true
}

func tenantQuery(cx *Cx, table string) *db.Query {
	q := db.Table(table)
	if cx.TenantID != nil {
		q = q.WhereEq("tenant_id", *cx.TenantID)
	}
	return q
}

// registerLanguages is Setup → Languages (PHP `SetupLanguagesList`, `SetupLanguageDetail`).
func registerLanguages() {
	resource := &TableResource{Key: "setup_language", Table: "setup_languages", Hooks: TableHooks{
		Blank: func(_ *Cx, data *Obj) { data.Set("is_active", true) },
		Validate: func(cx *Cx, id *int64, data *Obj, errors *FieldErrorBag) error {
			v, ok := data.Lookup("code")
			if !ok {
				return nil
			}
			code := strings.TrimSpace(Scalar(v))
			if code == "" {
				return nil
			}
			if !isLanguageTag(code) {
				errors.Add("code", cx.T(`The code must be a language code such as "de" or "en-GB".`))
				return nil
			}
			taken := tenantQuery(cx, "setup_languages").WhereEq("code", code)
			if id != nil {
				taken = taken.WhereNe("id", *id)
			}
			exists, err := taken.Exists(cx.R)
			if err == nil && exists {
				errors.Add("code", cx.T("A language with this code already exists."))
			}
			return err
		},
		Saved: func(cx *Cx, id int64, _ bool, data *Obj) error {
			// A tenant keeps exactly one default language.
			if Truthy(data.Get("is_default")) && cx.TenantID != nil {
				_, err := db.Table("setup_languages").WhereEq("tenant_id", *cx.TenantID).WhereNe("id", id).Update(cx.R, db.Values{"is_default": false})
				return err
			}
			return nil
		},
		DeletionBlocker: func(cx *Cx, id int64) (string, error) {
			row, err := FirstRow(cx.R, db.Table("setup_languages").WhereEq("id", id))
			if err != nil {
				return "", err
			}
			if row != nil && Truthy(row.Get("is_default")) {
				return "The default language cannot be deleted.", nil
			}
			count, err := tenantQuery(cx, "setup_languages").Count(cx.R)
			if err != nil {
				return "", err
			}
			if count <= 1 {
				return "The last language cannot be deleted.", nil
			}
			return "", nil
		},
	}}
	RegisterList("noerd::setup-languages-list", resource, ListOptions{
		DetailRoute: "noerd.setup-language.detail", DetailComponent: "noerd::setup-language-detail", ExposeDetail: true,
	})
	RegisterDetail("noerd::setup-language-detail", resource, DetailOptions{
		List: "noerd::setup-languages-list", URLAlias: "setupLanguageId",
		Loaded: func(cx *Cx) error {
			if modelID(cx) != nil {
				return nil
			}
			orders, err := tenantQuery(cx, "setup_languages").Pluck[*int64](cx.R, "sort_order")
			if err != nil {
				return err
			}
			highest := int64(0)
			for _, order := range orders {
				if order != nil && *order > highest {
					highest = *order
				}
			}
			data := cx.ObjectOf("detailData")
			data.Set("sort_order", highest+1)
			cx.Set("detailData", data)
			return nil
		},
		Present: func(cx *Cx, props *Obj) error {
			deletable := false
			if modelID(cx) != nil && !Truthy(Get(cx.Get("detailData"), "is_default")) {
				count, err := tenantQuery(cx, "setup_languages").Count(cx.R)
				if err != nil {
					return err
				}
				deletable = count > 1
			}
			if page := AsObj(props.Get("page")); page != nil {
				page.Set("modalTitle", cx.T("Language"))
				page.Set("showDelete", deletable)
			}
			return nil
		},
	})
}
