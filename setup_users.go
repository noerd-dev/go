package noerd

import (
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/hash"
)

// Setup → Users: the accounts an administrator manages, their tenant
// memberships and passwords (PHP `NoerdUsersList`, `NoerdUserPage`,
// `NoerdUserDetail`, `UserUpdatePassword`).

const withoutTenant = "none"

// Profiles are the profiles a membership can carry.
var Profiles = [][2]string{{"ADMIN", "Admin"}, {"USER", "User"}, {"READ_ONLY", "Read Only"}, {"MINIMAL", "Minimal Access"}, {"MINIMAL_READ_ONLY", "Minimal Read Only"}}

// UserLanguages are the interface languages a user may choose.
var UserLanguages = [][2]string{{"en", "English"}, {"de", "Deutsch"}}

// FormatLocales are the number and date formats.
var FormatLocales = [][2]string{
	{"de-DE", "Deutsch (Deutschland) · 1.234,56 · 31.12.2026"},
	{"de-AT", "Deutsch (Österreich) · 1.234,56 · 31.12.2026"},
	{"de-CH", "Deutsch (Schweiz) · 1’234.56 · 31.12.2026"},
	{"en-US", "English (United States) · 1,234.56 · 12/31/2026"},
	{"en-GB", "English (United Kingdom) · 1,234.56 · 31/12/2026"},
	{"en-IE", "English (Ireland) · 1,234.56 · 31/12/2026"},
	{"fr-FR", "Français (France) · 1 234,56 · 31/12/2026"},
	{"fr-CH", "Français (Suisse) · 1 234,56 · 31.12.2026"},
	{"it-IT", "Italiano (Italia) · 1.234,56 · 31/12/2026"},
	{"it-CH", "Italiano (Svizzera) · 1’234.56 · 31.12.2026"},
	{"nl-NL", "Nederlands (Nederland) · 1.234,56 · 31-12-2026"},
	{"nl-BE", "Nederlands (België) · 1.234,56 · 31/12/2026"},
	{"es-ES", "Español (España) · 1234,56 · 31/12/2026"},
	{"pt-PT", "Português (Portugal) · 1234,56 · 31/12/2026"},
	{"pl-PL", "Polski (Polska) · 1234,56 · 31.12.2026"},
	{"cs-CZ", "Čeština (Česko) · 1 234,56 · 31.12.2026"},
	{"da-DK", "Dansk (Danmark) · 1.234,56 · 31.12.2026"},
	{"sv-SE", "Svenska (Sverige) · 1 234,56 · 2026-12-31"},
	{"nb-NO", "Norsk bokmål (Norge) · 1 234,56 · 31.12.2026"},
	{"fi-FI", "Suomi (Suomi) · 1 234,56 · 31.12.2026"},
}

func hasOption(options [][2]string, value string) bool {
	for _, option := range options {
		if option[0] == value {
			return true
		}
	}
	return false
}

func profileLabel(key string) string {
	for _, p := range Profiles {
		if p[0] == key {
			return p[1]
		}
	}
	return key
}

// tenantRow is a tenant as the setup screens list it.
type tenantRow struct {
	ID   int64
	Name string
}

func tenantRowsOf(rows []*Obj) []tenantRow {
	var out []tenantRow
	for _, row := range rows {
		id, _ := AsInt(row.Get("id"))
		out = append(out, tenantRow{ID: id, Name: StrAt(row, "name")})
	}
	return out
}

// AdminTenants are the tenants admin administers (every tenant for a super admin).
func AdminTenants(cx *Cx, admin *NoerdUser) ([]tenantRow, error) {
	q := db.Table("tenants").OrderBy("name")
	if !admin.SuperAdmin {
		ids, err := db.Table("users_tenants").WhereEq("user_id", admin.ID).WhereEq("profile_key", "ADMIN").Pluck[int64](cx.R, "tenant_id")
		if err != nil || len(ids) == 0 {
			return nil, err
		}
		q = q.WhereIn("id", ids)
	}
	rows, err := Rows(cx.R, q)
	return tenantRowsOf(rows), err
}

