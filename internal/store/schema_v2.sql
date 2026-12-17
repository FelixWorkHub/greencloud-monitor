CREATE TABLE proxies (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL DEFAULT '',
    scheme TEXT NOT NULL CHECK(scheme IN ('http','https','socks5','socks5h')),
    host TEXT NOT NULL,
    port INTEGER NOT NULL CHECK(port BETWEEN 1 AND 65535),
    username TEXT NOT NULL DEFAULT '',
    password_enc TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),
    last_test_status TEXT NOT NULL DEFAULT '' CHECK(last_test_status IN ('','ok','error')),
    last_test_http INTEGER,
    last_test_ms INTEGER,
    last_test_error TEXT NOT NULL DEFAULT '',
    last_test_at INTEGER,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX idx_proxies_enabled ON proxies(enabled, id);

CREATE TABLE system_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    created_at INTEGER NOT NULL,
    level TEXT NOT NULL CHECK(level IN ('INFO','WARN','ERROR')),
    module TEXT NOT NULL CHECK(module IN ('system','collector','proxy','watch','notify','auth')),
    message TEXT NOT NULL,
    detail_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX idx_system_logs_created ON system_logs(created_at DESC);
CREATE INDEX idx_system_logs_mod_lvl ON system_logs(module, level, created_at DESC);
