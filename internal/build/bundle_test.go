package build

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runInNode extracts handler.js from the zip and invokes exportName with event, printing the JSON result.
func runInNode(t *testing.T, zipped []byte, exportName, event string) string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	zr, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "handler.js" {
		t.Fatalf("zip must hold only handler.js, got %v", zr.File)
	}
	f, _ := zr.File[0].Open()
	js, _ := io.ReadAll(f)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "handler.js"), js, 0o644)
	script := `require("./handler.js").` + exportName + `(` + event + `, {}).then(r => console.log(JSON.stringify(r)), e => { console.log("THREW " + e.message); })`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	return dir
}

func TestHTTPHandlerIsBundledAndRuns(t *testing.T) {
	dir := write(t, map[string]string{
		"src/api.ts": `import { greet } from "./lib";
export const handler = async (e: { name: string }) => ({ statusCode: 200, body: greet(e.name) });`,
		"src/lib.ts": `export const greet = (n: string): string => "hi " + n;`,
	})
	b, err := Bundle(dir, "src/api.handler", true)
	if err != nil {
		t.Fatal(err)
	}
	if b.Handler != "handler.handler" {
		t.Fatalf("handler ref %q", b.Handler)
	}
	if got := runInNode(t, b.Zip, "handler", `{"name":"ann"}`); got != `{"statusCode":200,"body":"hi ann"}` {
		t.Fatalf("got %s", got)
	}
}

func TestHTTPHandlerThatCrashesOnLoadReturns500(t *testing.T) {
	dir := write(t, map[string]string{
		"src/api.ts": `declare const gettt: any; gettt(); export const handler = async () => ({ statusCode: 200 });`,
	})
	b, err := Bundle(dir, "src/api.handler", true)
	if err != nil {
		t.Fatal(err)
	}
	got := runInNode(t, b.Zip, "handler", `{"requestContext":{"http":{"method":"GET"}}}`)
	if !strings.Contains(got, `"statusCode":500`) || !strings.Contains(got, "gettt") {
		t.Fatalf("got %s", got)
	}
}

func TestNonHTTPHandlerLetsThrowsPropagate(t *testing.T) {
	dir := write(t, map[string]string{
		"src/job.ts": `export const handler = async () => { throw new Error("retry me"); };`,
	})
	b, err := Bundle(dir, "src/job.handler", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := runInNode(t, b.Zip, "handler", `{}`); got != "THREW retry me" {
		t.Fatalf("got %s", got)
	}
}

func TestHTTPFunctionStillThrowsForNonHTTPTriggers(t *testing.T) {
	dir := write(t, map[string]string{
		"src/api.ts": `export const handler = async () => { throw new Error("retry me"); };`,
	})
	b, err := Bundle(dir, "src/api.handler", true)
	if err != nil {
		t.Fatal(err)
	}
	if got := runInNode(t, b.Zip, "handler", `{"Records":[{"body":"{}"}]}`); got != "THREW retry me" {
		t.Fatalf("a queue message must fail the invocation so SQS retries it, got %s", got)
	}
}
