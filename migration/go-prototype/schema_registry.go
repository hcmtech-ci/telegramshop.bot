package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
)

const financeShopSchema = "979ddd9b3e47a8636c7d8d88938bcdff3e33f80e16f9a69c40dfb9a2b7d1ab24"
const provisioningShopSchema = "9c9fc05f07469dde6db1b06a221096f5681a6a1ce6e416d4b8e65c3fda1f9e80"
const panelShopSchema = "6ae62c2a329e408c3e32fc757489ae9a226a5970f5a6e68693aee51d026ee25d"
const provisioningTargetShopSchema = "bbe73fd9c159f2b52949307969dcee244009b801ec8f635ae124bd443ed3e7e8"
const panelMonitoringShopSchema = "77b73be7781a42afab4d82ef551c92866e413274090057801371cd52bfbe7f5e"
const panelAlertShopSchema = "b82ca3396c6c81b5e1f57d2cd8c91335d2a68a40d64a493df892c066fac815bf"
const telegramShopSchema = "6fe062aaa07b32c116cfd7750dda626dcd63bc429513a1af34a8ea7441068fad"
const freeKeyShopSchema = "4c3a619899339c182fe8dd504f43d9967c4ceb056419d56c97251e7d622d3e83"
const telegramOperationsShopSchema = "4f3994529b3c7de748a9b8856cb65dbd78099f789dd8b14916ee95b53006f7e0"

type schemaVersion struct {
	version     int
	fingerprint string
}

var supportedSchemas = map[string][]string{
	"shop.sqlite3":  {pythonShopSchema, pythonShopSchema, financeShopSchema, provisioningShopSchema, panelShopSchema, provisioningTargetShopSchema, panelMonitoringShopSchema, panelAlertShopSchema, telegramShopSchema, freeKeyShopSchema, telegramOperationsShopSchema},
	"admin.sqlite3": {pythonAdminSchema, pythonAdminSchema},
}

type schemaReader interface {
	queryer
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func identifySchema(ctx context.Context, db schemaReader, name string) (schemaVersion, error) {
	var result schemaVersion
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&result.version); err != nil {
		return result, err
	}
	supported := supportedSchemas[name]
	if result.version < 0 || result.version >= len(supported) {
		return result, fmt.Errorf("unsupported %s schema version %d", name, result.version)
	}
	rows, err := catalog(ctx, db, "main")
	if err != nil {
		return result, err
	}
	result.fingerprint = schemaFingerprint(rows)
	if result.fingerprint != supported[result.version] {
		return result, fmt.Errorf("unknown %s schema fingerprint for version %d", name, result.version)
	}
	return result, nil
}

func registeredPair(ctx context.Context, dir string, validate bool) (map[string]schemaVersion, error) {
	pair := make(map[string]schemaVersion, len(databaseNames))
	for _, name := range databaseNames {
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "ro"))
		if err != nil {
			return nil, err
		}
		entry, err := identifySchema(ctx, db, name)
		if err == nil && validate {
			err = integrity(ctx, db, "main")
		}
		db.Close()
		if err != nil {
			return nil, err
		}
		pair[name] = entry
	}
	return pair, nil
}

func pairFingerprints(pair map[string]schemaVersion) map[string]string {
	result := make(map[string]string, len(pair))
	for name, entry := range pair {
		result[name] = entry.fingerprint
	}
	return result
}

// Only staging databases are passed here by restore. The caller chooses the
// target from the already validated live pair, so restore never downgrades it.
func advanceStagedPair(ctx context.Context, stage string, from, target map[string]schemaVersion) error {
	for _, name := range databaseNames {
		if from[name].version > target[name].version {
			return fmt.Errorf("archive %s schema %d is newer than local schema %d; upgrade the app before restoring", name, from[name].version, target[name].version)
		}
		if from[name].version == target[name].version {
			continue
		}
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(stage, name), "rw"))
		if err != nil {
			return err
		}
		if target[name].version == 10 {
			err = migrateTelegram(ctx, db)
		} else if target[name].version == 9 {
			err = migrateTelegramVersion(ctx, db, 8)
			if err == nil {
				err = migrateTelegramVersion(ctx, db, 9)
			}
		} else if target[name].version == 8 {
			err = migrateTelegramVersion(ctx, db, 8)
		} else if target[name].version == 7 {
			err = migratePanelMonitoring(ctx, db)
		} else if target[name].version == 6 {
			err = migratePanelMonitoringV6(ctx, db)
		} else if target[name].version == 4 {
			err = migratePanelAuth(ctx, db)
		} else if target[name].version == 3 {
			err = migrateProvisioning(ctx, db)
		} else if target[name].version == 2 {
			err = migrateFinance(ctx, db)
		} else {
			err = migratePythonBaseline(ctx, db, target[name].fingerprint)
		}
		db.Close()
		if err != nil {
			return fmt.Errorf("forward migration of %s failed: %w", name, err)
		}
	}
	after, err := registeredPair(ctx, stage, true)
	if err != nil {
		return err
	}
	for name, entry := range target {
		if after[name] != entry {
			return errors.New("forward migration did not produce the required schema pair")
		}
	}
	return nil
}

func stageRegisteredBackup(ctx context.Context, dir, key, token string, expected map[string]string) (map[string]schemaVersion, error) {
	manifest := make(map[string]string, len(databaseNames))
	if err := readBackup(key, token, expected, dir, manifest); err != nil {
		return nil, fmt.Errorf("invalid encrypted backup or manifest: %w", err)
	}
	pair, err := registeredPair(ctx, dir, true)
	if err != nil {
		return nil, err
	}
	for name, entry := range pair {
		if manifest[name] != entry.fingerprint {
			return nil, fmt.Errorf("%s archive schema differs from its manifest", name)
		}
	}
	return pair, nil
}
