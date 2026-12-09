-- Server-wide settings, such as the master key check value.
CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value BLOB NOT NULL
);

-- One restic repository per user. The password is sealed with the master key.
CREATE TABLE repositories (
    user_id         TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    password_sealed BLOB NOT NULL,
    created_at      TEXT NOT NULL,
    initialized_at  TEXT,
    size_bytes      INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE uploads (
    id          TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status      TEXT NOT NULL CHECK (status IN ('open', 'committed', 'aborted', 'expired', 'done')),
    device_name TEXT NOT NULL,
    job_id      TEXT,
    created_at  TEXT NOT NULL,
    expires_at  TEXT NOT NULL
);
CREATE INDEX uploads_user ON uploads(user_id, created_at);
CREATE INDEX uploads_status ON uploads(status, expires_at);

CREATE TABLE upload_files (
    id            TEXT PRIMARY KEY,
    upload_id     TEXT NOT NULL REFERENCES uploads(id) ON DELETE CASCADE,
    path          TEXT NOT NULL,
    size          INTEGER NOT NULL,
    received      INTEGER NOT NULL DEFAULT 0,
    modified_at   TEXT,
    status        TEXT NOT NULL CHECK (status IN ('pending', 'complete', 'rejected')),
    reject_reason TEXT,
    UNIQUE (upload_id, path)
);
