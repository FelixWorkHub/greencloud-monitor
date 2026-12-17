package proxypool

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
)

var (
	ErrTestRateLimited = errors.New("proxy test rate limited")
	ErrProxyBusy       = errors.New("该代理正在测试，请稍后刷新")
	ErrProxyConflict   = errors.New("代理配置或测量已变更，请刷新")
)

type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string { return ErrTestRateLimited.Error() }
func (e *RateLimitError) Unwrap() error { return ErrTestRateLimited }

type testGate struct {
	mu                    sync.Mutex
	nextSingle, nextBatch time.Time
	batchRunning          bool
	inFlight              map[int64]bool
}

var processTests testGate

// Admission reserves the entire snapshot or nothing. It holds no lock during I/O.
func (p *Pool) reserve(rows []model.Proxy, batch bool) (func(), error) {
	g := p.tests
	g.mu.Lock()
	defer g.mu.Unlock()
	now := p.now()
	if batch && (g.batchRunning || now.Before(g.nextBatch)) {
		return nil, &RateLimitError{max(time.Second, g.nextBatch.Sub(now))}
	}
	for _, v := range rows {
		if g.inFlight[v.ID] {
			return nil, ErrProxyBusy
		}
	}
	if batch {
		g.batchRunning = true
		g.nextBatch = now.Add(10 * time.Second)
	} else {
		if now.Before(g.nextSingle) {
			return nil, &RateLimitError{g.nextSingle.Sub(now)}
		}
		g.nextSingle = now.Add(3 * time.Second)
	}
	if g.inFlight == nil {
		g.inFlight = make(map[int64]bool)
	}
	for _, v := range rows {
		if v.ID > 0 {
			g.inFlight[v.ID] = true
		}
	}
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		for _, v := range rows {
			delete(g.inFlight, v.ID)
		}
		if batch {
			g.batchRunning = false
		}
	}, nil
}

func (p *Pool) TestSaved(ctx context.Context, id int64) (model.ProxyTestResult, model.Proxy, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	v, err := p.st.GetProxy(ctx, id)
	if err != nil {
		return model.ProxyTestResult{}, model.Proxy{}, err
	}
	release, err := p.reserve([]model.Proxy{v}, false)
	if err != nil {
		return model.ProxyTestResult{}, model.Proxy{}, err
	}
	defer release()
	item, err := p.measure(ctx, v, false)
	p.logTest(ctx, v, item.Result, "single")
	if item.Proxy != nil {
		return item.Result, *item.Proxy, err
	}
	return item.Result, model.Proxy{}, err
}

func (p *Pool) TestInput(ctx context.Context, id int64, in Input) (model.ProxyTestResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var v model.Proxy
	var err error
	if id > 0 && in.Password == "" && !in.ClearPassword {
		v, err = p.st.GetProxy(ctx, id)
		if err != nil {
			return model.ProxyTestResult{}, err
		}
	}
	v, err = p.prepare(in, v)
	if err != nil {
		return model.ProxyTestResult{}, err
	}
	v.ID = id
	release, err := p.reserve([]model.Proxy{v}, false)
	if err != nil {
		return model.ProxyTestResult{}, err
	}
	defer release()
	result := p.probe(ctx, v)
	result.SaveStatus = "preview"
	p.logTest(ctx, v, result, "preview")
	return result, nil
}

func setFailure(r *model.ProxyTestResult, d *DiagnosticError) {
	r.Stage = d.Stage
	r.ErrorCode = d.ErrorCode
	r.Error = d.Cause
	r.Hint = d.Hint
}

func (p *Pool) probe(ctx context.Context, v model.Proxy) model.ProxyTestResult {
	result := model.ProxyTestResult{GeoStatus: "skipped", SaveStatus: "skipped"}
	r, err := p.resolve(v)
	if err != nil {
		setFailure(&result, Diagnostic("config_error"))
		return result
	}
	main, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var trace RequestTrace
	start := time.Now()
	resp, err := p.testGET(trace.Context(main), r, p.target, false)
	stage, dial := trace.Measurement()
	result.DialMS = dial
	if err != nil {
		setFailure(&result, TargetDiagnostic(err, stage))
	} else {
		result.HTTPStatus = &resp.StatusCode
		_, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		closeErr := resp.Body.Close()
		switch {
		case resp.StatusCode != http.StatusOK:
			setFailure(&result, HTTPDiagnostic(resp.StatusCode))
		case readErr != nil:
			setFailure(&result, TargetDiagnostic(readErr, "target_body"))
		case closeErr != nil:
			setFailure(&result, TargetDiagnostic(closeErr, "target_body"))
		default:
			result.OK = true
			result.Stage = "complete"
		}
	}
	result.ElapsedMS = time.Since(start).Milliseconds()
	cancel()
	if result.OK {
		p.lookupGeo(ctx, r, &result)
	}
	return result
}

