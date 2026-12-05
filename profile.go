package noerd

import (
	"strings"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/hash"
)

// The profile of the signed-in user: name and e-mail, password, interface
// language and number format, tenant memberships, deleting the account
// (PHP `ProfilePage` and the `Profile\*` forms, `DeleteAccountModal`).

func profileUser(cx *Cx) (*NoerdUser, error) {
	if cx.User == nil {
		return nil, Fail(403, "Not signed in.")
	}
	return cx.User, nil
}

func forbidImpersonation(cx *Cx) error {
	if ImpersonationActive(cx) {
		return Fail(403, "Not while signed in as another user.")
	}
	return nil
}

// formsPage is a page made of child forms: its title and (prop, screen).
type formsPage struct {
	BaseScreen
	title string
	forms [][2]string
}

func (p formsPage) Title(cx *Cx) any { return cx.T(p.title) }

func (formsPage) Mount(cx *Cx) error {
	cx.State = NewObj()
	return nil
}

func (p formsPage) Present(cx *Cx) (any, error) {
	props := NewObj()
	for _, form := range p.forms {
		child, err := cx.Child(form[0], form[1], NewObj())
		if err != nil {
			return nil, err
		}
		props.Set(form[0], child)
	}
	return props, nil
}

type profileInformation struct{ BaseScreen }

func (profileInformation) Writable() []string { return []string{"name", "email"} }

func (profileInformation) Mount(cx *Cx) error {
	user, err := profileUser(cx)
	if err != nil {
		return err
	}
	email := ""
	if user.Email != nil {
		email = *user.Email
	}
	cx.State = O("name", user.Name, "email", email)
	return nil
}

func (profileInformation) Call(cx *Cx, method string, _ []any) error {
	if err := forbidImpersonation(cx); err != nil {
		return err
	}
	user, err := profileUser(cx)
	if err != nil {
		return err
	}
	switch method {
	case "updateProfileInformation":
		name := strings.TrimSpace(cx.String("name"))
		email := strings.TrimSpace(cx.String("email"))
		if name == "" {
			cx.ErrorT("name", "The name field is required.")
		} else if utf8.RuneCountInString(name) > 255 {
			cx.ErrorT("name", "The name field must not be greater than 255 characters.")
		}
		if email == "" {
			if user.Username == nil {
				cx.ErrorT("email", "The email field is required.")
			}
		} else if !strings.Contains(email, "@") || email != strings.ToLower(email) {
			cx.ErrorT("email", "The email field must be a valid email address.")
		} else {
			taken, err := db.Table("noerd_users").WhereEq("email", email).WhereNe("id", user.ID).Exists(cx.R)
			if err != nil {
				return err
			}
			if taken {
				cx.ErrorT("email", "The email has already been taken.")
			}
		}
		if cx.HasErrors() {
			return nil
		}
		var emailValue any
		if email != "" {
			emailValue = email
		}
		changed := (user.Email == nil) != (email == "") || (user.Email != nil && *user.Email != email)
		if _, err := db.Table("noerd_users").WhereEq("id", user.ID).Update(cx.R, db.Values{"name": name, "email": emailValue, "updated_at": Now()}); err != nil {
			return err
		}
		if changed {
			if _, err := db.Table("noerd_users").WhereEq("id", user.ID).Update(cx.R, db.Values{"email_verified_at": nil}); err != nil {
				return err
			}
		}
		cx.Dispatch("profile-updated", O("name", name))
	case "sendVerification":
		cx.Session().Flash("status", "verification-link-sent")
	}
	return nil
}

func (profileInformation) Present(cx *Cx) (any, error) {
	user, err := profileUser(cx)
	if err != nil {
		return nil, err
	}
	status, _ := SessString(cx.Session(), "status")
	return O("username", user.Username, "emailRequired", user.Username == nil, "mustVerifyEmail", false,
		"verificationLinkSent", status == "verification-link-sent"), nil
}

type profilePassword struct{ BaseScreen }

func (profilePassword) Writable() []string {
	return []string{"current_password", "password", "password_confirmation"}
}
func (profilePassword) Sensitive() []string {
	return []string{"current_password", "password", "password_confirmation"}
}

func (profilePassword) Mount(cx *Cx) error {
	cx.State = O("current_password", "", "password", "", "password_confirmation", "")
	return nil
}

