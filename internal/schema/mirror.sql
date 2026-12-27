-- Gives every table copied from the Source its touched list, and notes its name and its columns' names
-- there, in vdb.source: a client may rename them in VDB. Run after each schema copy.
CREATE SCHEMA IF NOT EXISTS vdb;
GRANT USAGE ON SCHEMA vdb TO PUBLIC;
CREATE TABLE IF NOT EXISTS vdb.source (rel oid CONSTRAINT source_rel PRIMARY KEY, nsp name NOT NULL, name name NOT NULL, cols name[] NOT NULL);
DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT relname FROM pg_class WHERE relnamespace = 'vdb'::regnamespace AND relkind = 'r' AND relname LIKE 't\_%'
           AND NOT EXISTS (SELECT FROM pg_class o WHERE o.oid = substr(pg_class.relname, 3)::oid) LOOP
    EXECUTE format('DROP TABLE vdb.%I', r.relname);
  END LOOP;
  DELETE FROM vdb.source WHERE NOT EXISTS (SELECT FROM pg_class o WHERE o.oid = rel);
  FOR r IN SELECT c.oid, nspname, relname FROM pg_class c JOIN pg_namespace n ON n.oid = relnamespace
           WHERE relkind IN ('r','m') AND relpersistence = 'p' AND nspname NOT IN ('pg_catalog','information_schema','vdb')
           AND to_regclass('vdb.t_' || c.oid) IS NULL LOOP
    INSERT INTO vdb.source SELECT r.oid, r.nspname, r.relname, coalesce(array_agg(CASE WHEN NOT attisdropped THEN attname END ORDER BY attnum), '{}') FROM pg_attribute WHERE attrelid = r.oid AND attnum > 0;
    EXECUTE format('CREATE TABLE vdb.t_%s (h int8, k bytea, tid tid, s int2)', r.oid);
    EXECUTE format('CREATE INDEX i_%s ON vdb.t_%s (h)', r.oid, r.oid);
    EXECUTE format('GRANT ALL ON vdb.t_%s TO PUBLIC', r.oid);
  END LOOP;
  PERFORM vdb_load(); -- vdb-core's catalog has them now
END $$;
