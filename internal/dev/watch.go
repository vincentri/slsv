package dev

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/fsnotify/fsnotify"
)

// watch reports changed paths under dir in batches, once edits pause for 200ms (editors
// and formatters write several times per save). skip prunes directories from the watch.
func watch(ctx context.Context, dir string, skip func(string) bool, w io.Writer) (<-chan []string, error) {
	wt, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	add := func(root string) {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			if p != dir && skip(p) {
				return filepath.SkipDir
			}
			if err := wt.Add(p); err != nil {
				fmt.Fprintln(w, "watch:", err)
			}
			return nil
		})
	}
	add(dir)
	out := make(chan []string)
	go func() {
		defer wt.Close()
		var batch []string
		quiet := time.NewTimer(time.Hour)
		quiet.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case e := <-wt.Events:
				if e.Op == fsnotify.Chmod {
					continue
				}
				if e.Has(fsnotify.Create) {
					if fi, err := os.Stat(e.Name); err == nil && fi.IsDir() && !skip(e.Name) {
						add(e.Name)
					}
				}
				batch = append(batch, e.Name)
				quiet.Reset(200 * time.Millisecond)
			case err := <-wt.Errors:
				fmt.Fprintln(w, "watch:", err)
			case <-quiet.C:
				select {
				case out <- batch:
					batch = nil
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
