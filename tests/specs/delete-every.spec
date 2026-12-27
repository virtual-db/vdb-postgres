# DELETE of every row, against other sessions that read, change, lock, insert or delete rows of the table.
# VDB does it in one step when it can. The expected output is plain PostgreSQL's.
setup
{
  CREATE TABLE t (id int PRIMARY KEY, v int NOT NULL);
  INSERT INTO t SELECT i, i FROM generate_series(1, 5) i;
}
teardown { DROP TABLE t; }

session a
step ab { BEGIN; }
step ar { BEGIN ISOLATION LEVEL REPEATABLE READ; SELECT count(*) FROM t; }
step as { BEGIN ISOLATION LEVEL SERIALIZABLE; SELECT count(*) FROM t; }
step ad { DELETE FROM t; }
step ax { SAVEPOINT x; DELETE FROM t; ROLLBACK TO x; }
step aq { SELECT count(*), sum(v) FROM t; }
step au { UPDATE t SET v = v + 100 WHERE id = 2; }
step ai { INSERT INTO t VALUES (3, 33); }
step ac { COMMIT; }
step aa { ROLLBACK; }

session b
step bb { BEGIN; }
step br { BEGIN ISOLATION LEVEL REPEATABLE READ; SELECT count(*), sum(v) FROM t; }
step bs { BEGIN ISOLATION LEVEL SERIALIZABLE; SELECT count(*) FROM t; }
step bq { SELECT count(*), sum(v) FROM t; }
step bu { UPDATE t SET v = v + 10 WHERE id = 1; }
step bk { UPDATE t SET id = 11 WHERE id = 1; }
step bo { DELETE FROM t WHERE id = 1; }
step bd { DELETE FROM t; }
step bi { INSERT INTO t VALUES (6, 6); }
step bj { INSERT INTO t VALUES (4, 44); }
step bn { INSERT INTO t VALUES (4, 44) ON CONFLICT (id) DO UPDATE SET v = t.v + 1000; }
step bl { SELECT * FROM t WHERE id = 2 FOR UPDATE; }
step bh { SELECT * FROM t WHERE id = 2 FOR KEY SHARE; }
step bw { SELECT id FROM t ORDER BY id FOR UPDATE SKIP LOCKED; }
step bc { COMMIT; }
step ba { ROLLBACK; }

# the other session comes second
permutation ab ad br ac bq bc bq
permutation ab ad bu ac bq
permutation ab ad bu aa bq
permutation ab ad bo ac bq
permutation ab ad bd ac bq
permutation ab ad bd aa bq
permutation ab ad bi ac bq
permutation ab ad bj ac bq
permutation ab ad bj aa bq
permutation ab ad bn ac bq
permutation ab ad bn aa bq
permutation ab ad bl ac
permutation ab ad bh aa
permutation ab ad bw ac
permutation ab ad ai bj ac bq
permutation br ab ad ac bu bc
permutation br ab ad ac bi bq bc bq
permutation br ab ad ac bd ba bq
permutation bs ab ad ac bu ba
# and first
permutation bb bu ab ad bc aq ac bq
permutation bb bu ab ad ba aq ac bq
permutation bb bk ab ad bc aq ac bq
permutation bb bo ab ad bc aq ac bq
permutation bb bi ab ad bc aq ac bq
permutation bb bj ab ad aa
permutation bb bl ab ad bc aq ac
permutation bb bh ab ad ba aq ac
permutation ar bu ad aa
permutation ar bo ad aa
permutation ar bi ad aq ac bq
permutation as bi ad aq ac bq
permutation bb bu ar ad bc aa bq
# savepoints and own changes
permutation ab ax bu aq ac bq
permutation ab ax ad bu ac bq
permutation ab au ad aq ai aq ac bq
permutation bu ab ad aq bq ac bq
permutation ab ad ac bi bj ab ad aq ac bq
permutation ab ad ai ad aq aa bq
