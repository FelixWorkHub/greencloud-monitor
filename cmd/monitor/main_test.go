package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
	"greencloud-monitor/internal/version"
)

func TestVersionCommand(t *testing.T) {
	if arg := os.Getenv("MONITOR_TEST_VERSION_ARG"); arg != "" {
		os.Args = []string{os.Args[0], arg}
		main()
		os.Exit(0)
	}

	for _, arg := range []string{"version", "--version", "-v"} {
		t.Run(arg, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestVersionCommand$")
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(), "MONITOR_TEST_VERSION_ARG="+arg, "AUTH_ENABLED=true", "ADMIN_PASSWORD=", "DB_PATH=monitor.db")
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			if want := version.String() + "\n"; string(out) != want {
				t.Errorf("stdout = %q, want %q", out, want)
			}
			if _, err := os.Stat(filepath.Join(cmd.Dir, "monitor.db")); !os.IsNotExist(err) {
				t.Errorf("expected no database file, stat error = %v", err)
			}
		})
	}
}

func TestHealthcheckURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{":8080", "http://127.0.0.1:8080/healthz"},
		{"0.0.0.0:9090", "http://127.0.0.1:9090/healthz"},
		{"127.0.0.1:8081", "http://127.0.0.1:8081/healthz"},
		{"[::]:8080", "http://127.0.0.1:8080/healthz"},
		{"[::1]:8082", "http://[::1]:8082/healthz"},
		{"localhost:9000", "http://localhost:9000/healthz"},
		{"", "http://127.0.0.1:8080/healthz"},
		{"8080", "http://127.0.0.1:8080/healthz"},
	}
	for _, tc := range cases {
		if got := healthcheckURL(tc.in); got != tc.want {
			t.Errorf("healthcheckURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRunHealthcheck(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Errorf("probe path = %q, want /healthz", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer ok.Close()
	if err := runHealthcheck(ok.URL + "/healthz"); err != nil {
		t.Fatalf("runHealthcheck(200) returned error: %v", err)
	}

	unhealthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer unhealthy.Close()
	if err := runHealthcheck(unhealthy.URL + "/healthz"); err == nil {
		t.Fatal("runHealthcheck(503) returned nil, want error")
	}

	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	if err := runHealthcheck(closedURL + "/healthz"); err == nil {
		t.Fatal("runHealthcheck(closed server) returned nil, want error")
	}
}

func TestNextUTCMidnight(t *testing.T) {
	now := time.Date(2026, 12, 17, 15, 4, 5, 0, time.FixedZone("UTC+8", 8*3600))
	want := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	if got := nextUTCMidnight(now); !got.Equal(want) {
		t.Errorf("nextUTCMidnight(%v) = %v, want %v", now, got, want)
	}
	midnight := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	wantNext := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	if got := nextUTCMidnight(midnight); !got.Equal(wantNext) {
		t.Errorf("nextUTCMidnight(%v) = %v, want %v", midnight, got, wantNext)
	}
}

func TestCleanupOnceLogsOutcome(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "monitor.db"), 60)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()
	now := time.Now().UTC()
	if err := st.InsertSystemLog(ctx, model.SystemLog{
		CreatedAt:  now.Add(-15 * 24 * time.Hour).UnixMilli(),
		Level:      model.LogLevelInfo,
		Module:     model.LogModSystem,
		Message:    "expired log entry",
		DetailJSON: "{}",
	}); err != nil {
		t.Fatal(err)
	}

	cleanupOnce(ctx, st, syslog.New(st), now.UnixMilli())

	logs, _, err := st.ListSystemLogs(ctx, store.SystemLogFilter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	foundCompletion := false
	for _, l := range logs {
		if l.Message == "expired log entry" {
			t.Fatal("expired log entry survived cleanup")
		}
		if l.Module == model.LogModSystem && l.Level == model.LogLevelInfo && l.Message == "每日数据清理完成" {
			foundCompletion = true
			var detail map[string]any
			if err := json.Unmarshal([]byte(l.DetailJSON), &detail); err != nil {
				t.Fatalf("cleanup detail %q: %v", l.DetailJSON, err)
			}
			if detail["v"] != float64(1) || detail["event"] != "system.cleanup" || detail["stage"] != "system" {
				t.Fatalf("cleanup detail = %+v", detail)
			}
		}
	}
	if !foundCompletion {
		t.Fatalf("cleanup completion log missing: %+v", logs)
	}
}
