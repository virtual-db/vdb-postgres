package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"

	core "github.com/virtual-db/vdb-core"
)

// watch attaches a handler to every point of the read, write and transaction
// pipelines and to their events when VDB_WATCH names a file, and writes each
// call to it in order. With VDB_WATCH_EVENTS it only listens to the events: a
// handler in a write pipeline makes vdb.so send rows one by one. VDB_REWRITE also lets a handler change what passes.
func watch(app *core.App) {
	path := os.Getenv("VDB_WATCH")
	if path == "" {
		return
	}
	f, err := os.Create(path)
	if err != nil {
		panic(err)
	}
	var mu sync.Mutex
	note := func(name string, p any) {
		b, _ := json.Marshal(p)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		mu.Lock()
		defer mu.Unlock()
		out, _ := json.Marshal(map[string]any{"at": name, "conn": m["ConnectionID"], "payload": m})
		fmt.Fprintf(f, "%s\n", out)
	}
	rewrite := os.Getenv("VDB_REWRITE") != ""
	points := map[string][]string{
		"vdb.records.source": {"build_context", "transform", "emit"}, "vdb.records.merged": {"build_context", "transform", "emit"},
		"vdb.write.insert": {"build_context", "apply", "emit"}, "vdb.write.update": {"build_context", "apply", "emit"},
		"vdb.write.delete": {"build_context", "apply", "emit"}, "vdb.write.truncate": {"build_context", "apply", "emit"},
		"vdb.transaction.begin":    {"build_context", "authorize", "emit"},
		"vdb.transaction.commit":   {"build_context", "apply", "emit"},
		"vdb.transaction.rollback": {"build_context", "apply", "emit"},
	}
	if os.Getenv("VDB_WATCH_EVENTS") != "" {
		points = nil
	}
	for pipe, ps := range points {
		for _, pt := range ps {
			name := pipe + "." + pt
			app.Attach(name, 5, func(ctx, p any) (any, any, error) {
				note(name, p)
				if rewrite {
					p = change(name, p)
				}
				return ctx, p, nil
			})
		}
	}
	for _, e := range []string{"vdb.transaction.started", "vdb.transaction.committed", "vdb.transaction.rolledback",
		"vdb.record.inserted", "vdb.record.updated", "vdb.record.deleted", "vdb.table.truncated"} {
		app.Subscribe(e, func(_, p any) error { note("event "+e, p); return nil })
	}
}

// change rewrites text the way a plugin would: 'secret' leaves the Source as
// 'masked', and 'raw' is stored as 'cooked'.
func change(name string, p any) any {
	from, to := "", ""
	switch name {
	case "vdb.records.source.transform", "vdb.records.merged.transform":
		from, to = "secret", "masked"
	case "vdb.write.insert.apply", "vdb.write.update.apply":
		from, to = "raw", "cooked"
	default:
		return p
	}
	b, _ := json.Marshal(p)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	fix := func(v any) {
		row, _ := v.([]any)
		for i, c := range row {
			if c, ok := c.(string); ok {
				row[i] = strings.ReplaceAll(c, from, to)
			}
		}
	}
	if rs, ok := m["Rows"].([]any); ok {
		for _, r := range rs {
			fix(r)
		}
	}
	fix(m["New"])
	return m
}
