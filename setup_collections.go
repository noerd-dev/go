package noerd

import (
	"io/fs"
	"path"
	"sort"
	"strings"

	"go.laravel.com/db"
)

// Setup → Collections: tenant-maintained value lists (countries, units, …)
// whose fields a YAML in `setup/collections/{key}.yml` defines (PHP
// `SetupCollectionsList`, `SetupCollectionDetail`).

// CollectionLayout is the definition of the collection key (`countries`), nil without one.
func CollectionLayout(key string) any {
	key = strings.ToLower(key)
	if layout, ok := LoadConfig("setup", "collections/"+key+".yml"); ok {
		return layout
	}
	for _, definition := range SetupCollections() {
		if strings.EqualFold(StrAt(definition, "key"), key) {
			return definition.Get("layout")
		}
	}
	return nil
}

// SetupCollections are every collection definition: `{key, title, titleList, buttonList, layout}`.
func SetupCollections() []*Obj {
	var found []*Obj
	seen := map[string]bool{}
	for _, root := range ConfigRoots() {
		apps, err := fs.ReadDir(root, ".")
		if err != nil {
			continue
		}
		for _, app := range apps {
			files, err := fs.Glob(root, path.Join(app.Name(), "collections", "*.yml"))
			if err != nil {
				continue
			}
			sort.Strings(files)
			for _, file := range files {
				key := strings.TrimSuffix(path.Base(file), ".yml")
				if seen[key] {
					continue
				}
				text, err := fs.ReadFile(root, file)
				if err != nil {
					continue
				}
				layout, err := ParseYAML(text)
				if err != nil {
					continue
				}
				seen[key] = true
				found = append(found, O("key", key, "title", GetOr(layout, "title", key), "titleList", GetOr(layout, "titleList", key),
					"buttonList", Get(layout, "buttonList"), "layout", layout))
			}
		}
	}
	return found
}

