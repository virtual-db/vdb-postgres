// Command probe is a VDB plugin for tests. It handles every pipeline point a
// plugin can reach, subscribes to every event, and writes each call to
// PROBE_LOG in the order of arrival. Words in the data make it act:
//
//	query text   swap_me becomes swapped; refuse_query, refuse_begin and
//	             refuse_commit refuse the statement, or the transaction that follows it
//	login        the user "refused" is refused
//	rows read    from the Source, secret becomes masked; after the merge, private becomes hidden
//	rows written raw becomes cooked; refuse_row is refused
//
// With PROBE_EVENTS_ONLY set it handles no point and only listens.
//
// The same program runs on VDB for MySQL and on VDB for Postgres.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
)

var points = map[string][]string{
	"vdb.server.start":         {"build_context", "configure", "launch", "emit"},
	"vdb.connection.opened":    {"build_context", "accept", "track", "emit"},
	"vdb.connection.closed":    {"build_context", "cleanup", "release", "emit"},
	"vdb.transaction.begin":    {"build_context", "authorize", "emit"},
	"vdb.transaction.commit":   {"build_context", "apply", "emit"},
	"vdb.transaction.rollback": {"build_context", "apply", "emit"},
	"vdb.query.received":       {"build_context", "intercept", "emit"},
	"vdb.records.source":       {"build_context", "transform", "emit"},
	"vdb.records.merged":       {"build_context", "transform", "emit"},
	"vdb.write.insert":         {"build_context", "apply", "emit"},
	"vdb.write.update":         {"build_context", "apply", "emit"},
	"vdb.write.delete":         {"build_context", "apply", "emit"},
	"vdb.write.truncate":       {"build_context", "apply", "emit"},
}

var events = []string{
	"vdb.server.stopped", "vdb.connection.opened", "vdb.connection.closed",
	"vdb.transaction.started", "vdb.transaction.committed", "vdb.transaction.rolledback",
	"vdb.query.completed", "vdb.record.inserted", "vdb.record.updated", "vdb.record.deleted", "vdb.table.truncated",
	"vdb.schema.loaded", "vdb.schema.invalidated", "vdb.limit.reached", "vdb.key.conflict",
	"vdb.source.requested", "vdb.snapshot.expired",
}

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Point   string         `json:"point"`
		Event   string         `json:"event"`
		Payload map[string]any `json:"payload"`
	} `json:"params"`
}

func main() {
	c, err := net.Dial("unix", os.Getenv("VDB_SOCKET"))
	if err != nil {
		log.Fatal(err)
	}
	out, err := os.OpenFile(os.Getenv("PROBE_LOG"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		log.Fatal(err)
	}
	send := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			log.Fatal(err)
		}
		if _, err := c.Write(append(b, '\n')); err != nil {
			log.Fatal(err)
		}
	}
	handlers := []map[string]any{}
	if os.Getenv("PROBE_EVENTS_ONLY") != "" {
		points = nil
	}
	for pipe, ps := range points {
		for _, p := range ps {
			handlers = append(handlers, map[string]any{"point": pipe + "." + p, "priority": 5})
		}
	}
	// A plugin names the columns it changes on the way out, so that no
	// condition about them is sent to the Source.
	send(map[string]any{"jsonrpc": "2.0", "method": "declare", "params": map[string]any{
		"plugin_id": "probe", "pipeline_handlers": handlers, "event_subscriptions": events,
		"transforms": strings.Split(os.Getenv("PROBE_TRANSFORMS"), ","),
	}})
	pending := map[any]string{} // what the connection's next transaction is refused for
	in := bufio.NewScanner(c)
	in.Buffer(nil, 64<<20)
	for in.Scan() {
		var m message
		d := json.NewDecoder(strings.NewReader(in.Text()))
		d.UseNumber() // table ids do not fit a float
		if err := d.Decode(&m); err != nil {
			log.Fatal(err)
		}
		reply := func(result any) { send(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result}) }
		switch m.Method {
		case "handle_pipeline_point":
			note(out, m.Params.Point, m.Params.Payload)
			if why := act(m.Params.Point, m.Params.Payload, pending); why != "" {
				send(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32000, "message": why}})
				continue
			}
			reply(map[string]any{"payload": m.Params.Payload})
		case "handle_event":
			note(out, "event "+m.Params.Event, m.Params.Payload)
		case "shutdown":
			reply(map[string]any{})
			return
		}
	}
}

func note(f *os.File, at string, payload any) {
	b, _ := json.Marshal(map[string]any{"at": at, "payload": payload})
	fmt.Fprintf(f, "%s\n", b)
}

// act changes the payload in place, or says why it refuses.
func act(point string, p map[string]any, pending map[any]string) string {
	conn := fmt.Sprint(p["ConnectionID"])
	switch point {
	case "vdb.connection.opened.accept":
		if u, _ := p["User"].(string); strings.HasPrefix(u, "refused") {
			return "no entry for this user"
		}
	case "vdb.query.received.intercept":
		q, _ := p["Query"].(string)
		p["Query"] = strings.ReplaceAll(q, "swap_me", "swapped")
		if strings.Contains(q, "refuse_query") {
			return "this statement is not allowed"
		}
		for _, w := range []string{"begin", "commit"} {
			if strings.Contains(q, "refuse_"+w) {
				pending[conn] = w
			}
		}
	case "vdb.transaction.begin.authorize", "vdb.transaction.commit.apply":
		w := strings.Split(point, ".")[2]
		if pending[conn] == w {
			delete(pending, conn)
			return "no " + w + " now"
		}
	case "vdb.records.source.transform":
		words(p["Rows"], "secret", "masked")
	case "vdb.records.merged.transform":
		words(p["Rows"], "private", "hidden")
	case "vdb.write.insert.apply":
		if words(p["Rows"], "raw", "cooked") {
			return "this row is not allowed"
		}
	case "vdb.write.update.apply":
		if words([]any{p["New"]}, "raw", "cooked") {
			return "this row is not allowed"
		}
	}
	return ""
}

// words replaces a word in every value, and reports the word refuse_row.
func words(rows any, from, to string) (refused bool) {
	rs, _ := rows.([]any)
	for _, r := range rs {
		vs, _ := r.([]any)
		for i, v := range vs {
			if s, ok := v.(string); ok {
				refused = refused || s == "refuse_row"
				vs[i] = strings.ReplaceAll(s, from, to)
			}
		}
	}
	return refused
}
