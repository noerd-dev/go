package noerd

import (
	"strings"
	"sync"
)

// PropsFunc gives the mount params of a screen-rendered field: (field, host, modelId).
type PropsFunc func(field any, host *Cx, modelID any) *Obj

// FieldType renders a field: a theme element (Include) or a screen of its own (Screen).
type FieldType struct {
	Include string
	Screen  string
	Props   PropsFunc
}

// TitleFunc is the title of a related record, read in the tenant.
type TitleFunc func(cx *Cx, id any) (string, error)

// Relation is a relation field type: the list it picks from and how a record's title reads.
type Relation struct {
	List        string
	Detail      string
	DetailRoute string
	SelectEvent string
	Title       TitleFunc
}

var (
	fieldsMu   sync.RWMutex
	fieldTypes = map[string]FieldType{
		"picklist":              {Include: "noerd::components.forms.picklist"},
		"setupCollectionSelect": {Include: "noerd::components.forms.setup-collection-select"},
		"belongsToMany":         {Include: "themes::default.belongs-to-many"},
		"checkbox":              {Include: "noerd::components.forms.checkbox"},
		"translatableRichText":  {Include: "themes::default.translatable-rich-text"},
		"translatableText":      {Include: "noerd::components.forms.translatable-text"},
		"translatableTextarea":  {Include: "noerd::components.forms.translatable-textarea"},
		"button":                {Include: "themes::default.button"},
		"colorHex":              {Include: "themes::default.color-hex"},
		"currency":              {Include: "noerd::components.forms.input-currency"},
		"textarea":              {Include: "noerd::components.forms.input-textarea"},
		"file":                  {Include: "noerd::components.forms.file"},
		"spacer":                {Include: "noerd::components.forms.spacer"},
		"phone":                 {Include: "noerd::components.forms.phone"},
		"email":                 {Include: "noerd::components.forms.email"},
		"select":                {Include: "noerd::components.forms.input-select"},
		"richText":              {Include: "themes::default.rich-text"},
		"image":                 {Include: "themes::default.image"},
		"icon":                  {Include: "themes::default.icon"},
	}
	relations = map[string]Relation{}
)

func fieldTypeOf(name string) (FieldType, bool) {
	fieldsMu.RLock()
	defer fieldsMu.RUnlock()
	t, ok := fieldTypes[name]
	return t, ok
}

// RegisterFieldScreen registers a field type rendered by the screen target.
func RegisterFieldScreen(fieldType, target string, props PropsFunc) {
	fieldsMu.Lock()
	defer fieldsMu.Unlock()
	fieldTypes[fieldType] = FieldType{Screen: target, Props: props}
}

// RegisterRelation registers a relation field type (`customerRelation`).
func RegisterRelation(fieldType string, relation Relation) {
	fieldsMu.Lock()
	relations[fieldType] = relation
	fieldsMu.Unlock()
	RegisterFieldScreen(fieldType, "noerd::noerd-relation-field", func(field any, host *Cx, modelID any) *Obj {
		name := StrAt(field, "name")
		props := O(
			"relationType", fieldType,
			"fieldName", name,
			"label", GetOr(field, "label", ""),
			"value", DataGet(host.Get("detailData"), strings.TrimPrefix(name, "detailData.")),
			"required", GetOr(field, "required", false),
			"readonly", GetOr(field, "readonly", false),
			"helpText", GetOr(field, "helpText", ""),
			"modelId", modelID,
			"owner", host.ID,
			"errorMessages", Or(host.Errors.Get(name), []any{}),
		)
		if number, ok := Lookup(field, "number"); ok {
			props.Set("number", number)
		}
		props.Set("theme", GetOr(field, "theme", "default"))
		return props
	})
}

func relationOf(fieldType string) (Relation, bool) {
	fieldsMu.RLock()
	defer fieldsMu.RUnlock()
	r, ok := relations[fieldType]
	return r, ok
}