func tenantIDsOf(tenants []tenantRow) []int64 {
	ids := make([]int64, len(tenants))
	for i, t := range tenants {
		ids[i] = t.ID
	}
	return ids
}

// assignableTenants are the tenants an administrator may give user access to.
func assignableTenants(cx *Cx, admin *NoerdUser, user *NoerdUser) ([]tenantRow, error) {
	tenants, err := AdminTenants(cx, admin)
	if err != nil {
		return nil, err
	}
	if admin.SuperAdmin {
		var ids []int64
		if cx.TenantID != nil {
			ids = append(ids, *cx.TenantID)
		}
		if user != nil {
			own, err := user.TenantIDs(cx.R)
			if err != nil {
				return nil, err
			}
			ids = append(ids, own...)
		}
		if len(ids) > 0 {
			rows, err := Rows(cx.R, db.Table("tenants").WhereIn("id", ids))
			if err != nil {
				return nil, err
			}
			tenants = append(tenants, tenantRowsOf(rows)...)
		}
	}
	sort.SliceStable(tenants, func(i, j int) bool { return strings.ToLower(tenants[i].Name) < strings.ToLower(tenants[j].Name) })
	seen := map[int64]bool{}
	var out []tenantRow
	for _, t := range tenants {
		if !seen[t.ID] {
			seen[t.ID] = true
			out = append(out, t)
		}
	}
	return out, nil
}

func wouldLoseLastAdmin(cx *Cx, tenantID int64, user *NoerdUser, profile string) (bool, error) {
	if profile == "ADMIN" {
		return false, nil
	}
	current, err := user.ProfileIn(cx.R, tenantID)
	if err != nil || current != "ADMIN" {
		return false, err
	}
	admins, err := db.Table("users_tenants").WhereEq("tenant_id", tenantID).WhereEq("profile_key", "ADMIN").Count(cx.R)
	return admins <= 1, err
}

func removeMember(cx *Cx, tenantID, userID int64) error {
	_, err := db.Table("users_tenants").WhereEq("tenant_id", tenantID).WhereEq("user_id", userID).Delete(cx.R)
	return err
}

func canManageAccount(cx *Cx, admin *NoerdUser, userID *int64) bool {
	return admin.SuperAdmin || (userID != nil && *userID == admin.ID && !ImpersonationActive(cx))
}

// adminOf is the person working: an administrator, else 403.
func adminOf(cx *Cx) (*NoerdUser, error) {
	if cx.User != nil {
		admin, err := cx.User.IsAdmin(cx.R)
		if err != nil {
			return nil, err
		}
		if admin {
			return cx.User, nil
		}
	}
	return nil, Fail(403, "Forbidden")
}

// authorizeTarget: a tenant admin only opens members of the tenants they administer, never a super admin.
func authorizeTarget(cx *Cx, admin *NoerdUser, target *int64) error {
	if target == nil || admin.SuperAdmin {
		return nil
	}
	user, err := FindUser(cx.R, *target)
	if err != nil {
		return err
	}
	if user == nil {
		return Fail(404, "Not Found")
	}
	if user.SuperAdmin {
		return Fail(403, "Forbidden")
	}
	administered, err := AdminTenants(cx, admin)
	if err != nil {
		return err
	}
	shared := false
	if len(administered) > 0 {
		shared, err = db.Table("users_tenants").WhereEq("user_id", user.ID).WhereIn("tenant_id", tenantIDsOf(administered)).Exists(cx.R)
		if err != nil {
			return err
		}
	}
	if !shared {
		return Fail(403, "Forbidden")
	}
	return nil
}

// addComputed adds `profile_for_tenant` and `latestLogin` of the user id.
func addComputed(cx *Cx, row *Obj, id int64) error {
	superAdmin := Truthy(row.Get("super_admin"))
	if !superAdmin {
		var err error
		if superAdmin, err = db.Table("noerd_users").WhereEq("id", id).WhereEq("super_admin", true).Exists(cx.R); err != nil {
			return err
		}
	}
	profile := ""
	if cx.TenantID != nil {
		p, err := db.Table("users_tenants").WhereEq("user_id", id).WhereEq("tenant_id", *cx.TenantID).Value[*string](cx.R, "profile_key")
		if err != nil && !db.IsNotFound(err) {
			return err
		}
		if p != nil {
			profile = profileLabel(*p)
		}
	}
	badge := ""
	if superAdmin {
		badge = "Super Admin"
	}
	row.Set("profile_for_tenant", O("badge", badge, "text", profile))
	login, err := FirstRow(cx.R, db.Table("noerd_logins").WhereEq("user_id", id).OrderByDesc("created_at").Select("created_at"))
	if err != nil {
		return err
	}
	row.Set("latestLogin", O("created_at", Get(login, "created_at")))
	return nil
}

