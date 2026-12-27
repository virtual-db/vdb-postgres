// Command leave connects many times, runs one statement and leaves at once.
// The probe plugin must be told of every statement. Then one client runs many
// statements that read no table, which must not fill up anything.
//
// usage: leave DSN PROBE_LOG TIMES
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func main() {
	times, err := strconv.Atoi(os.Args[3])
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	for i := range times {
		c, err := pgconn.Connect(ctx, os.Args[1])
		if err != nil {
			log.Fatal(err)
		}
		if _, err := c.Exec(ctx, fmt.Sprintf("SELECT id AS leave_%d_ FROM t WHERE id = 1", i)).ReadAll(); err != nil {
			log.Fatal(err)
		}
		_ = c.Close(ctx)
	}
	c, err := pgconn.Connect(ctx, os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	for range 10 * times {
		wait, stop := context.WithTimeout(ctx, 10*time.Second)
		if _, err := c.Exec(wait, "SELECT 1").ReadAll(); err != nil {
			log.Fatal("a statement that reads no table: ", err)
		}
		stop()
	}
	fmt.Printf("one client ran %d statements that read no table\n", 10*times)
	_ = c.Close(ctx)
	time.Sleep(time.Second)
	b, err := os.ReadFile(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	received, completed := 0, 0
	for l := range strings.Lines(string(b)) {
		if !strings.Contains(l, " AS leave_") {
			continue
		}
		switch {
		case strings.Contains(l, `"vdb.query.received.emit"`):
			received++
		case strings.Contains(l, `"event vdb.query.completed"`):
			completed++
		}
	}
	fmt.Printf("%d clients ran one statement and left: received %d, completed %d\n", times, received, completed)
	if received != times || completed != times {
		os.Exit(1)
	}
}
