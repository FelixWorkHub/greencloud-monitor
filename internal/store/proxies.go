package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"greencloud-monitor/internal/model"
)

const proxyColumns = `id,name,scheme,host,port,username,password_enc,enabled,last_test_status,
    last_test_http,last_test_ms,last_test_error,last_test_at,created_at,updated_at,last_exit_ip,last_exit_country,last_exit_country_code,last_exit_region,last_exit_city,last_test_stage`
const proxySelect = `SELECT ` + proxyColumns + ` FROM proxies`

func scanProxy(row scanner) (model.Proxy, error) {
	var v model.Proxy
	err := row.Scan(&v.ID, &v.Name, &v.Scheme, &v.Host, &v.Port, &v.Username, &v.PasswordEnc, &v.Enabled,
		&v.LastTestStatus, &v.LastTestHTTP, &v.LastTestMS, &v.LastTestError, &v.LastTestAt, &v.CreatedAt, &v.UpdatedAt, &v.LastExitIP, &v.LastExitCountry, &v.LastExitCountryCode, &v.LastExitRegion, &v.LastExitCity, &v.LastTestStage)
	return v, err
}

func (s *Store) ListProxies(ctx context.Context) ([]model.Proxy, error) {
	return list(ctx, s.db, scanProxy, proxySelect+` ORDER BY id`)
}

func (s *Store) ListEnabledProxies(ctx context.Context) ([]model.Proxy, error) {
	return list(ctx, s.db, scanProxy, proxySelect+` WHERE enabled=1 ORDER BY id`)
}

func (s *Store) GetProxy(ctx context.Context, id int64) (model.Proxy, error) {
	return scanProxy(s.db.QueryRowContext(ctx, proxySelect+` WHERE id=?`, id))
}

func (s *Store) CreateProxy(ctx context.Context, v model.Proxy) (int64, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO proxies(name,scheme,host,port,username,password_enc,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		v.Name, v.Scheme, v.Host, v.Port, v.Username, v.PasswordEnc, v.Enabled, v.CreatedAt, v.UpdatedAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateProxy(ctx context.Context, v model.Proxy) error {
	// SQLite evaluates every right-hand expression against the pre-update row.
	const same = `(scheme,host,port,username,password_enc)=(?2,?3,?4,?5,?6)`
	return changed(s.db.ExecContext(ctx, `UPDATE proxies SET name=?1,scheme=?2,host=?3,port=?4,username=?5,password_enc=?6,enabled=?7,updated_at=max(updated_at+1,?8),
 last_test_status=CASE WHEN `+same+` THEN last_test_status ELSE '' END,
 last_test_error=CASE WHEN `+same+` THEN last_test_error ELSE '' END,
 last_test_stage=CASE WHEN `+same+` THEN last_test_stage ELSE '' END,
 (last_test_http,last_test_ms,last_test_at,last_exit_ip,last_exit_country,last_exit_country_code,last_exit_region,last_exit_city)=
 (SELECT last_test_http,last_test_ms,last_test_at,last_exit_ip,last_exit_country,last_exit_country_code,last_exit_region,last_exit_city WHERE `+same+`)
 WHERE id=?9`, v.Name, v.Scheme, v.Host, v.Port, v.Username, v.PasswordEnc, v.Enabled, v.UpdatedAt, v.ID))
}

func (s *Store) SetProxyEnabled(ctx context.Context, id int64, enabled bool, updatedAt int64) error {
	return changed(s.db.ExecContext(ctx, `UPDATE proxies SET enabled=?,updated_at=max(updated_at+1,?) WHERE id=?`, enabled, updatedAt, id))
}

type ProxyTestUpdate struct {
	Status, Error, Stage                                       string
	HTTPStatus                                                 *int
	ElapsedMS                                                  *int64
	TestedAt                                                   int64
	ExitIP, ExitCountry, ExitCountryCode, ExitRegion, ExitCity *string
}

// UpdateProxyTestResultCAS returns the current row on a conflict and sql.ErrNoRows on deletion.
func (s *Store) UpdateProxyTestResultCAS(ctx context.Context, id, expectUpdatedAt int64, expectLastTestAt *int64, u ProxyTestUpdate) (model.Proxy, bool, error) {
	if u.Status != "ok" || u.ExitIP == nil || u.ExitCountryCode == nil || u.ExitCountry == nil {
		u.ExitIP, u.ExitCountry, u.ExitCountryCode, u.ExitRegion, u.ExitCity = nil, nil, nil, nil, nil
	}
	v, err := scanProxy(s.db.QueryRowContext(ctx, `UPDATE proxies SET last_test_status=?,last_test_http=?,last_test_ms=?,last_test_error=?,
 last_test_at=max(coalesce(last_test_at+1,?5),?5),last_test_stage=?,last_exit_ip=?,last_exit_country=?,last_exit_country_code=?,last_exit_region=?,last_exit_city=?
 WHERE id=? AND updated_at=? AND last_test_at IS ? RETURNING `+proxyColumns, u.Status, u.HTTPStatus, u.ElapsedMS, u.Error, u.TestedAt, u.Stage, u.ExitIP, u.ExitCountry, u.ExitCountryCode, u.ExitRegion, u.ExitCity, id, expectUpdatedAt, expectLastTestAt))
	if errors.Is(err, sql.ErrNoRows) {
		v, err = s.GetProxy(ctx, id)
		return v, false, err
	}
	return v, err == nil, err
}

func (s *Store) UpdateProxyTestResult(ctx context.Context, id int64, status string, httpStatus *int, ms *int64, errText string, testedAt int64) error {
	v, err := s.GetProxy(ctx, id)
	if err != nil {
		return err
	}
	_, ok, err := s.UpdateProxyTestResultCAS(ctx, id, v.UpdatedAt, v.LastTestAt, ProxyTestUpdate{Status: status, HTTPStatus: httpStatus, ElapsedMS: ms, Error: errText, TestedAt: testedAt})
	if !ok && err == nil {
		return errors.New("proxy changed during update")
	}
	return err
}

func (s *Store) DeleteProxy(ctx context.Context, id int64) error {
	return changed(s.db.ExecContext(ctx, `DELETE FROM proxies WHERE id=?`, id))
}

func (s *Store) GetProxyPolicy(ctx context.Context) (model.ProxyPolicy, error) {
	var v model.ProxyPolicy
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key='proxy_policy'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &v)
	}
	return v, err
}

func (s *Store) SaveProxyPolicy(ctx context.Context, v model.ProxyPolicy, updatedAt int64) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings(key,value_json,updated_at) VALUES('proxy_policy',?,?)
        ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at`, string(raw), updatedAt)
	return err
}
