package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/joho/godotenv"
	"github.com/vincentri/slsv/internal/config"
)

// secretValues reads each declared secret from, highest precedence first: the process
// environment (how CI passes secrets), .env.local (local stage only, never sent to the cloud),
// .env.<stage>, .env. Every secret must have a value.
func secretValues(app config.App, dir, stage string) (map[string]string, error) {
	files := []string{".env." + stage, ".env"}
	if stage == "local" {
		files = []string{".env.local", ".env"}
	}
	merged := map[string]string{}
	for _, f := range files {
		vals, err := godotenv.Read(filepath.Join(dir, f))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		for k, v := range vals {
			if _, set := merged[k]; !set {
				merged[k] = v
			}
		}
	}
	out := map[string]string{}
	var missing []string
	for _, s := range app.Secrets {
		v, ok := os.LookupEnv(s)
		if !ok {
			v, ok = merged[s]
		}
		if !ok {
			missing = append(missing, s)
			continue
		}
		out[s] = v
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("no value for secrets %s: set them in the environment or %s", strings.Join(missing, ", "), strings.Join(files, " or "))
	}
	return out, nil
}
