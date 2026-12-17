ALTER TABLE proxies ADD COLUMN last_exit_ip TEXT DEFAULT NULL;
ALTER TABLE proxies ADD COLUMN last_exit_country TEXT DEFAULT NULL;
ALTER TABLE proxies ADD COLUMN last_exit_country_code TEXT DEFAULT NULL
  CHECK (last_exit_country_code IS NULL OR last_exit_country_code GLOB '[A-Z][A-Z]');
ALTER TABLE proxies ADD COLUMN last_exit_region TEXT DEFAULT NULL;
ALTER TABLE proxies ADD COLUMN last_exit_city TEXT DEFAULT NULL;
ALTER TABLE proxies ADD COLUMN last_test_stage TEXT NOT NULL DEFAULT '';
