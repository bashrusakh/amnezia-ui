package panel

// Тесты HTTP-слоя backup/restore (пакет 6.1c, контракт §15).
//
// Покрытие по обязательным сценариям ТЗ §11/§15.13:
//   - GET отдаёт ZIP (магия/манифест/состав), секретов в логах нет;
//   - POST без confirm → ошибка формы, ничего не изменено;
//   - битый/чужой архив → _form-ошибка, состояние байт-в-байт;
//   - успешный restore: extras управляемого набора удалены, файлы/store
//     заменены, ВСЕ сессии невалидны, событие backup_restored;
//   - сбой применения конфига → операционный класс (не 500), состояние уже
//     новое, повтор идемпотентен;
//   - GET-инвариант store (backup — чтение).
//
// Ошибка "_form" уровня формы проверяется на МОДЕЛИ (preflightRestore →
// restoreErrs): рендер карта ожидается в HTML пакетом 6.2 (UI-шаблоны вне
// объёма 6.1c).

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/backup"
	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/store"
)

// restoreRequest — multipart POST /settings/restore (поле файла — "file",
// как в контракте §15).
func restoreRequest(t *testing.T, fields map[string]string, fileName string, fileData []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("WriteField(%s): %v", k, err)
		}
	}
	if fileName != "" {
		fw, err := mw.CreateFormFile("file", fileName)
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		if _, err := fw.Write(fileData); err != nil {
			t.Fatalf("write file part: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("multipart close: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, pathRestore, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func (e *env) doRestore(fields map[string]string, fileName string, fileData []byte, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	e.t.Helper()
	req := restoreRequest(e.t, fields, fileName, fileData)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

// dirSnapshot — хэши всех файлов каталога состояния: сравнение «байт-в-байт».
func dirSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	out := make(map[string]string, len(entries))
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, ent.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", ent.Name(), err)
		}
		out[ent.Name()] = fmt.Sprintf("%x", simpleSum(b))
	}
	return out
}

func simpleSum(b []byte) uint64 {
	var h uint64 = 14695981039346656037
	for _, c := range b {
		h ^= uint64(c)
		h *= 1099511628211
	}
	return h
}

func equalMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// getBackup выполняет GET /settings/backup и проверяет, что ответ — ZIP.
func (e *env) getBackup(cookies ...*http.Cookie) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := e.do(http.MethodGet, pathBackup, nil, cookies...)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("GET %s = %d, want 200; body: %s", pathBackup, rec.Code, rec.Body.String())
	}
	return rec
}

// zipEntries — содержимое ZIP-ответа: путь → байты.
func zipEntries(t *testing.T, raw []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	out := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %s: %v", f.Name, err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatalf("read entry %s: %v", f.Name, err)
		}
		out[f.Name] = b
	}
	return out
}

// ---------- GET /settings/backup ----------

