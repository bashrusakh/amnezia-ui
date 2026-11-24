package panel

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func TestFixPermissions(t *testing.T) {
	root := t.TempDir() // имитация /opt/amnezia/awg
	dataDir := filepath.Join(root, "panel")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mkFile := func(path string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	awgConf := filepath.Join(root, "awg0.conf")
	key := filepath.Join(root, "wireguard_server_private_key.key")
	db := filepath.Join(dataDir, "panel.db")
	token := filepath.Join(root, "bootstrap.token")

	// Намеренно неверные права (как у upstream: 0644) и отсутствующий файл ключа №2.
	mkFile(awgConf, 0o644)
	mkFile(key, 0o644)
	mkFile(db, 0o644)
	mkFile(token, 0o644)
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(root, "absent.key") // не должен создаться

	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	FixPermissions(root, dataDir, token, log)

	for _, f := range []string{awgConf, key, db, token} {
		fi, err := os.Stat(f)
		if err != nil {
			t.Fatalf("stat %s: %v", f, err)
		}
		if got := fi.Mode().Perm(); got != 0o600 {
			t.Errorf("%s mode = %04o, want 0600", f, got)
		}
	}
	for _, d := range []string{root, dataDir} {
		fi, err := os.Stat(d)
		if err != nil {
			t.Fatalf("stat %s: %v", d, err)
		}
		if got := fi.Mode().Perm(); got != 0o700 {
			t.Errorf("%s mode = %04o, want 0700", d, got)
		}
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("missing file was created: %v", err)
	}
	if !bytes.Contains(buf.Bytes(), []byte("permissions fixed")) {
		t.Errorf("log has no fix record: %s", buf.String())
	}
}
