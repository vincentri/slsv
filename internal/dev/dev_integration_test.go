//go:build integration

package dev

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vincentri/slsv/internal/config"
	"github.com/vincentri/slsv/internal/engine"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func wait(t *testing.T, what string, f func() bool) {
	t.Helper()
	for range 90 {
		if f() {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func get(url string) string {
	resp, err := http.Get(url)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

const yml = `
app: itdev
provider: aws
sites:
  web: { path: web, build: "true", output: dist, dev: "echo dev-server-on $VITE_SLSV_API_URL; sleep 600" }
functions:
  api:
    handler: src/api.handler
    runtime: node22
    http:
      - method: GET
        path: /hello
`

func handler(body string) string {
	return `export const handler = async () => { console.log("served-` + body + `"); return { statusCode: 200, body: "` + body + `" }; };`
}

func TestDevLoopOnFloci(t *testing.T) {
	if _, err := http.Get(engine.FlociURL); err != nil {
		t.Skip("Floci not running on :4566")
	}
	dir := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("slsv.yml", yml)
	write("src/api.ts", handler("v1"))
	write("web/index.html", "<h1>hi</h1>")
	load := func() (config.App, bool) {
		data, _ := os.ReadFile(filepath.Join(dir, "slsv.yml"))
		app, problems := config.ParseStage(data, "local")
		return app, len(problems) == 0
	}

	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuf{}
	done := make(chan error, 1)
	go func() { done <- Run(ctx, dir, load, out) }()
	t.Cleanup(func() {
		cancel()
		<-done
		app, _ := load()
		engine.Destroy(context.Background(), app, dir, "local", true, io.Discard)
	})

	var api string
	wait(t, "first deploy", func() bool {
		m := regexp.MustCompile(`API -> (\S+)`).FindStringSubmatch(out.String())
		if m != nil {
			api = m[1]
		}
		return api != ""
	})
	wait(t, "v1", func() bool { return get(api+"/hello") == "v1" })
	wait(t, "site dev server with the API URL", func() bool { return strings.Contains(out.String(), "[web] dev-server-on "+api) })
	wait(t, "logs streamed", func() bool { return strings.Contains(out.String(), "served-v1") })

	write("src/api.ts", handler("v2"))
	wait(t, "hot swap to v2", func() bool { return get(api+"/hello") == "v2" })

	write("slsv.yml", yml+"      - method: GET\n        path: /bye\n")
	wait(t, "new route after slsv.yml edit", func() bool { return get(api+"/bye") == "v2" })
}