func userTable() *TableResource {
	return &TableResource{Key: "noerd_user", Table: "noerd_users", Hooks: TableHooks{
		ListScope: func(cx *Cx, q *db.Query, list ListQuery) (*db.Query, bool, error) {
			actor := cx.User
			if actor == nil {
				return nil, false, nil
			}
			if !actor.SuperAdmin {
				administered, err := AdminTenants(cx, actor)
				if err != nil || len(administered) == 0 {
					return nil, false, err
				}
				q = q.WhereEq("noerd_users.super_admin", false).
					WhereExists(db.Table("users_tenants").WhereColumn("users_tenants.user_id", "=", "noerd_users.id").WhereIn("users_tenants.tenant_id", tenantIDsOf(administered)))
			}
			if filter, ok := list.ColumnFilters.Lookup("latestLogin.created_at"); ok && strings.TrimSpace(Scalar(filter)) != "" {
				latest := ColumnFilter(db.Table("noerd_logins").WhereColumn("noerd_logins.user_id", "=", "noerd_users.id"), "noerd_logins.created_at", Scalar(filter), "datetime")
				q = q.WhereExists(latest)
			}
			if v, ok := list.Filters.Lookup("tenant_id"); ok {
				tenant := Scalar(v)
				members := db.Table("users_tenants").WhereColumn("users_tenants.user_id", "=", "noerd_users.id")
				if tenant == withoutTenant {
					if !actor.SuperAdmin {
						return nil, false, nil
					}
					q = q.WhereNotExists(members)
				} else if id, err := strconv.ParseInt(tenant, 10, 64); err == nil {
					q = q.WhereExists(members.WhereEq("users_tenants.tenant_id", id))
				}
			}
			return q, true, nil
		},
		Rows: func(cx *Cx, rows []*Obj) error {
			for _, row := range rows {
				id, _ := AsInt(row.Get("id"))
				if err := addComputed(cx, row, id); err != nil {
					return err
				}
			}
			return nil
		},
		Values: func(cx *Cx, values *Obj, _ *Obj) (*Obj, error) {
			id, _ := AsInt(values.Get("id"))
			rows, err := Rows(cx.R, db.Table("tenants").Join("users_tenants", "users_tenants.tenant_id", "=", "tenants.id").
				WhereEq("users_tenants.user_id", id).Select("tenants.id", "tenants.name", "tenants.uuid", "users_tenants.profile_key").OrderBy("tenants.id"))
			if err != nil {
				return nil, err
			}
			tenants := []any{}
			for _, tenant := range rows {
				profile := tenant.Get("profile_key")
				tenant.Del("profile_key")
				tenant.Set("pivot", O("user_id", id, "tenant_id", tenant.Get("id"), "profile_key", profile))
				tenants = append(tenants, tenant)
			}
			if err := addComputed(cx, values, id); err != nil {
				return nil, err
			}
			var latest any
			if login := AsObj(values.Get("latestLogin")); login != nil && login.Get("created_at") != nil {
				latest = login
			}
			ordered := O("tenants", tenants, "latest_login", latest)
			for _, key := range values.Keys() {
				if !ordered.Has(key) {
					ordered.Set(key, values.Get(key))
				}
			}
			return ordered, nil
		},
	}}
}

// userResource reads through the table resource and writes with the account rules.
type userResource struct{ table *TableResource }

func (r userResource) ColumnType(field string) string { return r.table.ColumnType(field) }
func (r userResource) FilterColumns() []string {
	return append(r.table.FilterColumns(), "latestLogin.created_at")
}

