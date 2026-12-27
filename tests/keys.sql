-- A write brings the Source's half of its unique checks along. Every kind of
-- unique index, keys kept, changed, freed and taken, against Source rows and stored ones.
\set VERBOSITY verbose
UPDATE k SET note = 'x' WHERE id = 1;                      -- keeps every key
UPDATE k SET note = 'y' WHERE id = 1;                      -- again, now a stored row
UPDATE k SET u = u WHERE id < 4;
UPDATE k SET u = 105 WHERE id = 2;                         -- taken by Source row 5
UPDATE k SET u = 101 WHERE id = 2;                         -- taken by stored row 1
UPDATE k SET u = 205 WHERE id = 5;                         -- frees 105
UPDATE k SET u = 105 WHERE id = 2;                         -- now free
UPDATE k SET id = 6 WHERE id = 7;                          -- the primary key, taken
UPDATE k SET id = 70 WHERE id = 7;
INSERT INTO k (id, u) VALUES (7, 107);                     -- 107 went along to 70
INSERT INTO k (id, u) VALUES (7, 307), (8, 308);           -- 8 is taken on the Source
INSERT INTO k (id, u) VALUES (7, 307);
INSERT INTO k (id, u) VALUES (71, 307);
INSERT INTO k (id, u) VALUES (6, 106);                     -- two keys taken: the first index is named
INSERT INTO k (id, u) VALUES (72, NULL), (73, NULL);
UPDATE k SET u = u + 1 WHERE id IN (3, 4);                 -- depends on the order of the rows
UPDATE k SET u = u + 1000;
UPDATE k SET u = u - 1000;
-- a deferred key is asked for at the end, also when a later update keeps it
BEGIN; INSERT INTO k (id, d) VALUES (80, 9); UPDATE k SET note = 'kept' WHERE id = 80; COMMIT;
BEGIN; INSERT INTO k (id, d) VALUES (80, 9); UPDATE k SET note = 'kept' WHERE id = 80; UPDATE k SET d = 90 WHERE id = 9; COMMIT;
BEGIN; UPDATE k SET d = 3 WHERE id = 4; UPDATE k SET note = 'z' WHERE id = 4; UPDATE k SET d = 4 WHERE id = 3; COMMIT;
-- a condition, an expression and NULLS NOT DISTINCT
UPDATE k SET flag = true WHERE id = 3;                     -- comes into the index with p = 1, taken by 2
UPDATE k SET flag = true, p = 33 WHERE id = 3;
UPDATE k SET e = 'NAME8' WHERE id = 9;                     -- lower(e) taken on the Source
UPDATE k SET e = 'Name9' WHERE id = 9;
UPDATE k SET n = NULL WHERE id = 9;                        -- one NULL is on the Source already
UPDATE k SET n = NULL WHERE id = 10;
-- savepoints: a key freed inside one is taken again after it
BEGIN; SAVEPOINT a; DELETE FROM k WHERE id = 8; INSERT INTO k (id, u) VALUES (8, 108); ROLLBACK TO a;
INSERT INTO k (id, u) VALUES (8, 1); ROLLBACK;
BEGIN; DELETE FROM k WHERE id = 8; INSERT INTO k (id, u, d, n) VALUES (8, 108, 8, 8); COMMIT;
-- rows that come through a join, a sort, a cursor and a function
UPDATE k SET note = v.t FROM (VALUES (9, 'nine'), (10, 'ten')) v(i, t) WHERE id = v.i;
WITH s AS (SELECT id FROM k ORDER BY u DESC NULLS LAST LIMIT 4) UPDATE k SET note = 'top' FROM s WHERE k.id = s.id;
BEGIN; DECLARE c CURSOR FOR SELECT * FROM k WHERE id > 8 ORDER BY id FOR UPDATE; FETCH 1 FROM c; FETCH 1 FROM c;
UPDATE k SET note = 'cursor' WHERE CURRENT OF c; COMMIT;
CREATE FUNCTION f(i int) RETURNS text LANGUAGE plpgsql AS $$BEGIN UPDATE k SET note = 'in f' WHERE id = i; UPDATE k SET note = note || ' twice' WHERE id = i; RETURN (SELECT note FROM k WHERE id = i); END$$;
SELECT f(4), f(10);
-- the schema changes between two writes of one transaction
BEGIN; UPDATE k SET note = 'a' WHERE id = 10; DROP INDEX k_e; ALTER TABLE k DROP CONSTRAINT k_u_key; UPDATE k SET u = 101 WHERE id = 10; INSERT INTO k (id, u, e) VALUES (99, 101, 'name1'); ROLLBACK;
UPDATE k SET u = 101 WHERE id = 10;
MERGE INTO k USING (VALUES (1), (200)) v(i) ON id = v.i WHEN MATCHED THEN UPDATE SET note = 'merged' WHEN NOT MATCHED THEN INSERT (id, u, n) VALUES (v.i, 9999, 200);
INSERT INTO k (id, u, n) VALUES (10, 1, 1) ON CONFLICT (id) DO UPDATE SET u = 101;
INSERT INTO k (id, u, n) VALUES (10, 1, 1) ON CONFLICT (id) DO UPDATE SET u = 777, note = 'upsert';
DELETE FROM k WHERE id = 6 RETURNING id, u;
INSERT INTO k (id, u, n) SELECT 6, 106, 6;
SELECT * FROM k ORDER BY id;
ALTER TABLE k DROP CONSTRAINT k_n_key;
-- statements that write many rows: which row and which key is named, and what is left afterwards
INSERT INTO k (id, u) SELECT i, 200000 + i FROM generate_series(1000, 5500) i;
SELECT count(*), min(id), max(u) FROM k WHERE id >= 1000;
INSERT INTO k (id, u) SELECT 990 - i, 300000 + i FROM generate_series(1, 989) i;       -- 10 and below are on the Source or stored
INSERT INTO k (id, u) SELECT i, CASE i WHEN 6100 THEN 107 ELSE 20000 + i END FROM generate_series(6000, 8500) i;  -- freed, given to 70
INSERT INTO k (id, u) SELECT i, CASE i WHEN 7100 THEN 110 ELSE 20000 + i END FROM generate_series(6000, 8500) i;
INSERT INTO k (id, u) VALUES (9000, 30000), (4, 101), (1000, 30001);                   -- the second row, by its first key
INSERT INTO k (id, u) VALUES (9000, 30000), (1000, 30001), (4, 30002);                 -- the second row is stored, the third on the Source
INSERT INTO k (id, u) VALUES (9000, 30000), (4, 30001), (1000, 30002);                 -- the other way round
INSERT INTO k (id, u, n) VALUES (9000, 30000, 77), (9001, 103, 77);
INSERT INTO k (id, u) SELECT i, 40000 + i + 0 / (i - 9005) FROM generate_series(9000, 9010) i;
UPDATE k SET note = 'many' WHERE id > 2;
UPDATE k SET note = note || ' times' WHERE id > 1;
UPDATE k SET u = u + 100000 WHERE id > 2000;
UPDATE k SET u = u + 1 WHERE id BETWEEN 3000 AND 4000;
SELECT count(*), count(DISTINCT u), sum(u), count(DISTINCT note), min(note) FROM k;
DELETE FROM k WHERE id BETWEEN 1500 AND 3200 RETURNING CASE id WHEN 1500 THEN note END IS NULL AND id = 0;
DELETE FROM k; INSERT INTO k (id, u) SELECT i, i FROM generate_series(1, 2500) i;      -- keys that the Source still has
INSERT INTO k (id, u) SELECT i, i + 100 FROM generate_series(2501, 4000) i;
SELECT count(*), sum(u) FROM k;
TRUNCATE k; INSERT INTO k (id, u) SELECT i, i + 100 FROM generate_series(1, 10) i;
-- the same with a function of the client's that looks at the table while it is written
CREATE FUNCTION seen(i int) RETURNS bigint LANGUAGE plpgsql AS $$BEGIN BEGIN PERFORM count(*) FROM k; EXCEPTION WHEN unique_violation THEN RETURN -1; END; RETURN i; END$$;
INSERT INTO k (id, u) SELECT seen(i), i FROM generate_series(11, 15) i;
INSERT INTO k (id, u) SELECT seen(i), i FROM generate_series(16, 14, -1) i;
-- triggers: before each row, after each row and after the statement
CREATE TABLE lg (n serial, t text);
CREATE FUNCTION trg() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN INSERT INTO lg (t) SELECT concat_ws(' ', TG_WHEN, TG_LEVEL, TG_OP, CASE WHEN TG_LEVEL = 'ROW' AND TG_OP <> 'DELETE' THEN NEW.id END, (SELECT count(*) || ',' || sum(u) FROM k)); RETURN CASE TG_OP WHEN 'DELETE' THEN OLD ELSE NEW END; END$$;
CREATE TRIGGER a AFTER INSERT OR UPDATE OR DELETE ON k FOR EACH ROW EXECUTE FUNCTION trg();
CREATE TRIGGER s AFTER INSERT OR UPDATE OR DELETE ON k EXECUTE FUNCTION trg();
INSERT INTO k (id, u) SELECT i, i FROM generate_series(21, 23) i; UPDATE k SET note = 'trg' WHERE id < 4; DELETE FROM k WHERE id IN (2, 21);
CREATE TRIGGER b BEFORE INSERT OR UPDATE OR DELETE ON k FOR EACH ROW EXECUTE FUNCTION trg();
INSERT INTO k (id, u) SELECT i, i FROM generate_series(31, 33) i; UPDATE k SET note = 'trg' WHERE id < 4; DELETE FROM k WHERE id IN (3, 31);
SELECT * FROM lg ORDER BY n; DROP TRIGGER a ON k; DROP TRIGGER b ON k; DROP TRIGGER s ON k;
-- keys of other types: two columns, char(n), numeric, arrays, text to be quoted
INSERT INTO ty (a, b, c, num, arr, t) SELECT 1, 'b' || i, 'c' || i, i, ARRAY[i, i], 't' || i FROM generate_series(10, 20) i;
INSERT INTO ty (a, b) VALUES (9, 'z'), (1, 'b2'); INSERT INTO ty (a, b) VALUES (9, 'z'), (1, 'B2');
INSERT INTO ty (a, b, c) VALUES (2, 'q', 'zz'), (3, 'q', 'c2'); INSERT INTO ty (a, b, c) VALUES (2, 'q', 'c'), (3, 'q', 'c22');
INSERT INTO ty (a, b, num) VALUES (4, 'q', 7.5), (5, 'q', 2.000);
INSERT INTO ty (a, b, arr) VALUES (4, 'q', '{}'), (5, 'q', '{2,2}'); INSERT INTO ty (a, b, arr) VALUES (4, 'q', NULL), (5, 'q', '{2,NULL}');
INSERT INTO ty (a, b, t) VALUES (6, 'q', ''), (7, 'q', '"{,}\'); INSERT INTO ty (a, b, t) VALUES (6, 'q', '"{,}\\'), (7, 'q', 'it''s'); INSERT INTO ty (a, b, t) VALUES (8, 'q', '"{,}\\');
SELECT * FROM ty WHERE c = 'c2'; SELECT * FROM ty ORDER BY a, b;
-- keys of type name, which an index keeps in another form
SELECT * FROM nm WHERE n = 'name 2'; SET enable_seqscan = off; SELECT * FROM nm ORDER BY n; RESET enable_seqscan;
INSERT INTO nm VALUES ('name 6', 6), ('name 7', 7); INSERT INTO nm VALUES ('name 8', 8), ('name 3', 3);
UPDATE nm SET v = v + 10 WHERE n IN ('name 1', 'name 6'); UPDATE nm SET n = 'name 5' WHERE n = 'name 4'; UPDATE nm SET n = 'name 9' WHERE n = 'name 4';
DELETE FROM nm WHERE n = 'name 2'; INSERT INTO nm VALUES ('name 2', 22); SELECT * FROM nm ORDER BY n;
-- COPY
COPY ty (a, b, c) FROM stdin;
20	x	n1
21	x	n2
1	b1	n3
\.
COPY ty (a, b, c) FROM stdin;
20	x	n1
21	x	n2
20	x	n3
1	b1	n4
\.
COPY ty (a, b, c) FROM stdin;
20	x	n1
21	x	n2
\.
CREATE TABLE made AS SELECT i, i * 2 AS j FROM generate_series(1, 3000) i; SELECT count(*), sum(j) FROM made;
-- partitions, and a scan that goes back
INSERT INTO pt SELECT i, i FROM generate_series(5, 2004) i; INSERT INTO pt SELECT 2010 - i, i FROM generate_series(1, 2008) i;
UPDATE pt SET v = v + 1; UPDATE pt SET id = id + 5000 WHERE id < 100; SELECT count(*), sum(id), sum(v) FROM pt;
BEGIN; DECLARE c SCROLL CURSOR FOR SELECT id FROM ty2; FETCH 3 FROM c; FETCH 2000 FROM c \g /dev/null
FETCH BACKWARD 2 FROM c; FETCH LAST FROM c; FETCH FIRST FROM c; COMMIT;
BEGIN; DECLARE c NO SCROLL CURSOR FOR SELECT id FROM ty2; FETCH 3 FROM c; DECLARE d NO SCROLL CURSOR FOR SELECT id FROM ty2 ORDER BY id; FETCH 2 FROM d; UPDATE ty2 SET v = 0 WHERE id IN (4, 5000, 12000); INSERT INTO ty2 VALUES (20001, 1); FETCH 2 FROM c; MOVE 4990 FROM c; FETCH 4 FROM c; MOVE ALL FROM c; MOVE 11990 FROM d; FETCH 3 FROM d; MOVE ALL FROM d; COMMIT;
SELECT count(*), sum(v) FROM ty2; SELECT id FROM ty2 LIMIT 3; SELECT id FROM ty2 WHERE id > 9000 ORDER BY id LIMIT 2;
SELECT count(*) FROM (SELECT id FROM ty2 ORDER BY id DESC OFFSET 5) x JOIN ty2 USING (id) WHERE ty2.v > 5;
-- rows a statement comes back to after it has read many others: triggers, foreign keys, sorts, hash tables, locks
CREATE TABLE big_log (what text, id int, v int);
CREATE FUNCTION big_row() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO big_log VALUES (TG_OP, OLD.id, OLD.v); RETURN NULL; END $$;
CREATE TRIGGER big_row AFTER UPDATE OR DELETE ON ty2 FOR EACH ROW EXECUTE FUNCTION big_row();
UPDATE ty2 SET v = -v WHERE id % 2500 = 7; DELETE FROM ty2 WHERE id % 5000 = 9; SELECT * FROM big_log ORDER BY what, id;
DROP TRIGGER big_row ON ty2;
CREATE TABLE ty2_child (id int REFERENCES ty2 ON DELETE CASCADE); INSERT INTO ty2_child VALUES (100), (9100), (19100);
DELETE FROM ty2 WHERE id % 9000 = 100; SELECT * FROM ty2_child ORDER BY id;
SET enable_nestloop = off; SET enable_mergejoin = off; UPDATE ty2 SET v = x.v FROM (SELECT g * 4000 AS id, g AS v FROM generate_series(1, 4) g) x WHERE x.id = ty2.id; RESET enable_nestloop; RESET enable_mergejoin;
UPDATE ty2 SET v = s.v FROM (SELECT id, 0 AS v FROM ty2 ORDER BY v DESC, id LIMIT 3 FOR UPDATE) s WHERE s.id = ty2.id;
SELECT count(*), sum(v), sum(id::bigint * v) FROM ty2;
-- joins that look up many keys: every kind of key, rows changed in VDB, NULLs, repeated keys, more rows than are read ahead
UPDATE ch SET p = 41 WHERE id % 1000 = 1; DELETE FROM ch WHERE id % 1000 = 2; INSERT INTO ch SELECT i, i % 40, 'q1', 1.5, '2026-01-05' FROM generate_series(50001, 50100) i;
SET enable_hashjoin = off; SET enable_mergejoin = off; SET enable_seqscan = off; SET enable_material = off; SET enable_bitmapscan = off;
CREATE TABLE x (i int, j bigint, t text, n numeric, d date); INSERT INTO x SELECT i, i, 'q' || i % 4, i + 0.5, '2026-01-01'::date + i FROM generate_series(1, 60) i; INSERT INTO x VALUES (NULL, NULL, NULL, NULL, NULL), (5, 5, 'q1', 5.500, '2026-01-03'), (5, 5, 'q1', 5.5, '2026-01-03'); ANALYZE x;
EXPLAIN (COSTS OFF) SELECT 1 FROM x JOIN ch ON ch.id = x.i;
SELECT count(*), sum(ch.id) FROM x JOIN ch ON ch.id = x.i; SELECT count(*), sum(ch.id::bigint) FROM x JOIN ch ON ch.id = x.j * 100;
SELECT count(*), sum(ch.id::bigint) FROM x JOIN ch ON ch.p = x.i; SELECT count(*), sum(ch.id::bigint) FROM x JOIN ch ON ch.p = x.i AND ch.q = x.t; SELECT count(*), sum(ch.id::bigint) FROM x JOIN ch ON ch.p = 5 AND ch.q = x.t;
SELECT count(*), sum(ch.id::bigint) FROM x JOIN ch ON ch.n = x.n; SELECT count(*), sum(ch.id::bigint) FROM x JOIN ch ON ch.d = x.d;
SELECT x.i, (ch.id IS NULL), count(*) FROM x LEFT JOIN ch ON ch.p = x.i GROUP BY 1, 2 ORDER BY 1, 2; SELECT count(*) FROM x WHERE EXISTS (SELECT 1 FROM ch WHERE ch.p = x.i AND ch.id > 100); SELECT count(*) FROM x WHERE NOT EXISTS (SELECT 1 FROM ch WHERE ch.p = x.i);
SELECT x.i, ch.id FROM (SELECT i FROM x ORDER BY i LIMIT 20) x JOIN ch ON ch.p = x.i ORDER BY x.i, ch.id LIMIT 3; SELECT ty2.id, ch.p, c.id FROM ty2 JOIN ch ON ch.id = ty2.id JOIN ch c ON c.id = ch.p WHERE ty2.id BETWEEN 990 AND 1010 ORDER BY 1;
SELECT count(*), sum(ch.v) FROM ty2 JOIN (SELECT id, p AS v FROM ch) ch ON ch.id = ty2.id + 1; SELECT count(nm.v) FROM (SELECT ('name ' || i)::name AS n FROM x) y JOIN nm ON nm.n = y.n;
BEGIN; DECLARE c CURSOR FOR SELECT ty2.id, ch.p FROM ty2 JOIN ch ON ch.id = ty2.id ORDER BY ty2.id; FETCH 3 FROM c; UPDATE ch SET p = 0 WHERE id < 100; DELETE FROM ch WHERE id = 30; FETCH 40 FROM c; COMMIT;
BEGIN; DECLARE c SCROLL CURSOR FOR SELECT ty2.id, ch.p FROM ty2 JOIN ch ON ch.id = ty2.id ORDER BY ty2.id; FETCH 30 FROM c; FETCH BACKWARD 3 FROM c; COMMIT;
UPDATE ch SET q = 'joined' FROM x WHERE ch.id = x.i * 7; DELETE FROM ch USING x WHERE ch.id = x.i * 11; UPDATE ty2 SET v = ch.p FROM ch WHERE ch.id = ty2.id AND ty2.id % 7 = 0; UPDATE ch SET p = ty2.v FROM ty2 WHERE ch.id = ty2.id AND ch.id % 9 = 0;
SELECT x.i, ch.id FROM x JOIN ch ON ch.id = x.i * 3 WHERE x.i < 6 ORDER BY 1, 2 FOR UPDATE OF ch; SELECT count(*), sum(p), min(q), max(q) FROM ch; SELECT count(*), sum(v) FROM ty2;
RESET ALL;
SET enable_nestloop = off; SET enable_mergejoin = off; UPDATE ch SET n = n + 1 FROM generate_series(1, 30000, 2) g WHERE g = ch.id; DELETE FROM ch USING generate_series(1, 30000, 6) g WHERE g = ch.id; RESET ALL; SELECT count(*), sum(n) FROM ch;
-- conditions, needed columns and counts that the Source can answer; the same again with rows changed in VDB
ALTER TABLE f ADD own int DEFAULT 5; ALTER TABLE f DROP COLUMN fl;
PREPARE fp(int, text, date) AS SELECT count(*), sum(id) FROM f WHERE i > $1 AND t <> $2 AND d < $3;
PREPARE fc(int) AS SELECT count(*) FROM f WHERE i = $1; PREPARE fall AS SELECT count(*) FROM f;
CREATE FUNCTION f_loud(int) RETURNS boolean LANGUAGE plpgsql AS $$ BEGIN RETURN $1 > 2995; END $$;
CREATE VIEW fq AS
 SELECT 1 AS q, count(*) AS n, sum(id) AS s FROM f WHERE i = 4 UNION ALL SELECT 2, count(*), sum(id) FROM f WHERE i <> 4 UNION ALL SELECT 3, count(*), sum(id) FROM f WHERE i IS NULL
 UNION ALL SELECT 4, count(*), sum(id) FROM f WHERE NOT (i > 4 AND n < 200) UNION ALL SELECT 5, count(*), sum(id) FROM f WHERE i > 7 OR t IS NULL UNION ALL SELECT 6, count(*), sum(id) FROM f WHERE t = 'it''s 1'
 UNION ALL SELECT 7, count(*), sum(id) FROM f WHERE t LIKE 'it''s%6' UNION ALL SELECT 8, count(*), sum(id) FROM f WHERE t NOT LIKE '%1%' UNION ALL SELECT 9, count(*), sum(id) FROM f WHERE t LIKE 'a\\\_%'
 UNION ALL SELECT 10, count(*), sum(id) FROM f WHERE t LIKE 'Ü_ï%' UNION ALL SELECT 11, count(*), sum(id) FROM f WHERE c = 'c3' UNION ALL SELECT 12, count(*), sum(id) FROM f WHERE c LIKE 'c3 %'
 UNION ALL SELECT 13, count(*), sum(id) FROM f WHERE v IN ('v1', 'v2', NULL) UNION ALL SELECT 14, count(*), sum(id) FROM f WHERE v <> ALL ('{v1,v2}') UNION ALL SELECT 15, count(*), sum(id) FROM f WHERE d BETWEEN '2026-01-05' AND '2026-01-20'
 UNION ALL SELECT 16, count(*), sum(id) FROM f WHERE ts >= '2026-02-01 00:00+03' UNION ALL SELECT 17, count(*), sum(id) FROM f WHERE tt < '2026-02-01 05:06:07' UNION ALL SELECT 18, count(*), sum(id) FROM f WHERE tt < ts
 UNION ALL SELECT 19, count(*), sum(id) FROM f WHERE bo UNION ALL SELECT 20, count(*), sum(id) FROM f WHERE NOT bo UNION ALL SELECT 21, count(*), sum(id) FROM f WHERE bo IS NOT TRUE UNION ALL SELECT 22, count(*), sum(id) FROM f WHERE bo IS UNKNOWN
 UNION ALL SELECT 23, count(*), sum(id) FROM f WHERE u > '80000000-0000-0000-0000-000000000000' UNION ALL SELECT 24, count(*), sum(id) FROM f WHERE b > 5 * 1000000000::bigint AND n <= 700.25
 UNION ALL SELECT 25, count(*), sum(id) FROM f WHERE own = 5 UNION ALL SELECT 26, count(*), sum(id) FROM f WHERE own IS NULL OR i = 1 UNION ALL SELECT 27, count(*), sum(id) FROM f WHERE t > 'b' UNION ALL SELECT 28, count(*), sum(id) FROM f WHERE t COLLATE "C" > 'b'
 UNION ALL SELECT 29, count(*), sum(id) FROM f WHERE f_loud(id) UNION ALL SELECT 30, count(*), sum(id) FROM f WHERE id % 7 = 0 AND i = 2 UNION ALL SELECT 31, count(*), sum(length(big)) FROM f WHERE i = 2 UNION ALL SELECT 32, count(*), 0 FROM f
 UNION ALL SELECT 33, count(*), count(f) FROM f WHERE i < 3 UNION ALL SELECT 34, count(i), count(DISTINCT v) FROM f UNION ALL SELECT 35, count(*), 0 FROM nk UNION ALL SELECT 36, count(*), sum(a) FROM nk WHERE t = 'n1' UNION ALL SELECT 37, count(*), min(id) FROM f WHERE i = 2 AND id > 100;
SELECT id, i FROM f WHERE v = 'v8' LIMIT 12; TABLE fq ORDER BY q; EXECUTE fp(3, 'x', '2026-02-01'); EXECUTE fp(NULL, 'x', '2026-02-01'); EXECUTE fc(4); EXECUTE fall;
UPDATE f SET i = 4 WHERE id % 50 = 0; UPDATE f SET i = 99, t = 'moved' WHERE id % 50 = 4; DELETE FROM f WHERE id % 77 = 0; INSERT INTO f (id, i, t, c, v, bo) SELECT g, 4, 'it''s new', 'c3', 'v1', true FROM generate_series(4001, 4020) g; INSERT INTO f (id) VALUES (77); DELETE FROM nk WHERE a = 3; INSERT INTO nk VALUES (1, 'n1');
TABLE fq ORDER BY q; EXECUTE fp(3, 'x', '2026-02-01'); EXECUTE fc(4); EXECUTE fall;
BEGIN; DELETE FROM f WHERE id < 1000; SELECT count(*) FROM f; SAVEPOINT a; DELETE FROM f; SELECT count(*) FROM f; INSERT INTO f (id, i) VALUES (1, 4); SELECT count(*), count(i) FROM f; EXECUTE fc(4); ROLLBACK TO a; SELECT count(*) FROM f; TRUNCATE f; SELECT count(*) FROM f; INSERT INTO f (id, i) VALUES (1, 4); TABLE fq ORDER BY q; ROLLBACK; SELECT count(*) FROM f;
BEGIN; DECLARE a CURSOR FOR SELECT count(*) FROM f; DECLARE b CURSOR FOR SELECT id, t FROM f WHERE i = 4 ORDER BY id; DECLARE c SCROLL CURSOR FOR SELECT id FROM f WHERE v = 'v4'; FETCH 2 FROM b; UPDATE f SET i = 5 WHERE i = 4; DELETE FROM f WHERE id > 2000; FETCH 3 FROM b; FETCH a; SELECT count(*) FROM f WHERE i = 4; MOVE 5 FROM c; FETCH BACKWARD 2 FROM c; ROLLBACK;
BEGIN ISOLATION LEVEL REPEATABLE READ; SELECT count(*) FROM f; UPDATE f SET t = 'rr' WHERE i = 6; SELECT count(*), min(t) FROM f WHERE i = 6; SELECT count(*) FROM f WHERE t = 'rr'; COMMIT;
BEGIN ISOLATION LEVEL SERIALIZABLE; SELECT count(*) FROM f; SELECT count(*) FROM f WHERE i = 6; COMMIT;
SELECT f.* FROM f WHERE id IN (6, 50, 54, 77, 4001) ORDER BY id; SELECT id, tableoid::regclass FROM f WHERE i = 99 AND id < 200 ORDER BY id; SELECT id, t FROM f WHERE i = 6 AND id < 60 ORDER BY id FOR UPDATE; SELECT count(*) FROM f a JOIN f b ON a.id = b.i WHERE a.v = 'v4' AND b.bo; SELECT v, count(*), sum(n) FROM f WHERE d > '2026-01-10' GROUP BY v ORDER BY v; SELECT v, i, count(*) FROM f WHERE i > 7 GROUP BY GROUPING SETS ((v), (i), ()) ORDER BY 1, 2;
UPDATE f SET n = 0 WHERE t LIKE 'it''s%' AND i = 1 RETURNING id, n, length(big); DELETE FROM f USING nk WHERE nk.a = f.i AND f.v = 'v3' AND nk.t = 'n2'; TABLE fq ORDER BY q; SELECT (SELECT count(*) FROM f), (SELECT count(*) FROM f WHERE i = o.a) FROM (VALUES (1), (2), (4)) o (a);
SELECT id, i FROM f WHERE i = 8 AND id < 200; BEGIN; UPDATE f SET n = n WHERE i = 7; DELETE FROM f WHERE i = 7; SELECT count(*) FROM f WHERE i >= 7; ROLLBACK;
SELECT id FROM f WHERE id / (i - 4) = 7 AND i <> 4 AND i <> 99 ORDER BY id; ANALYZE f; SELECT count(*) FROM f WHERE i = 4;
-- scans that send only values: the system columns, whole rows, joins, cursors, columns only VDB has; before and after changes
SELECT sum(id), sum(own), min(tableoid::regclass::text) FROM f; SELECT count(DISTINCT ctid) = count(*), count(DISTINCT xmin) > 0 FROM f; SELECT sum(length(x::text)) FROM (SELECT f FROM f WHERE i = 1) x; SELECT md5(string_agg(f::text, ',' ORDER BY id)) FROM f;
SELECT sum(a), count(t), count(DISTINCT t) FROM nk; SELECT a, count(*) FROM nk GROUP BY a ORDER BY a; SELECT x.a, count(*) FROM nk x JOIN nk y USING (a, t) GROUP BY 1 ORDER BY 1; SELECT sum(v), max(id) FROM ty2; SELECT v, sum(id) FROM pt GROUP BY v ORDER BY v;
SELECT DISTINCT ON (q) q, min(p) OVER (PARTITION BY q) FROM ch ORDER BY q; SELECT q, sum(n) FROM ch GROUP BY q ORDER BY q; SELECT id, (SELECT max(b.id) FROM ch b WHERE b.id < a.id) FROM ch a WHERE a.p = 3 ORDER BY id LIMIT 3;
CREATE TABLE copied AS SELECT id, n, d FROM ch; SELECT count(*), sum(id::bigint), sum(n) FROM copied; INSERT INTO copied SELECT id + 100000, n, d FROM ch WHERE p IS NOT NULL; SELECT count(*), sum(id::bigint) FROM copied;
BEGIN; DECLARE w CURSOR FOR SELECT q FROM ch WHERE id + 0 IN (1501, 1502) ORDER BY id + 0 FOR UPDATE; MOVE 1 FROM w; SELECT count(*) FROM ch WHERE q = 'here'; UPDATE ch SET q = 'here' WHERE CURRENT OF w; MOVE 1 FROM w; DELETE FROM ch WHERE CURRENT OF w; SELECT count(*), sum(p) FROM ch; SELECT count(*) FROM ch WHERE q = 'here'; ROLLBACK;
BEGIN; DECLARE w SCROLL CURSOR FOR SELECT a, t FROM nk; FETCH 3 FROM w; FETCH BACKWARD 1 FROM w; FETCH LAST FROM w; FETCH FIRST FROM w; COMMIT;
BEGIN; SELECT count(*), sum(p) FROM ch; UPDATE ch SET p = p + 1 WHERE id < 50; SELECT count(*), sum(p) FROM ch; SAVEPOINT a; DELETE FROM ch WHERE id > 1000; SELECT count(*), sum(p) FROM ch; ROLLBACK TO a; SELECT count(*), sum(p) FROM ch; TRUNCATE ch; SELECT count(*), sum(p) FROM ch; ROLLBACK; SELECT count(*), sum(p) FROM ch;
BEGIN; DECLARE w CURSOR FOR SELECT p FROM ch; FETCH 2 FROM w; UPDATE ch SET p = -1; FETCH 2 FROM w; MOVE ALL FROM w; SELECT sum(p) FROM ch; ROLLBACK;
BEGIN; DECLARE w CURSOR FOR SELECT q FROM ch WHERE id + 0 = 1503; MOVE 1 FROM w; UPDATE ch SET q = 'here' WHERE CURRENT OF w; SELECT id, p FROM ch WHERE q = 'here'; ROLLBACK;
-- conditions with whole-number arithmetic, casts and lengths
SELECT count(*), sum(id) FROM f WHERE id % 7 = 3; SELECT count(*), sum(id) FROM f WHERE id % -7 = 3; SELECT count(*), sum(id) FROM f WHERE (id - 1500) % 7 = -3; SELECT count(*), sum(id) FROM f WHERE (id - 1500) / 7 = -3; SELECT count(*), sum(id) FROM f WHERE id / 100 = 7 AND b % 9 = 0; SELECT count(*), sum(id) FROM f WHERE id % -1 = 0;
SELECT count(*), sum(id) FROM f WHERE i::bigint * 3 = 12; SELECT count(*), sum(id) FROM f WHERE id::numeric > 2990.5; SELECT count(*), sum(id) FROM f WHERE id > 2990.5; SELECT count(*), sum(id) FROM f WHERE length(t) > 6; SELECT count(*), sum(id) FROM f WHERE length(t) = 0; SELECT count(*), sum(id) FROM f WHERE length(c) = 2; SELECT count(*), sum(id) FROM f WHERE b > id; SELECT count(*), sum(id) FROM f WHERE id::float8 < 10.5;
SELECT count(*) FROM f WHERE id % 0 = 1; SELECT count(*) FROM f WHERE id / (id - id) = 1; UPDATE f SET n = 1 WHERE id % 20 = 1; DELETE FROM f WHERE id % 20 = 2; SELECT count(*), sum(id), sum(n) FROM f; PREPARE fm(int) AS SELECT count(*) FROM f WHERE id % $1 = 1; EXECUTE fm(5); EXECUTE fm(-1); EXECUTE fm(0); EXECUTE fm(NULL);
-- a table that goes and comes back, in and out of a transaction
CREATE TABLE gone (id int PRIMARY KEY, v int); INSERT INTO gone VALUES (1, 1); DROP TABLE gone; CREATE TABLE gone (id int PRIMARY KEY, v int); INSERT INTO gone VALUES (1, 2); SELECT * FROM gone; BEGIN; DROP TABLE nk; CREATE TABLE nk (a int, t text); INSERT INTO nk VALUES (9, 'own'); SELECT * FROM nk; ROLLBACK; SELECT count(*), sum(a) FROM nk; DROP TABLE nk; SELECT * FROM nk;
-- conditions only VDB can check, on tables with many rows and with a list of changed rows of every size
BEGIN; DELETE FROM ch WHERE abs(id) % 20 = 2; SELECT count(*), sum(p), sum(n) FROM ch; DELETE FROM ch WHERE abs(id) % 20 = 2; WITH d AS (DELETE FROM ch WHERE abs(id) % 2000 = 3 AND q = 'q1' RETURNING *) SELECT * FROM d ORDER BY id; DELETE FROM ch WHERE abs(id) = 1203 RETURNING *; SAVEPOINT a; UPDATE ch SET q = 'new' WHERE abs(id) % 9 = 1; DELETE FROM ch WHERE upper(q) = 'NEW' AND abs(p) < 9; SELECT q, count(*), sum(p) FROM ch GROUP BY q ORDER BY q; ROLLBACK TO a; SELECT count(*), sum(p) FROM ch WHERE abs(id) > 0; ROLLBACK;
BEGIN; DELETE FROM ch WHERE abs(id) % 20 = 2; ROLLBACK; BEGIN; DELETE FROM ch WHERE abs(id) % 20 = 2; ROLLBACK; BEGIN; UPDATE ch SET p = 0 WHERE abs(id) % 20 = 2; SELECT count(*), sum(p) FROM ch; DELETE FROM ch WHERE abs(id) % 10 = 2; SELECT count(*), sum(p), min(d) FROM ch; ROLLBACK; SELECT count(*), sum(p) FROM ch WHERE abs(id) > 0;
CREATE FUNCTION del_then(int) RETURNS text LANGUAGE plpgsql AS $$ DECLARE r text; BEGIN BEGIN DELETE FROM ch WHERE abs(id) = $1; RAISE EXCEPTION 'no'; EXCEPTION WHEN raise_exception THEN NULL; END; UPDATE ch SET p = p + 1 WHERE abs(id) = $1 RETURNING ch::text INTO r; RETURN r; END $$;
BEGIN; SELECT del_then(i) FROM generate_series(41, 43) i; SELECT * FROM ch WHERE id IN (41, 42, 43) ORDER BY id; ROLLBACK;
CREATE FUNCTION seen_ch(int) RETURNS bigint LANGUAGE sql VOLATILE AS $$ SELECT count(*) FROM ch WHERE abs(id) <= 3000 AND p IS DISTINCT FROM $1 $$; BEGIN; UPDATE ch SET p = -5 WHERE id <= 2000; UPDATE ch SET p = seen_ch(-5) WHERE id IN (2100, 2200, 2300); SELECT id, p FROM ch WHERE id IN (2100, 2200, 2300) ORDER BY id; DELETE FROM ch WHERE id IN (5, 2400, 2500) AND seen_ch(-5) > 0; SELECT seen_ch(-5); ROLLBACK;
CREATE FUNCTION hide(int) RETURNS bigint LANGUAGE plpgsql VOLATILE AS $$ BEGIN DELETE FROM ch WHERE id = $1 + 1; RETURN (SELECT count(*) FROM ch WHERE abs(id) <= 6000); END $$; BEGIN; SELECT id, hide(id) FROM ch WHERE id IN (10, 11, 12, 5000) ORDER BY id; DELETE FROM ch WHERE abs(id) BETWEEN 100 AND 103 AND hide(id) > 0; SELECT id FROM ch WHERE id BETWEEN 98 AND 107 ORDER BY id; ROLLBACK;
BEGIN; CREATE FUNCTION ch_was() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO ch_was VALUES (OLD.*); RETURN NULL; END $$; CREATE TABLE ch_was (LIKE ch); CREATE TRIGGER e AFTER DELETE ON ch FOR EACH ROW EXECUTE FUNCTION ch_was(); DELETE FROM ch WHERE abs(id) % 9000 = 2; SELECT * FROM ch_was ORDER BY id; ROLLBACK;
BEGIN; DELETE FROM ch USING ty2 WHERE abs(ch.id) = ty2.id AND ty2.v > 1; SELECT count(*), sum(p) FROM ch; SET LOCAL enable_hashjoin = off; SET LOCAL enable_mergejoin = off; DELETE FROM ch USING ty2 WHERE ch.id = ty2.id + 100 AND abs(ch.p) > 1; SELECT count(*), sum(p) FROM ch; ROLLBACK; BEGIN; DELETE FROM nk WHERE upper(t) = 'N1'; SELECT * FROM nk ORDER BY a, t; ROLLBACK; SELECT count(*), sum(a) FROM nk;
BEGIN ISOLATION LEVEL SERIALIZABLE; DELETE FROM ch WHERE abs(id) % 9000 = 2; SELECT count(*), sum(p) FROM ch; ROLLBACK; BEGIN ISOLATION LEVEL REPEATABLE READ; DELETE FROM ch WHERE abs(id) % 20 = 2; UPDATE ch SET p = 1 WHERE abs(id) % 20 = 3; SELECT count(*), sum(p) FROM ch; ROLLBACK; BEGIN; DECLARE w CURSOR FOR SELECT id FROM ch WHERE abs(id) > 0; FETCH 2 FROM w; DELETE FROM ch WHERE abs(id) > 3; MOVE ALL FROM w; SELECT count(*) FROM ch; ROLLBACK;
-- DELETE of every row: undone, repeated, on top of own changes, seen by cursors, with triggers, foreign keys and RETURNING, and what comes after
CREATE TABLE del AS TABLE x; BEGIN; DELETE FROM pt; SELECT count(*) FROM pt; ROLLBACK; SELECT count(*), sum(v) FROM pt;
BEGIN; DECLARE w CURSOR FOR SELECT id FROM ty2 ORDER BY id; FETCH 2 FROM w; DECLARE d CURSOR FOR SELECT count(*), sum(v) FROM ty2; DELETE FROM ty2; SELECT count(*), sum(v) FROM ty2; SELECT count(*) FROM ty2 WHERE id = 5; SELECT * FROM ty2 WHERE v > 3 ORDER BY id LIMIT 1; FETCH 3 FROM w; MOVE ALL FROM w; FETCH d;
DELETE FROM ty2; INSERT INTO ty2 VALUES (5, 55), (6, 66); INSERT INTO ty2 SELECT i, 1 FROM generate_series(100, 1100) i; SELECT count(*), sum(v) FROM ty2; UPDATE ty2 SET v = v + 1 WHERE id < 103; DELETE FROM ty2 WHERE id = 6; INSERT INTO ty2 VALUES (5, 0); ROLLBACK;
SELECT count(*), sum(v) FROM ty2; BEGIN; UPDATE ty2 SET v = 1 WHERE id % 3 = 0; DELETE FROM ty2 WHERE id < 500; INSERT INTO ty2 VALUES (-1, 1); SAVEPOINT a; DELETE FROM ty2; SELECT count(*) FROM ty2; INSERT INTO ty2 VALUES (700, 7); SELECT * FROM ty2; ROLLBACK TO a; SELECT count(*), sum(v) FROM ty2; DELETE FROM ty2; SELECT count(*) FROM ty2; COMMIT; SELECT count(*) FROM ty2; SELECT * FROM ty2 WHERE id = 700;
INSERT INTO ty2 SELECT i, i FROM generate_series(1, 50) i; SELECT count(*), sum(v) FROM ty2; UPDATE ty2 SET id = id + 1000 WHERE id > 40; DELETE FROM ty2; SELECT count(*) FROM ty2; ANALYZE ty2; INSERT INTO ty2 VALUES (1, 1) ON CONFLICT (id) DO UPDATE SET v = 100; INSERT INTO ty2 VALUES (1, 1) ON CONFLICT (id) DO UPDATE SET v = 100; TABLE ty2;
CREATE TABLE ch_log (what text, n bigint); CREATE FUNCTION ch_gone() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO ch_log SELECT TG_WHEN || ' ' || TG_LEVEL, count(*) FROM ch; RETURN NULL; END $$; CREATE FUNCTION ch_old() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO ch_log SELECT 'old rows', count(*) FROM gone_rows; RETURN NULL; END $$;
BEGIN; CREATE TRIGGER a BEFORE DELETE ON ch FOR EACH STATEMENT EXECUTE FUNCTION ch_gone(); CREATE TRIGGER b AFTER DELETE ON ch FOR EACH STATEMENT EXECUTE FUNCTION ch_gone(); DELETE FROM ch; TABLE ch_log; ROLLBACK;
BEGIN; CREATE TRIGGER c AFTER DELETE ON ch REFERENCING OLD TABLE AS gone_rows FOR EACH STATEMENT EXECUTE FUNCTION ch_old(); DELETE FROM ch; TABLE ch_log; ROLLBACK;
BEGIN; CREATE FUNCTION ch_never() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN CASE WHEN OLD.id % 2 = 0 THEN OLD END; END $$; CREATE TRIGGER d BEFORE DELETE ON ch FOR EACH ROW EXECUTE FUNCTION ch_never(); DELETE FROM ch; SELECT count(*), sum(id::bigint) FROM ch; ROLLBACK;
BEGIN; WITH d AS (DELETE FROM ch RETURNING p) SELECT count(*), sum(p) FROM d; ROLLBACK; BEGIN; WITH d AS (DELETE FROM ch) SELECT count(*) FROM ch; SELECT count(*) FROM ch; ROLLBACK;
CREATE FUNCTION empty_ch() RETURNS bigint LANGUAGE plpgsql AS $$ DECLARE n bigint; BEGIN DELETE FROM ch; GET DIAGNOSTICS n = ROW_COUNT; BEGIN DELETE FROM f; RAISE EXCEPTION 'no'; EXCEPTION WHEN raise_exception THEN NULL; END; RETURN n; END $$; BEGIN; SELECT empty_ch(); SELECT count(*) FROM ch; SELECT count(*) FROM f; ROLLBACK; SELECT count(*) FROM ch;
BEGIN; CREATE TABLE f_child (f int REFERENCES f DEFERRABLE INITIALLY DEFERRED); INSERT INTO f_child SELECT min(id) FROM f; DELETE FROM f; COMMIT; SELECT count(*) FROM f; BEGIN ISOLATION LEVEL SERIALIZABLE; DELETE FROM f; SELECT count(*) FROM f; ROLLBACK; BEGIN ISOLATION LEVEL REPEATABLE READ; SELECT count(*) FROM f; DELETE FROM f; SELECT count(*) FROM f; ROLLBACK; SELECT count(*) FROM f;
PREPARE every AS DELETE FROM f; BEGIN; EXECUTE every; EXECUTE every; SELECT count(*) FROM f; ROLLBACK; BEGIN; DELETE FROM f; TRUNCATE f; INSERT INTO f (id) VALUES (1); DELETE FROM f; SELECT count(*) FROM f; ROLLBACK; DELETE FROM ch WHERE id > 0; SELECT count(*) FROM ch; DELETE FROM f; SELECT count(*), count(i) FROM f; INSERT INTO f (id, i) SELECT i, i FROM generate_series(1, 3) i; TABLE fq ORDER BY q;
-- names that change in VDB: tables, columns, schemas; undone, swapped, and with a new table under the old name
BEGIN; ALTER TABLE rn RENAME TO rn_old; SELECT count(*), sum(v) FROM rn_old; UPDATE rn_old SET v = 100 WHERE id < 3; CREATE TABLE rn (LIKE rn_old INCLUDING ALL); SELECT count(*) FROM rn; INSERT INTO rn SELECT id, v, w, 'copy' FROM rn_old WHERE id <= 5; SELECT * FROM rn ORDER BY id; DELETE FROM rn_old WHERE id = 4; SELECT a.id, a.v, b.v, b.t FROM rn a LEFT JOIN rn_old b USING (id) ORDER BY id; ROLLBACK; SELECT count(*), sum(v) FROM rn;
SELECT * FROM rn WHERE v = 3 ORDER BY id LIMIT 3; UPDATE rn SET v = 11 WHERE id = 13; ALTER TABLE rn RENAME TO rn_old; SELECT * FROM rn_old WHERE id IN (3, 13) ORDER BY id; SELECT * FROM rn; CREATE TABLE rn (id int PRIMARY KEY, other text); INSERT INTO rn VALUES (3, 'mine'); SELECT * FROM rn; UPDATE rn_old SET w = 0 WHERE id = 3; SELECT * FROM rn_old WHERE v = 3 ORDER BY id LIMIT 2; SELECT * FROM rn JOIN rn_old USING (id); INSERT INTO rn_old VALUES (5, 5); INSERT INTO rn VALUES (5, 'five'); DELETE FROM rn_old WHERE id = 5; INSERT INTO rn_old VALUES (5, 55, 55, 'again'); SELECT * FROM rn_old WHERE id = 5;
ALTER TABLE rn RENAME TO rn_new; ALTER TABLE rn_old RENAME TO rn; SELECT count(*), sum(v), sum(w) FROM rn; SELECT * FROM rn_new ORDER BY id; DROP TABLE rn_new; CREATE TABLE rn_new (id int); SELECT count(*) FROM rn_new;
ALTER TABLE rn RENAME v TO x; SELECT id, x FROM rn WHERE x = 4 ORDER BY id LIMIT 3; SELECT count(*), sum(x) FROM rn WHERE x + 1 = 5 AND length(t) > 2; SELECT x, count(*), sum(w) FROM rn GROUP BY x ORDER BY x; UPDATE rn SET x = x + 1 WHERE x = 4 AND id < 100; SELECT id, x, w, t FROM rn WHERE x = 5 ORDER BY id LIMIT 4; INSERT INTO rn VALUES (6, 1, 1, 'dup') ON CONFLICT (id) DO UPDATE SET x = rn.x + 1000; SELECT * FROM rn WHERE x > 1000;
BEGIN; ALTER TABLE rn RENAME x TO tmp; ALTER TABLE rn RENAME w TO x; ALTER TABLE rn RENAME tmp TO w; SELECT id, x, w FROM rn WHERE id BETWEEN 20 AND 22 ORDER BY id; SELECT count(*), sum(x), sum(w) FROM rn WHERE x > 100 AND w < 5; DELETE FROM rn WHERE abs(w) = 2; SELECT count(*), sum(x), sum(w) FROM rn; ROLLBACK; SELECT count(*), sum(x), sum(w) FROM rn;
ALTER TABLE rn RENAME id TO "Key No"; SELECT * FROM rn WHERE "Key No" IN (7, 8) ORDER BY 1; DELETE FROM rn WHERE "Key No" = 7; INSERT INTO rn VALUES (8, 8); INSERT INTO rn VALUES (7, 7, 7, 'seven'); SELECT * FROM rn WHERE "Key No" < 10 ORDER BY "Key No" DESC; SELECT count(*) FROM rn a JOIN rn b ON a."Key No" = b.x; CREATE TABLE rn_child (r int REFERENCES rn); INSERT INTO rn_child VALUES (9); INSERT INTO rn_child VALUES (9999); DELETE FROM rn WHERE "Key No" = 9;
ALTER TABLE rn DROP COLUMN t; ALTER TABLE rn ADD COLUMN t text DEFAULT 'new'; SELECT * FROM rn WHERE "Key No" BETWEEN 30 AND 32 ORDER BY 1; SELECT t, count(*) FROM rn GROUP BY t ORDER BY t; SELECT count(*) FROM rn WHERE t = 'r30'; UPDATE rn SET t = 'set' WHERE "Key No" = 30; SELECT * FROM rn WHERE "Key No" IN (30, 31) ORDER BY 1;
CREATE SCHEMA moved; ALTER TABLE rn SET SCHEMA moved; SELECT count(*), sum(x) FROM moved.rn; SELECT * FROM rn; ALTER SCHEMA moved RENAME TO moved2; SELECT count(*), sum(x) FROM moved2.rn; UPDATE moved2.rn SET x = 0 WHERE "Key No" > 490; SELECT count(*), sum(x) FROM moved2.rn;
DELETE FROM rk WHERE a = 1; ALTER TABLE rk RENAME TO rk2; ALTER TABLE rk2 RENAME a TO b; SELECT b, t, count(*) FROM rk2 GROUP BY b, t ORDER BY b; DELETE FROM rk2 WHERE ctid = (SELECT min(ctid) FROM rk2 WHERE b = 2); SELECT b, t, count(*) FROM rk2 GROUP BY b, t ORDER BY b; UPDATE rk2 SET t = 'z' WHERE b = 3; SELECT b, t, count(*) FROM rk2 GROUP BY b, t ORDER BY b; SELECT sum(b) FROM rk2;
ALTER TABLE rp RENAME v TO w; ALTER TABLE rp1 RENAME TO rp_one; SELECT count(*), sum(w) FROM rp; UPDATE rp SET w = 0 WHERE id = 3; SELECT * FROM rp_one WHERE w < 3 ORDER BY id; TRUNCATE rp; SELECT count(*) FROM rp; CREATE TABLE "RP" (id int); INSERT INTO "RP" VALUES (1); INSERT INTO rp VALUES (1, 1); SELECT * FROM "RP"; SELECT * FROM rp;
BEGIN; DELETE FROM moved2.rn; SELECT count(*) FROM moved2.rn; ROLLBACK; ALTER TABLE moved2.rn RENAME TO rn_last; DELETE FROM moved2.rn_last WHERE "Key No" > 0; SELECT count(*) FROM moved2.rn_last; TRUNCATE moved2.rn_last, rn_child; SELECT count(*) FROM moved2.rn_last;
CREATE TABLE late (id int PRIMARY KEY, a text, b int); INSERT INTO late VALUES (1, 'x', 1), (2, 'y', 2), (3, 'z', 3); UPDATE f SET v = 'q' WHERE id < 3; ALTER TABLE late DROP COLUMN a; ALTER TABLE f DROP COLUMN v CASCADE; UPDATE late SET b = 9 WHERE id = 1; DELETE FROM late WHERE id = 2; SELECT * FROM late WHERE id = 3 FOR UPDATE; INSERT INTO late VALUES (3, 3) ON CONFLICT (id) DO UPDATE SET b = 33; TABLE late ORDER BY id; UPDATE f SET i = 5 WHERE id = 1; DELETE FROM f WHERE id = 2; SELECT count(*), sum(i) FROM f; DELETE FROM f; DELETE FROM late;
SELECT count(*) FROM bare; ALTER TABLE bare RENAME TO bare2; INSERT INTO bare2 DEFAULT VALUES; SELECT count(*) FROM bare2; ALTER TABLE bare2 ADD COLUMN a int DEFAULT 4; SELECT sum(a) FROM bare2; UPDATE bare2 SET a = 5; SELECT sum(a) FROM bare2; DELETE FROM bare2; SELECT count(*) FROM bare2;
-- a batch is refused while the next ones are being written; bt has rows 1 to 20000 on the Source
CREATE TABLE late2 (LIKE bt INCLUDING ALL); BEGIN; DELETE FROM bt WHERE id > 10000; SAVEPOINT a; INSERT INTO bt SELECT 20000 - i, i FROM generate_series(1, 19000) i; ROLLBACK TO a; SELECT count(*) FROM bt; INSERT INTO bt SELECT CASE i WHEN 5 THEN 77 ELSE i + 30000 END, i FROM generate_series(1, 9000) i; ROLLBACK TO a; SELECT count(*), sum(v::bigint) FROM bt; INSERT INTO bt SELECT CASE i WHEN 5 THEN 77 WHEN 6000 THEN 30001 ELSE i + 30000 END, i FROM generate_series(1, 9000) i; ROLLBACK TO a; INSERT INTO bt SELECT CASE i WHEN 8999 THEN 78 ELSE i + 30000 END, i FROM generate_series(1, 9000) i; ROLLBACK; SELECT count(*), sum(v::bigint) FROM bt;
CREATE FUNCTION tries() RETURNS text LANGUAGE plpgsql AS $$ DECLARE n bigint; BEGIN FOR k IN 1..3 LOOP BEGIN INSERT INTO bt SELECT CASE i WHEN k * 1500 THEN k ELSE i + 40000 * k END, i FROM generate_series(1, 5000) i; EXCEPTION WHEN unique_violation THEN RAISE NOTICE 'refused %', k; END; UPDATE bt SET v = v + 1 WHERE id % 2 = k % 2; END LOOP; SELECT sum(v::bigint) INTO n FROM bt; RETURN n; END $$; BEGIN; SELECT tries(); SELECT count(*), sum(v::bigint) FROM bt; ROLLBACK; SELECT count(*), sum(v::bigint) FROM bt;
BEGIN; UPDATE bt SET v = v + 1; UPDATE bt SET v = v + 1 WHERE id % 3 = 0; SAVEPOINT a; UPDATE bt SET v = 10 / (id - 19990); ROLLBACK TO a; SELECT count(*), sum(v::bigint) FROM bt; UPDATE bt SET v = 10 / (id - 5000) WHERE id < 6000; ROLLBACK TO a; UPDATE bt SET v = v + 1 WHERE id > 100; DELETE FROM bt WHERE id % 7 = 0; SELECT count(*), sum(v::bigint) FROM bt; ROLLBACK; SELECT count(*), sum(v::bigint) FROM bt;
BEGIN; WITH a AS (UPDATE bt SET v = v + 5 WHERE id <= 4000 RETURNING id) INSERT INTO late2 SELECT id, 1 FROM a; INSERT INTO late2 SELECT id + 50000, v FROM bt; INSERT INTO bt SELECT id + 50000, v FROM bt; SELECT count(*), sum(v::bigint) FROM bt; SELECT count(*), sum(v::bigint) FROM late2; COMMIT; UPDATE bt SET id = id + 100000; SELECT count(*), min(id), max(id) FROM bt; UPDATE bt SET v = 0 FROM late2 WHERE late2.id + 100000 = bt.id; SELECT count(*), sum(v::bigint) FROM bt;
