CREATE FUNCTION pg_catalog.vdb_heap_handler(internal) RETURNS table_am_handler LANGUAGE c AS 'vdb';
CREATE FUNCTION pg_catalog.vdb_requests() RETURNS text LANGUAGE c AS 'vdb';
CREATE FUNCTION pg_catalog.vdb_load() RETURNS void LANGUAGE c AS 'vdb';
UPDATE pg_am SET amhandler = 'vdb_heap_handler(internal)'::regprocedure WHERE amname = 'heap';
