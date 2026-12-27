CREATE TABLE t (id int PRIMARY KEY, v varchar(50), n int);
CREATE TABLE u (id int PRIMARY KEY, k int, CONSTRAINT u_k UNIQUE (k));
