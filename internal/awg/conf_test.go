package awg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"amnezia-ui/internal/awg/awgtest"
)

// sampleWithPeer — awg0.conf с одной [Peer]-секцией (официальный формат
// дописывания: wireguardConfigurator.cpp:186-191).
func sampleWithPeer() string {
	return awgtest.SampleConf() + NewPeerSection(awgtest.Key(21), awgtest.Key(22), "10.8.1.5/32").Raw()
}

// TestConfRoundtripPreservesBytes — парс/сериализация обязаны быть
// байт-нейтральными: [Interface] не переписывается никогда (инвариант
// байтовой стабильности из e2e: sha256 до = sha256 после).
func TestConfRoundtripPreservesBytes(t *testing.T) {
	for _, src := range []string{awgtest.SampleConf(), sampleWithPeer()} {
		c, err := ParseConf([]byte(src))
		if err != nil {
			t.Fatalf("ParseConf: %v", err)
		}
		if got := string(c.Bytes()); got != src {
			t.Errorf("roundtrip mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, src)
		}
		if !strings.HasPrefix(string(c.Bytes()), c.InterfaceRaw()) {
			t.Error("interface section is not a prefix of the rendered file")
		}
	}

	c, err := ParseConf([]byte(sampleWithPeer()))
	if err != nil {
		t.Fatal(err)
	}
	params := c.InterfaceParams()
	if params["ListenPort"] != "55424" || params["Address"] != "10.8.1.0/24" {
		t.Errorf("interface params = %v", params)
	}
	// Закомментированный I1 читается как "# I1" — семантика awgInstaller.cpp:100-104.
	if !strings.Contains(params["# I1"], "<r 2>") {
		t.Errorf(`params["# I1"] = %q, want commented junk value`, params["# I1"])
	}
	if params["HeaderProtectionKey"] == "" {
		t.Error("HeaderProtectionKey not parsed")
	}
	peers := c.Peers()
	if len(peers) != 1 || peers[0].PublicKey != awgtest.Key(21) ||
		peers[0].AllowedIPs != "10.8.1.5/32" || peers[0].PresharedKey != awgtest.Key(22) {
		t.Errorf("peers = %+v", peers)
	}
}

// TestConfAddRemovePeerRestoresBytes — добавление в точности повторяет
// официальную запись (секция + пустая строка), удаление возвращает исходные
// байты файла (чистота конфига после delete из e2e).
func TestConfAddRemovePeerRestoresBytes(t *testing.T) {
	src := awgtest.SampleConf()
	c, err := ParseConf([]byte(src))
	if err != nil {
		t.Fatal(err)
	}

	pub := awgtest.Key(31)
	peer := NewPeerSection(pub, awgtest.Key(32), "10.8.1.7/32")
	if err := c.AddPeer(peer); err != nil {
		t.Fatalf("AddPeer: %v", err)
	}
	if err := c.AddPeer(peer); err != ErrPeerExists {
		t.Errorf("duplicate add err = %v, want ErrPeerExists", err)
	}
	wantTail := src + "[Peer]\n" +
		"PublicKey = " + pub + "\n" +
		"PresharedKey = " + awgtest.Key(32) + "\n" +
		"AllowedIPs = 10.8.1.7/32\n\n"
	if got := string(c.Bytes()); got != wantTail {
		t.Errorf("added layout mismatch:\n--- got ---\n%q\n--- want ---\n%q", got, wantTail)
	}
	if !c.HasPeer(pub) {
		t.Error("HasPeer = false after add")
	}

	if err := c.RemovePeer(pub); err != nil {
		t.Fatalf("RemovePeer: %v", err)
	}
	if got := string(c.Bytes()); got != src {
		t.Errorf("bytes after remove = %q, want original", got)
	}
	if err := c.RemovePeer(pub); err == nil {
		t.Error("second remove must fail")
	}
}

// TestAddPeerSeparatesManualSection — после ЧУЖОЙ ручной [Peer]-секции без
// пустой строки-разделителя панель дописывает секцию с каноническим
// разделителем: между секциями [Peer] ровно одна пустая строка. Незатронутый
// roundtrip остаётся байт-в-байт: нормализация применяется только на границе
// дописывания, Bytes() вход не переписывает.
func TestAddPeerSeparatesManualSection(t *testing.T) {
	head := awgtest.SampleConf()
	manual := "[Peer]\nPublicKey = " + awgtest.Key(21) + "\nAllowedIPs = 10.8.1.9/32"
	pub := awgtest.Key(31)
	next := "[Peer]\nPublicKey = " + pub + "\nPresharedKey = " + awgtest.Key(32) +
		"\nAllowedIPs = 10.8.1.7/32\n\n"

	// Хвосты ручной секции: от полного отсутствия перевода до лишних пустых
	// строк — на границе дописывания всегда ровно одна пустая строка.
	for _, tail := range []string{"", "\n", "\n\n", "\n\n\n"} {
		src := head + manual + tail
		c, err := ParseConf([]byte(src))
		if err != nil {
			t.Fatalf("ParseConf(tail=%q): %v", tail, err)
		}
		if got := string(c.Bytes()); got != src {
			t.Fatalf("roundtrip before mutation changed bytes (tail=%q):\n%q", tail, got)
		}
		if err := c.AddPeer(NewPeerSection(pub, awgtest.Key(32), "10.8.1.7/32")); err != nil {
			t.Fatalf("AddPeer(tail=%q): %v", tail, err)
		}
		want := head + manual + "\n\n" + next
		if got := string(c.Bytes()); got != want {
			t.Errorf("tail=%q: layout mismatch:\n--- got ---\n%q\n--- want ---\n%q", tail, got, want)
		}
		if strings.Contains(string(c.Bytes()), "10.8.1.9/32\n\n\n") {
			t.Errorf("tail=%q: more than one blank line between sections", tail)
		}
		// Нормализация — постоянная (каноническая) форма: удаление своей секции
		// не возвращает файл к склеенному виду.
		if err := c.RemovePeer(pub); err != nil {
			t.Fatalf("RemovePeer: %v", err)
		}
		if got := string(c.Bytes()); got != head+manual+"\n\n" {
			t.Errorf("tail=%q: bytes after remove = %q, want canonical separator", tail, got)
		}
	}
}

// TestConfSaveAtomicAndPermissions — запись tmp+rename с правами 0600 и без
// остаточных tmp-файлов.
func TestConfSaveAtomicAndPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "awg0.conf")

	c, err := ParseConf([]byte(awgtest.SampleConf()))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0600 {
		t.Errorf("mode = %04o, want 0600", got)
	}
	// Повторное чтение — те же байты.
	back, err := LoadConf(path)
	if err != nil {
		t.Fatalf("LoadConf: %v", err)
	}
	if string(back.Bytes()) != awgtest.SampleConf() {
		t.Error("reload changed bytes")
	}
	// Нет остаточных tmp-файлов.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("dir entries = %d, want only awg0.conf", len(entries))
	}
}

func TestConfParseErrors(t *testing.T) {
	if _, err := ParseConf([]byte("[Peer]\nPublicKey = x\n")); err == nil {
		t.Error("config without [Interface] must be rejected")
	}
	if _, err := ParseConf([]byte("[Interface]\nAddress = 10.0.0.1/24\n[Peer]\nAllowedIPs = 10.0.0.2/32\n")); err == nil {
		t.Error("peer without PublicKey must be rejected")
	}
	if _, err := LoadConf(filepath.Join(t.TempDir(), "absent.conf")); err == nil {
		t.Error("missing file must be rejected")
	}
}