func (profilePassword) Call(cx *Cx, method string, _ []any) error {
	if method != "updatePassword" {
		return nil
	}
	if err := forbidImpersonation(cx); err != nil {
		return err
	}
	user, err := profileUser(cx)
	if err != nil {
		return err
	}
	current, password := cx.String("current_password"), cx.String("password")
	if current == "" {
		cx.ErrorT("current_password", "The current password field is required.")
	} else if !hash.Check(current, user.Password) {
		cx.ErrorT("current_password", "The password is incorrect.")
	}
	switch {
	case password == "":
		cx.ErrorT("password", "The password field is required.")
	case utf8.RuneCountInString(password) < 8:
		cx.ErrorT("password", "The password field must be at least 8 characters.")
	case password != cx.String("password_confirmation"):
		cx.ErrorT("password", "The password field confirmation does not match.")
	}
	if !cx.HasErrors() {
		hashed, err := hash.Make(cx.R, password)
		if err != nil {
			return err
		}
		if _, err := db.Table("noerd_users").WhereEq("id", user.ID).Update(cx.R, db.Values{"password": hashed, "updated_at": Now()}); err != nil {
			return err
		}
		cx.Dispatch("password-updated", []any{})
	}
	cx.Set("current_password", "")
	cx.Set("password", "")
	cx.Set("password_confirmation", "")
	return nil
}

func activeLanguages(cx *Cx) ([][2]string, error) {
	q := db.Table("setup_languages").WhereEq("is_active", true)
	if cx.TenantID != nil {
		q = q.WhereEq("tenant_id", *cx.TenantID)
	}
	rows, err := Rows(cx.R, q.OrderByDesc("is_default").OrderBy("sort_order"))
	if err != nil {
		return nil, err
	}
	var options [][2]string
	for _, row := range rows {
		options = append(options, [2]string{StrAt(row, "code"), StrAt(row, "name")})
	}
	if len(options) == 0 {
		options = UserLanguages
	}
	return options, nil
}

func optionObjects(options [][2]string) []any {
	out := []any{}
	for _, o := range options {
		out = append(out, O("value", o[0], "label", o[1]))
	}
	return out
}

type profileLanguage struct{ BaseScreen }

func (profileLanguage) Writable() []string { return []string{"locale", "languages"} }

func (profileLanguage) Mount(cx *Cx) error {
	user, err := profileUser(cx)
	if err != nil {
		return err
	}
	settings, err := user.Settings(cx.R)
	if err != nil {
		return err
	}
	languages, err := activeLanguages(cx)
	if err != nil {
		return err
	}
	cx.State = O("locale", settings.Locale, "languages", optionObjects(languages))
	return nil
}

func (profileLanguage) Call(cx *Cx, method string, _ []any) error {
	if method != "updateLanguage" {
		return nil
	}
	if err := forbidImpersonation(cx); err != nil {
		return err
	}
	locale := cx.String("locale")
	languages, err := activeLanguages(cx)
	if err != nil {
		return err
	}
	if !hasOption(languages, locale) {
		cx.Error("locale", cx.T("The selected locale is invalid."))
		return nil
	}
	user, err := profileUser(cx)
	if err != nil {
		return err
	}
	if _, err := user.Settings(cx.R); err != nil {
		return err
	}
	if _, err := db.Table("noerd_user_settings").WhereEq("user_id", user.ID).Update(cx.R, db.Values{"locale": locale, "updated_at": Now()}); err != nil {
		return err
	}
	cx.Session().Put(LocaleKey, locale)
	cx.Dispatch("language-updated", []any{})
	return nil
}

type profileLocale struct{ BaseScreen }

func (profileLocale) Writable() []string { return []string{"formatLocale", "locales"} }

func (profileLocale) Mount(cx *Cx) error {
	user, err := profileUser(cx)
	if err != nil {
		return err
	}
	locale, err := db.Table("noerd_user_settings").WhereEq("user_id", user.ID).Value[*string](cx.R, "format_locale")
	if err != nil && !db.IsNotFound(err) {
		return err
	}
	if _, err := user.Settings(cx.R); err != nil {
		return err
	}
	formatLocale := "de-DE"
	if locale != nil {
		formatLocale = *locale
	}
	cx.State = O("formatLocale", formatLocale, "locales", optionObjects(FormatLocales))
	return nil
}

func (profileLocale) Call(cx *Cx, method string, _ []any) error {
	if method != "updateLocale" {
		return nil
	}
	if err := forbidImpersonation(cx); err != nil {
		return err
	}
	locale := cx.String("formatLocale")
	if !hasOption(FormatLocales, locale) {
		cx.Error("formatLocale", cx.T("The selected format locale is invalid."))
		return nil
	}
	user, err := profileUser(cx)
	if err != nil {
		return err
	}
	if _, err := user.Settings(cx.R); err != nil {
		return err
	}
	if _, err := db.Table("noerd_user_settings").WhereEq("user_id", user.ID).Update(cx.R, db.Values{"format_locale": locale, "updated_at": Now()}); err != nil {
		return err
	}
	cx.Dispatch("locale-updated", []any{})
	return nil
}

type tenantAccess struct{ BaseScreen }

func (tenantAccess) Mount(cx *Cx) error {
	cx.State = NewObj()
	return nil
}