func TestBackupDownloadServesZipWithoutSecretsInLogs(t *testing.T) {
	e := newEnv(t)
	cookie := e.completeSetup(testUser, testPass)

	// Представительное состояние: клиент в store до бэкапа.
	if err := e.st.CreateClient(store.Client{
		ID: "0123456789abcdef", Name: "alice", VPNIP: "10.8.1.2",
		PublicKey: "PUBALICE1", PrivateKey: "PRIVALICE1",
	}, time.Now()); err != nil {
		t.Fatalf("CreateClient: %v", err)
	}

	rec := e.getBackup(cookie)

	ct := rec.Header().Get("Content-Type")
	if ct != "application/zip" {
		t.Errorf("Content-Type = %q, want application/zip", ct)
	}
	// Имя файла детерминированно форматируется: amnezia-backup-<UTC basic>.zip.
	cd := rec.Header().Get("Content-Disposition")
	if !regexp.MustCompile(`^attachment; filename="amnezia-backup-\d{8}T\d{6}Z\.zip"$`).MatchString(cd) {
		t.Errorf("Content-Disposition = %q, want attachment; filename=\"amnezia-backup-<UTC>.zip\"", cd)
	}
	// SEC-3: архив содержит приватные ключи — кэширование запрещено.
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if pr := rec.Header().Get("Pragma"); pr != "no-cache" {
		t.Errorf("Pragma = %q, want no-cache", pr)
	}

	raw := rec.Body.Bytes()
	// Магия ZIP.
	if !bytes.HasPrefix(raw, []byte("PK\x03\x04")) {
		t.Fatalf("body is not a ZIP (magic %q)", raw[:min(4, len(raw))])
	}

	entries := zipEntries(t, raw)

	// Манифест: format_version 1.
	var man backup.Manifest
	if err := json.Unmarshal(entries["manifest.json"], &man); err != nil {
		t.Fatalf("manifest decode: %v", err)
	}
	if man.FormatVersion != backup.FormatVersion {
		t.Errorf("format_version = %d, want %d", man.FormatVersion, backup.FormatVersion)
	}

	// Состав: снапшот store + конфиг + минимум один ключ.
	if _, ok := entries["store/snapshot.json"]; !ok {
		t.Error("archive misses store/snapshot.json")
	}
	if _, ok := entries[backup.ConfFile]; !ok {
		t.Errorf("archive misses %s", backup.ConfFile)
	}
	keyCount := 0
	for name := range entries {
		if strings.HasSuffix(name, ".key") {
			keyCount++
		}
	}
	if keyCount == 0 {
		t.Errorf("archive misses *.key files (entries: %v)", keysOf(entries))
	}

	// Снапшот содержит клиента (состав реально восстановим).
	if !bytes.Contains(entries["store/snapshot.json"], []byte("0123456789abcdef")) {
		t.Error("snapshot misses created client")
	}

	// Контроль «секрет есть в архиве, но НЕ в логах»: материал ключей
	// seed-каталога (приватный ключ из awg0.conf и серверские *.key).
	// Позитив-контроль — по РАСПАКОВАННЫМ записям: Deflate меняет байты ZIP.
	secrets := []string{awgtest.Key(11), awgtest.Key(3), awgtest.Key(4)}
	for _, s := range secrets {
		found := false
		for _, b := range entries {
			if bytes.Contains(b, []byte(s)) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("positive control failed: archive does not contain seeded secret %q…", s[:8])
		}
		if strings.Contains(e.logs.String(), s) {
			t.Errorf("secret %q… leaked into logs", s[:8])
		}
	}
	// Состав/содержимое не логируются: в логах нет имён компонентов архива.
	for _, marker := range []string{"manifest.json", "snapshot.json"} {
		if strings.Contains(e.logs.String(), marker) {
			t.Errorf("archive composition %q leaked into logs", marker)
		}
	}
}

func TestBackupDownloadRequiresAuthAndMissingStateIs409(t *testing.T) {
	e := newEnv(t)
	cookie := e.completeSetup(testUser, testPass)

	// Аноним → 303 на login (requireAuth).
	rec := e.do(http.MethodGet, pathBackup, nil)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anon GET = %d loc %q, want 303 /login", rec.Code, rec.Header().Get("Location"))
	}

	// Отсутствует файл окружения → известный операционный класс: 409 + перевод.
	conf := filepath.Join(e.dataRoot, backup.ConfFile)
	if err := os.Rename(conf, conf+".bak"); err != nil {
		t.Fatalf("rename conf: %v", err)
	}
	rec = e.do(http.MethodGet, pathBackup, nil, cookie)
	if rec.Code != http.StatusConflict {
		t.Errorf("GET without conf = %d, want 409", rec.Code)
	}
	want := i18n.T(i18n.LangRU, "err.no_config")
	if !strings.Contains(rec.Body.String(), want) {
		t.Errorf("409 body lacks translated %q", want)
	}
	if err := os.Rename(conf+".bak", conf); err != nil {
		t.Fatalf("restore conf: %v", err)
	}
}

func TestBackupDownloadDoesNotMutateStore(t *testing.T) {
	e := newEnv(t)
	cookie := e.completeSetup(testUser, testPass)

	before := e.fingerprint()
	e.getBackup(cookie)
	after := e.fingerprint()
	if before != after {
		t.Fatalf("GET backup mutated store:\nbefore=%s\nafter=%s", before, after)
	}
}

// ---------- preflight: классификация отказов ДО мутаций ----------