func (r userResource) Columns() []string {
	var columns []string
	for _, c := range r.table.Columns() {
		if c != "profile_for_tenant" {
			columns = append(columns, c)
		}
	}
	return append(columns, "latestLogin.created_at")
}

func (r userResource) List(cx *Cx, query ListQuery) (ListPage, error) { return r.table.List(cx, query) }
func (r userResource) Find(cx *Cx, id int64) (*Obj, error)            { return r.table.Find(cx, id) }

func (userResource) Blank(cx *Cx) *Obj {
	return O("locale", cx.Locale(), "format_locale", "en-US")
}

type membership struct {
	tenant  int64
	access  bool
	profile string
}

func membershipsOf(cx *Cx) []membership {
	var out []membership
	possible := AsObj(cx.Get("possibleTenants"))
	for _, key := range possible.Keys() {
		tenant, err := strconv.ParseInt(key, 10, 64)
		if err != nil {
			continue
		}
		value := possible.Get(key)
		profile := Scalar(Get(value, "selectedProfile"))
		if profile == "" {
			profile = "USER"
		}
		out = append(out, membership{tenant: tenant, access: Truthy(Get(value, "hasAccess")), profile: profile})
	}
	return out
}

func randomString(n int) string { return randomID(n) }

func (r userResource) Save(cx *Cx, id *int64, data *Obj) (Saved, error) {
	admin, err := adminOf(cx)
	if err != nil {
		return Saved{}, err
	}
	text := func(key string) string { return strings.TrimSpace(Scalar(data.Get(key))) }
	email, name := text("email"), text("name")

	var existing *NoerdUser
	if id != nil {
		existing, err = FindUser(cx.R, *id)
	} else if email != "" {
		existing, err = (Users{}).FindForEmail(cx, email)
	}
	if err != nil {
		return Saved{}, err
	}
	if existing != nil && existing.SuperAdmin && existing.ID != admin.ID && !admin.SuperAdmin {
		return Saved{}, Fail(403, "Forbidden")
	}

	assignable, err := assignableTenants(cx, admin, existing)
	if err != nil {
		return Saved{}, err
	}
	var memberships []membership
	for _, m := range membershipsOf(cx) {
		for _, t := range assignable {
			if t.ID == m.tenant {
				memberships = append(memberships, m)
				break
			}
		}
	}
	manages := id == nil || canManageAccount(cx, admin, id)

	errors := NewObj()
	fail := func(key, message string) {
		list, _ := errors.Get(key).([]any)
		errors.Set(key, append(list, message))
	}
	if manages {
		_, domain, hasAt := strings.Cut(email, "@")
		switch {
		case email == "":
			fail("detailData.email", cx.T("The email field is required."))
		case !hasAt || !strings.Contains(domain, "."):
			fail("detailData.email", cx.T("The email field must be a valid email address."))
		case utf8.RuneCountInString(email) > 255:
			fail("detailData.email", cx.T("The email field must not be greater than 255 characters."))
		case id != nil:
			taken, err := db.Table("noerd_users").WhereEq("email", email).WhereNe("id", *id).Exists(cx.R)
			if err != nil {
				return Saved{}, err
			}
			if taken {
				fail("detailData.email", cx.T("The email has already been taken."))
			}
		}
	}
	if id == nil && existing == nil {
		if name == "" {
			fail("detailData.name", cx.T("The name field is required."))
		}
		anyAccess := false
		for _, m := range memberships {
			anyAccess = anyAccess || m.access
		}
		if !anyAccess {
			fail("tenantAccess", cx.T("The tenant access field must have at least 1 items."))
		}
	}
	for _, m := range memberships {
		if m.access && !hasOption(Profiles, m.profile) {
			fail("possibleTenants."+strconv.FormatInt(m.tenant, 10)+".selectedProfile", cx.T("The selected profile is invalid."))
		}
	}
	if existing != nil && id != nil {
		for _, m := range memberships {
			if !m.access && existing.ID == admin.ID {
				continue
			}
			profile := ""
			if m.access {
				profile = m.profile
			}
			lose, err := wouldLoseLastAdmin(cx, m.tenant, existing, profile)
			if err != nil {
				return Saved{}, err
			}
			if lose {
				tenantName := ""
				for _, t := range assignable {
					if t.ID == m.tenant {
						tenantName = t.Name
					}
				}
				fail("possibleTenants."+strconv.FormatInt(m.tenant, 10)+".selectedProfile",
					strings.ReplaceAll(cx.T("This is the only administrator of :tenant. Assign another administrator first."), ":tenant", tenantName))
			}
		}
	}
	if errors.Len() > 0 {
		return Invalid(errors), nil
	}

	user := existing
	if user != nil {
		if id != nil && manages {
			newName := name
			if newName == "" {
				newName = user.Name
			}
			var emailValue any
			if email != "" {
				emailValue = email
			}
			if _, err := db.Table("noerd_users").WhereEq("id", user.ID).Update(cx.R, db.Values{"name": newName, "email": emailValue, "updated_at": Now()}); err != nil {
				return Saved{}, err
			}
		}
	} else {
		hashed, err := hash.Make(cx.R, randomString(32))
		if err != nil {
			return Saved{}, err
		}
		now := Now()
		var emailValue any
		if email != "" {
			emailValue = email
		}
		newID, err := db.Table("noerd_users").InsertGetID(cx.R, db.Values{"name": name, "email": emailValue, "password": hashed, "created_at": now, "updated_at": now})
		if err != nil {
			return Saved{}, err
		}
		if user, err = FindUser(cx.R, newID); err != nil || user == nil {
			return Saved{}, err
		}
		if _, err := user.Settings(cx.R); err != nil {
			return Saved{}, err
		}
		locale := text("locale")
		if !hasOption(UserLanguages, locale) {
			locale = "en"
		}
		var formatLocale any
		if fl := text("format_locale"); hasOption(FormatLocales, fl) {
			formatLocale = fl
		}
		if _, err := db.Table("noerd_user_settings").WhereEq("user_id", user.ID).Update(cx.R, db.Values{"locale": locale, "format_locale": formatLocale}); err != nil {
			return Saved{}, err
		}
	}

	for _, m := range memberships {
		if m.access {
			now := Now()
			added, err := db.Table("users_tenants").InsertOrIgnore(cx.R, db.Values{"user_id": user.ID, "tenant_id": m.tenant, "profile_key": m.profile, "created_at": now, "updated_at": now})
			if err != nil {
				return Saved{}, err
			}
			if added == 0 {
				if _, err := db.Table("users_tenants").WhereEq("user_id", user.ID).WhereEq("tenant_id", m.tenant).Update(cx.R, db.Values{"profile_key": m.profile, "updated_at": now}); err != nil {
					return Saved{}, err
				}
			}
		} else if id != nil && user.ID != admin.ID {
			if err := removeMember(cx, m.tenant, user.ID); err != nil {
				return Saved{}, err
			}
		}
	}
	return Stored(user.ID), nil
}

