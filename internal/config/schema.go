package config

import (
	"encoding/json"

	"github.com/invopop/jsonschema"
)

// JSONSchema returns the JSON Schema for slsv.yml, generated from App, for editors and agents.
// It describes shape only; Parse stays the authority on cross-field rules (references,
// provider capabilities, value ranges).
func JSONSchema() []byte {
	r := jsonschema.Reflector{FieldNameTag: "yaml", AllowAdditionalProperties: false, RequiredFromJSONSchemaTags: true}
	s := r.Reflect(&App{})
	s.Title = "slsv.yml"
	// `stages` is removed before decoding (see applyStage), so App has no field for it.
	// Each overlay is a partial App.
	if app, ok := s.Definitions["App"]; ok {
		app.Properties.Set("stages", &jsonschema.Schema{
			Type:                 "object",
			AdditionalProperties: &jsonschema.Schema{Ref: "#/$defs/App"},
		})
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		panic(err) // the schema is built from static types; this can't fail at runtime
	}
	return b
}

// JSONSchema lets a DLQ be `true`/`false` or a custom name.
func (DLQ) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{OneOf: []*jsonschema.Schema{{Type: "boolean"}, {Type: "string"}}}
}
