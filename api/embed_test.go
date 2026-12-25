package spec

import (
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

func TestEveryTextIsTranslated(t *testing.T) {
	_, missing, err := Localized(i18n.DE)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range missing {
		t.Errorf("no German translation for: %q", text)
	}
}

func TestBothDocumentsAreValid(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.EN, i18n.DE} {
		data, _, err := Localized(lang)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := openapi3.NewLoader().LoadFromData(data)
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		if err := doc.Validate(t.Context()); err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
	}
}

func TestGermanReplacesTexts(t *testing.T) {
	data, _, err := Localized(i18n.DE)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "Sign of life without authentication") {
		t.Error("the German document still contains English summaries")
	}
}
