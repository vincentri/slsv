package dev

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
)

// tail prints new events from every log group starting with prefix (one per function), as
// `[function] message`, until ctx ends. Groups created later are picked up too. A non-empty
// only keeps just that function's group.
func tail(ctx context.Context, logs *cloudwatchlogs.Client, prefix, only string, w io.Writer) {
	// Lines can arrive late (overlapping or long invocations flush after newer ones), so each
	// poll re-reads a trailing window and dedupes by event id.
	const window = 10 * time.Second
	start := time.Now().UnixMilli()
	seen := map[string]int64{} // event id -> timestamp, pruned once older than the window
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
		from := max(start, time.Now().Add(-window).UnixMilli())
		groups, err := logs.DescribeLogGroups(ctx, &cloudwatchlogs.DescribeLogGroupsInput{LogGroupNamePrefix: aws.String(prefix)})
		if err != nil {
			continue
		}
		for _, g := range groups.LogGroups {
			name := aws.ToString(g.LogGroupName)
			if only != "" && name != prefix+only {
				continue
			}
			pages := cloudwatchlogs.NewFilterLogEventsPaginator(logs, &cloudwatchlogs.FilterLogEventsInput{LogGroupName: g.LogGroupName, StartTime: aws.Int64(from)})
			for pages.HasMorePages() {
				page, err := pages.NextPage(ctx)
				if err != nil {
					break
				}
				for _, e := range page.Events {
					id := aws.ToString(e.EventId)
					if _, dup := seen[id]; dup {
						continue
					}
					seen[id] = aws.ToInt64(e.Timestamp)
					if msg := message(aws.ToString(e.Message)); msg != "" {
						fmt.Fprintf(w, "[%s] %s\n", strings.TrimPrefix(name, prefix), msg)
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
