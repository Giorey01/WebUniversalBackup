-- Plain storage imports in progress. A row is written before any file is moved
-- and removed in the same transaction that records the result, so after a crash
-- the server can tell which step was reached and finish or undo it.
CREATE TABLE library_pending (
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device       TEXT NOT NULL,
    path         TEXT NOT NULL,
    size         INTEGER NOT NULL,
    mtime        TEXT NOT NULL,
    sha256       TEXT NOT NULL,
    temp_path    TEXT NOT NULL,           -- relative to the device folder
    version_path TEXT NOT NULL DEFAULT '', -- where the previous copy goes, if any
    old_size     INTEGER NOT NULL DEFAULT 0,
    old_mtime    TEXT NOT NULL DEFAULT '',
    old_sha256   TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL,
    PRIMARY KEY (user_id, device, path)
);
