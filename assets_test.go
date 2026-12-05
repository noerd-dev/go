package noerd

import (
	"io/fs"
	"testing"
)

func TestBootLoadsTheEmbeddedFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	Boot()

	if ListConfig("setup::tenants-list") == nil {
		t.Error("the list config setup::tenants-list is missing")
	}
	if ListConfig("tenants-list") == nil {
		t.Error("tenants-list is not found without its app")
	}

	keys := map[string]bool{}
	for _, collection := range SetupCollections() {
		keys[collection.Get("key").(string)] = true
	}
	if !keys["countries"] {
		t.Errorf("the setup collection countries is missing: %v", keys)
	}

	if got := TranslateIn("de", "A language with this code already exists."); got != "Eine Sprache mit diesem Code existiert bereits." {
		t.Errorf("German translation = %q", got)
	}

	if _, err := fs.Stat(Public(), "fonts/fonts.css"); err != nil {
		t.Errorf("public fonts: %v", err)
	}
}

func TestThemesComeFromTheManifest(t *testing.T) {
	compact := GetTheme("compact")
	if compact.Name != "compact" {
		t.Fatalf("theme compact = %q, want compact", compact.Name)
	}
	if compact.SpacerClass != "h-7" {
		t.Errorf("compact spacer = %q, want h-7", compact.SpacerClass)
	}
	if element, ok := ResolveElement("input", "compact"); !ok || element != "themes::compact.input" {
		t.Errorf("ResolveElement(input, compact) = %q, %v", element, ok)
	}
	if GetTheme("no-such-theme").Name != fallbackTheme {
		t.Error("an unknown theme does not fall back to default")
	}
}
