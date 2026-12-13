package config

import (
	"reflect"

	"gopkg.in/yaml.v3"
)

// applyStage removes the top-level `stages:` block from doc and, when stage names one of
// its entries, deep-merges that overlay over the base: mappings merge key by key, scalars
// and lists replace, and `null` removes the base key.
// It returns unknown-field problems for the base and every overlay (not just the applied
// one), each at the path where it is written.
func applyStage(doc *yaml.Node, stage string) []Problem {
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	root := doc.Content[0]
	stages := take(root, "stages")
	problems := unknownFields(doc, reflect.TypeOf(App{}), "")
	if stages == nil {
		return problems
	}
	for i := 0; i+1 < len(stages.Content); i += 2 {
		problems = append(problems, unknownFields(stages.Content[i+1], reflect.TypeOf(App{}), "stages."+stages.Content[i].Value)...)
	}
	if overlay := get(stages, stage); stage != "" && overlay != nil && overlay.Kind == yaml.MappingNode {
		merge(root, overlay)
	}
	return problems
}

func merge(base, overlay *yaml.Node) {
	for i := 0; i+1 < len(overlay.Content); i += 2 {
		key, val := overlay.Content[i], overlay.Content[i+1]
		switch existing := get(base, key.Value); {
		case val.Tag == "!!null":
			take(base, key.Value)
		case existing != nil && existing.Kind == yaml.MappingNode && val.Kind == yaml.MappingNode:
			merge(existing, val)
		case existing != nil:
			*existing = *val
		default:
			base.Content = append(base.Content, key, val)
		}
	}
}

func get(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// take removes key from mapping m and returns its value.
func take(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			v := m.Content[i+1]
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return v
		}
	}
	return nil
}