func TestRestorePreflightClassifiesRejections(t *testing.T) {
	e := newEnv(t)
	e.completeSetup(testUser, testPass)

	archive, err := backup.Build(context.Background(), e.st, e.dataRoot)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Чужой архив: валидный ZIP с неизвестной версией формата.
	foreign := []byte("PK\x03\x04not-a-real-archive-but-nonempty")

	// Hook-архив SEC-1: штатный набор файлов состояния с запрещённой
	// hook-строкой в awg0.conf; файл затем возвращается байт-в-байт.
	conf := filepath.Join(e.dataRoot, backup.ConfFile)
	orig, err := os.ReadFile(conf)
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}
	hooked := append(append([]byte(nil), orig...), []byte("PostUp = /bin/evil\n")...)
	if err := os.WriteFile(conf, hooked, 0o600); err != nil {
		t.Fatalf("write hook conf: %v", err)
	}
	hook, err := backup.Build(context.Background(), e.st, e.dataRoot)
	if err != nil {
		t.Fatalf("Build hook archive: %v", err)
	}
	if err := os.WriteFile(conf, orig, 0o600); err != nil {
		t.Fatalf("restore conf: %v", err)
	}

	cases := []struct {
		name     string
		fields   map[string]string
		file     []byte
		wantCode string
	}{
		{"без confirm", map[string]string{"file": "x"}, archive, "err.restore_confirm"},
		{"confirm, но без файла", map[string]string{"confirm": "restore"}, nil, "err.restore_no_file"},
		{"битый архив", map[string]string{"confirm": "restore"}, []byte("garbage-not-zip"), "err.restore_invalid"},
		{"чужой архив", map[string]string{"confirm": "restore"}, foreign, "err.restore_invalid"},
		{"hook-строки в конфиге архива", map[string]string{"confirm": "restore"}, hook, "err.restore_hooks"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fileName := ""
			if tc.file != nil {
				fileName = "backup.zip"
			}
			p := e.app.preflightRestore(restoreRequest(t, tc.fields, fileName, tc.file))
			if p.code != tc.wantCode {
				t.Fatalf("code = %q, want %q", p.code, tc.wantCode)
			}
			if p.code == "" {
				t.Error("rejected preflight must carry a code")
			}
			// Отказ уровня формы: ровно "_form" с переведённым сообщением.
			errs := restoreErrs(i18n.LangRU, p.code)
			if len(errs) != 1 || errs["_form"] != i18n.T(i18n.LangRU, p.code) {
				t.Errorf("restoreErrs = %v, want single translated _form", errs)
			}
		})
	}

	// Валидный архив проходит и несёт манифест.
	p := e.app.preflightRestore(restoreRequest(t,
		map[string]string{"confirm": "restore"}, "backup.zip", archive))
	if p.code != "" {
		t.Fatalf("valid archive rejected: %q", p.code)
	}
	if p.man.FormatVersion != backup.FormatVersion {
		t.Errorf("manifest format_version = %d", p.man.FormatVersion)
	}
}

// ---------- POST: валидационные отказы не меняют состояние ----------

func TestRestoreWithoutConfirmKeepsStateByteForByte(t *testing.T) {
	e := newEnv(t)
	cookie := e.completeSetup(testUser, testPass)

	archive, err := backup.Build(context.Background(), e.st, e.dataRoot)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// Мутация ПОСЛЕ бэкапа: если бы confirm-гейта не было, состояние изменилось.
	if err := os.WriteFile(filepath.Join(e.dataRoot, "foreign.key"), []byte("junk"), 0o600); err != nil {
		t.Fatalf("write foreign.key: %v", err)
	}

	storeBefore := e.fingerprint()
	dirBefore := dirSnapshot(t, e.dataRoot)

	rec := e.doRestore(map[string]string{"file": "x"}, "backup.zip", archive, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST without confirm = %d, want 200", rec.Code)
	}
	// Отказ уровня формы: "_form" с переведённым сообщением на МОДЕЛИ
	// (рендер карта — зона пакета 6.2, контракт §15).
	want := i18n.T(i18n.LangRU, "err.restore_confirm")
	if got := restoreErrs(i18n.LangRU, "err.restore_confirm")["_form"]; got != want {
		t.Errorf("confirm rejection message = %q, want %q", got, want)
	}

	if storeBefore != e.fingerprint() {
		t.Fatal("POST without confirm mutated store")
	}
	if !equalMaps(dirBefore, dirSnapshot(t, e.dataRoot)) {
		t.Fatal("POST without confirm mutated state directory")
	}
	// Сессии живы: отказ до инвалидации.
	if rec := e.do(http.MethodGet, "/dashboard", nil, cookie); rec.Code != http.StatusOK {
		t.Errorf("session must survive a rejected restore, got %d", rec.Code)
	}
}

