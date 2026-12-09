-- Devices a user backs up. The name stays fixed: it labels encrypted snapshots
-- (restic host) and names the plain storage folder.
CREATE TABLE devices (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    platform     TEXT NOT NULL DEFAULT 'unknown'
                 CHECK (platform IN ('unknown', 'android', 'ios', 'ipados', 'browser')),
    model        TEXT NOT NULL DEFAULT '',
    os_version   TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL,
    last_seen_at TEXT,
    UNIQUE (user_id, name)
);

-- Devices already known from uploads and plain storage.
INSERT OR IGNORE INTO devices (id, user_id, name, created_at, last_seen_at)
SELECT lower(hex(randomblob(16))), user_id, device_name, MIN(created_at), MAX(created_at)
FROM uploads GROUP BY user_id, device_name;
INSERT OR IGNORE INTO devices (id, user_id, name, created_at, last_seen_at)
SELECT lower(hex(randomblob(16))), user_id, device, MIN(created_at), MAX(updated_at)
FROM library_files GROUP BY user_id, device;
