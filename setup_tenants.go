package noerd

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"unicode/utf8"

	"go.laravel.com/db"
)

// Setup → Tenants: the tenants a person administers, creating and deleting
// them (PHP `TenantsList`, `TenantDetail`, `CreateTenant`, `CreateTenantForm`,
// `TenantDeleteModal`).

var (
	blockersMu     sync.RWMutex
	tenantBlockers []func(cx *Cx, tenantID int64) (string, error)
)

// RegisterTenantDeletionBlocker registers a reason a tenant may not be deleted.
func RegisterTenantDeletionBlocker(blocker func(cx *Cx, tenantID int64) (string, error)) {
	blockersMu.Lock()
	defer blockersMu.Unlock()
	tenantBlockers = append(tenantBlockers, blocker)
}

func tenantBlockerReasons(cx *Cx, tenantID int64) ([]string, error) {
	blockersMu.RLock()
	registered := append([]func(cx *Cx, tenantID int64) (string, error){}, tenantBlockers...)
	blockersMu.RUnlock()
	reasons := []string{}
	for _, blocker := range registered {
		reason, err := blocker(cx, tenantID)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			reasons = append(reasons, reason)
		}
	}
	return reasons, nil
}

// MayCreateTenant reports whether the signed-in user may create a tenant.
func MayCreateTenant(cx *Cx) (bool, error) {
	if cx.User == nil || !TenantsMultiple() || !NewTenantFeature() {
		return false, nil
	}
	return cx.User.IsAdmin(cx.R)
}

func superAdmin(cx *Cx) bool { return cx.User != nil && cx.User.SuperAdmin }

func registerTenants() {
	resource := &TableResource{Key: "tenant", Table: "tenants", Hooks: TableHooks{
		ListScope: func(cx *Cx, q *db.Query, _ ListQuery) (*db.Query, bool, error) {
			if cx.User == nil {
				return nil, false, nil
			}
			if cx.User.SuperAdmin {
				return q, true, nil
			}
			tenants, err := AdminTenants(cx, cx.User)
			if err != nil || len(tenants) == 0 {
				return nil, false, err
			}
			return q.WhereIn("tenants.id", tenantIDsOf(tenants)), true, nil
		},
	}}
	RegisterList("noerd::tenants-list", resource, ListOptions{
		DetailRoute: "noerd.tenant.detail", DetailComponent: "noerd::tenant-detail", ExposeDetail: true,
	})
	RegisterDetail("noerd::tenant-detail", resource, DetailOptions{
		List: "noerd::tenants-list", URLAlias: "tenantId",
		DefaultModelID: func(cx *Cx) *int64 { return cx.TenantID },
		Loaded: func(cx *Cx) error {
			if cx.User == nil {
				return Fail(403, "Forbidden")
			}
			allowed := cx.User.SuperAdmin
			if id := modelID(cx); !allowed && id != nil {
				tenants, err := AdminTenants(cx, cx.User)
				if err != nil {
					return err
				}
				for _, t := range tenants {
					allowed = allowed || t.ID == *id
				}
			}
			if !allowed {
				return Fail(403, "Forbidden")
			}
			return nil
		},
		Call: func(cx *Cx, method string, _ []any) (bool, error) {
			if method != "delete" {
				return false, nil
			}
			if id := modelID(cx); superAdmin(cx) && id != nil {
				OpenModal(cx, nil, "noerd::tenant-delete-modal", O("tenantId", *id))
			}
			return true, nil
		},
		Present: func(cx *Cx, props *Obj) error {
			if page := AsObj(props.Get("page")); page != nil {
				page.Set("modalTitle", cx.T("Tenant"))
				page.Set("showDelete", true)
				page.Set("canDelete", superAdmin(cx) && modelID(cx) != nil)
				page.Set("deleteLabel", cx.T("Delete tenant"))
			}
			return nil
		},
	})
	RegisterScreen("noerd::tenant-delete-modal", tenantDeleteModal{})
	RegisterScreen("noerd::create-tenant", createTenant{})
	RegisterScreen("noerd::create-tenant-form", createTenantForm{})
}

// tenantDeleteModal is `noerd::tenant-delete-modal`: confirm a tenant's deletion by its name.
type tenantDeleteModal struct{ BaseScreen }

func (tenantDeleteModal) Writable() []string { return []string{"confirmation"} }

