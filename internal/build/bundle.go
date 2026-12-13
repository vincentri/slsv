// Package build bundles handlers into deployable Lambda zips.
package build

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// Artifact is one function's deployable zip.
type Artifact struct {
	Zip     []byte // a single handler.js
	Handler string // Lambda handler reference, e.g. handler.handler
}

// Bundle compiles the handler `<file>.<export>` in dir into one CommonJS file with every
// dependency inlined (including @slsv/sdk and @aws-sdk/*: the Lambda base image doesn't ship
// them all). HTTP handlers are wrapped so a crash at module load or an uncaught throw returns
// a 500 with the error instead of failing init, which Floci surfaces as a silent hang. Other
// handlers must let throws propagate: that's how queue retries and DLQs work.
// ponytail: @slsv/sdk must be installed in the app; the TS CLI fell back to its own copy.
func Bundle(dir, handler string, http bool) (Artifact, error) {
	dir, err := filepath.Abs(dir) // esbuild requires an absolute working dir
	if err != nil {
		return Artifact{}, err
	}
	dot := strings.LastIndex(handler, ".")
	file, export := handler[:dot], handler[dot+1:]
	entry, err := filepath.Abs(filepath.Join(dir, file+".ts"))
	if err != nil {
		return Artifact{}, err
	}
	opts := api.BuildOptions{
		Bundle:            true,
		Platform:          api.PlatformNode,
		Target:            api.ES2023, // node22+
		Format:            api.FormatCommonJS,
		Write:             false,
		MinifyWhitespace:  true,
		MinifySyntax:      true,
		MinifyIdentifiers: true,
		KeepNames:         true,
		AbsWorkingDir:     dir,
		LogLevel:          api.LogLevelSilent,
	}
	if http {
		opts.Stdin = &api.StdinOptions{Contents: httpWrapper(entry, export), ResolveDir: dir, Sourcefile: "handler-wrapper.js", Loader: api.LoaderJS}
	} else {
		opts.EntryPoints = []string{entry}
	}
	res := api.Build(opts)
	if len(res.Errors) > 0 {
		msgs := api.FormatMessages(res.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage})
		return Artifact{}, errors.New(strings.Join(msgs, ""))
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("handler.js")
	if err != nil {
		return Artifact{}, err
	}
	w.Write(res.OutputFiles[0].Contents)
	if err := zw.Close(); err != nil {
		return Artifact{}, err
	}
	return Artifact{Zip: buf.Bytes(), Handler: "handler." + export}, nil
}

func httpWrapper(entry, export string) string {
	e, _ := json.Marshal(entry)
	x, _ := json.Marshal(export)
	return fmt.Sprintf(`
let __mod, __err;
function __load() {
  if (__mod || __err) return;
  try { __mod = require(%[1]s); } catch (e) { __err = e; }
}
function __fail(err) {
  console.error(err);
  const detail = err instanceof Error ? err.message : String(err);
  return { statusCode: 500, headers: { "content-type": "application/json" },
    body: JSON.stringify({ error: "Internal Server Error", detail }) };
}
exports[%[2]s] = async (event, context) => {
  // Only API Gateway calls get a 500; other triggers (queue, schedule, ...) must throw so
  // Lambda retries and dead-letters them.
  const http = !!(event && event.requestContext && event.requestContext.http);
  __load();
  if (__err) { if (http) return __fail(__err); throw __err; }
  if (!http) return __mod[%[2]s](event, context);
  try { return await __mod[%[2]s](event, context); } catch (e) { return __fail(e); }
};
`, e, x)
}
