// Command harness wires vdb-core and vdb-postgres-engine to servers the test
// scripts start themselves, so that a test can watch every pipeline and reach
// both sides. It is not part of the product: no login check, no schema copy.
package main

import (
	"log"
	"os"
	"strconv"
	"time"

	core "github.com/virtual-db/vdb-core"
	engine "github.com/virtual-db/vdb-postgres-engine"
)

func main() {
	log.SetFlags(log.Lmicroseconds)
	cfg := engine.DefaultConfig()
	cfg.Socket, cfg.Server, cfg.SourceDSN = os.Getenv("VDB_SOCKET"), os.Getenv("VDB_SERVER"), os.Getenv("SOURCE_DSN")
	cfg.PluginDir, cfg.Debug = os.Getenv("VDB_PLUGIN_DIR"), os.Getenv("VDB_DEBUG") != ""
	cfg.ReadAhead = os.Getenv("VDB_SOURCE_READ_AHEAD") != "off"
	cfg.SnapshotRelaxed = os.Getenv("VDB_SOURCE_SNAPSHOT_POLICY") == "relaxed"
	number := func(name string, at *int) {
		if v := os.Getenv(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				log.Fatal(name + " must be a number, 0 or more")
			}
			*at = n
		}
	}
	number("VDB_BATCH_ROWS", &cfg.BatchRows)
	number("VDB_BATCH_BYTES", &cfg.BatchBytes)
	number("VDB_WRITE_BATCH", &cfg.WriteBatch)
	number("VDB_IDENTITY_LIMIT", &cfg.IdentityLimit)
	duration := func(name string, at *time.Duration) {
		if v := os.Getenv(name); v != "" {
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				log.Fatal(name + " must be a duration, such as 60s")
			}
			*at = d
		}
	}
	duration("VDB_SOURCE_SNAPSHOT_IDLE_TIMEOUT", &cfg.SnapshotIdle)
	duration("VDB_SOURCE_SNAPSHOT_MAX_AGE", &cfg.SnapshotMaxAge)
	if v := os.Getenv("VDB_DELTA_MAX_BYTES"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			log.Fatal(err)
		}
		cfg.DeltaMaxBytes = n
	}
	if v := os.Getenv("VDB_MEMORY_RESERVE"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			log.Fatal(err)
		}
		cfg.MemoryReserve = f
	}

	app := core.New(cfg.CoreConfig())
	watch(app)
	driver, err := engine.NewDriver(cfg, app.DriverAPI())
	if err != nil {
		log.Fatal(err)
	}
	// The test's PostgreSQL runs as another user than this program.
	if err := os.Chmod(cfg.Socket, 0o777); err != nil {
		log.Fatal(err)
	}
	app.UseDriver(driver)
	go func() {
		if err := driver.ServeClients(os.Getenv("VDB_LISTEN")); err != nil {
			log.Fatal(err)
		}
	}()
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
