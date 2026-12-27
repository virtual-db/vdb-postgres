\set ON_ERROR_STOP 0
\set VERBOSITY verbose
\set SHOW_CONTEXT never
\pset null '~'
SET timezone = 'UTC';
\echo === reads
SELECT count(*), sum(total) FROM orders;
SELECT * FROM customers WHERE id IN (3, 7, 250) ORDER BY id;
SELECT id, status FROM orders ORDER BY id DESC LIMIT 3;
\echo === update, delete, insert on Source rows
UPDATE orders SET status = 'zz' WHERE id IN (2999, 5) RETURNING id, status, total;
DELETE FROM orders WHERE id = 3000 RETURNING *;
INSERT INTO orders VALUES (5000, 1, 'aa', 9.99, '2026-02-02', NULL, '{"k":1}') RETURNING id;
SELECT id, status FROM orders ORDER BY id DESC LIMIT 4;
SELECT what FROM audit ORDER BY n;
SELECT status, count(*), sum(total), min(created) FROM orders GROUP BY 1 ORDER BY 1;
\echo === index order merges both layers
SET enable_seqscan = off; SET enable_sort = off;
SELECT status, created, id FROM orders WHERE status >= 'ship' ORDER BY status, created DESC LIMIT 5;
SELECT status, created, id FROM orders ORDER BY status DESC, created LIMIT 3;
SELECT status, created, id FROM orders ORDER BY status, created DESC LIMIT 3;
SELECT count(*) FROM orders WHERE customer_id = 1;
RESET enable_seqscan; RESET enable_sort;
\echo === unique and foreign keys against Source rows
INSERT INTO customers VALUES (5, 'new@x.com');
INSERT INTO customers VALUES (900, 'user9@x.com');
UPDATE customers SET email = 'user10@x.com' WHERE id = 11;
INSERT INTO orders VALUES (6000, 777, 'x');
DELETE FROM customers WHERE id = 20;
SELECT count(*) FROM orders WHERE customer_id = 20;
INSERT INTO customers VALUES (20, 'user20@x.com', 'again');
SELECT * FROM customers WHERE email = 'user20@x.com';
\echo === upsert on a Source row, a Delta row and a new row
INSERT INTO customers VALUES (3, 'x', 'up'), (20, 'y', 'up'), (901, 'z', 'up')
  ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name || ' ' || customers.name RETURNING *;
INSERT INTO customers VALUES (902, 'user4@x.com') ON CONFLICT (email) DO NOTHING RETURNING id;
INSERT INTO customers VALUES (3, 'a'), (3, 'b') ON CONFLICT (id) DO UPDATE SET name = 'twice';
MERGE INTO customers c USING (VALUES (4, 'm4'), (903, 'm903')) v(id, n) ON c.id = v.id
  WHEN MATCHED THEN UPDATE SET name = v.n WHEN NOT MATCHED THEN INSERT VALUES (v.id, v.n, v.n) RETURNING merge_action(), c.*;
\echo === a statement never sees its own writes
INSERT INTO customers SELECT id + 1000, 'c' || email, name FROM customers WHERE id < 5;
WITH u AS (UPDATE customers SET tier = 'w' WHERE id = 1 RETURNING tier) SELECT (SELECT tier FROM u), tier FROM customers WHERE id = 1;
UPDATE orders SET id = id + 100000 WHERE id < 4;
SELECT id FROM orders WHERE id > 100000 ORDER BY id;
\echo === savepoints and exception blocks
BEGIN;
UPDATE customers SET name = 'a' WHERE id = 50; SAVEPOINT s;
UPDATE customers SET name = 'b' WHERE id = 50; DELETE FROM customers WHERE id = 51; ROLLBACK TO s;
SELECT id, name FROM customers WHERE id IN (50, 51) ORDER BY id;
DO $$BEGIN BEGIN DELETE FROM customers WHERE id = 52; RAISE 'x'; EXCEPTION WHEN OTHERS THEN NULL; END; UPDATE customers SET name = 'do' WHERE id = 53; END$$;
SELECT id, name FROM customers WHERE id IN (50, 51, 52, 53) ORDER BY id;
ROLLBACK;
SELECT id, name FROM customers WHERE id IN (50, 53) ORDER BY id;
\echo === cursors keep the state they opened with
BEGIN;
DECLARE c CURSOR FOR SELECT id, name FROM customers WHERE id IN (60, 61) ORDER BY id;
FETCH 1 FROM c; UPDATE customers SET name = 'later' WHERE id = 61; FETCH 1 FROM c;
COMMIT;
\echo === tables without a key, joins, windows
UPDATE nokey SET b = 'changed' WHERE b = 'b7'; DELETE FROM nokey WHERE a = 1; SELECT * FROM nokey ORDER BY a, b;
SELECT c.id, count(o.*), max(o.total) FROM customers c LEFT JOIN orders o ON o.customer_id = c.id WHERE c.id < 6 GROUP BY 1 ORDER BY 1;
SELECT id, rank() OVER (ORDER BY total DESC) FROM orders ORDER BY 2, 1 LIMIT 3;
\echo === DDL
ALTER TABLE customers ADD COLUMN score int DEFAULT 7;
SELECT id, name, score FROM customers WHERE id IN (1, 5, 903) ORDER BY id; UPDATE customers SET score = score + 1 WHERE id = 5 RETURNING *;
CREATE UNIQUE INDEX ON customers (name) WHERE name = 'again';
CREATE TABLE widgets (id serial PRIMARY KEY, n text UNIQUE); INSERT INTO widgets(n) VALUES ('a'), ('b'); INSERT INTO widgets(n) VALUES ('a');
ALTER TABLE widgets ADD CHECK (n <> 'q'); INSERT INTO widgets(n) VALUES ('q');
CREATE TEMP TABLE tt AS SELECT * FROM widgets; SELECT * FROM tt ORDER BY id;
SELECT conname, contype FROM pg_constraint WHERE conrelid = 'orders'::regclass ORDER BY 1;
SELECT indexdef FROM pg_indexes WHERE tablename = 'orders' ORDER BY 1;
