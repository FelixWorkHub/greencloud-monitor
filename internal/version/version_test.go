package version

import "testing"

func TestVersion(t *testing.T) {
	originalVersion, originalCommit, originalDate := Version, Commit, BuildDate
	t.Cleanup(func() { Version, Commit, BuildDate = originalVersion, originalCommit, originalDate })

	const defaultString = "greencloud-monitor dev (commit: none, built: unknown)"
	if Version != "dev" || Commit != "none" || BuildDate != "unknown" {
		t.Fatalf("unexpected defaults: %q, %q, %q", Version, Commit, BuildDate)
	}
	for _, tc := range []struct {
		name, version, commit, date, short, full string
	}{
		{"defaults", Version, Commit, BuildDate, "dev", defaultString},
		{"empty", "", "", "", "dev", defaultString},
		{"whitespace", " ", "\t", "\n", "dev", defaultString},
		{"injected", " v1.4.0 ", " test123 ", " 2026-12-17T00:00:00Z ", "v1.4.0", "greencloud-monitor v1.4.0 (commit: test123, built: 2026-12-17T00:00:00Z)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			Version, Commit, BuildDate = tc.version, tc.commit, tc.date
			if got := Short(); got != tc.short {
				t.Errorf("Short() = %q, want %q", got, tc.short)
			}
			if got := String(); got != tc.full {
				t.Errorf("String() = %q, want %q", got, tc.full)
			}
		})
	}
}
