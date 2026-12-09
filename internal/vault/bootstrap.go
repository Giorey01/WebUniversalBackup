package vault

import (
	"context"
	"errors"
	"fmt"
)

// SettingsStore keeps a value sealed with the master key, to recognize the right key.
type SettingsStore interface {
	GetSetting(ctx context.Context, key string) ([]byte, error)
	SetSetting(ctx context.Context, key string, value []byte) error
}

const checkKey = "master_key_check"

// OpenOrCreate loads the master key at path, creating it on first start (created
// is then true). The store keeps a value sealed with the key, so a missing or
// wrong key file is an error instead of a silently new key that cannot open the
// existing backups. notFound is the store's "no such setting" error.
func OpenOrCreate(ctx context.Context, path string, st SettingsStore, notFound error) (v *Vault, created bool, err error) {
	check, err := st.GetSetting(ctx, checkKey)
	if err != nil && !errors.Is(err, notFound) {
		return nil, false, err
	}
	hasCheck := err == nil
	v, err = Load(path)
	switch {
	case errors.Is(err, ErrNoKeyFile) && hasCheck:
		return nil, false, fmt.Errorf("master key file %s is missing, but this database was set up with one: "+
			"restore the file from your backup (without it the backups cannot be decrypted)", path)
	case errors.Is(err, ErrNoKeyFile):
		if v, err = Create(path); err != nil {
			return nil, false, fmt.Errorf("create master key: %w", err)
		}
		created = true
	case err != nil:
		return nil, false, err
	}
	if hasCheck {
		if _, err := v.Open(check, checkKey); err != nil {
			return nil, false, fmt.Errorf("master key file %s does not match this database", path)
		}
		return v, created, nil
	}
	return v, created, st.SetSetting(ctx, checkKey, v.Seal([]byte("ok"), checkKey))
}