// RelationForColumn is the relation type of a foreign key: `customer_id` → `customerRelation`.
func RelationForColumn(column string) (string, Relation, bool) {
	base, ok := strings.CutSuffix(column, "_id")
	if !ok {
		return "", Relation{}, false
	}
	name := Camel(base) + "Relation"
	r, ok := relationOf(name)
	return name, r, ok
}

func listEntity(list string) (string, bool) {
	bare := list
	if at := strings.LastIndex(bare, "::"); at >= 0 {
		bare = bare[at+2:]
	}
	if at := strings.LastIndex(bare, "."); at >= 0 {
		bare = bare[at+1:]
	}
	entity, ok := strings.CutSuffix(bare, "-list")
	if !ok {
		return "", false
	}
	return singular(entity), true
}

// PairedDetail is `crm::accounts-list` → `crm::account-detail`.
func PairedDetail(list string) (string, bool) {
	entity, ok := listEntity(list)
	if !ok {
		return "", false
	}
	prefix := ""
	if at := strings.LastIndex(list, "::"); at >= 0 {
		prefix = list[:at+2]
	}
	return prefix + entity + "-detail", true
}

// SelectEventOf is `crm::accounts-list` → `accountSelected`.
func SelectEventOf(list string) (string, bool) {
	entity, ok := listEntity(list)
	if !ok {
		return "", false
	}
	return Camel(entity) + "Selected", true
}

// PairedList is `crm::account-detail` → `crm::accounts-list`.
func PairedList(component string) string {
	prefix, bare := "", component
	if at := strings.LastIndex(component, "::"); at >= 0 {
		prefix, bare = component[:at+2], component[at+2:]
	}
	if strings.HasSuffix(bare, "-list") {
		return component
	}
	entity := bare
	if e, ok := strings.CutSuffix(bare, "-page"); ok {
		entity = e
	} else if e, ok := strings.CutSuffix(bare, "-detail"); ok {
		entity = e
	}
	return prefix + plural(entity) + "-list"
}

// Camel is `product_group` → `productGroup`.
func Camel(text string) string {
	var b strings.Builder
	upper := false
	for i, ch := range text {
		if ch == '_' || ch == '-' || ch == ' ' {
			upper = i > 0
		} else if upper {
			b.WriteString(strings.ToUpper(string(ch)))
			upper = false
		} else {
			b.WriteRune(ch)
		}
	}
	return b.String()
}

func splitLast(word string) (string, string) {
	if at := strings.LastIndex(word, "-"); at >= 0 {
		return word[:at+1], word[at+1:]
	}
	return "", word
}

func singular(word string) string {
	head, last := splitLast(word)
	switch {
	case strings.HasSuffix(last, "ies"):
		last = strings.TrimSuffix(last, "ies") + "y"
	case strings.HasSuffix(last, "sses") || strings.HasSuffix(last, "ches") || strings.HasSuffix(last, "shes") || strings.HasSuffix(last, "xes"):
		last = last[:len(last)-2]
	case strings.HasSuffix(last, "s") && !strings.HasSuffix(last, "ss"):
		last = last[:len(last)-1]
	}
	return head + last
}

func plural(word string) string {
	head, last := splitLast(word)
	switch {
	case strings.HasSuffix(last, "y") && !strings.HasSuffix(last, "ay") && !strings.HasSuffix(last, "ey") && !strings.HasSuffix(last, "oy"):
		last = last[:len(last)-1] + "ies"
	case strings.HasSuffix(last, "s") || strings.HasSuffix(last, "ch") || strings.HasSuffix(last, "sh") || strings.HasSuffix(last, "x"):
		last += "es"
	default:
		last += "s"
	}
	return head + last
}

// relationField is `noerd::noerd-relation-field`.
type relationField struct{ BaseScreen }

func (relationField) Writable() []string     { return []string{"value", "displayTitle", "errorMessages"} }
func (relationField) Listeners(*Cx) []string { return []string{"noerdRelationSelected"} }

