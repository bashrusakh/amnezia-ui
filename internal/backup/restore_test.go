package backup_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"amnezia-ui/internal/backup"
	"amnezia-ui/internal/store"
)

// Литералы формата архива v1 (см. документацию пакета backup): манифест и
// путь снапшота не экспортированы, но входят в публичный контракт формата.
const (
	testManifestPath = "manifest.json"
	testSnapshotPath = "store/snapshot.json"
)

// ---------- хелперы восстановления ----------

func buildArchive(t *testing.T) []byte {
	t.Helper()
	src := newStore(t)
	seedStore(t, src)
	raw, err := backup.Build(context.Background(), src, newAwgDir(t))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return raw
}

// unpackArchive разбирает архив на манифест и payload-записи (без manifest.json).
func unpackArchive(t *testing.T, raw []byte) (backup.Manifest, map[string][]byte) {
	t.Helper()
	entries := readArchive(t, raw)
	var man backup.Manifest
	if err := json.Unmarshal(entries[testManifestPath], &man); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	delete(entries, testManifestPath)
	return man, entries
}

// packArchive собирает архив из манифеста и записей (манифест первым).
func packArchive(t *testing.T, man backup.Manifest, entries map[string][]byte) []byte {
	t.Helper()
	manJSON, err := json.Marshal(man)
	if err != nil {
		t.Fatalf("encode manifest: %v", err)
	}
	names := make([]string, 0, len(entries))
	for n := range entries {
		names = append(names, n)
	}
	sort.Strings(names)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	zipAdd(t, zw, testManifestPath, manJSON)
	for _, n := range names {
		zipAdd(t, zw, n, entries[n])
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func zipAdd(t *testing.T, zw *zip.Writer, name string, data []byte) {
	t.Helper()
	w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
	if err != nil {
		t.Fatalf("zip create %s: %v", name, err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatalf("zip write %s: %v", name, err)
	}
}

func setComponentSize(t *testing.T, man *backup.Manifest, path string, size int64) {
	t.Helper()
	for i := range man.Components {
		if man.Components[i].Path == path {
			man.Components[i].Size = size
			return
		}
	}
	t.Fatalf("component %q not found in manifest", path)
}

func renameComponent(t *testing.T, man *backup.Manifest, entries map[string][]byte, from, to string) {
	t.Helper()
	found := false
	for i := range man.Components {
		if man.Components[i].Path == from {
			man.Components[i].Path = to
			found = true
		}
	}
	data, ok := entries[from]
	if !found || !ok {
		t.Fatalf("entry %q not found", from)
	}
	delete(entries, from)
	entries[to] = data
}

// seedTargetPrestates — отличное от архива состояние назначения: его изменения
// после отклонённого Restore видны байт-в-байт.
func seedTargetPrestates(t *testing.T, s store.Store) {
	t.Helper()
	now := time.Now().UTC()
	if err := s.PutBootstrapToken("0000000000000000000000000000000000000000000000000000000000000000", now); err != nil {
		t.Fatalf("PutBootstrapToken: %v", err)
	}
	if err := s.CompleteBootstrap("target-admin", "$argon2id$v=19$m=65536,t=1,p=1$aGFzaA$aGFzaA", now); err != nil {
		t.Fatalf("CompleteBootstrap: %v", err)
	}
	if err := s.CreateClient(store.Client{
		ID: "pre", Name: "Pre", VPNIP: "10.9.9.9", PublicKey: "PUB_PRE", Enabled: true,
	}, now); err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	if err := s.PutSetting("pre", "existing"); err != nil {
		t.Fatalf("PutSetting: %v", err)
	}
	if err := s.AppendEvent(store.Event{Type: "pre", Severity: store.SeverityInfo}, now); err != nil {
		t.Fatalf("AppendEvent: %v", err)
	}
}

func writePreFiles(t *testing.T, dir string) {
	t.Helper()
	for name, content := range map[string]string{
		"awg0.conf":   "OLD\n",
		"old_bad.key": "OLDKEY\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
}

// stateCapture — байт-в-байт состояние store (снапшот как JSON) и каталога.
type stateCapture struct {
	snap    []byte
	dirMode fs.FileMode
	files   map[string][]byte
	modes   map[string]fs.FileMode
}

func captureState(t *testing.T, s store.Store, dir string) stateCapture {
	t.Helper()
	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	snapJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	st := stateCapture{snap: snapJSON, files: map[string][]byte{}, modes: map[string]fs.FileMode{}}
	di, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	st.dirMode = di.Mode().Perm()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	for _, e := range ents {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		info, err := e.Info()
		if err != nil {
			t.Fatalf("info %s: %v", e.Name(), err)
		}
		st.files[e.Name()] = data
		st.modes[e.Name()] = info.Mode().Perm()
	}
	return st
}

// ---------- тесты ----------

// TestRestoreRoundtrip — Build → Restore в новый пустой store: файлы
// идентичны, рабочая конфигурация восстановлена.
func TestRestoreRoundtrip(t *testing.T) {
	raw := buildArchive(t)

	dst := newStore(t)
	dstDir := t.TempDir()
	if err := backup.Restore(raw, dst, dstDir); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	// Файлы каталога состояния байт-в-байт и без лишних.
	for name, want := range awgFiles {
		got, err := os.ReadFile(filepath.Join(dstDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if !bytes.Equal(got, []byte(want)) {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	ents, err := os.ReadDir(dstDir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(ents) != len(awgFiles) {
		t.Errorf("restored dir has %d files, want %d", len(ents), len(awgFiles))
	}

	// Рабочая конфигурация в «новом» store.
	admin, ok, err := dst.GetAdmin()
	if err != nil || !ok {
		t.Fatalf("GetAdmin: ok=%v err=%v", ok, err)
	}
	if admin.Username != "admin" {
		t.Errorf("admin = %q, want admin", admin.Username)
	}
	clients, err := dst.ListClients()
	if err != nil {
		t.Fatalf("ListClients: %v", err)
	}
	if len(clients) != 2 {
		t.Errorf("clients = %d, want 2", len(clients))
	}
	lim, ok, err := dst.GetLimits("c1")
	if err != nil || !ok || lim.DownMbps != 100 || lim.ClassID != 7 {
		t.Errorf("limits c1 = %+v ok=%v err=%v, want 100/7", lim, ok, err)
	}
	q, ok, err := dst.GetQuota("c1")
	if err != nil || !ok || q.LimitBytes != 1<<40 || q.UsedRX != 222 || q.UsedTX != 444 {
		t.Errorf("quota c1 = %+v ok=%v err=%v, want 1<<40/222/444", q, ok, err)
	}
	v, ok, err := dst.GetSetting(store.KeyServerEndpoint)
	if err != nil || !ok || v != "203.0.113.10" {
		t.Errorf("setting endpoint = %q ok=%v err=%v", v, ok, err)
	}
	// Bootstrap-токен в архив не входит — на назначении его быть не должно.
	if _, ok, _ := dst.GetBootstrapToken(); ok {
		t.Error("bootstrap token unexpectedly restored")
	}
}

// TestRestoreMatchesSourceSnapshot — восстановленный снапшот идентичен
// снапшоту из архива (meta, admin, clients, ip_alloc, quota, limits,
// counters, events, settings).
func TestRestoreMatchesSourceSnapshot(t *testing.T) {
	raw := buildArchive(t)

	srcEntries := readArchive(t, raw)
	var srcSnap store.Snapshot
	if err := json.Unmarshal(srcEntries[testSnapshotPath], &srcSnap); err != nil {
		t.Fatalf("decode archive snapshot: %v", err)
	}
	// JSON-контракт v1: ClientID (json:"-") в JSON не попадает и восстанавливается
	// из ключа bucket'а — нормализуем декодированный снапшот к виду Snapshot().
	for id, q := range srcSnap.Quota {
		q.ClientID = id
		srcSnap.Quota[id] = q
	}
	for id, l := range srcSnap.Limits {
		l.ClientID = id
		srcSnap.Limits[id] = l
	}
	for id, c := range srcSnap.Counters {
		c.ClientID = id
		srcSnap.Counters[id] = c
	}

	dst := newStore(t)
	if err := backup.Restore(raw, dst, t.TempDir()); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	got, err := dst.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !reflect.DeepEqual(got, srcSnap) {
		t.Errorf("restored snapshot differs from archive snapshot:\ngot  %+v\nwant %+v", got, srcSnap)
	}
}

// TestRestoreFilePermissions — каталог 0700, файлы 0600.
func TestRestoreFilePermissions(t *testing.T) {
	raw := buildArchive(t)
	dst := newStore(t)
	dir := filepath.Join(t.TempDir(), "state")
	if err := backup.Restore(raw, dst, dir); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	di, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if got := di.Mode().Perm(); got != 0o700 {
		t.Errorf("dir mode = %o, want 700", got)
	}
	for name := range awgFiles {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if got := fi.Mode().Perm(); got != 0o600 {
			t.Errorf("%s mode = %o, want 600", name, got)
		}
	}
}

// TestRestoreRejectsInvalidArchives — таблица отказов валидации: в каждом
// случае Restore возвращает ошибку, а состояние store и каталога байт-в-байт
// не меняется (валидация предшествует каким-либо мутациям).
func TestRestoreRejectsInvalidArchives(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, man *backup.Manifest, entries map[string][]byte)
	}{
		{"чужая версия формата", func(_ *testing.T, man *backup.Manifest, _ map[string][]byte) {
			man.FormatVersion = 99
		}},
		{"неизвестный schema_version", func(t *testing.T, man *backup.Manifest, entries map[string][]byte) {
			var snap store.Snapshot
			if err := json.Unmarshal(entries[testSnapshotPath], &snap); err != nil {
				t.Fatalf("decode snapshot: %v", err)
			}
			snap.Meta.SchemaVersion = 99
			raw, err := json.Marshal(snap)
			if err != nil {
				t.Fatalf("encode snapshot: %v", err)
			}
			entries[testSnapshotPath] = raw
			setComponentSize(t, man, testSnapshotPath, int64(len(raw)))
			man.SchemaVersion = 99
		}},
		{"лишний компонент", func(_ *testing.T, _ *backup.Manifest, entries map[string][]byte) {
			entries["extra.txt"] = []byte("surprise")
		}},
		{"недостающий компонент", func(_ *testing.T, _ *backup.Manifest, entries map[string][]byte) {
			delete(entries, "wireguard_psk.key")
		}},
		{"несовпадение размера", func(_ *testing.T, man *backup.Manifest, _ map[string][]byte) {
			for i := range man.Components {
				if man.Components[i].Path == backup.ConfFile {
					man.Components[i].Size++
				}
			}
		}},
		{"path traversal ../evil", func(t *testing.T, man *backup.Manifest, entries map[string][]byte) {
			renameComponent(t, man, entries, "wireguard_psk.key", "../evil")
		}},
		{"абсолютный путь", func(t *testing.T, man *backup.Manifest, entries map[string][]byte) {
			renameComponent(t, man, entries, "wireguard_psk.key", "/tmp/evil.key")
		}},
		{"битый snapshot.json", func(t *testing.T, man *backup.Manifest, entries map[string][]byte) {
			corrupt := []byte("{ this is not json")
			entries[testSnapshotPath] = corrupt
			setComponentSize(t, man, testSnapshotPath, int64(len(corrupt)))
		}},
		{"нет ключей", func(_ *testing.T, man *backup.Manifest, entries map[string][]byte) {
			for i := 0; i < len(man.Components); {
				if strings.HasSuffix(man.Components[i].Path, ".key") {
					man.Components = append(man.Components[:i], man.Components[i+1:]...)
					continue
				}
				i++
			}
			for name := range entries {
				if strings.HasSuffix(name, ".key") {
					delete(entries, name)
				}
			}
		}},
		{"null-коллекция снапшота", func(t *testing.T, man *backup.Manifest, entries map[string][]byte) {
			// "clients": null — не-nil инвариант store.ValidateSnapshot.
			var snap store.Snapshot
			if err := json.Unmarshal(entries[testSnapshotPath], &snap); err != nil {
				t.Fatalf("decode snapshot: %v", err)
			}
			snap.Clients = nil
			raw, err := json.Marshal(snap)
			if err != nil {
				t.Fatalf("encode snapshot: %v", err)
			}
			entries[testSnapshotPath] = raw
			setComponentSize(t, man, testSnapshotPath, int64(len(raw)))
		}},
		{"ip_alloc без клиента", func(t *testing.T, man *backup.Manifest, entries map[string][]byte) {
			// Сирота в ip_alloc: согласованность ip_alloc ↔ clients.
			var snap store.Snapshot
			if err := json.Unmarshal(entries[testSnapshotPath], &snap); err != nil {
				t.Fatalf("decode snapshot: %v", err)
			}
			snap.IPAlloc["10.8.99.99"] = "ghost"
			raw, err := json.Marshal(snap)
			if err != nil {
				t.Fatalf("encode snapshot: %v", err)
			}
			entries[testSnapshotPath] = raw
			setComponentSize(t, man, testSnapshotPath, int64(len(raw)))
		}},
		{"SEC-1: hook-ключ PostUp в [Interface]", func(t *testing.T, man *backup.Manifest, entries map[string][]byte) {
			conf := []byte("[Interface]\nPrivateKey = K\nAddress = 10.8.0.1/24\nPostUp = /bin/evil\n")
			entries[backup.ConfFile] = conf
			setComponentSize(t, man, backup.ConfFile, int64(len(conf)))
		}},
		{"SEC-1: hook-ключ PostDown в секции [Peer]", func(t *testing.T, man *backup.Manifest, entries map[string][]byte) {
			conf := []byte("[Interface]\nPrivateKey = K\n\n[Peer]\nPublicKey = P\nPostDown = /bin/evil\n")
			entries[backup.ConfFile] = conf
			setComponentSize(t, man, backup.ConfFile, int64(len(conf)))
		}},
		{"SEC-1: регистр-вариант POSTUP (fail-closed)", func(t *testing.T, man *backup.Manifest, entries map[string][]byte) {
			conf := []byte("[Interface]\nPrivateKey = K\nPOSTUP = /bin/evil\n")
			entries[backup.ConfFile] = conf
			setComponentSize(t, man, backup.ConfFile, int64(len(conf)))
		}},
		{"SEC-1: hook-ключ PreUp", func(t *testing.T, man *backup.Manifest, entries map[string][]byte) {
			conf := []byte("[Interface]\nPrivateKey = K\nPreUp = /bin/evil\n")
			entries[backup.ConfFile] = conf
			setComponentSize(t, man, backup.ConfFile, int64(len(conf)))
		}},
		{"SEC-1: hook-ключ PreDown", func(t *testing.T, man *backup.Manifest, entries map[string][]byte) {
			conf := []byte("[Interface]\nPrivateKey = K\nPreDown = /bin/evil\n")
			entries[backup.ConfFile] = conf
			setComponentSize(t, man, backup.ConfFile, int64(len(conf)))
		}},
		{"S6-2: сирота quota в снапшоте архива (интеграция)", func(t *testing.T, man *backup.Manifest, entries map[string][]byte) {
			// ValidateSnapshot — владелец проверки; restore обязан её применять.
			var snap store.Snapshot
			if err := json.Unmarshal(entries[testSnapshotPath], &snap); err != nil {
				t.Fatalf("decode snapshot: %v", err)
			}
			snap.Quota["ghost"] = store.Quota{Period: store.QuotaPeriodDaily}
			raw, err := json.Marshal(snap)
			if err != nil {
				t.Fatalf("encode snapshot: %v", err)
			}
			entries[testSnapshotPath] = raw
			setComponentSize(t, man, testSnapshotPath, int64(len(raw)))
		}},
		{"S6-1: объявленный размер за per-entry капом", func(t *testing.T, man *backup.Manifest, _ map[string][]byte) {
			// Ложь манифеста: чтение ограничено константой бюджета, а не c.Size.
			setComponentSize(t, man, backup.ConfFile, backup.PerEntrySizeCap+1)
		}},
		{"S6-1: сумма заявленных размеров за глобальным капом", func(t *testing.T, man *backup.Manifest, _ map[string][]byte) {
			// Каждая запись в per-entry капе, но их сумма > TotalSizeCap.
			setComponentSize(t, man, testSnapshotPath, backup.PerEntrySizeCap)
			setComponentSize(t, man, backup.ConfFile, backup.PerEntrySizeCap)
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			man, entries := unpackArchive(t, buildArchive(t))
			tc.mutate(t, &man, entries)
			bad := packArchive(t, man, entries)

			dst := newStore(t)
			seedTargetPrestates(t, dst)
			dstDir := t.TempDir()
			writePreFiles(t, dstDir)

			before := captureState(t, dst, dstDir)
			if err := backup.Restore(bad, dst, dstDir); err == nil {
				t.Fatal("Restore: want error, got nil")
			}
			after := captureState(t, dst, dstDir)
			if !reflect.DeepEqual(before, after) {
				t.Error("state changed after rejected restore (store or dir)")
			}
		})
	}
}

// TestRestoreEmptySnapshotInstallsEmptyState — пустой снапшет = чистая
// установка пустого состояния: прежний контент store полностью заменён,
// схема остаётся рабочей.
func TestRestoreEmptySnapshotInstallsEmptyState(t *testing.T) {
	empty := store.Snapshot{
		Meta:     store.Meta{SchemaVersion: 1},
		Clients:  []store.Client{},
		IPAlloc:  map[string]string{},
		Quota:    map[string]store.Quota{},
		Limits:   map[string]store.Limits{},
		Counters: map[string]store.Counters{},
		Events:   []store.Event{},
		Settings: map[string]string{},
	}
	snapJSON, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("encode empty snapshot: %v", err)
	}
	conf := []byte("[Interface]\nPrivateKey = NEW\n")
	key := []byte("NEWKEY\n")
	entries := map[string][]byte{
		testSnapshotPath: snapJSON,
		backup.ConfFile:  conf,
		"server.key":     key,
	}
	man := backup.Manifest{
		FormatVersion: backup.FormatVersion,
		SchemaVersion: 1,
		CreatedAt:     time.Now().UTC(),
		Components: []backup.Component{
			{Name: "store", Path: testSnapshotPath, Size: int64(len(snapJSON))},
			{Name: backup.ConfFile, Path: backup.ConfFile, Size: int64(len(conf))},
			{Name: "server.key", Path: "server.key", Size: int64(len(key))},
		},
	}

	dst := newStore(t)
	seedTargetPrestates(t, dst)
	dstDir := t.TempDir()
	writePreFiles(t, dstDir)

	if err := backup.Restore(packArchive(t, man, entries), dst, dstDir); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	snap, err := dst.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Clients) != 0 || len(snap.Settings) != 0 || len(snap.Events) != 0 || snap.Admin != nil {
		t.Errorf("state not empty after empty-snapshot restore: %+v", snap)
	}
	if _, ok, _ := dst.GetBootstrapToken(); ok {
		t.Error("bootstrap token survived empty-snapshot restore")
	}
	m, err := dst.Meta()
	if err != nil || m.SchemaVersion != 1 {
		t.Errorf("Meta = %+v err=%v, want schema 1", m, err)
	}
	// Прошлые файлы состояния заменены архивными.
	if got, err := os.ReadFile(filepath.Join(dstDir, backup.ConfFile)); err != nil || !bytes.Equal(got, conf) {
		t.Errorf("awg0.conf = %q err=%v, want archive content", got, err)
	}
}

// ---------- SEC-1 / S6-1: положительные случаи и класс отказа ----------

// archiveWithConf — архив штатной сборки с подменённым содержимым awg0.conf
// (размер в манифесте синхронизируется).
func archiveWithConf(t *testing.T, conf string) []byte {
	t.Helper()
	man, entries := unpackArchive(t, buildArchive(t))
	entries[backup.ConfFile] = []byte(conf)
	setComponentSize(t, &man, backup.ConfFile, int64(len(conf)))
	return packArchive(t, man, entries)
}

// TestValidateStandardGeneratedConfPasses — штатно сгенерированный конфиг
// (upstream-стиль: секции, канон Key = Value, комментарии, hook-слово в
// значении) проходит валидацию: SEC-1 не задевает штатный поток, комментарии
// ключами не считаются.
func TestValidateStandardGeneratedConfPasses(t *testing.T) {
	for name, conf := range map[string]string{
		"стандартный рендер панели": "[Interface]\nPrivateKey = SERVER_PRIVATE\n" +
			"Address = 10.8.0.1/24\nListenPort = 55424\nS1 = 0\nS2 = 0\n\n" +
			"[Peer]\nPublicKey = PUB_C1\nAllowedIPs = 10.8.0.2/32\n",
		"hook-текст только в комментариях": "# PostUp = upstream comment\n" +
			"[Interface]\nPrivateKey = K\n#   PostDown = indented comment\n",
		"hook-слово в значении, не в ключе": "[Interface]\nPrivateKey = K\nDNS = PostUp\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := backup.Validate(archiveWithConf(t, conf), newStore(t)); err != nil {
				t.Fatalf("Validate standard conf: %v", err)
			}
		})
	}
}

// TestValidateHookArchivesRejectedAsHookClass — SEC-1 (контракт §15.3/§15.7):
// каждая hook-строка архива отказывает РОВНО классом ErrHookKeys — к нему
// HTTP-слой мапит различимый ключ err.restore_hooks вместо общего
// err.restore_invalid; содержимое конфига в сообщение не попадает (§13).
// Штатные конфиги — TestValidateStandardGeneratedConfPasses.
func TestValidateHookArchivesRejectedAsHookClass(t *testing.T) {
	cases := map[string]string{
		"PostUp в [Interface]": "[Interface]\nPrivateKey = K\nPostUp = /bin/evil\n",
		"PostDown в [Peer]":    "[Interface]\nPrivateKey = K\n\n[Peer]\nPublicKey = P\nPostDown = /bin/evil\n",
		"регистр POSTUP":       "[Interface]\nPrivateKey = K\nPOSTUP = /bin/evil\n",
		"PreUp":                "[Interface]\nPrivateKey = K\nPreUp = /bin/evil\n",
		"PreDown":              "[Interface]\nPrivateKey = K\nPreDown = /bin/evil\n",
	}
	for name, conf := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := backup.Validate(archiveWithConf(t, conf), newStore(t))
			if !errors.Is(err, backup.ErrHookKeys) {
				t.Fatalf("Validate = %v, want ErrHookKeys class", err)
			}
		})
	}
}

