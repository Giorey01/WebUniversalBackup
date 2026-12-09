-- What the user chose for the last phone backup of a device (sections, storage
-- mode, photo layout), as JSON; NULL until the first one.
ALTER TABLE devices ADD COLUMN backup_prefs TEXT;
