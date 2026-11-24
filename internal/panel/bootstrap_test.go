package panel

import (
	"bytes"
	"encoding/base64"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amnezia-ui/internal/store"
)

func newTestStore(t *testing.T) store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "panel", store.DBFileName))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func testLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, nil))
}

func TestGenerateTokenFormat(t *testing.T) {
	tok, err := GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	if !strings.HasPrefix(tok, "awgb_") {
		t.Fatalf("token %q lacks awgb_ prefix", tok)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(tok, "awgb_"))
	if err != nil {
		t.Fatalf("base64url decode: %v", err)
	}
	if len(raw) != 32 {
		t.Fatalf("decoded length = %d, want 32", len(raw))
	}
	// Два токена различны.
	tok2, _ := GenerateToken()
	if tok == tok2 {
		t.Error("two generated tokens are identical")
	}
}

func TestEnsureBootstrapTokenLifecycle(t *testing.T) {
	st := newTestStore(t)
	path := filepath.Join(t.TempDir(), "bootstrap.token")
	var logs bytes.Buffer
	log := testLogger(&logs)

	// 1) Первичный старт: файл создан, store содержит только SHA-256.
	if err := EnsureBootstrapToken(st, path, log); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	token, err := ReadTokenFile(path)
	if err != nil {
		t.Fatalf("ReadTokenFile: %v", err)
	}
	if !strings.HasPrefix(token, "awgb_") {
		t.Fatalf("token file content %q lacks prefix", token)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Errorf("token file mode = %04o, want 0600", got)
	}
	rec, found, err := st.GetBootstrapToken()
	if err != nil || !found {
		t.Fatalf("GetBootstrapToken: found=%v err=%v", found, err)
	}
	if rec.TokenSHA256 != TokenSHA256Hex(token) {
		t.Errorf("store hash mismatch with file token")
	}
	if rec.UsedAt != nil {
		t.Error("fresh token already marked used")
	}

	// 2) Сам токен НИКОГДА не в логах; есть только указатель.
	logOut := logs.String()
	if strings.Contains(logOut, token) {
		t.Error("bootstrap token leaked into logs")
	}
	if strings.Contains(logOut, rec.TokenSHA256) {
		t.Error("token sha256 leaked into logs")
	}
	if !strings.Contains(logOut, "первичная настройка") || !strings.Contains(logOut, "bootstrap-token") {
		t.Errorf("log lacks pointer hint: %s", logOut)
	}

	// 3) Повторный старт не ротирует токен (файл и store согласованы).
	if err := EnsureBootstrapToken(st, path, log); err != nil {
		t.Fatalf("Ensure#2: %v", err)
	}
	token2, err := ReadTokenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if token2 != token {
		t.Error("token regenerated despite valid file/store pair")
	}

	// 4) Файл утерян/испорчен → токен невосстановим из хеша → новый.
	if err := os.WriteFile(path, []byte("awgb_tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnsureBootstrapToken(st, path, log); err != nil {
		t.Fatalf("Ensure#3: %v", err)
	}
	token3, err := ReadTokenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if token3 == token || token3 == "awgb_tampered" {
		t.Error("token not regenerated after file mismatch")
	}
	rec3, _, err := st.GetBootstrapToken()
	if err != nil {
		t.Fatal(err)
	}
	if rec3.TokenSHA256 != TokenSHA256Hex(token3) {
		t.Error("store hash not updated after regeneration")
	}

	// 5) Bootstrap завершён → файл удаляется, повторный старт не выпускает новый.
	if err := st.CompleteBootstrap("admin01", "argon2id$v=19$m=1,t=1,p=1$c2FsdA$aGFzaA", time.Now()); err != nil {
		t.Fatalf("CompleteBootstrap: %v", err)
	}
	if err := EnsureBootstrapToken(st, path, log); err != nil {
		t.Fatalf("Ensure#4: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("token file still present after bootstrap: %v", err)
	}
	if err := EnsureBootstrapToken(st, path, log); err != nil {
		t.Fatalf("Ensure#5: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("token file resurrected on later start: %v", err)
	}
}

func TestTokenPathFor(t *testing.T) {
	if got := TokenPathFor("/opt/amnezia/awg/panel"); got != "/opt/amnezia/awg/bootstrap.token" {
		t.Errorf("default data dir → %q", got)
	}
	if got := TokenPathFor("/var/lib/panel"); got != "/var/lib/bootstrap.token" {
		t.Errorf("custom data dir → %q", got)
	}
}