func skipped(id int64, code string) model.BatchProxyItem {
	r := model.ProxyTestResult{SaveStatus: "skipped", GeoStatus: "skipped"}
	setFailure(&r, Diagnostic(code))
	return model.BatchProxyItem{ProxyID: id, Result: r}
}

const writeReserve = 500 * time.Millisecond

func (p *Pool) measure(ctx context.Context, v model.Proxy, batch bool) (model.BatchProxyItem, error) {
	limit, _ := ctx.Deadline()
	cutoff := limit.Add(-writeReserve)
	if !time.Now().Before(cutoff) {
		return skipped(v.ID, "batch_timeout"), context.DeadlineExceeded
	}
	network, cancel := context.WithDeadline(ctx, cutoff)
	defer cancel()
	result := p.probe(network, v)
	if errors.Is(ctx.Err(), context.Canceled) {
		return skipped(v.ID, "canceled"), ctx.Err()
	}
	if batch && !result.OK && (network.Err() != nil || !time.Now().Before(cutoff)) {
		return skipped(v.ID, "batch_timeout"), context.DeadlineExceeded
	}
	cancel()
	item := model.BatchProxyItem{ProxyID: v.ID, Result: result}
	status := "error"
	if result.OK {
		status = "ok"
	}
	write, done := context.WithTimeout(ctx, writeReserve)
	defer done()
	saved, ok, err := p.st.UpdateProxyTestResultCAS(write, v.ID, v.UpdatedAt, v.LastTestAt, store.ProxyTestUpdate{
		Status: status, HTTPStatus: result.HTTPStatus, ElapsedMS: &result.ElapsedMS, Stage: result.Stage, Error: result.Error, TestedAt: p.now().UnixMilli(),
		ExitIP: result.ExitIP, ExitCountry: result.ExitCountry, ExitCountryCode: result.ExitCountryCode, ExitRegion: result.ExitRegion, ExitCity: result.ExitCity})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		item.Result.SaveStatus = "deleted"
	case err != nil:
		item.Result.SaveStatus = "write_failed"
	case !ok:
		item.Result.SaveStatus = "changed"
		item.Proxy = &saved
		err = ErrProxyConflict
	default:
		item.Result.SaveStatus = "saved"
		item.Proxy = &saved
	}
	return item, err
}

func (p *Pool) TestAll(parent context.Context) (model.BatchProxyTestResult, error) {
	start := time.Now()
	ctx, cancel := context.WithDeadline(parent, start.Add(45*time.Second))
	defer cancel()
	rows, err := p.st.ListProxies(ctx)
	if err != nil {
		return model.BatchProxyTestResult{}, err
	}
	b := model.BatchProxyTestResult{Total: len(rows), BatchID: rand.Text(), Results: make([]model.BatchProxyItem, len(rows))}
	workers := min(3, len(rows))
	if workers == 0 {
		p.logBatch(ctx, b, 0)
		return b, nil
	}
	release, err := p.reserve(rows, true)
	if err != nil {
		return model.BatchProxyTestResult{}, err
	}
	defer release()
	limit, _ := ctx.Deadline()
	end := minTime(start.Add(42*time.Second), limit)
	jobs := make(chan int, 3)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil || time.Until(end) <= writeReserve {
					return
				}
				item, stop := context.WithDeadline(ctx, minTime(time.Now().Add(12*time.Second), end))
				b.Results[i], _ = p.measure(item, rows[i], true)
				stop()
			}
		})
	}
	dispatch, stop := context.WithDeadline(ctx, end.Add(-writeReserve))
