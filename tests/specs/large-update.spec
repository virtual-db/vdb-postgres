# A statement that changes many rows, while another session changes one further on. VDB skips
# the look into its list of changed rows as long as nobody else has added to it, so this is
# where a change of the other session could get lost. The expected output is plain PostgreSQL's.
setup
{
  CREATE TABLE t (id int PRIMARY KEY, v int NOT NULL, w text);
  INSERT INTO t SELECT i, i, 'w' FROM generate_series(1, 400) i;
}
teardown { DROP TABLE t; }

session a
step ab { BEGIN; }
step ar { BEGIN ISOLATION LEVEL REPEATABLE READ; SELECT count(*) FROM t; }
step ah { UPDATE t SET v = v + 1000 WHERE id <= 250; }
step au { UPDATE t SET v = v + 1000; }
step ax { SAVEPOINT x; UPDATE t SET v = v + 5 WHERE id <= 250; ROLLBACK TO x; }
step ad { DELETE FROM t WHERE abs(v) > 0; }
step ae { UPDATE t SET v = v + 1000 WHERE v % 100 <> 10; }
step aq { SELECT count(*), sum(v), min(v) FROM t; }
step ac { COMMIT; }

session b
step bb { BEGIN; }
step bl { UPDATE t SET w = 'b' WHERE id = 150; }
step bu { UPDATE t SET v = v + 10 WHERE id = 300; }
step bd { DELETE FROM t WHERE id = 300; }
step bi { DELETE FROM t WHERE id = 300; INSERT INTO t VALUES (300, 7); }
step bs { SELECT v FROM t WHERE id = 300 FOR UPDATE; }
step bm { UPDATE t SET v = v + 10 WHERE id > 290; }
step bq { SELECT count(*), sum(v), min(v) FROM t; }
step bc { COMMIT; }
step ba { ROLLBACK; }

# a waits at row 150, b goes on to row 300
permutation bb bl ab au bu bc aq ac bq
permutation bb bl ab au bd bc aq ac bq
permutation bb bl ab au bi bc aq ac bq
permutation bb bl ab au bm bc aq ac bq
permutation bb bl ab au bs bc aq ac bq
permutation bb bl ab au bu ba aq ac bq
permutation bb bl ab ae bu bc aq ac bq
permutation bb bl ab ad bu bc aq ac bq
permutation bb bl ab ad bd bc aq ac bq
permutation bb bl ab ad bi bc aq ac bq
permutation bb bl ab ad bu ba aq ac bq
permutation bb bl ar au bu bc ac bq
permutation bb bl ar au bu ba aq ac bq
# b comes between two statements of a, or after a part that a took back
permutation ab ah bu au aq ac bq
permutation ab ah bd au aq ac bq
permutation ab ah bm ad aq ac bq
permutation ab ah bb bu au bc aq ac bq
permutation ab ah bb bd ad ba aq ac bq
permutation ab ax bl bu au aq ac bq
permutation ar ah bu au ac bq
