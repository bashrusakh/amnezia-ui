package awg

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfirmsInterfaceAbsentOnlyForIPLinkDiagnostic(t *testing.T) {
	tests := []struct {
		name, output string
		want         bool
	}{
		{"ip absent diagnostic", `Device "awg0" does not exist.`, true},
		{"BusyBox absent diagnostic", `ip: can't find device 'awg0'`, true},
		{"BusyBox diagnostic for another interface", `ip: can't find device 'awg1'`, false},
		{"permission failure", `RTNETLINK answers: Operation not permitted`, false},
		{"other failure", `Cannot open netlink socket: Permission denied`, false},
		{"empty failure", "", false},
		{"extra output", "warning\n" + `Device "awg0" does not exist.`, false},
		{"BusyBox extra output", "warning\n" + `ip: can't find device 'awg0'`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := confirmsInterfaceAbsent(tt.output, "awg0"); got != tt.want {
				t.Fatalf("confirmsInterfaceAbsent() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestProbeAvailabilityAndLegacyJSON(t *testing.T) {
	dir := t.TempDir()
	ip := filepath.Join(dir, "ip")
	awgCmd := filepath.Join(dir, "awg")
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	write(awgCmd, `echo 51820`)
	run := func(script string, parent context.Context) Status {
		write(ip, script)
		return Probe(parent, "awg0", nil)
	}
	if st := run(`echo "3: awg0: <UP>"; exit 0`, context.Background()); !st.Known || !st.Present {
		t.Fatalf("present probe = %+v", st)
	}
	if st := run(`echo 'Device "awg0" does not exist.' >&2; exit 1`, context.Background()); !st.Known || st.Present {
		t.Fatalf("confirmed absence probe = %+v", st)
	}
	for _, script := range []string{
		`echo "permission denied" >&2; exit 2`,
		`sleep 1`,
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		st := run(script, ctx)
		cancel()
		if st.Known || st.Present {
			t.Fatalf("indeterminate probe = %+v for %q", st, script)
		}
	}
	if st := run(`echo "3: awg0: <UP>"; exit 0`, context.Background()); !st.Known || !st.Present {
		t.Fatalf("recovered probe = %+v", st)
	}

	// A missing `ip` is also unknown, not evidence of interface absence.
	t.Setenv("PATH", filepath.Join(dir, "missing"))
	st := Probe(context.Background(), "awg0", nil)
	if st.Known || st.Present {
		t.Fatalf("unavailable ip probe = %+v", st)
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "known") || string(raw) != `{"present":false,"peers":0}` {
		t.Fatalf("legacy status JSON changed: %s", raw)
	}
}
