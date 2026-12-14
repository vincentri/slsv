package engine

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/vincentri/slsv/internal/config"
)

// sqlRunner runs SQL against one database: scripts may hold many statements; query returns
// the rows' first column, one per line.
type sqlRunner interface {
	exec(script string) error
	query(q string) (string, error)
}

// migrate brings each SQL database up to date after a deploy: the .sql files in its
// migrations folder in name order, then its seed file, each applied once and recorded in
// slsv_migrations. A failed step is retried on the next deploy. drizzle-kit's
// "--> statement-breakpoint" separators are dropped (MySQL doesn't read them as comments).
// runner returns nil for databases slsv can't reach (e.g. bring-your-own).
// ponytail: a MySQL migration that fails halfway stays half-applied (MySQL DDL can't roll
// back): fix it by hand, then redeploy.
func migrate(app config.App, dir string, runner func(name string) sqlRunner, w io.Writer) error {
	for _, name := range sortedKeys(app.Databases) {
		db := app.Databases[name]
		if db.Migrations == "" && db.Seed == "" {
			continue
		}
		r := runner(name)
		if r == nil {
			continue
		}
		type step struct{ name, file string } // name is recorded in slsv_migrations
		var steps []step
		if db.Migrations != "" {
			files, err := filepath.Glob(filepath.Join(dir, db.Migrations, "*.sql"))
			if err != nil {
				return err
			}
			slices.Sort(files)
			for _, f := range files {
				steps = append(steps, step{filepath.Base(f), f})
			}
		}
		if db.Seed != "" {
			steps = append(steps, step{"seed:" + filepath.Base(db.Seed), filepath.Join(dir, db.Seed)})
		}
		fail := func(err error) error { return fmt.Errorf("databases.%s: %w", name, err) }
		if err := r.exec("CREATE TABLE IF NOT EXISTS slsv_migrations (name varchar(255) PRIMARY KEY, applied_at timestamp DEFAULT CURRENT_TIMESTAMP);"); err != nil {
			return fail(err)
		}
		out, err := r.query("SELECT name FROM slsv_migrations;")
		if err != nil {
			return fail(err)
		}
		applied := strings.Fields(out)
		for _, s := range steps {
			if slices.Contains(applied, s.name) {
				continue
			}
			body, err := os.ReadFile(s.file)
			if err != nil {
				return fail(err)
			}
			script := strings.ReplaceAll(string(body), "--> statement-breakpoint", "")
			record := fmt.Sprintf("\nINSERT INTO slsv_migrations (name) VALUES ('%s');\n", strings.ReplaceAll(s.name, "'", "''"))
			if db.Type == "postgres" {
				script = "BEGIN;\n" + script + record + "COMMIT;\n"
			} else {
				script += record
			}
			if err := r.exec(script); err != nil {
				return fail(fmt.Errorf("%s: %w", s.name, err))
			}
			fmt.Fprintf(w, "applied %s to %s\n", s.name, name)
		}
	}
	return nil
}

// flociSQL runs SQL in a local database's Floci container.
type flociSQL struct{ engine, db string }

func (f flociSQL) exec(script string) error       { return execSQL(f.engine, f.db, script) }
func (f flociSQL) query(q string) (string, error) { return querySQL(f.engine, f.db, q) }

// postgresURL runs SQL over a Postgres connection string (Neon).
type postgresURL struct {
	ctx context.Context
	url string
}

func (u postgresURL) exec(script string) error {
	_, err := u.run(script)
	return err
}

func (u postgresURL) query(q string) (string, error) { return u.run(q) }

func (u postgresURL) run(sql string) (string, error) {
	ctx, cancel := context.WithTimeout(u.ctx, 10*time.Minute) // a hung connection can't stall a deploy
	defer cancel()
	conn, err := pgx.Connect(ctx, u.url)
	if err != nil {
		return "", err
	}
	defer conn.Close(ctx)
	results, err := conn.PgConn().Exec(ctx, sql).ReadAll() // simple protocol: many statements
	if err != nil {
		return "", err
	}
	var rows []string
	for _, r := range results {
		for _, row := range r.Rows {
			if len(row) > 0 {
				rows = append(rows, string(row[0]))
			}
		}
	}
	return strings.Join(rows, "\n"), nil
}

// sqlRunners finds each database's runner: its Floci container locally, its Neon URL (a
// stack output) on cloud stages.
func sqlRunners(ctx context.Context, app config.App, stage string, outputs map[string]any) func(string) sqlRunner {
	return func(name string) sqlRunner {
		db := app.Databases[name]
		if db.Type != "postgres" && db.Type != "mysql" {
			return nil
		}
		if stage == "local" {
			return flociSQL{db.Type, cmp.Or(db.Name, name)}
		}
		if u, _ := outputs["database:"+name].(string); u != "" {
			return postgresURL{ctx, u}
		}
		return nil
	}
}
