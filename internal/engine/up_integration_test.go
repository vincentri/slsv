//go:build integration

package engine

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vincentri/slsv/internal/config"
)

// Needs Floci on :4566 and the pulumi CLI. Run: go test -tags integration ./internal/engine/
func TestUpDeploysAnHTTPFunctionToFloci(t *testing.T) {
	if _, err := http.Get(FlociURL); err != nil {
		t.Skip("Floci not running on :4566")
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	os.WriteFile(filepath.Join(dir, "src/api.ts"), []byte(`export const handler = async () => ({ statusCode: 200, body: "ok from " + process.env.SLSV_STAGE });`), 0o644)
	yml := `
app: itest
provider: aws
functions:
  api: { handler: src/api.handler, runtime: node22, http: [{ method: GET, path: /health }] }
`
	app, problems := config.ParseStage([]byte(yml), "local")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	ctx := context.Background()
	t.Cleanup(func() { Destroy(ctx, app, dir, "local", true, io.Discard) })

	out, err := Up(ctx, app, dir, "local", os.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	var body string
	for range 30 { // first invoke pulls the runtime image
		resp, err := http.Get(out.APIURL + "/health")
		if err == nil && resp.StatusCode == 200 {
			b, _ := io.ReadAll(resp.Body)
			body = string(b)
			break
		}
		time.Sleep(2 * time.Second)
	}
	if body != "ok from local" {
		t.Fatalf("GET %s/health: %q", out.APIURL, body)
	}
}
