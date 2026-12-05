package noerd

import (
	"io"
	"io/fs"
	"path/filepath"

	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// Boot registers the screens, translations and app configs of the noerd core.
// Call it once before the routes are registered.
func Boot() {
	configs, _ := fs.Sub(files, "app-configs")
	AddConfigFS("noerd", configs)
	AddTranslationsFS("de", files, "resources/lang/de.json")
	AddTranslationsFS("de", files, "resources/modal/lang/de.json")
	registerShell()
	registerSetup()
}

// Public is the module's public folder (fonts), served at /vendor/noerd/.
func Public() fs.FS {
	public, _ := fs.Sub(files, "public")
	return public
}

// Routes registers the noerd routes: login, apps overview, setup, screen frames and the modal stack.
func Routes(route *routing.Router) {
	route.Redirect("/noerd", HomePath)

	route.Middleware(RedirectIfAuthenticated).Group(func(guest *routing.Router) {
		NewScreens(guest).Page("noerd.login", LoginPath, "noerd::auth.login")
	})

	Authenticated(route, func(r *routing.Router) {
		NewScreens(r).Page("noerd-apps", HomePath, "noerd::noerd-apps")
		RegisterFrameRoutes(r)
		r.Post("/noerd-modal/open", modalOpen)
		r.Post("/noerd-modal/fullscreen", modalFullscreen)
		r.Middleware(RequireAdmin).Group(func(admin *routing.Router) {
			setupRoutes(NewScreens(admin).App(SetupApp))
		})
		profileRoutes(NewScreens(r).App("PROFILE"))
	})
}

// Authenticated groups routes behind the login and the tenant membership.
func Authenticated(route *routing.Router, register func(r *routing.Router)) {
	route.Middleware(Authenticate, EnsureTenantMembership).Group(func(r *routing.Router) {
		register(r)
	})
}

func readBody(r *web.Request) ([]byte, error) {
	return io.ReadAll(r.Body)
}

func globPattern(pattern string) ([]string, error) {
	return filepath.Glob(pattern)
}
