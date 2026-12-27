CREATE TABLE customers (id int PRIMARY KEY, email text NOT NULL UNIQUE, name text, tier text DEFAULT 'free');
CREATE TABLE orders (id bigint PRIMARY KEY, customer_id int NOT NULL REFERENCES customers ON DELETE CASCADE,
                     status text NOT NULL, total numeric(10,2), created timestamptz, tags text[], doc jsonb);
CREATE INDEX orders_status ON orders (status, created DESC);
CREATE INDEX orders_customer ON orders (customer_id);
CREATE TABLE nokey (a int, b text);
CREATE TABLE audit (n int GENERATED ALWAYS AS IDENTITY, what text);
CREATE FUNCTION log_order() RETURNS trigger LANGUAGE plpgsql AS
  $$BEGIN INSERT INTO audit(what) VALUES (TG_OP || ' ' || coalesce(NEW.id, OLD.id) || ' ' || coalesce(NEW.status, '-')); RETURN NULL; END$$;
CREATE TRIGGER t AFTER INSERT OR UPDATE OR DELETE ON orders FOR EACH ROW EXECUTE FUNCTION log_order();