func selectionContext(cx *Cx) string {
	field := cx.String("fieldName")
	if owner, ok := cx.Get("owner").(string); ok && owner != "" {
		return field + "@" + owner
	}
	return field
}

func (relationField) resolveTitle(cx *Cx) error {
	value := cx.Get("value")
	title := ""
	if relation, ok := relationOf(cx.String("relationType")); ok && value != nil && value != "" && relation.Title != nil {
		var err error
		if title, err = relation.Title(cx, value); err != nil {
			return err
		}
	}
	cx.Set("displayTitle", title)
	return nil
}

func (s relationField) Mount(cx *Cx) error {
	relationType, _ := cx.ParamString("relationType")
	relation, ok := relationOf(relationType)
	if !ok {
		return Fail(500, "Relation field type [%s] is not registered.", relationType)
	}
	detail := relation.Detail
	if detail == "" {
		detail, _ = PairedDetail(relation.List)
	}
	event := relation.SelectEvent
	if event == "" {
		event, _ = SelectEventOf(relation.List)
	}
	param := func(key string, def any) any {
		if v, ok := cx.Params.Lookup(key); ok && v != nil {
			return v
		}
		return def
	}
	cx.State = O(
		"relationType", relationType,
		"listComponent", relation.List,
		"detailComponent", nilIfEmpty(detail),
		"detailRoute", nilIfEmpty(relation.DetailRoute),
		"selectEvent", nilIfEmpty(event),
		"fieldName", param("fieldName", ""),
		"label", param("label", ""),
		"value", param("value", nil),
		"required", AsBool(param("required", false)),
		"readonly", AsBool(param("readonly", false)),
		"helpText", param("helpText", ""),
		"modelId", param("modelId", nil),
		"number", param("number", nil),
		"theme", param("theme", "default"),
		"displayTitle", "",
		"owner", param("owner", nil),
		"errorMessages", param("errorMessages", []any{}),
	)
	return s.resolveTitle(cx)
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func syncField(cx *Cx, field string, value, title any) {
	cx.Dispatch("setFieldValue", O("field", field, "value", value, "relationTitle", title, "owner", cx.Get("owner")))
}

func (s relationField) Call(cx *Cx, method string, params []any) error {
	switch method {
	case "noerdRelationSelected":
		first := At(params, 0)
		var value, context any
		switch x := first.(type) {
		case *Obj:
			value = Or(x.Get("value"), x.Get("id"))
			context = x.Get("context")
		case []any:
			value, context = At(x, 0), At(x, 1)
		default:
			value, context = x, At(params, 1)
		}
		ctx, _ := context.(string)
		if cx.Bool("readonly") || ctx != selectionContext(cx) {
			return nil
		}
		cx.Set("value", value)
		if err := s.resolveTitle(cx); err != nil {
			return err
		}
		field := cx.String("fieldName")
		syncField(cx, field, value, cx.Get("displayTitle"))
		if event, ok := cx.Get("selectEvent").(string); ok && event != "" {
			cx.Dispatch(event, []any{value, field})
		}
	case "clear":
		if cx.Bool("readonly") {
			return nil
		}
		cx.Set("value", nil)
		cx.Set("displayTitle", "")
		syncField(cx, cx.String("fieldName"), nil, "")
	case "openDetail":
		value := cx.Get("value")
		if value == nil || value == "" {
			return nil
		}
		OpenModal(cx, cx.Get("detailRoute"), cx.Get("detailComponent"), O("modelId", value))
	default:
		return Fail(404, "Unknown screen action [%s].", method)
	}
	return nil
}

func (relationField) Present(cx *Cx) (any, error) {
	template, ok := ResolveElement("relation-field", cx.String("theme"))
	if !ok {
		template = "themes::default.relation-field"
	}
	return O(
		"template", template,
		"selectionContext", selectionContext(cx),
		"numberedRowField", O("name", cx.Get("fieldName"), "label", cx.Get("label"), "required", cx.Get("required"), "number", cx.Get("number"), "helpText", cx.Get("helpText")),
	), nil
}
