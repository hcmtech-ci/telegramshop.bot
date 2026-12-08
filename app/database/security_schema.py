"""Additive tables for web authentication and Admin permissions."""

SCHEMA = (
    """CREATE TABLE IF NOT EXISTS account_factors (
        account_id INTEGER PRIMARY KEY REFERENCES admin_accounts(id) ON DELETE CASCADE,
        secret_enc TEXT NOT NULL, last_counter INTEGER NOT NULL
    )""",
    """CREATE TABLE IF NOT EXISTS account_recovery_codes (
        account_id INTEGER NOT NULL REFERENCES admin_accounts(id) ON DELETE CASCADE,
        code_hash TEXT NOT NULL, PRIMARY KEY (account_id, code_hash)
    )""",
    """CREATE TABLE IF NOT EXISTS admin_session_security (
        token_hash TEXT PRIMARY KEY REFERENCES admin_sessions(token_hash) ON DELETE CASCADE,
        created_at INTEGER NOT NULL, verified_at INTEGER NOT NULL
    )""",
    """CREATE TABLE IF NOT EXISTS factor_enrollments (
        token_hash TEXT PRIMARY KEY REFERENCES admin_sessions(token_hash) ON DELETE CASCADE,
        secret_enc TEXT NOT NULL, expires_at INTEGER NOT NULL
    )""",
    """CREATE TABLE IF NOT EXISTS admin_security_policy (
        id INTEGER PRIMARY KEY CHECK (id = 1),
        require_admin_totp INTEGER NOT NULL CHECK (require_admin_totp IN (0,1))
    )""",
    """CREATE TABLE IF NOT EXISTS admin_denied_permissions (
        account_id INTEGER NOT NULL REFERENCES admin_accounts(id) ON DELETE CASCADE,
        permission TEXT NOT NULL, PRIMARY KEY (account_id, permission)
    )""",
    """CREATE TABLE IF NOT EXISTS admin_auth_limits (
        bucket TEXT PRIMARY KEY, until INTEGER NOT NULL, attempts INTEGER NOT NULL
    )""",
    """CREATE INDEX IF NOT EXISTS admin_auth_limits_expiry ON admin_auth_limits(until)""",
    """CREATE TABLE IF NOT EXISTS admin_security_events (
        id INTEGER PRIMARY KEY, account_id INTEGER, action TEXT NOT NULL, created_at INTEGER NOT NULL
    )""",
    """CREATE INDEX IF NOT EXISTS admin_security_events_time ON admin_security_events(created_at)""",
)


SECURITY_OBJECTS = frozenset(statement.split()[5] for statement in SCHEMA)


def migrate_security(db):
    for statement in SCHEMA:
        db.execute(statement)
