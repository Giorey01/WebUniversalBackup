-- A disabled user cannot sign in, and its sessions and tokens stop working.
ALTER TABLE users ADD COLUMN disabled_at TEXT;
