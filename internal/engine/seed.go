package engine

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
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