func capitalize(text string) string {
	if text == "" {
		return text
	}
	r := []rune(text)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

func collectionFieldKey(field any) string {
	return strings.TrimPrefix(StrAt(field, "name"), "detailData.")
}

// collectionID is the collection row of the tenant for key, created on first use.
func collectionID(cx *Cx, tenantID int64, key string, layout any) (int64, error) {
	upper := strings.ToUpper(key)
	q := func() *db.Query {
		return db.Table("setup_collections").WhereEq("tenant_id", tenantID).WhereEq("collection_key", upper)
	}
	id, err := q().Value[int64](cx.R, "id")
	if err == nil || !db.IsNotFound(err) {
		return id, err
	}
	name := capitalize(key)
	if v := Get(layout, "titleList"); v != nil {
		name = Scalar(v)
	}
	now := Now()
	if _, err := db.Table("setup_collections").InsertOrIgnore(cx.R, db.Values{"tenant_id": tenantID, "collection_key": upper, "name": name, "sort": 0, "created_at": now, "updated_at": now}); err != nil {
		return 0, err
	}
	id, err = q().Value[int64](cx.R, "id")
	if db.IsNotFound(err) {
		return 0, Fail(500, "The collection could not be created.")
	}
	return id, err
}

// activeLanguageCodes are the active languages of the tenant: (code, name).
func activeLanguageCodes(cx *Cx) ([][2]string, error) {
	if cx.TenantID == nil {
		return nil, nil
	}
	rows, err := Rows(cx.R, db.Table("setup_languages").WhereEq("tenant_id", *cx.TenantID).WhereEq("is_active", true).OrderByDesc("is_default").OrderBy("sort_order"))
	if err != nil {
		return nil, err
	}
	var out [][2]string
	for _, row := range rows {
		out = append(out, [2]string{StrAt(row, "code"), StrAt(row, "name")})
	}
	return out, nil
}

func entryData(entry *Obj) any {
	data := entry.Get("data")
	if s, ok := data.(string); ok {
		data, _ = ParseJSON([]byte(s))
	}
	return data
}

// entryResource is the entries of one collection.
type entryResource struct{}

func (entryResource) Columns() []string { return []string{"id", "sort", "updated_at"} }

func (entryResource) List(cx *Cx, query ListQuery) (ListPage, error) {
	key := Scalar(query.Relations.Get("collectionKey"))
	if query.TenantID == nil || key == "" {
		return ListPage{}, nil
	}
	layout := CollectionLayout(key)
	collection, err := collectionID(cx, *query.TenantID, key, layout)
	if err != nil {
		return ListPage{}, err
	}
	fields := AsList(Get(layout, "fields"))
	language := Scalar(query.Filters.Get("language"))
	if language == "" {
		language = "en"
	}
	entries, err := Rows(cx.R, db.Table("setup_collection_entries").WhereEq("setup_collection_id", collection).OrderByDesc("id"))
	if err != nil {
		return ListPage{}, err
	}
	term := strings.ToLower(strings.TrimSpace(query.Search))
	var rows []*Obj
	for _, entry := range entries {
		data := entryData(entry)
		row := O("id", entry.Get("id"), "sort", Or(entry.Get("sort"), int64(0)), "updated_at", entry.Get("updated_at"))
		for _, field := range fields {
			key := collectionFieldKey(field)
			value, ok := Lookup(data, key)
			if !ok {
				value = ""
			}
			if translations := AsObj(value); translations != nil {
				if v, ok := translations.Lookup(language); ok {
					value = v
				} else if translations.Len() > 0 {
					value = translations.Get(translations.Keys()[0])
				} else {
					value = ""
				}
			}
			if StrAt(field, "type") == "image" && value != nil && value != "" {
				value = "✓ Image present"
			}
			if value == nil || value == "" || value == false {
				value = "-"
			}
			row.Set(key, value)
		}
		if term != "" {
			match := false
			for _, k := range row.Keys() {
				if strings.Contains(strings.ToLower(Scalar(row.Get(k))), term) {
					match = true
				}
			}
			if !match {
				continue
			}
		}
		rows = append(rows, row)
	}
	for _, field := range query.ColumnFilters.Keys() {
		filter := strings.ToLower(strings.TrimSpace(Scalar(query.ColumnFilters.Get(field))))
		if filter == "" {
			continue
		}
		needle := strings.TrimLeft(filter, "=")
		kept := rows[:0]
		for _, row := range rows {
			if strings.Contains(strings.ToLower(Scalar(row.Get(field))), needle) {
				kept = append(kept, row)
			}
		}
		rows = kept
	}
	sortField := query.SortField
	sort.SliceStable(rows, func(i, j int) bool {
		x, y := rows[i].Get(sortField), rows[j].Get(sortField)
		var less, greater bool
		if a, ok := AsFloat(x); ok {
			if b, ok := AsFloat(y); ok {
				less, greater = a < b, a > b
			} else {
				less, greater = strings.ToLower(Scalar(x)) < strings.ToLower(Scalar(y)), strings.ToLower(Scalar(x)) > strings.ToLower(Scalar(y))
			}
		} else {
			less, greater = strings.ToLower(Scalar(x)) < strings.ToLower(Scalar(y)), strings.ToLower(Scalar(x)) > strings.ToLower(Scalar(y))
		}
		if query.SortAsc {
			return less
		}
		return greater
	})
	total := int64(len(rows))
	start := min(int((max(query.Page, 1)-1)*query.PerPage), len(rows))
	end := min(start+int(query.PerPage), len(rows))
	return ListPage{Rows: rows[start:end], Total: total}, nil
}

func (entryResource) Find(cx *Cx, id int64) (*Obj, error) {
	entry, err := FirstRow(cx.R, tenantQuery(cx, "setup_collection_entries").WhereEq("id", id))
	if err != nil || entry == nil {
		return nil, err
	}
	data := ObjectOf(entryData(entry))
	data.Set("sort", Or(entry.Get("sort"), int64(0)))
	return data, nil
}

func (entryResource) Blank(*Cx) *Obj { return O("sort", 0) }

func (entryResource) Save(cx *Cx, id *int64, data *Obj) (Saved, error) {
	tenantID, err := RequireTenant(cx)
	if err != nil {
		return Saved{}, err
	}
	key := cx.String("collectionKey")
	if key == "" {
		return Invalid(NewObj()), nil
	}
	sortOrder, _ := AsInt(data.Get("sort"))
	payload := data.Copy()
	payload.Del("sort")
	payload.Del("id")
	now := Now()
	if id != nil {
		if _, err := db.Table("setup_collection_entries").WhereEq("id", *id).WhereEq("tenant_id", tenantID).Update(cx.R, db.Values{"data": JSON(payload), "sort": sortOrder, "updated_at": now}); err != nil {
			return Saved{}, err
		}
		return Stored(*id), nil
	}
	collection, err := collectionID(cx, tenantID, key, CollectionLayout(key))
	if err != nil {
		return Saved{}, err
	}
	saved, err := db.Table("setup_collection_entries").InsertGetID(cx.R, db.Values{"tenant_id": tenantID, "setup_collection_id": collection, "data": JSON(payload), "sort": sortOrder, "created_at": now, "updated_at": now})
	if err != nil {
		return Saved{}, err
	}
	return Stored(saved), nil
}

func (entryResource) Delete(cx *Cx, id int64) (string, error) {
	_, err := tenantQuery(cx, "setup_collection_entries").WhereEq("id", id).Delete(cx.R)
	return "", err
}

func collectionKeyParam(cx *Cx) any {
	for _, key := range []string{"collectionKey", "key"} {
		if v, ok := cx.ParamString(key); ok {
			return v
		}
	}
	if v := cx.Query.Get("key"); v != nil {
		return Scalar(v)
	}
	return nil
}

func registerCollections() {
	resource := entryResource{}
	RegisterList("noerd::setup-collections-list", resource, ListOptions{
		DetailRoute: "noerd.setup-collection.detail", DetailComponent: "noerd::setup-collection-detail", Relations: []string{"collectionKey"},
		State: func(cx *Cx) *Obj {
			key := collectionKeyParam(cx)
			var layout any
			if s, ok := key.(string); ok {
				layout = CollectionLayout(s)
			}
			return O("detailRoute", "noerd.setup-collection.detail", "collectionKey", key, "collectionLayout", layout)
		},
		Writable:    []string{"collectionKey"},
		URLBindings: O("collectionKey", O("as", "key", "keep", false, "except", nil)),
		Config: func(cx *Cx, _ string) any {
			key, _ := cx.Get("collectionKey").(string)
			if key == "" {
				return O("title", cx.T("Collections"), "actions", []any{O("label", cx.T("New Entry"), "action", "listAction")}, "disableSearch", false, "columns", []any{})
			}
			layout := cx.Get("collectionLayout")
			columns := []any{}
			for _, field := range AsList(Get(layout, "fields")) {
				kind := StrAt(field, "type")
				if kind == "" {
					kind = "text"
				}
				width := 1.0
				switch kind {
				case "image":
					width = 0.8
				case "translatableText":
					width = 1.2
				case "translatableTextarea":
					width = 1.5
				}
				columns = append(columns, O("field", collectionFieldKey(field), "label", GetOr(field, "label", capitalize(collectionFieldKey(field))),
					"width", width, "translatable", strings.HasPrefix(kind, "translatable")))
			}
			columns = append(columns, O("field", "sort", "label", cx.T("Sort Order"), "width", 0.5))
			columns = append(columns, O("field", "updated_at", "label", cx.T("Last Modified"), "type", "datetime"))
			return O("title", GetOr(layout, "titleList", capitalize(key)), "actions", []any{O("label", GetOr(layout, "buttonList", cx.T("New Entry")), "action", "listAction")},
				"disableSearch", false, "columns", columns)
		},
		Filters: func(cx *Cx) ([]ListFilter, error) {
			languages, err := activeLanguageCodes(cx)
			if err != nil || len(languages) < 2 {
				return nil, err
			}
			def := SelectedLanguage(cx)
			return []ListFilter{{Label: cx.T("Language"), Column: "language", Kind: "picklist", Options: languages, Default: &def}}, nil
		},
		Call: func(cx *Cx, method string, params []any) (bool, error) {
			switch method {
			case "listAction", "openListRow":
				OpenModal(cx, "noerd.setup-collection.detail", "noerd::setup-collection-detail", O("modelId", At(params, 0), "collectionKey", cx.Get("collectionKey"), "relations", []any{}))
				return true, nil
			case "storeActiveListFilters":
				language := Scalar(Get(cx.Get("listFilters"), "language"))
				languages, err := activeLanguageCodes(cx)
				if err != nil {
					return true, err
				}
				if hasOption(languages, language) {
					cx.Session().Put(SelectedLanguageKey, language)
				}
			}
			return false, nil
		},
	})

	detailKey := func(cx *Cx) string {
		key, _ := cx.ParamString("collectionKey")
		return key
	}
	RegisterDetail("noerd::setup-collection-detail", resource, DetailOptions{
		List: "noerd::setup-collections-list", URLAlias: "setupCollectionEntryId",
		Layout: func(cx *Cx) any {
			if key := detailKey(cx); key != "" {
				if layout := CollectionLayout(key); layout != nil {
					return layout
				}
			}
			return O("fields", []any{})
		},
		State: func(cx *Cx) *Obj {
			key := detailKey(cx)
			var layout, keyValue any
			if key != "" {
				layout, keyValue = CollectionLayout(key), key
			}
			return O("collectionLayout", layout, "collectionKey", keyValue, "imageUploads", []any{}, "mediaSelectToken", nil, "entryExists", false)
		},
		Writable:  []string{"imageUploads", "entryExists"},
		Listeners: []string{"mediaSelected", "setupLanguageChanged"},
		Loaded: func(cx *Cx) error {
			id := modelID(cx)
			cx.Set("entryExists", id != nil)
			if cx.Get("collectionKey") != nil || id == nil {
				return nil
			}
			collection, err := db.Table("setup_collection_entries").WhereEq("id", *id).Value[int64](cx.R, "setup_collection_id")
			if db.IsNotFound(err) {
				return nil
			}
			if err != nil {
				return err
			}
			collectionKey, err := db.Table("setup_collections").WhereEq("id", collection).Value[string](cx.R, "collection_key")
			if db.IsNotFound(err) {
				return nil
			}
			if err != nil {
				return err
			}
			key := strings.ToLower(collectionKey)
			layout := CollectionLayout(key)
			cx.Set("collectionKey", key)
			cx.Set("collectionLayout", layout)
			page := Clone(layout)
			if page == nil {
				page = O("fields", []any{})
			}
			prefixFields(AsList(Get(page, "fields")))
			cx.Set("pageLayout", page)
			return nil
		},
		Call: func(cx *Cx, method string, params []any) (bool, error) {
			switch method {
			case "deleteImage":
				field := Scalar(At(params, 0))
				if data := AsObj(cx.Get("detailData")); data != nil && field != "" {
					data.Set(field, nil)
				}
				return true, nil
			case "setupLanguageChanged", "mediaSelected":
				return true, nil
			}
			return false, nil
		},
	})
	RegisterScreen("noerd::setup-language-switcher", languageSwitcher{})
}

// languageSwitcher is `noerd::setup-language-switcher`: the language the setup screens edit.
type languageSwitcher struct{ BaseScreen }

func (languageSwitcher) Mount(cx *Cx) error {
	languages, err := activeLanguageCodes(cx)
	if err != nil {
		return err
	}
	list := []any{}
	for _, l := range languages {
		list = append(list, O("code", l[0], "name", l[1]))
	}
	cx.State = O("languages", list)
	return nil
}

func (languageSwitcher) Call(cx *Cx, method string, params []any) error {
	if method == "setLanguage" {
		code := Scalar(At(params, 0))
		languages, err := activeLanguageCodes(cx)
		if err != nil {
			return err
		}
		if hasOption(languages, code) {
			cx.Session().Put(SelectedLanguageKey, code)
			cx.Dispatch("setupLanguageChanged", []any{})
		}
	}
	return nil
}

func (languageSwitcher) Present(cx *Cx) (any, error) {
	return O("selectedCode", SelectedLanguage(cx)), nil
}
