CREATE TABLE bot_message_templates (
            template_key TEXT PRIMARY KEY,
            body TEXT NOT NULL,
            revision INTEGER NOT NULL DEFAULT 0,
            updated_at TEXT
        );
CREATE TABLE bot_template_audit (
            id INTEGER PRIMARY KEY,
            template_key TEXT NOT NULL REFERENCES bot_message_templates(template_key),
            actor_id INTEGER NOT NULL,
            actor_username TEXT NOT NULL,
            actor_role TEXT NOT NULL,
            changed_at TEXT NOT NULL
        );
CREATE TABLE connection_events(id INTEGER PRIMARY KEY AUTOINCREMENT,key_type TEXT NOT NULL,key_id INTEGER NOT NULL,customer_id INTEGER,customer_name TEXT,username TEXT,issuer_admin_id INTEGER,plan TEXT,panel_name TEXT,inbound TEXT,client_email TEXT,client_app TEXT,hwid_count INTEGER,hwid_limit INTEGER,event_type TEXT NOT NULL DEFAULT 'first_connection',connected_at TEXT NOT NULL);
CREATE TABLE free_keys(id INTEGER PRIMARY KEY AUTOINCREMENT,admin_id INTEGER,user_id INTEGER,plan TEXT,months INTEGER,devices INTEGER,panel_id INTEGER,inbound_id INTEGER,client_info TEXT,created TEXT NOT NULL,duration_days INTEGER,key_enabled INTEGER NOT NULL DEFAULT 1,deleted_at TEXT,connection_notified INTEGER NOT NULL DEFAULT 1,first_connected_at TEXT,expiry_reminder_sent INTEGER NOT NULL DEFAULT 0,expiry_reminder_at TEXT);
CREATE TABLE kbzpay_accounts (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            name TEXT NOT NULL,
            account_number TEXT NOT NULL,
            instructions TEXT NOT NULL,
            qr_png BLOB,
            active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1))
        );
CREATE TABLE key_renewal_events (
            id INTEGER PRIMARY KEY,
            renewal_id INTEGER NOT NULL REFERENCES key_renewals(id),
            action TEXT NOT NULL,
            actor_account_id INTEGER,
            actor_username TEXT,
            actor_role TEXT,
            detail TEXT,
            created_at TEXT NOT NULL
        );
CREATE TABLE key_renewals (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            key_kind TEXT NOT NULL CHECK (key_kind IN ('o', 'f')),
            key_id INTEGER NOT NULL,
            user_id INTEGER NOT NULL,
            panel_id INTEGER NOT NULL,
            inbound_id INTEGER NOT NULL,
            client_email TEXT NOT NULL,
            plan_id INTEGER NOT NULL,
            plan_name TEXT NOT NULL,
            purchased_bytes INTEGER NOT NULL CHECK (purchased_bytes > 0),
            duration_days INTEGER NOT NULL CHECK (duration_days > 0),
            price_mmk INTEGER NOT NULL CHECK (price_mmk >= 0),
            status TEXT NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending', 'reserved', 'recovery', 'complete', 'refunded', 'declined')),
            data_policy TEXT CHECK (data_policy IN ('add', 'replace')),
            time_policy TEXT CHECK (time_policy IN ('add', 'replace')),
            before_json TEXT,
            target_json TEXT,
            approved_by INTEGER,
            attempts INTEGER NOT NULL DEFAULT 0,
            write_ack INTEGER NOT NULL DEFAULT 0 CHECK (write_ack IN (0, 1)),
            created_at TEXT NOT NULL,
            approved_at TEXT,
            completed_at TEXT,
            resolved_at TEXT,
            receipt_attempt_at TEXT,
            receipt_sent_at TEXT
        );
CREATE TABLE ledger(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER,delta INTEGER,note TEXT,admin_id INTEGER,created TEXT NOT NULL);
CREATE TABLE manual_key_issue_audit (
            id INTEGER PRIMARY KEY,
            issue_id INTEGER NOT NULL REFERENCES manual_key_issues(id),
            actor_id INTEGER NOT NULL,
            actor_role TEXT NOT NULL,
            actor_username TEXT NOT NULL,
            action TEXT NOT NULL,
            created_at TEXT NOT NULL
        );
CREATE TABLE manual_key_issues (
            id INTEGER PRIMARY KEY,
            nonce TEXT NOT NULL UNIQUE,
            actor_id INTEGER NOT NULL,
            quote TEXT NOT NULL,
            status TEXT NOT NULL DEFAULT 'draft'
                CHECK (status IN ('draft', 'reserved', 'uncertain', 'issued', 'cancelled')),
            order_id INTEGER UNIQUE,
            delivered_at TEXT,
            created_at TEXT NOT NULL
        );
CREATE TABLE orders(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER,plan TEXT,months INTEGER,devices INTEGER,amount INTEGER,status TEXT DEFAULT 'awaiting_admin',panel_id INTEGER,inbound_id INTEGER,client_info TEXT,created TEXT NOT NULL,key_enabled INTEGER NOT NULL DEFAULT 1,waiting_notified INTEGER NOT NULL DEFAULT 0,deleted_at TEXT,connection_notified INTEGER NOT NULL DEFAULT 1,first_connected_at TEXT,expiry_reminder_sent INTEGER NOT NULL DEFAULT 0,expiry_reminder_at TEXT, plan_id INTEGER, quota_gb TEXT, validity_days INTEGER, price_mmk INTEGER, device_limit INTEGER, checkout_token TEXT);
CREATE TABLE panel_change_audit (
            id INTEGER PRIMARY KEY,
            panel_id INTEGER NOT NULL,
            actor_account_id INTEGER NOT NULL,
            actor_username TEXT NOT NULL,
            actor_role TEXT NOT NULL CHECK (actor_role IN ('owner', 'admin')),
            action TEXT NOT NULL CHECK (action IN ('create', 'edit', 'enable', 'disable', 'remove')),
            created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
        );