func TestRestoreCorruptArchiveKeepsStateByteForByte(t *testing.T) {
	e := newEnv(t)
	cookie := e.completeSetup(testUser, testPass)

	corrupt := []byte("this is definitely not a zip archive")

	storeBefore := e.fingerprint()
	dirBefore := dirSnapshot(t, e.dataRoot)

	rec := e.doRestore(map[string]string{"confirm": "restore"}, "backup.zip", corrupt, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST corrupt archive = %d, want 200 (_form, не 500/303)", rec.Code)
	}

	if storeBefore != e.fingerprint() {
		t.Fatal("corrupt archive mutated store (нарушение «байт-в-байт»)")
	}
	if !equalMaps(dirBefore, dirSnapshot(t, e.dataRoot)) {
		t.Fatal("corrupt archive mutated state directory (нарушение «байт-в-байт»)")
	}
	// Детали валидации не утекают в ответ (ТЗ §13).
	body := rec.Body.String()
	if strings.Contains(body, `name="confirm" value="restore" checked`) {
		t.Error("rejected archive must require a new acknowledgement")
	}
	for _, leak := range []string{"format_version", "manifest.json", "zip:", "EOF"} {
		if strings.Contains(body, leak) {
			t.Errorf("response leaks validation detail %q", leak)
		}
	}
	// Сессии живы — инвалидация происходит только после успешного Restore.
	if rec := e.do(http.MethodGet, "/dashboard", nil, cookie); rec.Code != http.StatusOK {
		t.Error("session must survive a rejected restore")
	}
}

// ---------- успешный restore ----------