func tenantName(cx *Cx, id int64) (string, error) {
	name, err := db.Table("tenants").WhereEq("id", id).Value[string](cx.R, "name")
	if db.IsNotFound(err) {
		return "", Fail(404, "No such tenant.")
	}
	return name, err
}

func deleteReasons(cx *Cx, tenantID int64) ([]string, error) {
	reasons, err := tenantBlockerReasons(cx, tenantID)
	if err != nil {
		return nil, err
	}
	if cx.TenantID != nil && *cx.TenantID == tenantID {
		reasons = append([]string{cx.T("You are working in this tenant. Switch to another tenant first.")}, reasons...)
	}
	return reasons, nil
}

func (tenantDeleteModal) Mount(cx *Cx) error {
	if !superAdmin(cx) {
		return Fail(403, "Only a super admin deletes a tenant.")
	}
	id, _ := cx.ParamInt("tenantId")
	if _, err := tenantName(cx, id); err != nil {
		return err
	}
	cx.State = O("tenantId", id, "confirmation", "")
	return nil
}

func (tenantDeleteModal) Call(cx *Cx, method string, _ []any) error {
	if method != "deleteTenant" {
		return nil
	}
	if !superAdmin(cx) {
		return Fail(403, "Only a super admin deletes a tenant.")
	}
	id, _ := cx.Int("tenantId")
	name, err := tenantName(cx, id)
	if err != nil {
		return err
	}
	reasons, err := deleteReasons(cx, id)
	if err != nil || len(reasons) > 0 {
		return err
	}
	if strings.TrimSpace(cx.String("confirmation")) != name {
		cx.Error("confirmation", cx.T("The name does not match the tenant."))
		return nil
	}
	if _, err := db.Table("users_tenants").WhereEq("tenant_id", id).Delete(cx.R); err != nil {
		return err
	}
	if _, err := db.Table("noerd_user_settings").WhereEq("selected_tenant_id", id).Update(cx.R, db.Values{"selected_tenant_id": nil}); err != nil {
		return err
	}
	if _, err := db.Table("tenants").WhereEq("id", id).Delete(cx.R); err != nil {
		return err
	}
	cx.Redirect(cx.URL("/noerd/setup/tenants"))
	return nil
}

func (tenantDeleteModal) Present(cx *Cx) (any, error) {
	id, _ := cx.Int("tenantId")
	name, err := tenantName(cx, id)
	if err != nil {
		return nil, err
	}
	reasons, err := deleteReasons(cx, id)
	if err != nil {
		return nil, err
	}
	return O("tenantName", name, "blockers", reasons), nil
}

// createTenant is `noerd::create-tenant`: the page around the form.
type createTenant struct{ BaseScreen }

func (createTenant) Mount(cx *Cx) error {
	cx.State = NewObj()
	return nil
}

func (createTenant) Present(cx *Cx) (any, error) {
	form, err := cx.Child("create-tenant-form", "noerd::create-tenant-form", NewObj())
	if err != nil {
		return nil, err
	}
	return O("form", form), nil
}

// createTenantForm is `noerd::create-tenant-form`: name a new tenant and become its admin.
type createTenantForm struct{ BaseScreen }

func (createTenantForm) Writable() []string { return []string{"name", "showSuccess"} }

func (createTenantForm) Mount(cx *Cx) error {
	may, err := MayCreateTenant(cx)
	if err != nil {
		return err
	}
	if !may {
		return Fail(403, "Forbidden")
	}
	cx.State = O("name", "", "showSuccess", false)
	return nil
}

// UUIDv4 is a random UUID (version 4).
func UUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

var countries = [][3]string{
	{"DE", "Deutschland", "Germany"}, {"AT", "Österreich", "Austria"}, {"CH", "Schweiz", "Switzerland"},
	{"NL", "Niederlande", "Netherlands"}, {"BE", "Belgien", "Belgium"}, {"LU", "Luxemburg", "Luxembourg"},
	{"FR", "Frankreich", "France"}, {"IT", "Italien", "Italy"}, {"ES", "Spanien", "Spain"},
	{"PL", "Polen", "Poland"}, {"CZ", "Tschechien", "Czech Republic"}, {"GB", "Vereinigtes Königreich", "United Kingdom"},
	{"US", "Vereinigte Staaten", "United States"},
}