func (userResource) Delete(*Cx, int64) (string, error) { return "", nil }

// FindForEmail is the user with the e-mail address email.
func (Users) FindForEmail(cx *Cx, email string) (*NoerdUser, error) {
	id, err := db.Table("noerd_users").WhereEq("email", email).Value[int64](cx.R, "id")
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return FindUser(cx.R, id)
}

func closeUserScreen(cx *Cx) {
	cx.Set("currentTab", 1)
	cx.Dispatch("closeTopModal", []any{})
	cx.Dispatch("refreshList-noerd::noerd-users-list", []any{})
}

// removeFromSelectedTenant removes the opened user from the selected tenant (the delete of the user screens).
func removeFromSelectedTenant(cx *Cx) error {
	admin, err := adminOf(cx)
	if err != nil {
		return err
	}
	id := modelID(cx)
	if id == nil {
		return nil
	}
	if err := authorizeTarget(cx, admin, id); err != nil {
		return err
	}
	if *id == admin.ID || cx.TenantID == nil {
		return Fail(403, "Forbidden")
	}
	isAdmin, err := admin.IsAdminOf(cx.R, *cx.TenantID)
	if err != nil {
		return err
	}
	if !isAdmin {
		return Fail(403, "Forbidden")
	}
	user, err := FindUser(cx.R, *id)
	if err != nil {
		return err
	}
	if user == nil {
		return Fail(404, "Not Found")
	}
	tenantName, err := db.Table("tenants").WhereEq("id", *cx.TenantID).Value[string](cx.R, "name")
	if err != nil {
		return Fail(404, "No tenant.")
	}
	lose, err := wouldLoseLastAdmin(cx, *cx.TenantID, user, "")
	if err != nil {
		return err
	}
	if lose {
		cx.Error("detailData.email", strings.ReplaceAll(cx.T("This is the only administrator of :tenant. Assign another administrator first."), ":tenant", tenantName))
		return nil
	}
	if err := removeMember(cx, *cx.TenantID, user.ID); err != nil {
		return err
	}
	closeUserScreen(cx)
	return nil
}

