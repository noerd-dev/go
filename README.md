# noerd for Go

noerd for [Laravel for Go](https://go.laravel.com): the screen runtime, tenants, and the YAML-driven lists and details behind the noerd Vue frontend (`@noerd/vue`).

## Installation

```sh
go get github.com/noerd-dev/go@v0.0.1
```

The package is named `noerd`:

```go
import noerd "github.com/noerd-dev/go"

// before the routes are registered
noerd.Boot()

// in the web routes
route.Assets("noerd", noerd.Public())
noerd.Routes(route)
```

The app configs, translations, themes manifest and fonts are embedded in the module. A host overrides an app config by placing a file with the same path in its own `app-configs` folder; a package of its own adds its folder with `noerd.AddConfigRoot` or `noerd.AddConfigFS`.

## License

MIT
