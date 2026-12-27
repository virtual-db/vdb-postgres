INSERT INTO acct SELECT g, 1000 FROM generate_series(1, 40) g;
INSERT INTO hits SELECT g, 10 FROM generate_series(1, 15) g;
INSERT INTO parent SELECT g, 'old' FROM generate_series(1, 20) g;
INSERT INTO child (parent) SELECT 1 + g % 10 FROM generate_series(1, 50) g;
INSERT INTO pet SELECT 1 + g % 20 FROM generate_series(1, 60) g;
INSERT INTO usr SELECT g, 'u' || g FROM generate_series(1, 40) g;
INSERT INTO job SELECT g FROM generate_series(1, 3000) g;
INSERT INTO doc SELECT s, w, true FROM generate_series(1, 6) s, generate_series(1, 3) w;
DO $$ BEGIN FOR i IN 1..12 LOOP EXECUTE format('INSERT INTO slot_%s SELECT g FROM generate_series(1, 60) g', i); END LOOP; END $$;