// deleteAccount deletes the opened account for good (a super admin only).
func deleteAccount(cx *Cx) error {
	admin, err := adminOf(cx)
	if err != nil {
		return err
	}
	id := modelID(cx)
	if id == nil || !admin.SuperAdmin || *id == admin.ID {
		return Fail(403, "Forbidden")
	}
	user, err := FindUser(cx.R, *id)
	if err != nil {
		return err
	}
	if user == nil {
		return Fail(404, "Not Found")
	}
	if user.SuperAdmin {
		return Fail(403, "Forbidden")
	}
	if _, err := db.Table("users_tenants").WhereEq("user_id", user.ID).Delete(cx.R); err != nil {
		return err
	}
	if _, err := db.Table("noerd_users").WhereEq("id", user.ID).Delete(cx.R); err != nil {
		return err
	}
	closeUserScreen(cx)
	return nil
}

func assignedToCurrentTenant(cx *Cx) (bool, error) {
	id := modelID(cx)
	if id == nil || cx.TenantID == nil {
		return false, nil
	}
	return db.Table("users_tenants").WhereEq("user_id", *id).WhereEq("tenant_id", *cx.TenantID).Exists(cx.R)
}

func userScreenCall(cx *Cx, method string, _ []any) (bool, error) {
	switch method {
	case "delete":
		return true, removeFromSelectedTenant(cx)
	case "deleteAccount":
		return true, deleteAccount(cx)
	}
	return false, nil
}

