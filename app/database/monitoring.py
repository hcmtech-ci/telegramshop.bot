"""Panel monitoring configuration and durable alert cooldowns in the shop database."""

from contextlib import closing
from secrets import randbits
import sqlite3

from app.database.connection import connect


CPU_DEFAULT = 90
MEMORY_DEFAULT = 90
DISK_DEFAULT = 90
COOLDOWN_DEFAULT = 30
POLL_INTERVAL_DEFAULT = 20
FAILURE_THRESHOLD_DEFAULT = 3


class MonitoringConflict(ValueError):
    pass


def migrate_monitoring(db):
    db.executescript("""
        BEGIN;
        CREATE TABLE IF NOT EXISTS panel_monitoring (
            panel_id INTEGER PRIMARY KEY REFERENCES panels(id) ON DELETE CASCADE,
            endpoint TEXT NOT NULL,
            token_enc TEXT NOT NULL,
            token_hash TEXT NOT NULL UNIQUE,
            alerts_enabled INTEGER NOT NULL CHECK (alerts_enabled IN (0, 1)),
            cpu_limit INTEGER NOT NULL CHECK (cpu_limit BETWEEN 1 AND 100),
            memory_limit INTEGER NOT NULL CHECK (memory_limit BETWEEN 1 AND 100),
            disk_limit INTEGER NOT NULL CHECK (disk_limit BETWEEN 1 AND 100),
            cooldown_minutes INTEGER NOT NULL CHECK (cooldown_minutes BETWEEN 5 AND 1440),
            version INTEGER NOT NULL DEFAULT 1
        );
        CREATE TABLE IF NOT EXISTS panel_monitor_cooldowns (
            panel_id INTEGER NOT NULL REFERENCES panel_monitoring(panel_id) ON DELETE CASCADE,
            event TEXT NOT NULL,
            last_attempt_at INTEGER NOT NULL,
            PRIMARY KEY (panel_id, event)
        );
        COMMIT;
    """)
    columns = {row["name"] for row in db.execute("PRAGMA table_info(panel_monitoring)")}
    if "poll_interval_sec" not in columns:
        db.execute("ALTER TABLE panel_monitoring ADD COLUMN poll_interval_sec INTEGER NOT NULL DEFAULT 20 CHECK(poll_interval_sec BETWEEN 15 AND 25)")
    if "failure_threshold" not in columns:
        db.execute("ALTER TABLE panel_monitoring ADD COLUMN failure_threshold INTEGER NOT NULL DEFAULT 3 CHECK(failure_threshold BETWEEN 1 AND 10)")


def monitoring_rows():
    with closing(connect()) as db:
        return {row["panel_id"]: row for row in db.execute("SELECT * FROM panel_monitoring")}


def monitoring_row(panel_id):
    with closing(connect()) as db:
        return db.execute("SELECT * FROM panel_monitoring WHERE panel_id = ?", (panel_id,)).fetchone()


def save(panel_id, version, endpoint, token_enc, token_hash, thresholds):
    try:
        with closing(connect()) as db, db:
            db.execute("BEGIN IMMEDIATE")
            panel = db.execute("SELECT 1 FROM panels WHERE id = ?", (panel_id,)).fetchone()
            current = db.execute("SELECT version FROM panel_monitoring WHERE panel_id = ?", (panel_id,)).fetchone()
            if panel is None or (current["version"] if current else 0) != version:
                raise MonitoringConflict("The panel monitoring configuration changed. Reload it and try again.")
            db.execute("""
                INSERT INTO panel_monitoring (
                    panel_id, endpoint, token_enc, token_hash, alerts_enabled,
                    cpu_limit, memory_limit, disk_limit, cooldown_minutes, version,
                    poll_interval_sec, failure_threshold
                ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                ON CONFLICT(panel_id) DO UPDATE SET endpoint = excluded.endpoint,
                    token_enc = excluded.token_enc, token_hash = excluded.token_hash,
                    alerts_enabled = excluded.alerts_enabled, cpu_limit = excluded.cpu_limit,
                    memory_limit = excluded.memory_limit, disk_limit = excluded.disk_limit,
                    cooldown_minutes = excluded.cooldown_minutes,
                    poll_interval_sec = excluded.poll_interval_sec, version = excluded.version,
                    failure_threshold = excluded.failure_threshold
            """, (panel_id, endpoint, token_enc, token_hash, *thresholds[:5],
                  randbits(63) or 1, *thresholds[5:]))
    except sqlite3.IntegrityError as error:
        raise MonitoringConflict("Use a unique monitoring token for each panel.") from error


def remove(panel_id, version):
    with closing(connect()) as db, db:
        return db.execute("DELETE FROM panel_monitoring WHERE panel_id = ? AND version = ?",
                          (panel_id, version)).rowcount == 1


def alert_targets():
    with closing(connect()) as db:
        return db.execute("""
            SELECT m.*, p.name, p.base_url, p.username, p.password_enc
            FROM panel_monitoring m JOIN panels p ON p.id = m.panel_id
            WHERE m.alerts_enabled = 1 AND p.enabled = 1
        """).fetchall()


def reserve_alerts(config, events, timestamp):
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        current = db.execute("""
            SELECT 1 FROM panel_monitoring m JOIN panels p ON p.id = m.panel_id
            WHERE m.panel_id = ? AND m.version = ? AND m.alerts_enabled = 1 AND p.enabled = 1
              AND p.base_url IS ? AND p.username IS ? AND p.password_enc IS ?
        """, (config["panel_id"], config["version"], config["base_url"],
              config["username"], config["password_enc"])).fetchone()
        if current is None:
            return []
        reserved = []
        for event in events:
            change = db.execute("""
                INSERT INTO panel_monitor_cooldowns (panel_id, event, last_attempt_at)
                VALUES (?, ?, ?)
                ON CONFLICT(panel_id, event) DO UPDATE SET last_attempt_at = excluded.last_attempt_at
                    WHERE panel_monitor_cooldowns.last_attempt_at <= ?
            """, (config["panel_id"], event, timestamp, timestamp - config["cooldown_minutes"] * 60))
            if change.rowcount:
                reserved.append(event)
        return reserved
