CREATE TABLE sources (
    id INTEGER PRIMARY KEY,
    url TEXT NOT NULL UNIQUE,
    host TEXT NOT NULL,
    title TEXT NOT NULL,
    parser_key TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    interval_s INTEGER NOT NULL CHECK(interval_s BETWEEN 30 AND 3600),
    paused_reason TEXT NOT NULL DEFAULT '',
    last_attempt_at INTEGER,
    last_validated_at INTEGER,
    last_body_at INTEGER,
    next_due_at INTEGER NOT NULL DEFAULT 0,
    last_http INTEGER,
    last_error TEXT NOT NULL DEFAULT '',
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    last_valid_count INTEGER,
    candidate_shrink_hash TEXT NOT NULL DEFAULT '',
    etag TEXT NOT NULL DEFAULT '',
    last_modified TEXT NOT NULL DEFAULT '',
    last_alert_code TEXT NOT NULL DEFAULT '',
    last_alert_at INTEGER,
    recovery_streak INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE host_limits (
    host TEXT PRIMARY KEY,
    not_before INTEGER NOT NULL DEFAULT 0,
    rate_limit_count INTEGER NOT NULL DEFAULT 0,
    paused_reason TEXT NOT NULL DEFAULT ''
);

CREATE TABLE products (
    id INTEGER PRIMARY KEY,
    source_id INTEGER NOT NULL REFERENCES sources(id),
    external_id TEXT NOT NULL,
    name TEXT NOT NULL,
    slug TEXT NOT NULL DEFAULT '',
    order_url TEXT NOT NULL DEFAULT '',
    price_raw TEXT NOT NULL DEFAULT '',
    price_minor INTEGER,
    currency TEXT NOT NULL DEFAULT '',
    cycle_raw TEXT NOT NULL DEFAULT '',
    cycle TEXT NOT NULL DEFAULT '',
    features_json TEXT NOT NULL DEFAULT '[]',
    notes_json TEXT NOT NULL DEFAULT '[]',
    location_display TEXT NOT NULL DEFAULT '',
    location_key TEXT NOT NULL DEFAULT '',
    ram_mb INTEGER,
    cores INTEGER,
    disk_gb INTEGER,
    stock_state TEXT NOT NULL,
    qty INTEGER,
    qty_raw TEXT NOT NULL DEFAULT '',
    parse_reason TEXT NOT NULL DEFAULT '',
    last_numeric_qty INTEGER,
    last_numeric_at INTEGER,
    presence TEXT NOT NULL DEFAULT 'active' CHECK(presence IN ('active','missing','archived')),
    missing_count INTEGER NOT NULL DEFAULT 0,
    no_qty_count INTEGER NOT NULL DEFAULT 0,
    identity_suspect INTEGER NOT NULL DEFAULT 0,
    first_seen_at INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    changed_at INTEGER NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1,
    UNIQUE(source_id, external_id),
    CHECK ((stock_state = 'in_stock' AND typeof(qty) = 'integer' AND qty BETWEEN 1 AND 2147483647)
        OR (stock_state = 'out_of_stock' AND qty IS 0)
        OR (stock_state IN ('unknown', 'unmetered') AND qty IS NULL))
);

CREATE TABLE watch_rules (
    id INTEGER PRIMARY KEY,
    source_id INTEGER NOT NULL REFERENCES sources(id),
    kind TEXT NOT NULL CHECK(kind IN ('direct','filter')),
    product_id INTEGER REFERENCES products(id),
    name TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1,
    filter_json TEXT NOT NULL DEFAULT '',
    min_qty INTEGER NOT NULL DEFAULT 1 CHECK(min_qty >= 1),
    notify_current INTEGER NOT NULL DEFAULT 1,
    notify_increase INTEGER NOT NULL DEFAULT 0,
    notify_sold_out INTEGER NOT NULL DEFAULT 0,
    notify_unmetered INTEGER NOT NULL DEFAULT 0,
    cooldown_s INTEGER NOT NULL DEFAULT 1800,
    updated_at INTEGER NOT NULL,
    CHECK(kind <> 'direct' OR product_id IS NOT NULL)
);
CREATE UNIQUE INDEX idx_watch_rules_direct ON watch_rules(source_id, product_id) WHERE kind = 'direct';

CREATE TABLE rule_state (
    rule_id INTEGER NOT NULL REFERENCES watch_rules(id),
    product_id INTEGER NOT NULL REFERENCES products(id),
    last_eligible INTEGER,
    last_qty INTEGER,
    last_unmetered INTEGER NOT NULL DEFAULT 0,
    pending_initial INTEGER NOT NULL DEFAULT 0,
    last_episode_id TEXT NOT NULL DEFAULT '',
    last_enqueued_at INTEGER,
    last_increase_at INTEGER,
    evaluated_revision INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(rule_id, product_id)
);

CREATE TABLE stock_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    product_id INTEGER NOT NULL REFERENCES products(id),
    revision INTEGER NOT NULL,
    kind TEXT NOT NULL,
    before_json TEXT,
    after_json TEXT NOT NULL,
    observed_at INTEGER NOT NULL,
    UNIQUE(product_id, revision)
);
CREATE INDEX idx_events_product_time ON stock_events(product_id, observed_at DESC);
CREATE INDEX idx_events_time ON stock_events(observed_at DESC);

CREATE TABLE notification_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    event_id INTEGER REFERENCES stock_events(id) ON DELETE SET NULL,
    source_id INTEGER REFERENCES sources(id),
    product_id INTEGER REFERENCES products(id),
    rule_id INTEGER REFERENCES watch_rules(id),
    episode_id TEXT NOT NULL DEFAULT '',
    category TEXT NOT NULL CHECK(category IN ('stock','alert','recovery','test')),
    dedupe_key TEXT NOT NULL UNIQUE,
    subject TEXT NOT NULL DEFAULT '',
    payload_json TEXT NOT NULL DEFAULT '{}',
    recipients_masked TEXT NOT NULL DEFAULT '',
    message_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK(status IN ('pending','sending','retry','accepted','failed','delivery_uncertain','expired','canceled')),
    attempts INTEGER NOT NULL DEFAULT 0,
    uncertain_compensated INTEGER NOT NULL DEFAULT 0,
    next_try_at INTEGER,
    lease_until INTEGER,
    last_error TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    accepted_at INTEGER
);
CREATE INDEX idx_notifications_due ON notification_logs(status, next_try_at);
CREATE INDEX idx_notifications_event ON notification_logs(event_id);
CREATE INDEX idx_notifications_created ON notification_logs(created_at);

CREATE TABLE settings (
    key TEXT PRIMARY KEY,
    value_json TEXT,
    ciphertext BLOB,
    nonce BLOB,
    updated_at INTEGER NOT NULL
);

CREATE TABLE fetch_runs (
    id TEXT PRIMARY KEY,
    source_id INTEGER NOT NULL REFERENCES sources(id),
    trigger TEXT NOT NULL,
    started_at INTEGER NOT NULL,
    finished_at INTEGER,
    http_status INTEGER,
    outcome TEXT NOT NULL,
    parsed_count INTEGER NOT NULL DEFAULT 0,
    error_text TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_runs_started ON fetch_runs(started_at);
