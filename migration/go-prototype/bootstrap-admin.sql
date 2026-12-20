CREATE TABLE account_factors (
        account_id INTEGER PRIMARY KEY REFERENCES admin_accounts(id) ON DELETE CASCADE,
        secret_enc TEXT NOT NULL, last_counter INTEGER NOT NULL
    );
CREATE TABLE account_recovery_codes (
        account_id INTEGER NOT NULL REFERENCES admin_accounts(id) ON DELETE CASCADE,
        code_hash TEXT NOT NULL, PRIMARY KEY (account_id, code_hash)
    );
CREATE TABLE "admin_accounts" (
            id INTEGER PRIMARY KEY,
            username TEXT NOT NULL UNIQUE COLLATE NOCASE,
            password_hash TEXT NOT NULL,
            telegram_id INTEGER UNIQUE CHECK (telegram_id > 0),
            role TEXT NOT NULL CHECK (role IN ('owner', 'admin')),
            active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
            created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
            updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
            CHECK (role <> 'owner' OR telegram_id IS NOT NULL)
        );
CREATE TABLE admin_auth_limits (
        bucket TEXT PRIMARY KEY, until INTEGER NOT NULL, attempts INTEGER NOT NULL
    );
CREATE TABLE admin_denied_permissions (
        account_id INTEGER NOT NULL REFERENCES admin_accounts(id) ON DELETE CASCADE,
        permission TEXT NOT NULL, PRIMARY KEY (account_id, permission)
    );
CREATE TABLE admin_security_events (
        id INTEGER PRIMARY KEY, account_id INTEGER, action TEXT NOT NULL, created_at INTEGER NOT NULL
    );
CREATE TABLE admin_security_policy (
        id INTEGER PRIMARY KEY CHECK (id = 1),
        require_admin_totp INTEGER NOT NULL CHECK (require_admin_totp IN (0,1))
    );
CREATE TABLE admin_session_security (
        token_hash TEXT PRIMARY KEY REFERENCES admin_sessions(token_hash) ON DELETE CASCADE,
        created_at INTEGER NOT NULL, verified_at INTEGER NOT NULL
    );
CREATE TABLE admin_sessions (
            token_hash TEXT PRIMARY KEY,
            account_id INTEGER NOT NULL REFERENCES admin_accounts(id) ON DELETE CASCADE,
            expires_at INTEGER NOT NULL
        );
CREATE TABLE factor_enrollments (
        token_hash TEXT PRIMARY KEY REFERENCES admin_sessions(token_hash) ON DELETE CASCADE,
        secret_enc TEXT NOT NULL, expires_at INTEGER NOT NULL
    );
CREATE INDEX admin_auth_limits_expiry ON admin_auth_limits(until);
CREATE INDEX admin_security_events_time ON admin_security_events(created_at);
CREATE INDEX admin_sessions_account ON admin_sessions(account_id);
CREATE UNIQUE INDEX single_web_owner
            ON admin_accounts(role) WHERE role = 'owner'
            ;
