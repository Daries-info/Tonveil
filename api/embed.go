// Package spec ships the API description as part of the program.
package spec

import (
	_ "embed"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

//go:generate go tool oapi-codegen -config oapi-codegen.yaml openapi.yaml

// OpenAPI is the English API description, the source of truth.
//
//go:embed openapi.yaml
var OpenAPI []byte

//go:embed openapi.de.yaml
var german []byte

type translation struct {
	En string `yaml:"en"`
	De string `yaml:"de"`
}

// Localized returns the API description in the given language. Missing lists
// the English texts that have no translation.
func Localized(lang i18n.Lang) (doc []byte, missing []string, err error) {
	if lang != i18n.DE {
		return OpenAPI, nil, nil
	}
	var pairs []translation
	if err := yaml.Unmarshal(german, &pairs); err != nil {
		return nil, nil, fmt.Errorf("openapi.de.yaml: %w", err)
	}
	table := make(map[string]string, len(pairs))
	for _, p := range pairs {
		table[strings.TrimSpace(p.En)] = strings.TrimSpace(p.De)
	}
	var root yaml.Node
	if err := yaml.Unmarshal(OpenAPI, &root); err != nil {
		return nil, nil, fmt.Errorf("openapi.yaml: %w", err)
	}
	translate(&root, table, &missing)
	doc, err = yaml.Marshal(&root)
	return doc, missing, err
}

// translate replaces every summary and description text in the tree.
func translate(n *yaml.Node, table map[string]string, missing *[]string) {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i].Value, n.Content[i+1]
			if (key == "summary" || key == "description") && value.Kind == yaml.ScalarNode {
				en := strings.TrimSpace(value.Value)
				if de, ok := table[en]; ok {
					value.SetString(de)
				} else {
					*missing = append(*missing, en)
				}
				continue
			}
			translate(value, table, missing)
		}
		return
	}
	for _, child := range n.Content {
		translate(child, table, missing)
	}
}
