-- When a photo or video was taken, read from its metadata after it was stored:
-- NULL not read yet, '' read but no date in the file.
ALTER TABLE library_files ADD COLUMN taken_at TEXT;