// TestValidateUnpackBudgetClass — S6-1: отказы бюджета распаковки падают
// РОВНО на бюджетной проверке (класс ошибки), а не на сверке заголовков или
// чтении: ложь манифеста отсекается ДО чтения payload.
func TestValidateUnpackBudgetClass(t *testing.T) {
	t.Run("per-entry кап", func(t *testing.T) {
		man, entries := unpackArchive(t, buildArchive(t))
		setComponentSize(t, &man, backup.ConfFile, backup.PerEntrySizeCap+1)
		_, err := backup.Validate(packArchive(t, man, entries), newStore(t))
		if err == nil || !strings.Contains(err.Error(), "per-entry budget") {
			t.Fatalf("Validate error = %v, want per-entry budget rejection", err)
		}
	})
	t.Run("глобальный кап", func(t *testing.T) {
		man, entries := unpackArchive(t, buildArchive(t))
		setComponentSize(t, &man, testSnapshotPath, backup.PerEntrySizeCap)
		setComponentSize(t, &man, backup.ConfFile, backup.PerEntrySizeCap)
		_, err := backup.Validate(packArchive(t, man, entries), newStore(t))
		if err == nil || !strings.Contains(err.Error(), "archive budget") {
			t.Fatalf("Validate error = %v, want total budget rejection", err)
		}
	})
	t.Run("штатный архив проходит", func(t *testing.T) {
		if _, err := backup.Validate(buildArchive(t), newStore(t)); err != nil {
			t.Fatalf("Validate standard archive: %v", err)
		}
	})
}
