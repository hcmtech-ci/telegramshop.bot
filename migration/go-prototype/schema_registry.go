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
const serverGroupsShopSchema = "dfbdd820abf70cf9bc37ee8515b985a16e2daa54aa0ccbab5b5e333644a050be"
const cleanupReviewShopSchema = "260c2b0e28973f06f181ad1ab11c2fb4dcc262bced4ace370b353cf5cb33fd3a"
const groupPlansShopSchema = "9a69a6283cea0f1eabe35170df238b1bb302db6a4bbce17a20f284d7ac34798b"
const automationShopSchema = "b71f21bab8df63732672e14096e438fed5c331277698b5440e71c696c83c0bd1"
const panelSyncShopSchema = "fb200831e61b849e0d0a20b17d8dcb63496dfe97539e989b6ec28b5bb03acf51"
const transferReviewShopSchema = "2ad711a6331e9f23ad8d23925bc4468d8596a114ac247640010e4eb39e2adf5d"
const keyRetentionShopSchema = "1103f66aa95a35d88016f6a2ac5c0a26eeb6b785981631f048d16072b5a15ea0"
const capacityAlertsShopSchema = "d0ecb57d161c13d35058da1e88d5b48fc3e39d661dab82a829662bf7eabdeaeb"
const allocationControlsShopSchema = "24027020faafb386dbfa90dc4aff06e8d5e06cbff62f54257b347dd3718017b2"
const allocationShopSchema = "d60041f7127b4ff9f372db9eef293dd9717c95a1ad43971e360d03997cdfd4c1"
const capacityShopSchema = "11eadfc08083e877f8687a2e5f4daf4c3899522c875ad01c2d30288870bd95f1"

type schemaVersion struct {
	version     int
	fingerprint string
}

var supportedSchemas = map[string][]string{
	"shop.sqlite3":  {pythonShopSchema, pythonShopSchema, financeShopSchema, provisioningShopSchema, panelShopSchema, provisioningTargetShopSchema, panelMonitoringShopSchema, panelAlertShopSchema, telegramShopSchema, freeKeyShopSchema, telegramOperationsShopSchema, serverGroupsShopSchema, capacityShopSchema, allocationShopSchema, allocationControlsShopSchema, capacityAlertsShopSchema, keyRetentionShopSchema, cleanupReviewShopSchema, groupPlansShopSchema, automationShopSchema, automationShopSchema, panelSyncShopSchema, transferReviewShopSchema, "82c95d92dd393a83f0925791728467a0873196964b094965a351ac878cd99270", "c76292cc6e6ea79280baac7d59c0e5f1bc71a0e672b8d97f21534e71a50d295d", "b73c3e98cd814efc8dd2e1c86cfe5bd2895d1bbe27421839fdbbe31520719527", "b62a5854dd8e0745e0ec6f48ff2dfba326654d3d38f291961c24b079a64ae360", "37a49e39a1d36735200773e49e5487b81107e3340f9a64edad443807e4ff8401", "7632b258b90b0b081a3d3bb0f9d00f6aa6da3d8a69fd6ec5d3e3d243257575aa", "b98ef52c5f4920c234e6ac70d3240c6246f75707c4a63c7d2a9ac56651cae40d"},
	"admin.sqlite3": {pythonAdminSchema, pythonAdminSchema},
}

// The current Python baseline already contains the two additive monitoring
// columns that older Go schema versions add at versions 6 and 7. Keep this
// separately fingerprinted lineage explicit at each version; unknown hashes
// remain rejected.
var schemaAliases = map[string]map[int][]string{
	"shop.sqlite3": {
		0: {"c5be4bad566b41ef6725ffec5ba1912e56751fcb29e06b561adad0cbc656bd51"},
		1: {"c5be4bad566b41ef6725ffec5ba1912e56751fcb29e06b561adad0cbc656bd51"},
		2: {"74278c5522377ccdb6fb209478dfc0f60652fbb2d55c5bc4e93200db1b78fc9c"},
		3: {"90039c077aa274ae442cfe480ac3555216260f19ffe0680ec3503fd386286352"},
		4: {"e90d5ae2c6bbfefc544352ec19cd4b558295bef9b9d0850e388479d2231386a0"},
		5: {"da520083754ccd77a0336843ca7e79a57760793fbaeb57491676b2dd11aca341"},
		6: {"c4d227e297b5ebb775054b8519495ef96205d4a484540d693e9c18324c3f03c2"},
	},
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
	if !registeredSchemaFingerprint(name, result.version, result.fingerprint) {
		return result, fmt.Errorf("unknown %s schema fingerprint for version %d: %s", name, result.version, result.fingerprint)
	}
	return result, nil
}

func registeredSchemaFingerprint(name string, version int, fingerprint string) bool {
	if version < 0 || version >= len(supportedSchemas[name]) {
		return false
	}
	if supportedSchemas[name][version] == fingerprint {
		return true
	}
	for _, alias := range schemaAliases[name][version] {
		if alias == fingerprint {
			return true
		}
	}
	return false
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
		if target[name].version == 29 {
			err = migrateUnlimitedTerms(ctx, db)
		} else if target[name].version == 28 {
			err = migrateRenewalPlans(ctx, db)
		} else if target[name].version == 27 {
			err = migrateBotSettings(ctx, db)
		} else if target[name].version == 26 {
			err = migrateSystemSettings(ctx, db)
		} else if target[name].version == 25 {
			err = migrateConsoleHistory(ctx, db)
		} else if target[name].version == 24 {
			err = migrateRecovery(ctx, db)
		} else if target[name].version == 23 {
			err = migrateHealth(ctx, db)
		} else if target[name].version == 22 {
			err = migrateTransferReviews(ctx, db)
		} else if target[name].version == 21 {
			err = migratePanelSync(ctx, db)
		} else if target[name].version == 20 {
			err = migrateAutomation(ctx, db)
		} else if target[name].version == 19 {
			err = migrateAutomation(ctx, db)
		} else if target[name].version == 18 {
			err = migrateGroupPlans(ctx, db)
		} else if target[name].version == 17 {
			err = migrateCleanupReview(ctx, db)
		} else if target[name].version == 16 {
			err = migrateKeyRetention(ctx, db)
		} else if target[name].version == 15 {
			err = migrateCapacityAlerts(ctx, db)
		} else if target[name].version == 14 {
			err = migrateAllocationControls(ctx, db)
		} else if target[name].version == 13 {
			err = migrateAllocation(ctx, db)
		} else if target[name].version == 12 {
			err = migrateCapacity(ctx, db)
		} else if target[name].version == 11 {
			err = migrateServerGroups(ctx, db)
		} else if target[name].version == 10 {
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