func registerUsers() {
	resource := userResource{table: userTable()}

	RegisterList("noerd::noerd-users-list", resource, ListOptions{
		DetailRoute: "noerd.user.detail", DetailComponent: "noerd::noerd-user-page", ExposeDetail: true,
		State:    func(*Cx) *Obj { return O("impersonationNotice", nil) },
		Writable: []string{"impersonationNotice"},
		Call: func(cx *Cx, method string, params []any) (bool, error) {
			if method != "loginAsUser" {
				return false, nil
			}
			admin, err := adminOf(cx)
			if err != nil {
				return true, err
			}
			if !admin.SuperAdmin {
				return true, Fail(403, "Forbidden")
			}
			var target *NoerdUser
			if id, ok := AsInt(At(params, 0)); ok {
				if target, err = FindUser(cx.R, id); err != nil {
					return true, err
				}
			}
			if target == nil {
				return true, Fail(403, "Forbidden")
			}
			member := false
			if cx.TenantID != nil {
				if member, err = target.IsMemberOf(cx.R, *cx.TenantID); err != nil {
					return true, err
				}
			}
			if !target.SuperAdmin && !member {
				cx.Set("impersonationNotice", cx.T("This user does not belong to the selected tenant. Select one of their tenants to sign in as them."))
				return true, nil
			}
			if err := StartImpersonation(cx, target); err != nil {
				return true, err
			}
			cx.Redirect(cx.URL("/"))
			return true, nil
		},
		Filters: func(cx *Cx) ([]ListFilter, error) {
			if cx.User == nil {
				return nil, nil
			}
			tenants, err := AdminTenants(cx, cx.User)
			if err != nil {
				return nil, err
			}
			sort.SliceStable(tenants, func(i, j int) bool { return tenants[i].ID < tenants[j].ID })
			var options [][2]string
			for _, t := range tenants {
				options = append(options, [2]string{strconv.FormatInt(t.ID, 10), t.Name})
			}
			if cx.User.SuperAdmin {
				options = append(options, [2]string{withoutTenant, cx.T("Without tenant")})
			}
			return []ListFilter{{Label: cx.T("Tenant"), Column: "tenant_id", Kind: "picklist", Options: options}}, nil
		},
	})

	RegisterPage("noerd::noerd-user-page", resource, DetailOptions{
		List: "noerd::noerd-users-list", URLAlias: "noerdUserId", NotDeletable: true,
		State: func(*Cx) *Obj { return O("accountManageable", false, "accountDeletable", false) },
		Loaded: func(cx *Cx) error {
			admin, err := adminOf(cx)
			if err != nil {
				return err
			}
			id := modelID(cx)
			if err := authorizeTarget(cx, admin, id); err != nil {
				return err
			}
			manageable := id != nil && canManageAccount(cx, admin, id)
			deletable := false
			if id != nil {
				target, err := FindUser(cx.R, *id)
				if err != nil {
					return err
				}
				deletable = target != nil && admin.SuperAdmin && target.ID != admin.ID && !target.SuperAdmin
			}
			cx.Set("accountManageable", manageable)
			cx.Set("accountDeletable", deletable)
			return nil
		},
		Call: userScreenCall,
		Present: func(cx *Cx, props *Obj) error {
			id := modelID(cx)
			var form any
			if id != nil && cx.Bool("accountManageable") {
				form = O("name", "noerd::user-update-password", "params", O("userId", *id))
			}
			props.Set("passwordForm", form)
			assigned, err := assignedToCurrentTenant(cx)
			if err != nil {
				return err
			}
			showDelete := id != nil && (cx.User == nil || *id != cx.User.ID) && assigned
			if page := AsObj(props.Get("page")); page != nil {
				page.Set("modalTitle", cx.T("User"))
				page.Set("showDelete", showDelete)
				page.Set("deleteLabel", cx.T("Remove from tenant"))
			}
			return nil
		},
	})

	RegisterDetail("noerd::noerd-user-detail", resource, DetailOptions{
		List: "noerd::noerd-users-list", NotDeletable: true,
		State: func(*Cx) *Obj {
			return O("isOwner", false, "accountEditable", true, "sendPasswordResetMail", true, "initialPassword", nil, "tenantAccess", []any{}, "possibleTenants", []any{})
		},
		Writable: []string{"isOwner", "sendPasswordResetMail", "tenantAccess", "possibleTenants"},
		Options: func(_ *Cx, method string) [][2]string {
			switch method {
			case "localeOptions":
				return UserLanguages
			case "formatLocaleOptions":
				return FormatLocales
			}
			return nil
		},
		Loaded: func(cx *Cx) error {
			admin, err := adminOf(cx)
			if err != nil {
				return err
			}
			id := modelID(cx)
			if err := authorizeTarget(cx, admin, id); err != nil {
				return err
			}
			cx.Set("isOwner", id != nil && *id == admin.ID)
			var user *NoerdUser
			if id != nil {
				if user, err = FindUser(cx.R, *id); err != nil {
					return err
				}
			}
			editable := user == nil || canManageAccount(cx, admin, id)
			cx.Set("accountEditable", editable)
			if layout := AsObj(cx.Get("pageLayout")); layout != nil {
				fields := AsList(layout.Get("fields"))
				kept := []any{}
				for _, field := range fields {
					name := StrAt(field, "name")
					if !editable && (name == "detailData.name" || name == "detailData.email" || name == "detailData.username") {
						AsObj(field).Set("readonly", true)
					}
					if name == "detailData.username" && !ConfigEnabled("noerd.auth.username_login") {
						continue
					}
					kept = append(kept, field)
				}
				layout.Set("fields", kept)
			}
			profiles := NewObj()
			if user != nil {
				rows, err := Rows(cx.R, db.Table("users_tenants").WhereEq("user_id", user.ID).Select("tenant_id", "profile_key"))
				if err != nil {
					return err
				}
				for _, row := range rows {
					profiles.Set(Scalar(row.Get("tenant_id")), row.Get("profile_key"))
				}
			}
			assignable, err := assignableTenants(cx, admin, user)
			if err != nil {
				return err
			}
			possible := NewObj()
			for _, t := range assignable {
				key := strconv.FormatInt(t.ID, 10)
				profile := profiles.Get(key)
				if profile == nil {
					profile = "USER"
				}
				possible.Set(key, O("id", t.ID, "name", t.Name, "selectedProfile", profile, "hasAccess", profiles.Has(key)))
			}
			cx.Set("possibleTenants", MapValue(possible))
			return nil
		},
		Call: userScreenCall,
		Present: func(cx *Cx, props *Obj) error {
			options := []any{}
			for _, p := range Profiles {
				options = append(options, O("value", p[0], "label", cx.T(p[1])))
			}
			props.Set("profileOptions", options)
			props.Set("userBelowForm", []any{})
			assigned, err := assignedToCurrentTenant(cx)
			if err != nil {
				return err
			}
			showDelete := modelID(cx) != nil && !cx.Bool("isOwner") && assigned
			if page := AsObj(props.Get("page")); page != nil {
				page.Set("modalTitle", cx.T("User"))
				page.Set("showDelete", showDelete)
				page.Set("deleteLabel", cx.T("Remove from tenant"))
			}
			return nil
		},
	})

	RegisterScreen("noerd::user-update-password", updateUserPassword{})
}

