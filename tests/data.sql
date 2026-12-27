SET timezone = 'UTC';
ALTER TABLE orders DISABLE TRIGGER t;
INSERT INTO customers SELECT i, 'user' || i || '@x.com', CASE WHEN i % 7 = 0 THEN NULL ELSE 'Name ' || i END, CASE WHEN i % 10 = 0 THEN 'pro' ELSE 'free' END FROM generate_series(1, 200) i;
INSERT INTO orders SELECT i, 1 + i % 200, (ARRAY['new','paid','shipped','refunded'])[1 + i % 4], i * 1.25, '2026-01-01'::timestamptz + i * interval '1 hour', ARRAY['t' || i % 3], jsonb_build_object('n', i) FROM generate_series(1, 3000) i;
INSERT INTO nokey SELECT i % 5, 'b' || i FROM generate_series(1, 20) i;
ALTER TABLE orders ENABLE TRIGGER t;
ANALYZE;
