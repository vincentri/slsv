package config

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

func compiled(t *testing.T) *jsonschema.Schema {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(JSONSchema()))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("slsv.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("slsv.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// asJSON converts YAML to the generic JSON value the validator expects.
func asJSON(t *testing.T, y []byte) any {
	t.Helper()
	var v any
	if err := yaml.Unmarshal(y, &v); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(v)
	out, _ := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	return out
}

func TestExamplesMatchTheJSONSchema(t *testing.T) {
	s := compiled(t)
	for _, f := range []string{"../../packages/cli/templates/slsv.example.yml", "../../packages/cli/templates/demo/slsv.yml"} {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Validate(asJSON(t, data)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	staged := []byte("app: a\nprovider: aws\nqueues: { q: { dlq: q-dead } }\nstages: { prod: { aws: { profile: p } } }\n")
	if err := s.Validate(asJSON(t, staged)); err != nil {
		t.Errorf("stages and string dlq must be allowed: %v", err)
	}
}

func TestJSONSchemaRejectsTypos(t *testing.T) {
	if err := compiled(t).Validate(asJSON(t, []byte("app: a\nprovider: aws\nfucntions: {}\n"))); err == nil {
		t.Fatal("expected the typo to be rejected")
	}
}