CREATE TABLE panel_monitor_cooldowns (
            panel_id INTEGER NOT NULL REFERENCES panel_monitoring(panel_id) ON DELETE CASCADE,
            event TEXT NOT NULL,
            last_attempt_at INTEGER NOT NULL,
            PRIMARY KEY (panel_id, event)
        );
CREATE TABLE panel_monitoring (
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
        , poll_interval_sec INTEGER NOT NULL DEFAULT 20 CHECK(poll_interval_sec BETWEEN 15 AND 25), failure_threshold INTEGER NOT NULL DEFAULT 3 CHECK(failure_threshold BETWEEN 1 AND 10));
CREATE TABLE panels(id INTEGER PRIMARY KEY AUTOINCREMENT,name TEXT,base_url TEXT,username TEXT,password_enc TEXT,share_host TEXT,enabled INTEGER DEFAULT 1,created TEXT NOT NULL);
CREATE TABLE redeem_codes(code TEXT PRIMARY KEY,admin_id INTEGER NOT NULL,free_key_id INTEGER NOT NULL UNIQUE,batch_id TEXT,created TEXT NOT NULL,used_by INTEGER,used_at TEXT);
CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT NOT NULL);
CREATE TABLE shop_plans (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            name TEXT NOT NULL,
            quota_gb TEXT NOT NULL,
            validity_days INTEGER NOT NULL CHECK (validity_days > 0),
            price_mmk INTEGER NOT NULL CHECK (price_mmk > 0),
            device_limit INTEGER NOT NULL CHECK (device_limit > 0),
            description TEXT NOT NULL DEFAULT '',
            active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1))
        );
CREATE TABLE shop_settings_audit (
            id INTEGER PRIMARY KEY,
            actor_account_id INTEGER NOT NULL,
            actor_username TEXT NOT NULL,
            actor_role TEXT NOT NULL CHECK (actor_role IN ('owner', 'admin')),
            entity TEXT NOT NULL CHECK (entity IN ('kbzpay_accounts', 'shop_plans')),
            entity_id INTEGER NOT NULL,
            action TEXT NOT NULL CHECK (action IN ('create', 'edit', 'enable', 'disable', 'remove')),
            created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
        );
CREATE TABLE support_conversations (
            customer_id INTEGER PRIMARY KEY CHECK (customer_id > 0),
            created_at TEXT NOT NULL,
            last_message_id INTEGER NOT NULL DEFAULT 0,
            last_incoming_id INTEGER NOT NULL DEFAULT 0,
            read_through_id INTEGER NOT NULL DEFAULT 0,
            claimed_by INTEGER,
            claimed_username TEXT
        );
CREATE TABLE support_events (
            id INTEGER PRIMARY KEY,
            customer_id INTEGER NOT NULL REFERENCES support_conversations(customer_id),
            message_id INTEGER REFERENCES support_messages(id),
            action TEXT NOT NULL,
            actor_id INTEGER NOT NULL,
            actor_username TEXT NOT NULL,
            actor_role TEXT NOT NULL,
            created_at TEXT NOT NULL
        );
CREATE TABLE support_messages (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            customer_id INTEGER NOT NULL REFERENCES support_conversations(customer_id),
            direction TEXT NOT NULL CHECK (direction IN ('incoming', 'outgoing')),
            kind TEXT NOT NULL CHECK (kind IN ('text', 'photo', 'document', 'video', 'voice')),
            body TEXT NOT NULL,
            telegram_file_id TEXT,
            file_name TEXT,
            file_size INTEGER,
            telegram_message_id INTEGER,
            created_at TEXT NOT NULL,
            delivery TEXT NOT NULL CHECK (delivery IN ('received', 'sending', 'sent', 'failed', 'unconfirmed')),
            reply_nonce TEXT UNIQUE,
            actor_id INTEGER,
            actor_username TEXT,
            actor_role TEXT,
            seen_incoming_id INTEGER,
            UNIQUE (customer_id, telegram_message_id)
        );
CREATE TABLE topups(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER,amount INTEGER,proof_file TEXT,status TEXT DEFAULT 'pending',created TEXT NOT NULL, payment_account_id INTEGER, payment_account_name TEXT, payment_account_number TEXT, checkout_token TEXT);
CREATE TABLE users(id INTEGER PRIMARY KEY,name TEXT,balance INTEGER NOT NULL DEFAULT 0,created TEXT NOT NULL, username TEXT, first_name TEXT, last_name TEXT, blocked_until TEXT);
CREATE INDEX bot_template_audit_key ON bot_template_audit(template_key, id);
CREATE INDEX idx_connection_events_connected_at ON connection_events(id DESC);
CREATE UNIQUE INDEX idx_orders_checkout_token ON orders(checkout_token) WHERE checkout_token IS NOT NULL;
CREATE UNIQUE INDEX idx_topups_checkout_token ON topups(checkout_token) WHERE checkout_token IS NOT NULL;
CREATE UNIQUE INDEX open_client_renewal
            ON key_renewals(panel_id, client_email COLLATE NOCASE) WHERE status IN ('pending', 'reserved', 'recovery');
CREATE UNIQUE INDEX open_key_renewal
            ON key_renewals(key_kind, key_id) WHERE status IN ('pending', 'reserved', 'recovery');
CREATE INDEX support_events_by_customer ON support_events(customer_id, id);
CREATE INDEX support_messages_by_customer ON support_messages(customer_id, id);
CREATE UNIQUE INDEX support_one_pending_send
            ON support_messages(customer_id) WHERE delivery = 'sending';