// EnsureTenantDefaults gives a new tenant English and German and the countries.
func EnsureTenantDefaults(cx *Cx, tenantID int64) error {
	now := Now()
	exists, err := db.Table("setup_languages").WhereEq("tenant_id", tenantID).Exists(cx.R)
	if err != nil {
		return err
	}
	if !exists {
		for sort, language := range [][2]string{{"en", "English"}, {"de", "Deutsch"}} {
			if err := db.Table("setup_languages").Insert(cx.R, db.Values{"tenant_id": tenantID, "code": language[0], "name": language[1], "is_active": true, "is_default": sort == 0, "sort_order": sort, "created_at": now, "updated_at": now}); err != nil {
				return err
			}
		}
	}
	collection, err := db.Table("setup_collections").WhereEq("tenant_id", tenantID).WhereEq("collection_key", "COUNTRIES").Value[int64](cx.R, "id")
	if db.IsNotFound(err) {
		collection, err = db.Table("setup_collections").InsertGetID(cx.R, db.Values{"tenant_id": tenantID, "collection_key": "COUNTRIES", "name": "Countries", "sort": 0, "created_at": now, "updated_at": now})
	}
	if err != nil {
		return err
	}
	entries, err := Rows(cx.R, db.Table("setup_collection_entries").WhereEq("setup_collection_id", collection))
	if err != nil {
		return err
	}
	for sort, country := range countries {
		known := false
		for _, entry := range entries {
			data := entry.Get("data")
			if s, ok := data.(string); ok {
				data, _ = ParseJSON([]byte(s))
			}
			if StrAt(data, "code") == country[0] {
				known = true
			}
			names := AsObj(Get(data, "name"))
			for _, key := range names.Keys() {
				if n := Scalar(names.Get(key)); n == country[1] || n == country[2] {
					known = true
				}
			}
		}
		if known {
			continue
		}
		data := O("name", O("de", country[1], "en", country[2]), "code", country[0])
		if err := db.Table("setup_collection_entries").Insert(cx.R, db.Values{"tenant_id": tenantID, "setup_collection_id": collection, "data": JSON(data), "sort": sort, "created_at": now, "updated_at": now}); err != nil {
			return err
		}
	}
	return nil
}

func (createTenantForm) Call(cx *Cx, method string, _ []any) error {
	switch method {
	case "goHome":
		cx.Redirect(cx.URL(HomePath))
	case "createTenant":
		may, err := MayCreateTenant(cx)
		if err != nil {
			return err
		}
		if !may {
			return Fail(403, "Forbidden")
		}
		name := strings.TrimSpace(cx.String("name"))
		length := utf8.RuneCountInString(name)
		switch {
		case name == "":
			cx.Error("name", cx.T("The name field is required."))
		case length < 3:
			cx.Error("name", cx.T("The name field must be at least 3 characters."))
		case length > 50:
			cx.Error("name", cx.T("The name field must not be greater than 50 characters."))
		}
		if cx.HasErrors() {
			return nil
		}
		user := cx.User
		if user == nil {
			return Fail(403, "Forbidden")
		}
		now := Now()
		tenantID, err := db.Table("tenants").InsertGetID(cx.R, db.Values{"name": name, "uuid": UUIDv4(), "created_at": now, "updated_at": now})
		if err != nil {
			return err
		}
		if err := EnsureTenantDefaults(cx, tenantID); err != nil {
			return err
		}
		if _, err := db.Table("users_tenants").InsertOrIgnore(cx.R, db.Values{"user_id": user.ID, "tenant_id": tenantID, "profile_key": "ADMIN", "created_at": now, "updated_at": now}); err != nil {
			return err
		}
		if user.SuperAdmin && cx.TenantID != nil {
			pivots, err := Rows(cx.R, db.Table("tenant_app").WhereEq("tenant_id", *cx.TenantID))
			if err != nil {
				return err
			}
			for _, pivot := range pivots {
				appID, _ := AsInt(pivot.Get("tenant_app_id"))
				exists, err := db.Table("tenant_apps").WhereEq("id", appID).Exists(cx.R)
				if err != nil {
					return err
				}
				if !exists {
					continue
				}
				order, _ := AsInt(pivot.Get("sort_order"))
				if _, err := db.Table("tenant_app").InsertOrIgnore(cx.R, db.Values{"tenant_app_id": appID, "tenant_id": tenantID, "is_hidden": Truthy(pivot.Get("is_hidden")), "sort_order": order, "created_at": now, "updated_at": now}); err != nil {
					return err
				}
			}
		}
		if err := user.SelectTenant(cx.R, &tenantID); err != nil {
			return err
		}
		cx.Session().Put(SelectedTenant, tenantID)
		cx.Set("showSuccess", true)
	}
	return nil
}
