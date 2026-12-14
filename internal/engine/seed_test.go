package engine

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vincentri/slsv/internal/config"
)

// fakeSQL is a database that remembers what was applied, like slsv_migrations does.
type fakeSQL struct {
	applied []string
	scripts []string
}

func (f *fakeSQL) exec(script string) error {
	f.scripts = append(f.scripts, script)
	if i := strings.Index(script, "INSERT INTO slsv_migrations (name) VALUES ('"); i >= 0 {
		rest := script[i+len("INSERT INTO slsv_migrations (name) VALUES ('"):]
		f.applied = append(f.applied, rest[:strings.Index(rest, "'")])
	}
	return nil
}

func (f *fakeSQL) query(string) (string, error) { return strings.Join(f.applied, "\n"), nil }

func TestMigrationsThenSeedEachOnce(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "drizzle"), 0o755)
	os.WriteFile(filepath.Join(dir, "drizzle/0001_b.sql"), []byte("B;\n--> statement-breakpoint\nB2;"), 0o644)
	os.WriteFile(filepath.Join(dir, "drizzle/0000_a.sql"), []byte("A;"), 0o644)
	os.WriteFile(filepath.Join(dir, "seed.sql"), []byte("SEED;"), 0o644)
	app := config.App{Databases: map[string]config.Database{
		"main":  {Type: "postgres", Migrations: "./drizzle", Seed: "./seed.sql"},
		"other": {Type: "dynamodb"},
	}}
	db := &fakeSQL{}
	runner := func(name string) sqlRunner { return db }
	if err := migrate(app, dir, runner, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(db.applied, ","); got != "0000_a.sql,0001_b.sql,seed:seed.sql" {
		t.Errorf("applied %s", got)
	}
	all := strings.Join(db.scripts, "\n")
	if strings.Contains(all, "statement-breakpoint") || !strings.Contains(all, "BEGIN;") {
		t.Errorf("scripts:\n%s", all)
	}
	// The next deploy applies nothing again.
	before := len(db.scripts)
	if err := migrate(app, dir, runner, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(db.scripts) != before+1 { // only the CREATE TABLE IF NOT EXISTS
		t.Errorf("re-ran: %v", db.scripts[before:])
	}
}
