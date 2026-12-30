-- The roles and database of the oracle, on the Source and on the reference.
CREATE ROLE vdb_svc LOGIN BYPASSRLS PASSWORD 'svcpassword';
GRANT pg_read_all_data TO vdb_svc;
CREATE ROLE app LOGIN PASSWORD 'apppassword';
CREATE DATABASE app OWNER app;
