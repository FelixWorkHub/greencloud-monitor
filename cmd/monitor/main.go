// Command monitor runs the GreenCloud stock monitor server and its healthcheck probe.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"greencloud-monitor/internal/collector"
	"greencloud-monitor/internal/config"
	"greencloud-monitor/internal/crypto"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/notify"
	"greencloud-monitor/internal/proxypool"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
	"greencloud-monitor/internal/version"
	"greencloud-monitor/internal/watch"
	"greencloud-monitor/internal/web"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version" || os.Args[1] == "-v") {
		fmt.Println(version.String())
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		target := healthcheckURL(os.Getenv("LISTEN_ADDR"))
		if err := runHealthcheck(target); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := runServer(); err != nil {
		slog.Error("monitor stopped with error", "error", err)
		os.Exit(1)
	}
}

// healthcheckURL derives the local loopback probe URL from LISTEN_ADDR.
func healthcheckURL(listenAddr string) string {
	addr := strings.TrimSpace(listenAddr)
	if addr == "" {
		addr = config.DefaultListenAddr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		port = strings.TrimPrefix(addr, ":")
		if n, convErr := strconv.Atoi(port); convErr != nil || n < 1 || n > 65535 {
			host, port = "", "8080"
		} else {
			host = ""
		}
	}
	targetHost := strings.Trim(host, "[]")
	switch targetHost {
	case "", "0.0.0.0", "::":
		targetHost = "127.0.0.1"
	}
	if port == "" {
		port = "8080"
	}
	return "http://" + net.JoinHostPort(targetHost, port) + "/healthz"
}

// runHealthcheck performs a single bounded GET against the local /healthz endpoint.
func runHealthcheck(target string) error {
	client := &http.Client{Timeout: 4 * time.Second}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return fmt.Errorf("build healthcheck request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("healthcheck request failed: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func nextUTCMidnight(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month(), u.Day()+1, 0, 0, 0, 0, time.UTC)
}

func runDailyCleanup(ctx context.Context, st *store.Store, log *syslog.Logger) {
	for {
		wait := time.Until(nextUTCMidnight(time.Now()))
		if wait <= 0 {
			wait = time.Second
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		cleanupOnce(ctx, st, log, time.Now().UTC().UnixMilli())
	}
}

func cleanupOnce(ctx context.Context, st *store.Store, log *syslog.Logger, nowMs int64) {
	start := time.Now()
	if err := st.CleanupOldData(ctx, nowMs); err != nil {
		if ctx.Err() == nil {
			slog.Error("daily cleanup failed", "error", err)
			log.Error(ctx, model.LogModSystem, "每日数据清理失败", syslog.BuildDetailV1(
				"system.cleanup_failed", "system", "",
				"清理过期系统日志或历史数据时数据库写入失败",
				"检查 /data 磁盘空间、数据库权限与挂载状态后重试",
				map[string]any{"elapsed_ms": time.Since(start).Milliseconds()},
			))
		}
		return
	}
	log.Info(ctx, model.LogModSystem, "每日数据清理完成", syslog.BuildDetailV1(
		"system.cleanup", "system", "", "", "",
		map[string]any{"elapsed_ms": time.Since(start).Milliseconds()},
	))
}

func runServer() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if loc, err := time.LoadLocation(cfg.TZ); err != nil {
		slog.Warn("cannot load configured timezone; keeping default", "tz", cfg.TZ, "error", err)
	} else {
		time.Local = loc
	}

	key, created, err := crypto.LoadOrCreateMasterKey(cfg.MasterKeyB64, cfg.MasterKeyPath)
	if err != nil {
		return fmt.Errorf("load master key: %w", err)
	}
	if created {
		slog.Info("master key newly created", "path", cfg.MasterKeyPath)
	} else {
		slog.Info("master key loaded")
	}
	ciph, err := crypto.NewCipher(key)
	if err != nil {
		return fmt.Errorf("init cipher: %w", err)
	}

	st, err := store.Open(cfg.DBPath, cfg.DefaultIntervalSeconds)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer st.Close()

	sysLog := syslog.New(st)
	pool := proxypool.New(st, ciph, cfg, proxypool.WithLogger(sysLog))
	mailer := notify.New(st, ciph, cfg, notify.WithProxyPool(pool), notify.WithLogger(sysLog))
	eng := watch.New(st, watch.WithOnEnqueue(mailer.Wake), watch.WithLogger(sysLog))
	col := collector.New(st, eng, cfg, collector.WithOnEnqueue(mailer.Wake), collector.WithProxyPool(pool), collector.WithLogger(sysLog))
	handler := web.NewHandler(st, eng, col, mailer, cfg, web.WithProxyPool(pool), web.WithLogger(sysLog))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	col.Start(ctx)
	mailer.Start(ctx)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		runDailyCleanup(ctx, st, sysLog)
	}()

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.ListenAndServe()
	}()
	sysLog.Info(ctx, model.LogModSystem, "监控服务已启动", syslog.BuildDetailV1(
		"system.started", "system", "", "", "",
		map[string]any{
			"version":    version.Short(),
			"enabled":    cfg.AuthEnabled,
			"interval_s": cfg.DefaultIntervalSeconds,
		},
	))
	slog.Info("monitor listening", "version", version.Short(), "addr", cfg.ListenAddr, "db", cfg.DBPath, "auth_enabled", cfg.AuthEnabled, "tz", cfg.TZ)

	var runErr error
	select {
	case <-ctx.Done():
		slog.Info("shutdown signal received")
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			runErr = fmt.Errorf("http server: %w", err)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Warn("graceful shutdown timed out; closing server", "error", err)
		_ = srv.Close()
	}
	stop()
	wg.Wait()
	if err := st.Close(); err != nil {
		slog.Warn("cannot close store cleanly", "error", err)
	}
	return runErr
}
