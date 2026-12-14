package engine

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pulumi/pulumi/sdk/v3/go/auto/events"
	"github.com/vincentri/slsv/internal/config"
)

// createdSQL collects the names of RDS instances an update created (not updated or kept).
func createdSQL(ch <-chan events.EngineEvent, done chan<- map[string]bool) {
	created := map[string]bool{}
	for e := range ch {
		if o := e.ResOutputsEvent; o != nil && (o.Metadata.Op == "create" || o.Metadata.Op == "create-replacement") && o.Metadata.Type == "aws:rds/instance:Instance" {
			created[o.Metadata.URN[strings.LastIndex(o.Metadata.URN, "::")+2:]] = true
		}
	}
	done <- created
}

// seed runs each newly created database's seed file once, mirroring
// docker-entrypoint-initdb.d's "runs on a fresh database" semantics.
// ponytail: local stage only (Floci containers); Neon seeds come with SLSV-10.
func seed(app config.App, dir string, created map[string]bool) error {
	for name := range created {
		db := app.Databases[name]
		if db.Seed == "" {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, db.Seed))
		if err != nil {
			return fmt.Errorf("databases.%s.seed: %w", name, err)
		}
		if err := execSQL(db.Type, cmp.Or(db.Name, name), string(body)); err != nil {
			return fmt.Errorf("databases.%s.seed: %w", name, err)
		}
	}
	return nil
}

// migrate applies each SQL database's pending migrations: the .sql files in its migrations
// folder, in name order, each recorded in slsv_migrations once applied. drizzle-kit's
// "--> statement-breakpoint" separators are dropped (MySQL doesn't read them as comments).
// ponytail: local stage only, like seed; Neon comes with SLSV-10. A MySQL migration that fails
// halfway stays half-applied (MySQL DDL can't roll back): fix it by hand, then redeploy.
func migrate(app config.App, dir string, w io.Writer) error {
	for _, name := range sortedKeys(app.Databases) {
		db := app.Databases[name]
		if db.Migrations == "" {
			continue
		}
		dbName := cmp.Or(db.Name, name)
		files, err := filepath.Glob(filepath.Join(dir, db.Migrations, "*.sql"))
		if err != nil {
			return err
		}
		slices.Sort(files)
		const table = "CREATE TABLE IF NOT EXISTS slsv_migrations (name varchar(255) PRIMARY KEY, applied_at timestamp DEFAULT CURRENT_TIMESTAMP);"
		if err := execSQL(db.Type, dbName, table); err != nil {
			return fmt.Errorf("databases.%s.migrations: %w", name, err)
		}
		out, err := querySQL(db.Type, dbName, "SELECT name FROM slsv_migrations;")
		if err != nil {
			return fmt.Errorf("databases.%s.migrations: %w", name, err)
		}
		applied := strings.Fields(out)
		for _, f := range files {
			base := filepath.Base(f)
			if slices.Contains(applied, base) {
				continue
			}
			body, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			script := strings.ReplaceAll(string(body), "--> statement-breakpoint", "")
			record := fmt.Sprintf("\nINSERT INTO slsv_migrations (name) VALUES ('%s');\n", strings.ReplaceAll(base, "'", "''"))
			if db.Type == "postgres" {
				script = "BEGIN;\n" + script + record + "COMMIT;\n"
			} else {
				script += record
			}
			if err := execSQL(db.Type, dbName, script); err != nil {
				return fmt.Errorf("databases.%s.migrations: %s: %w", name, base, err)
			}
			fmt.Fprintf(w, "migrated %s: %s\n", name, base)
		}
	}
	return nil
}
