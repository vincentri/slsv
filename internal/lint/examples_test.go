package lint

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vincentri/slsv/internal/config"
)

// The shipped examples are documentation: they must stay valid as the schema changes.

const templates = "../../packages/cli/templates"

func TestDemoAppIsValid(t *testing.T) {
	dir := filepath.Join(templates, "demo")
	data, err := os.ReadFile(filepath.Join(dir, "slsv.yml"))
	if err != nil {
		t.Fatal(err)
	}
	app, problems := config.Parse(data)
	if len(problems) != 0 {
		t.Fatalf("demo slsv.yml: %+v", problems)
	}
	for _, stage := range []string{"local", "prod"} {
		if problems := Check(app, dir, stage); len(problems) != 0 {
			t.Fatalf("demo on stage %s: %+v", stage, problems)
		}
	}
}

func TestReferenceExampleIsValid(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(templates, "slsv.example.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, problems := config.Parse(data); len(problems) != 0 {
		t.Fatalf("slsv.example.yml: %+v", problems)
	}
}

func TestReferenceExampleStagesAreValid(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(templates, "slsv.example.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"local", "prod"} {
		if _, problems := config.ParseStage(data, stage); len(problems) != 0 {
			t.Fatalf("slsv.example.yml on stage %s: %+v", stage, problems)
		}
	}
}
