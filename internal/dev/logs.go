package dev

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
)

// tail prints new events from the log groups of functions (`<prefix><function>`) as
// `[function] message`, until ctx ends. Groups that don't exist yet are skipped until they
// do. A failing poll (expired credentials, AccessDenied) is reported once per new error.
func tail(ctx context.Context, logs *cloudwatchlogs.Client, prefix string, functions []string, w io.Writer) {
	// Lines can arrive late (overlapping or long invocations flush after newer ones), so each
	// poll re-reads a trailing window and dedupes by event id.
	const window = 10 * time.Second
	start := time.Now().UnixMilli()
	seen := map[string]int64{} // event id -> timestamp, pruned once older than the window
	lastErr := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
		from := max(start, time.Now().Add(-window).UnixMilli())
		for _, fn := range functions {
			pages := cloudwatchlogs.NewFilterLogEventsPaginator(logs, &cloudwatchlogs.FilterLogEventsInput{
				LogGroupName: aws.String(prefix + fn), StartTime: aws.Int64(from)})
			for pages.HasMorePages() {
				page, err := pages.NextPage(ctx)
				if _, missing := errors.AsType[*types.ResourceNotFoundException](err); missing {
					break // not invoked yet
				}
				if err != nil {
					if msg := err.Error(); msg != lastErr && ctx.Err() == nil {
						lastErr = msg
						fmt.Fprintln(w, "logs:", msg)
					}
					break
				}
				lastErr = ""
				for _, e := range page.Events {
					id := aws.ToString(e.EventId)
					if _, dup := seen[id]; dup {
						continue
					}
					seen[id] = aws.ToInt64(e.Timestamp)
					if msg := message(aws.ToString(e.Message)); msg != "" {
						fmt.Fprintf(w, "[%s] %s\n", fn, msg)
					}
				}
			}
		}
		for id, ts := range seen {
			if ts < from {
				delete(seen, id)
			}
		}
	}
}

// message strips Lambda's per-line prefix (time, request id, level) and drops the
// START/END/REPORT bookkeeping lines.
func message(raw string) string {
	raw = strings.TrimSpace(raw)
	for _, p := range []string{"START RequestId", "END RequestId", "REPORT RequestId", "INIT_START"} {
		if strings.HasPrefix(raw, p) {
			return ""
		}
	}
	if parts := strings.SplitN(raw, "\t", 4); len(parts) == 4 {
		return parts[2] + " " + parts[3]
	}
	return raw
}
