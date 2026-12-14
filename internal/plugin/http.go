package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// api is a JSON HTTP API; auth is its Authorization header.
type api struct {
	base, auth string
}

// do sends body (JSON) and decodes the response into out. It retries 423 Locked (Neon: another
// operation is running) and 503, which both APIs document as safe to retry. A 404 returns
// errNotFound.
func (a api) do(ctx context.Context, method, path string, body, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	delay := time.Second
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, a.base+path, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", a.auth)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "slsv")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		switch {
		case (resp.StatusCode == 423 || resp.StatusCode == 503) && attempt < 8:
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
			delay *= 2
			continue
		case resp.StatusCode == 404:
			return errNotFound
		case resp.StatusCode >= 300:
			return fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, bytes.TrimSpace(data))
		}
		if out == nil || len(data) == 0 {
			return nil
		}
		return json.Unmarshal(data, out)
	}
}

var errNotFound = fmt.Errorf("not found")
