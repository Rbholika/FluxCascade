-- Roles are bits of a bigint mask (D13). Usable bits are 0..62 (bit 63 reserved
-- because bigint is signed); the gateway rejects a mask with bit 63 set.
CREATE TABLE IF NOT EXISTS roles (
  bit         smallint PRIMARY KEY CHECK (bit BETWEEN 0 AND 62),
  name        text UNIQUE NOT NULL,
  description text NOT NULL DEFAULT ''
);