func (tenantAccess) Present(cx *Cx) (any, error) {
	user, err := profileUser(cx)
	if err != nil {
		return nil, err
	}
	rows, err := Rows(cx.R, db.Table("tenants").Join("users_tenants", "users_tenants.tenant_id", "=", "tenants.id").
		WhereEq("users_tenants.user_id", user.ID).Select("tenants.id", "tenants.name", "users_tenants.profile_key").OrderBy("tenants.id"))
	if err != nil {
		return nil, err
	}
	tenants := []any{}
	for _, row := range rows {
		key, hasKey := row.Get("profile_key").(string)
		label := cx.T("No profile")
		if hasKey {
			for _, p := range Profiles {
				if p[0] == key {
					label = cx.T(p[1])
				}
			}
		}
		var keyValue any
		if hasKey {
			keyValue = key
		}
		tenants = append(tenants, O("id", row.Get("id"), "name", row.Get("name"), "profile_name", label, "profile_key", keyValue))
	}
	return O("tenants", tenants), nil
}

type deleteUserForm struct{ BaseScreen }

func (deleteUserForm) Mount(cx *Cx) error {
	cx.State = NewObj()
	return nil
}

func (deleteUserForm) Call(cx *Cx, method string, _ []any) error {
	if method == "openConfirmation" {
		OpenModal(cx, nil, "noerd::delete-account-modal", []any{})
	}
	return nil
}

type deleteAccountModal struct{ BaseScreen }

func (deleteAccountModal) Writable() []string  { return []string{"password"} }
func (deleteAccountModal) Sensitive() []string { return []string{"password"} }

func (deleteAccountModal) Mount(cx *Cx) error {
	cx.State = O("password", "")
	return nil
}

func (deleteAccountModal) Call(cx *Cx, method string, _ []any) error {
	if method != "deleteUser" {
		return nil
	}
	if err := forbidImpersonation(cx); err != nil {
		return err
	}
	password := cx.String("password")
	if password == "" {
		cx.Error("password", cx.T("The password field is required."))
		return nil
	}
	user, err := profileUser(cx)
	if err != nil {
		return err
	}
	if !hash.Check(password, user.Password) {
		cx.Error("password", cx.T("This password does not match our records."))
		return nil
	}
	administered, err := db.Table("users_tenants").WhereEq("user_id", user.ID).WhereEq("profile_key", "ADMIN").Pluck[int64](cx.R, "tenant_id")
	if err != nil {
		return err
	}
	for _, tenantID := range administered {
		admins, err := db.Table("users_tenants").WhereEq("tenant_id", tenantID).WhereEq("profile_key", "ADMIN").Count(cx.R)
		if err != nil {
			return err
		}
		if admins <= 1 {
			name, _ := db.Table("tenants").WhereEq("id", tenantID).Value[string](cx.R, "name")
			cx.Error("password", strings.ReplaceAll(cx.T("You are the only administrator of :tenant. Assign another administrator first."), ":tenant", name))
			return nil
		}
	}
	if err := auth.Logout(cx.R); err != nil {
		return err
	}
	for _, table := range []string{"users_tenants", "noerd_user_settings"} {
		if _, err := db.Table(table).WhereEq("user_id", user.ID).Delete(cx.R); err != nil {
			return err
		}
	}
	if _, err := db.Table("noerd_users").WhereEq("id", user.ID).Delete(cx.R); err != nil {
		return err
	}
	cx.Redirect(cx.URL("/"))
	return nil
}

func registerProfile() {
	RegisterScreen("noerd::profile-page", formsPage{title: "Profile and Password", forms: [][2]string{{"profileInformation", "noerd::profile.update-profile-information-form"}, {"password", "noerd::profile.update-password-form"}}})
	RegisterScreen("noerd::profile-language-page", formsPage{title: "Language and Locale", forms: [][2]string{{"language", "noerd::profile.update-language-form"}, {"locale", "noerd::profile.update-locale-form"}}})
	RegisterScreen("noerd::profile-tenants-page", formsPage{title: "Tenant Access", forms: [][2]string{{"tenantAccess", "noerd::profile.tenant-access-display-form"}}})
	RegisterScreen("noerd::profile-delete-page", formsPage{title: "Delete Account", forms: [][2]string{{"deleteUser", "noerd::profile.delete-user-form"}}})
	RegisterScreen("noerd::profile.update-profile-information-form", profileInformation{})
	RegisterScreen("noerd::profile.update-password-form", profilePassword{})
	RegisterScreen("noerd::profile.update-language-form", profileLanguage{})
	RegisterScreen("noerd::profile.update-locale-form", profileLocale{})
	RegisterScreen("noerd::profile.tenant-access-display-form", tenantAccess{})
	RegisterScreen("noerd::profile.delete-user-form", deleteUserForm{})
	RegisterScreen("noerd::delete-account-modal", deleteAccountModal{})
}