func TestRestoreSuccessReplacesStateInvalidatesSessionsAndEmitsEvent(t *testing.T) {
	e := newEnv(t)
	cookie := e.completeSetup(testUser, testPass)

	// Состояние A: клиент есть ДО бэкапа.
	if err := e.st.CreateClient(store.Client{
		ID: "0123456789abcdef", Name: "alice", VPNIP: "10.8.1.2",
		PublicKey: "PUBALICE1", PrivateKey: "PRIVALICE1",
	}, time.Now()); err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	backupRec := e.getBackup(cookie)
	archive := backupRec.Body.Bytes()
	entries := zipEntries(t, archive)
	archivedConf := entries[backup.ConfFile]

	// Состояние B (после бэкапа): лишний клиент + extras и неуправляемый файл.
	if err := e.st.CreateClient(store.Client{
		ID: "fedcba9876543210", Name: "bob", VPNIP: "10.8.1.3",
		PublicKey: "PUBBOB1", PrivateKey: "PRIVBOB1",
	}, time.Now()); err != nil {
		t.Fatalf("CreateClient bob: %v", err)
	}
	if err := os.WriteFile(filepath.Join(e.dataRoot, "foreign.key"), []byte("foreign-psk"), 0o600); err != nil {
		t.Fatalf("write foreign.key: %v", err)
	}
	if err := os.WriteFile(filepath.Join(e.dataRoot, "keep.txt"), []byte("keep-me"), 0o600); err != nil {
		t.Fatalf("write keep.txt: %v", err)
	}

	rec := e.doRestore(map[string]string{"confirm": "restore"}, "backup.zip", archive, cookie)

	// Успех: 303 на /login с query-маркером (сессии погашены, flash недоступен).
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST restore = %d, want 303; body: %s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/login?restored=1" {
		t.Errorf("Location = %q, want /login?restored=1", loc)
	}

	// Точная замена managed-набора: extras удалён, неуправляемый файл цел.
	if _, err := os.Stat(filepath.Join(e.dataRoot, "foreign.key")); !os.IsNotExist(err) {
		t.Errorf("foreign.key must be deleted (err=%v)", err)
	}
	keep, err := os.ReadFile(filepath.Join(e.dataRoot, "keep.txt"))
	if err != nil || string(keep) != "keep-me" {
		t.Errorf("keep.txt must be untouched: %q, err=%v", keep, err)
	}
	// Файлы заменены байт-в-байт архивом.
	conf, err := os.ReadFile(filepath.Join(e.dataRoot, backup.ConfFile))
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}
	if !bytes.Equal(conf, archivedConf) {
		t.Error("awg0.conf not replaced by archived bytes")
	}

	// Store заменён: bob исчез, alice вернулась.
	if _, found, err := e.st.GetClient("fedcba9876543210"); err != nil || found {
		t.Errorf("bob must be gone after restore (found=%v err=%v)", found, err)
	}
	if _, found, err := e.st.GetClient("0123456789abcdef"); err != nil || !found {
		t.Errorf("alice must be restored (found=%v err=%v)", found, err)
	}

	// Событие backup_restored с Detail = число клиентов восстановленного
	// состояния (ровно 1 — alice).
	ev := findEvent(t, e, store.EventBackupRestored)
	if ev.Detail != "1" {
		t.Errorf("backup_restored.Detail = %q, want \"1\"", ev.Detail)
	}

	// ВСЕ сессии невалидны: старый cookie → login.
	if rec := e.do(http.MethodGet, "/dashboard", nil, cookie); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("old session after restore = %d, want 303 login", rec.Code)
	}

	// Конфиг применён штатным протоколом: контролируемый awg-quick down/up.
	confPath := filepath.Join(e.dataRoot, backup.ConfFile)
	if !hasCall(e.fakeAWG.Calls, "awg-quick", "down", confPath) ||
		!hasCall(e.fakeAWG.Calls, "awg-quick", "up", confPath) {
		t.Errorf("restart protocol not executed (calls=%v)", e.fakeAWG.Calls)
	}

	// Вход восстановленной учёткой работает (store заменён, admin в архиве).
	e.loginPOST(testUser, testPass)

	// Секреты не попали в логи и на этом пути.
	for _, s := range []string{awgtest.Key(11), awgtest.Key(3), awgtest.Key(4)} {
		if strings.Contains(e.logs.String(), s) {
			t.Errorf("secret %q… leaked into logs", s[:8])
		}
	}
}

// ---------- сбой применения конфига ----------

func TestRestoreApplyFailureIsOperationalPartialAndIdempotentRetry(t *testing.T) {
	e := newEnv(t)
	cookie := e.completeSetup(testUser, testPass)

	if err := e.st.CreateClient(store.Client{
		ID: "0123456789abcdef", Name: "alice", VPNIP: "10.8.1.2",
		PublicKey: "PUBALICE1", PrivateKey: "PRIVALICE1",
	}, time.Now()); err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	archive := e.getBackup(cookie).Body.Bytes()

	// Мутация после бэкапа + extras: observability частичности.
	if err := e.st.CreateClient(store.Client{
		ID: "fedcba9876543210", Name: "bob", VPNIP: "10.8.1.3",
		PublicKey: "PUBBOB1", PrivateKey: "PRIVBOB1",
	}, time.Now()); err != nil {
		t.Fatalf("CreateClient bob: %v", err)
	}
	if err := os.WriteFile(filepath.Join(e.dataRoot, "foreign.key"), []byte("foreign-psk"), 0o600); err != nil {
		t.Fatalf("write foreign.key: %v", err)
	}

	// Сбой шага up контролируемого перезапуска.
	confPath := filepath.Join(e.dataRoot, backup.ConfFile)
	failKey := awgtest.KeyOf("awg-quick", "up", confPath)
	e.fakeAWG.Fail[failKey] = errors.New("simulated awg-quick up failure")

	rec := e.doRestore(map[string]string{"confirm": "restore"}, "backup.zip", archive, cookie)

	// Известный операционный класс: 303 с маркером, НЕ 500.
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("apply failure = %d, want 303 (операционный класс); body: %s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/login?restored=1&apply_failed=1" {
		t.Errorf("Location = %q, want /login?restored=1&apply_failed=1", loc)
	}
	if !strings.Contains(e.logs.String(), "configuration apply failed") {
		t.Error("apply failure must be logged with details")
	}

	// Заявленная частичность: store/файлы УЖЕ новое.
	if _, found, err := e.st.GetClient("fedcba9876543210"); err != nil || found {
		t.Errorf("store must be replaced despite apply failure (found=%v err=%v)", found, err)
	}
	if _, err := os.Stat(filepath.Join(e.dataRoot, "foreign.key")); !os.IsNotExist(err) {
		t.Errorf("extras must be deleted despite apply failure (err=%v)", err)
	}
	// Событие сбоя; backup_restored НЕ записан (применение не удалось).
	findEvent(t, e, store.EventBackupApplyFailed)
	if hasEvent(e, store.EventBackupRestored) {
		t.Error("backup_restored must not be emitted on apply failure")
	}
	// Сессии погашены и в этом пути (инвалидация до применения).
	if rec := e.do(http.MethodGet, "/dashboard", nil, cookie); rec.Code != http.StatusSeeOther {
		t.Error("old session must be invalidated even on apply failure")
	}

	// Повтор идемпотентен: тот же архив после re-login при снятом сбое.
	delete(e.fakeAWG.Fail, failKey)
	dirAfterFailure := dirSnapshot(t, e.dataRoot)
	retryCookie := e.loginPOST(testUser, testPass)

	rec = e.doRestore(map[string]string{"confirm": "restore"}, "backup.zip", archive, retryCookie)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?restored=1" {
		t.Fatalf("retry = %d loc %q, want 303 /login?restored=1", rec.Code, rec.Header().Get("Location"))
	}
	if !equalMaps(dirAfterFailure, dirSnapshot(t, e.dataRoot)) {
		t.Error("idempotent retry must leave state files byte-for-byte equal")
	}
	if _, found, err := e.st.GetClient("0123456789abcdef"); err != nil || !found {
		t.Errorf("alice missing after retry (found=%v err=%v)", found, err)
	}
	findEvent(t, e, store.EventBackupRestored) // теперь записан
}

