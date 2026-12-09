-- How an upload is stored: encrypted snapshots (restic) or plain files.
ALTER TABLE uploads ADD COLUMN mode TEXT NOT NULL DEFAULT 'encrypted'
    CHECK (mode IN ('encrypted', 'plain'));

-- Plain storage: one row per file kept, with its checksum.
CREATE TABLE library_files (
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device     TEXT NOT NULL,
    path       TEXT NOT NULL,
    size       INTEGER NOT NULL,
    mtime      TEXT NOT NULL,
    sha256     TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    versions   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, device, path)
);

-- Older copies of files that changed. Never deleted automatically.
CREATE TABLE library_versions (
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device      TEXT NOT NULL,
    path        TEXT NOT NULL,
    stored_path TEXT NOT NULL,
    size        INTEGER NOT NULL,
    mtime       TEXT NOT NULL,
    sha256      TEXT NOT NULL,
    archived_at TEXT NOT NULL
);
CREATE INDEX library_versions_file ON library_versions(user_id, device, path);
