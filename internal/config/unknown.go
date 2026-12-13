package config

import (
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// unknownFields walks the YAML tree alongside the Go type and reports every
// mapping key the type does not declare. yaml.v3's KnownFields only reports the
// first one and by line number; agents need every one, addressed by path.
func unknownFields(node *yaml.Node, t reflect.Type, path string) []Problem {
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		return unknownFields(node.Content[0], t, path)
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if node.Kind == yaml.SequenceNode && t.Kind() == reflect.Slice {
		var problems []Problem
		for i, item := range node.Content {
			problems = append(problems, unknownFields(item, t.Elem(), fmt.Sprintf("%s[%d]", path, i))...)
		}
		return problems
	}
	if node.Kind != yaml.MappingNode {
		return nil
	}
	var problems []Problem
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, val := node.Content[i].Value, node.Content[i+1]
		child := join(path, key)
		switch t.Kind() {
		case reflect.Map:
			problems = append(problems, unknownFields(val, t.Elem(), child)...)
		case reflect.Struct:
			ft, ok := fieldByTag(t, key)
			if !ok {
				problems = append(problems, Problem{Path: child, Message: "unknown field " + key})
				continue
			}
			problems = append(problems, unknownFields(val, ft, child)...)
		}
	}
	return problems
}

func fieldByTag(t reflect.Type, key string) (reflect.Type, bool) {
	for i := range t.NumField() {
		f := t.Field(i)
		if strings.Split(f.Tag.Get("yaml"), ",")[0] == key {
			return f.Type, true
		}
	}
	return nil, false
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// keyLines maps the line of every mapping value to its path in the document.
func keyLines(node *yaml.Node, path string) map[int]string {
	lines := map[int]string{}
	var walk func(n *yaml.Node, path string)
	walk = func(n *yaml.Node, path string) {
		switch n.Kind {
		case yaml.DocumentNode:
			for _, c := range n.Content {
				walk(c, path)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				child := join(path, n.Content[i].Value)
				lines[n.Content[i+1].Line] = child
				walk(n.Content[i+1], child)
			}
		case yaml.SequenceNode:
			for i, c := range n.Content {
				walk(c, fmt.Sprintf("%s[%d]", path, i))
			}
		}
	}
	walk(node, path)
	return lines
}