// ---------- хелперы событий/вызовов ----------

func findEvent(t *testing.T, e *env, typ string) store.Event {
	t.Helper()
	events, err := e.st.ListEvents(0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	for _, ev := range events {
		if ev.Type == typ {
			return ev
		}
	}
	t.Fatalf("event %q not found in journal (%d events)", typ, len(events))
	return store.Event{}
}

func hasCall(calls []awgtest.Call, name string, args ...string) bool {
	for _, c := range calls {
		if c.Name != name || len(c.Args) != len(args) {
			continue
		}
		match := true
		for i, a := range args {
			if c.Args[i] != a {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func keysOf(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// ---------- S6-3: кэш bootstrapped после restore ----------

// TestRestoreWithoutAdminReturnsPanelToSetupMode — restore снапшота БЕЗ admin:
// кэш bootstrapped согласован со store, гейт ведёт на /setup (а не /login),
// новый bootstrap-токен выпущен существующим EnsureBootstrapToken —
// POST /setup работает без 500. До фикса кэш оставался true до перезапуска:
// GET /setup → 404, POST /setup → 500 «record missing».
func TestRestoreWithoutAdminReturnsPanelToSetupMode(t *testing.T) {
	e := newEnv(t)
	oldCookie := e.completeSetup(testUser, testPass) // окружение стартует с admin

	// Архив БЕЗ admin: отдельный чистый store + минимальный каталог состояния.
	src, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatalf("open source store: %v", err)
	}
	defer src.Close()
	srcDir := t.TempDir()
	for name, content := range map[string]string{
		"awg0.conf":  "[Interface]\nPrivateKey = NEW_PRIVATE\nAddress = 10.8.0.1/24\n",
		"server.key": "NEW_PRIVATE\n",
	} {
		if err := os.WriteFile(filepath.Join(srcDir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	archive, err := backup.Build(context.Background(), src, srcDir)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	rec := e.doRestore(map[string]string{"confirm": "restore"}, "backup.zip", archive, oldCookie)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?restored=1" {
		t.Fatalf("restore = %d loc %q, want 303 /login?restored=1", rec.Code, rec.Header().Get("Location"))
	}

	// Кэш согласован с store: admin нет → режим первичной настройки.
	if e.app.bootstrapped.Load() {
		t.Fatal("bootstrapped cache must be false after admin-less restore")
	}
	// Login-гейт согласован: защищённый путь ведёт на /setup, не на /login.
	if rec := e.do(http.MethodGet, "/dashboard", nil); rec.Code != http.StatusSeeOther ||
		rec.Header().Get("Location") != "/setup" {
		t.Errorf("anonymous /dashboard after restore = %d loc %q, want 303 /setup",
			rec.Code, rec.Header().Get("Location"))
	}
	// Форма настройки доступна (до фикса — 404 из-за stale-кэша true).
	if rec := e.do(http.MethodGet, "/setup", nil); rec.Code != http.StatusOK {
		t.Errorf("GET /setup = %d, want 200", rec.Code)
	}
	// Штатная первичная настройка: новый токен выпущен, POST без 500.
	if rec := e.do(http.MethodPost, "/setup", setupForm(e.token(), "admin02", testPass)); rec.Code != http.StatusSeeOther ||
		rec.Header().Get("Location") != "/dashboard" {
		t.Errorf("POST /setup after restore = %d loc %q, want 303 /dashboard (no 500); body: %s",
			rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if !e.app.bootstrapped.Load() {
		t.Error("bootstrapped must be true after successful re-setup")
	}
}

// TestRestoreWithAdminSetupPostReturns409 — restore снапшота С admin: bucket
// bootstrap в архив не входит (решение §11) и EnsureBootstrapToken при живом
// admin токен не переиздаёт, кэш bootstrapped=true. POST /setup без активной
// записи токена обязан отвечать 409 с generic-сообщением (контракт §7.1/§3),
// а НЕ 500 «bootstrap record missing» (ТЗ §13 — без утечки состояния).
func TestRestoreWithAdminSetupPostReturns409(t *testing.T) {
	e := newEnv(t)
	oldCookie := e.completeSetup(testUser, testPass) // окружение стартует с admin

	// Архив С admin: отдельный чистый store, где уже завершена настройка.
	src, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatalf("open source store: %v", err)
	}
	defer src.Close()
	if err := src.PutBootstrapToken(
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", time.Now()); err != nil {
		t.Fatalf("PutBootstrapToken: %v", err)
	}
	if err := src.CompleteBootstrap("admin01", "$argon2id$v=19$fake", time.Now()); err != nil {
		t.Fatalf("CompleteBootstrap: %v", err)
	}
	srcDir := t.TempDir()
	for name, content := range map[string]string{
		"awg0.conf":  "[Interface]\nPrivateKey = OLD_PRIVATE\nAddress = 10.8.0.1/24\n",
		"server.key": "OLD_PRIVATE\n",
	} {
		if err := os.WriteFile(filepath.Join(srcDir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	archive, err := backup.Build(context.Background(), src, srcDir)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	rec := e.doRestore(map[string]string{"confirm": "restore"}, "backup.zip", archive, oldCookie)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?restored=1" {
		t.Fatalf("restore = %d loc %q, want 303 /login?restored=1", rec.Code, rec.Header().Get("Location"))
	}

	// Предусловие дискриминатора: admin восстановлен, активной записи токена нет.
	if _, adminFound, err := e.st.GetAdmin(); err != nil || !adminFound {
		t.Fatalf("GetAdmin: found=%v err=%v, want present", adminFound, err)
	}
	if _, found, err := e.st.GetBootstrapToken(); err != nil || found {
		t.Fatalf("GetBootstrapToken: found=%v err=%v, want no record", found, err)
	}

	// Контракт сохраняется: после настройки GET /setup → 404.
	if rec := e.do(http.MethodGet, "/setup", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /setup after restore with admin = %d, want 404", rec.Code)
	}

	// Инвариант: POST /setup без активной записи токена → 409 generic, не 500.
	rec = e.do(http.MethodPost, "/setup", setupForm("awgb_anytoken", "admin02", testPass))
	if rec.Code != http.StatusConflict {
		t.Errorf("POST /setup with empty bootstrap bucket = %d, want 409; body: %s",
			rec.Code, rec.Body.String())
	}
	if want := i18n.T(i18n.LangRU, "err.token_used"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("POST /setup body lacks generic %q: %q", want, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "record missing") {
		t.Errorf("POST /setup body leaks internal state: %q", rec.Body.String())
	}
}