send:
	for i := range rows {
		select {
		case <-dispatch.Done():
			break send
		case jobs <- i:
		}
	}
	close(jobs)
	stop()
	wg.Wait()
	for i, v := range rows {
		if b.Results[i].ProxyID == 0 {
			code := "batch_timeout"
			if errors.Is(ctx.Err(), context.Canceled) {
				code = "canceled"
			}
			b.Results[i] = skipped(v.ID, code)
		}
		if b.Results[i].Result.OK {
			b.OKCount++
		}
	}
	b.FailCount = b.Total - b.OKCount
	b.ElapsedMS = time.Since(start).Milliseconds()
	p.logBatch(ctx, b, workers)
	return b, ctx.Err()
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (p *Pool) logTest(ctx context.Context, v model.Proxy, r model.ProxyTestResult, trigger string) {
	fields := map[string]any{"trigger": trigger, "proxy": display(v), "route": "proxy", "dial_ms": r.DialMS, "elapsed_ms": r.ElapsedMS, "http_status": r.HTTPStatus, "geo_status": r.GeoStatus, "geo_elapsed_ms": r.GeoElapsedMS, "save_status": r.SaveStatus}
	if v.ID > 0 {
		fields["proxy_id"] = v.ID
	}
	if r.ExitIP != nil {
		fields["exit_ip"] = r.ExitIP
		location := *r.ExitCountry
		if r.ExitRegion != nil && *r.ExitRegion != location {
			location += " · " + *r.ExitRegion
		}
		if r.ExitCity != nil && (r.ExitRegion == nil || *r.ExitCity != *r.ExitRegion) && *r.ExitCity != *r.ExitCountry {
			location += " · " + *r.ExitCity
		}
		fields["exit_location"] = location
	}
	event, msg, level := "proxy.test_ok", "代理连通测试成功", model.LogLevelInfo
	cause, hint := r.Error, r.Hint
	if !r.OK {
		event, msg, level = "proxy.test_failed", "代理连通测试失败："+r.Error, model.LogLevelWarn
	} else if r.SaveStatus != "saved" && r.SaveStatus != "preview" {
		msg, level = "代理连通，结果未保存", model.LogLevelWarn
		cause, hint = "测试结果未写入", "刷新代理列表并检查配置和数据库状态"
	}
	p.log.LogBounded(ctx, level, model.LogModProxy, msg, syslog.BuildDetailV1(event, r.Stage, r.ErrorCode, cause, hint, fields))
}

func (p *Pool) logBatch(ctx context.Context, b model.BatchProxyTestResult, workers int) {
	var geo, unavailable, incomplete, unsaved, omitted int
	failures := []map[string]any{}
	for _, item := range b.Results {
		r := item.Result
		switch r.GeoStatus {
		case "ok":
			geo++
		case "unavailable":
			unavailable++
		}
		if r.SaveStatus == "skipped" {
			incomplete++
		} else if r.SaveStatus != "saved" {
			unsaved++
		}
		if !r.OK || r.SaveStatus != "saved" {
			if len(failures) >= 20 {
				omitted++
				continue
			}
			failures = append(failures, map[string]any{"proxy_id": item.ProxyID, "stage": r.Stage, "error_code": r.ErrorCode, "http_status": r.HTTPStatus, "elapsed_ms": r.ElapsedMS, "save_status": r.SaveStatus})
		}
	}
	level, cause, hint := model.LogLevelInfo, "", ""
	if b.FailCount+unsaved > 0 {
		level = model.LogLevelWarn
		cause = "部分代理未连通、未测完或未保存"
		hint = "刷新代理列表，按失败编号逐条复测"
		if b.OKCount == 0 && incomplete == 0 {
			level = model.LogLevelError
			cause = "全部代理连接失败"
		}
	}
	detail := syslog.BuildDetailV1("proxy.test_all", "batch", "", cause, hint, map[string]any{"batch_id": b.BatchID, "total": b.Total, "ok_count": b.OKCount, "fail_count": b.FailCount, "elapsed_ms": b.ElapsedMS, "concurrency": workers, "geo_ok_count": geo, "geo_unavailable_count": unavailable, "incomplete_count": incomplete, "unsaved_count": unsaved})
	detail["failures"] = failures
	detail["omitted_count"] = omitted
	msg := fmt.Sprintf("批量测试完成：%d/%d 条连通，%d 条失败，%d 条未测完，%d 条未保存", b.OKCount, b.Total, b.FailCount-incomplete, incomplete, unsaved)
	deadline, _ := ctx.Deadline()
	// Keep one second for encoding, scaled down for shorter parent deadlines.
	reserve := min(time.Second, max(0, time.Until(deadline)/3))
	logctx, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline.Add(-reserve))
	defer cancel()
	p.log.LogBounded(logctx, level, model.LogModProxy, msg, detail)
}
