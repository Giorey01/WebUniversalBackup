-- Cloud accounts copied with rclone. config_sealed is the rclone config of the
-- account (tokens, obscured passwords) sealed with the master key; state is the
-- pending question while connecting.
CREATE TABLE cloud_accounts (
    id             TEXT PRIMARY KEY,
    user_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    provider       TEXT NOT NULL,
    status         TEXT NOT NULL DEFAULT 'connecting' CHECK (status IN ('connecting', 'ready')),
    config_sealed  BLOB,
    state          TEXT NOT NULL DEFAULT '',
    folder         TEXT NOT NULL DEFAULT '',
    created_at     TEXT NOT NULL,
    last_backup_at TEXT,
    UNIQUE (user_id, name)
);