// updateUserPassword is `noerd::user-update-password`: an administrator sets a password.
type updateUserPassword struct{ BaseScreen }

func (updateUserPassword) Writable() []string  { return []string{"password", "password_confirmation"} }
func (updateUserPassword) Sensitive() []string { return []string{"password", "password_confirmation"} }

func canSetPassword(cx *Cx) (bool, error) {
	userID, ok := cx.Int("userId")
	if cx.User == nil || !ok {
		return false, nil
	}
	admin, err := cx.User.IsAdmin(cx.R)
	if err != nil || !admin {
		return false, err
	}
	return cx.User.SuperAdmin || (userID == cx.User.ID && !ImpersonationActive(cx)), nil
}

func (updateUserPassword) Mount(cx *Cx) error {
	var userID any
	if id, ok := cx.ParamInt("userId"); ok {
		userID = id
	}
	cx.State = O("userId", userID, "password", "", "password_confirmation", "", "showSuccessIndicator", false)
	return nil
}

func (updateUserPassword) Call(cx *Cx, method string, _ []any) error {
	can, err := canSetPassword(cx)
	if err != nil {
		return err
	}
	if !can {
		return Fail(403, "Forbidden")
	}
	switch method {
	case "generatePassword":
		password := randomString(16)
		cx.Set("password", password)
		cx.Set("password_confirmation", password)
	case "updatePassword":
		password := cx.String("password")
		switch {
		case password == "":
			cx.Error("password", cx.T("The password field is required."))
		case utf8.RuneCountInString(password) < 8:
			cx.Error("password", cx.T("The password field must be at least 8 characters."))
		case password != cx.String("password_confirmation"):
			cx.Error("password", cx.T("The password field confirmation does not match."))
		}
		if cx.HasErrors() {
			return nil
		}
		hashed, err := hash.Make(cx.R, password)
		if err != nil {
			return err
		}
		userID, _ := cx.Int("userId")
		if _, err := db.Table("noerd_users").WhereEq("id", userID).Update(cx.R, db.Values{"password": hashed, "updated_at": Now()}); err != nil {
			return err
		}
		cx.Set("password", "")
		cx.Set("password_confirmation", "")
		cx.Set("showSuccessIndicator", true)
	}
	return nil
}

func (updateUserPassword) Present(cx *Cx) (any, error) {
	can, err := canSetPassword(cx)
	if err != nil {
		return nil, err
	}
	var target any
	if id, ok := cx.Int("userId"); can && ok {
		user, err := FindUser(cx.R, id)
		if err != nil {
			return nil, err
		}
		if user != nil {
			login := ""
			if user.Email != nil {
				login = *user.Email
			} else if user.Username != nil {
				login = *user.Username
			}
			target = O("name", user.Name, "loginName", login)
		}
	}
	return O("canSetPassword", can, "targetUser", target), nil
}
