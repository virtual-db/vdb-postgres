-- On the Source and on VDB, beside ../tables.sql
CREATE TABLE d (id int PRIMARY KEY, v text, CONSTRAINT late UNIQUE (v) DEFERRABLE INITIALLY DEFERRED);
CREATE TABLE e (id int, v text); CREATE UNIQUE INDEX ON e (lower(v)); CREATE UNIQUE INDEX ON e (id) WHERE id > 0;
CREATE TABLE x (id int, EXCLUDE USING btree (id WITH =));
CREATE FUNCTION slow(t text) RETURNS text IMMUTABLE LANGUAGE plpgsql AS $$ DECLARE n int := current_setting('test.calls', true); BEGIN
  IF n > 0 THEN PERFORM set_config('test.calls', (n - 1)::text, false); END IF;
  IF n = 1 THEN PERFORM pg_advisory_lock(7); PERFORM pg_advisory_unlock(7); END IF; RETURN t; END $$;
CREATE TABLE r (id int, v text); CREATE UNIQUE INDEX ON r (slow(v));
CREATE FUNCTION busy(i int) RETURNS int IMMUTABLE LANGUAGE plpgsql AS $$ BEGIN
  PERFORM FROM t WHERE id = 5; RETURN i; END $$;
CREATE TABLE f (id int, v text); CREATE UNIQUE INDEX ON f (busy(id));
CREATE FUNCTION look() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
  PERFORM FROM t WHERE id = 6; BEGIN PERFORM 1 / (new.id - new.id); EXCEPTION WHEN division_by_zero THEN NULL; END; RETURN new; END $$;
CREATE TABLE g (id int PRIMARY KEY); CREATE TRIGGER b BEFORE INSERT ON g FOR EACH ROW EXECUTE FUNCTION look();
CREATE TRIGGER a AFTER INSERT ON g FOR EACH ROW EXECUTE FUNCTION look();
