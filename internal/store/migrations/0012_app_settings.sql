-- Server-wide settings the admin changes in the app (for example the OAuth
-- apps of cloud services); secret values are sealed with the master key.
CREATE TABLE app_settings (
    key        TEXT PRIMARY KEY,
    value      BLOB NOT NULL,
    updated_at TEXT NOT NULL
);
