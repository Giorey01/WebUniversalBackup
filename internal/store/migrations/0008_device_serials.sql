-- A device can be tied to the phone's hardware id (Android serial, iPhone UDID),
-- so a detector that sees the phone finds its device.
ALTER TABLE devices ADD COLUMN serial TEXT;
CREATE UNIQUE INDEX devices_user_serial ON devices (user_id, serial) WHERE serial IS NOT NULL;

-- Android phones paired with the server over Wi-Fi, and who paired them. The
-- server only connects to these, and shows each only to its owner.
CREATE TABLE paired_phones (
    serial    TEXT NOT NULL,
    user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    paired_at TEXT NOT NULL,
    PRIMARY KEY (serial, user_id)
);
