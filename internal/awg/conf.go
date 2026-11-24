package awg

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Ошибки конфигурации.
var (
	// ErrConfMissing — файла конфигурации нет (первичная инициализация не выполнена).
	ErrConfMissing = errors.New("awg: config file not found")
	// ErrConfFormat — файл не является валидным awg0.conf (нет [Interface]
	// или у [Peer] нет PublicKey).
	ErrConfFormat = errors.New("awg: invalid config format")
	// ErrPeerExists / ErrPeerNotFound — операции с [Peer]-секциями.
	ErrPeerExists   = errors.New("awg: peer already exists")
	ErrPeerNotFound = errors.New("awg: peer not found")
)

// PeerSection — одна [Peer]-секция серверного конфига.
//
// Raw хранит исходный текст секции байт-в-байт (включая управляющие строки и
// пустую строку-разделитель после неё): парс/сериализация обязана быть
// roundtrip-нейтральной, чтобы штатный [Interface] никогда не переписывался.
type PeerSection struct {
	PublicKey    string
	PresharedKey string
	AllowedIPs   string
	Endpoint     string
	raw          string
}

// Raw — исходный текст секции (для roundtrip/диагностики; ключи публичны).
func (p PeerSection) Raw() string { return p.raw }

// NewPeerSection строит секцию в точности так, как её дописывает официальный
// клиент при добавлении peer (wireguardConfigurator.cpp:186-191 @ 4f0fa344):
// "[Peer]\nPublicKey = …\nPresharedKey = …\nAllowedIPs = <ip>/32\n\n".
func NewPeerSection(publicKey, presharedKey, allowedIPs string) PeerSection {
	var b strings.Builder
	b.WriteString("[Peer]\n")
	fmt.Fprintf(&b, "PublicKey = %s\n", publicKey)
	fmt.Fprintf(&b, "PresharedKey = %s\n", presharedKey)
	fmt.Fprintf(&b, "AllowedIPs = %s\n", allowedIPs)
	b.WriteString("\n")
	return PeerSection{
		PublicKey:    publicKey,
		PresharedKey: presharedKey,
		AllowedIPs:   allowedIPs,
		raw:          b.String(),
	}
}

// Conf — распарсенный awg0.conf: секция [Interface] (весь «хвост» файла до
// первой [Peer]-секции) хранится исходными байтами и не интерпретируется,
// [Peer]-секции — отдельным списком (добавление/удаление — наша зона, ТЗ §3.2:
// официальный механизм применения — awg syncconf, см. Runtime.SyncConf).
type Conf struct {
	head  string
	peers []PeerSection
}

// ParseConf разбирает содержимое awg0.conf. Требования: есть секция
// [Interface]; у каждой [Peer]-секции указан PublicKey (иначе awg-quick
// отверг бы файл). Ничего не переписывает: Bytes() воспроизводит вход байт-в-байт.
func ParseConf(data []byte) (*Conf, error) {
	text := string(data)

	type span struct{ start, end int }
	var peerSpans []span
	var ifaceSeen bool

	for off := 0; off < len(text); {
		nl := strings.IndexByte(text[off:], '\n')
		lineEnd := len(text)
		if nl >= 0 {
			lineEnd = off + nl + 1
		}
		line := strings.TrimRight(text[off:lineEnd], "\r\n")
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "[interface]":
			ifaceSeen = true
		case "[peer]":
			peerSpans = append(peerSpans, span{start: off, end: lineEnd})
		}
		off = lineEnd
	}
	if !ifaceSeen {
		return nil, fmt.Errorf("%w: no [Interface] section", ErrConfFormat)
	}

	c := &Conf{}
	if len(peerSpans) == 0 {
		c.head = text
		return c, nil
	}
	c.head = text[:peerSpans[0].start]

	for i, sp := range peerSpans {
		end := len(text)
		if i+1 < len(peerSpans) {
			end = peerSpans[i+1].start
		}
		raw := text[sp.start:end]
		p, err := parsePeer(raw)
		if err != nil {
			return nil, err
		}
		c.peers = append(c.peers, p)
	}
	return c, nil
}

// parsePeer выделяет ключевые поля [Peer]-секции из её исходного текста.
func parsePeer(raw string) (PeerSection, error) {
	p := PeerSection{raw: raw}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") ||
			strings.HasPrefix(trimmed, "[") {
			continue
		}
		key, value, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "PublicKey":
			p.PublicKey = value
		case "PresharedKey", "PreSharedKey":
			p.PresharedKey = value
		case "AllowedIPs":
			p.AllowedIPs = value
		case "Endpoint":
			p.Endpoint = value
		}
	}
	if p.PublicKey == "" {
		return PeerSection{}, fmt.Errorf("%w: peer without PublicKey", ErrConfFormat)
	}
	return p, nil
}

// LoadConf читает и разбирает файл конфигурации.
func LoadConf(path string) (*Conf, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrConfMissing, path)
		}
		return nil, fmt.Errorf("awg: read %s: %w", path, err)
	}
	return ParseConf(data)
}

// Bytes — полное содержимое файла (head + все [Peer]-секции в исходном порядке).
func (c *Conf) Bytes() []byte {
	var b strings.Builder
	b.WriteString(c.head)
	for _, p := range c.peers {
		b.WriteString(p.raw)
	}
	return []byte(b.String())
}

// InterfaceRaw — секция [Interface] (и всё до неё, напр. комментарии-shablon)
// исходными байтами: источник параметров экспорта и объект байтовой
// стабильности при добавлении/удалении peer (e2e: sha256 до = sha256 после).
func (c *Conf) InterfaceRaw() string { return c.head }

// InterfaceParams — параметры секции [Interface] как key → value.
//
// Закомментированные параметры I1–I5 официальный клиент читает по ключу
// "# I1" (awgInstaller.cpp:100-104 — «hack to parse i1-i5 from commented
// lines»), поэтому комментарии-параметры сохраняются в карте под ключом с
// ведущим "# " — семантика чтения совпадает с upstream.
func (c *Conf) InterfaceParams() map[string]string {
	params := make(map[string]string)
	inIface := false
	for _, line := range strings.Split(c.head, "\n") {
		trimmed := strings.TrimSpace(line)
		switch strings.ToLower(trimmed) {
		case "[interface]":
			inIface = true
			continue
		}
		if !inIface || trimmed == "" {
			continue
		}
		key, value, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		params[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return params
}

// Peers — копии всех [Peer]-секций (для чтения/реконсиляции).
func (c *Conf) Peers() []PeerSection {
	out := make([]PeerSection, len(c.peers))
	copy(out, c.peers)
	return out
}

// HasPeer / Peer — поиск [Peer]-секции по публичному ключу.
func (c *Conf) HasPeer(publicKey string) bool {
	_, ok := c.Peer(publicKey)
	return ok
}

func (c *Conf) Peer(publicKey string) (PeerSection, bool) {
	for _, p := range c.peers {
		if p.PublicKey == publicKey {
			return p, true
		}
	}
	return PeerSection{}, false
}

// AddPeer дописывает [Peer]-секцию в конец файла. Гарантия: существующие
// байты (head и уже добавленные секции) не меняются; при отсутствии
// завершающего перевода строки он добавляется (иначе секция склеилась бы с
// последней строкой [Interface]).
//
// Между секциями [Peer] ровно одна пустая строка (канон upstream): хвост
// последней секции нормализуется при дописывании; незатронутый roundtrip
// остаётся байт-в-байт.
func (c *Conf) AddPeer(p PeerSection) error {
	if p.PublicKey == "" || p.raw == "" {
		return fmt.Errorf("%w: empty peer", ErrConfFormat)
	}
	if c.HasPeer(p.PublicKey) {
		return ErrPeerExists
	}
	if !strings.HasSuffix(c.head, "\n") {
		c.head += "\n"
	}
	if n := len(c.peers); n > 0 {
		c.peers[n-1].raw = strings.TrimRight(c.peers[n-1].raw, "\n") + "\n\n"
	}
	c.peers = append(c.peers, p)
	return nil
}

// RemovePeer удаляет [Peer]-секцию по публичному ключу; отсутствие секции —
// ErrPeerNotFound (вызывающий решает, это сбой или идемпотентный повтор).
func (c *Conf) RemovePeer(publicKey string) error {
	for i, p := range c.peers {
		if p.PublicKey == publicKey {
			c.peers = append(c.peers[:i], c.peers[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrPeerNotFound, publicKey)
}

// Save атомарно записывает конфиг: tmp-файл (0600) в том же каталоге →
// fsync → rename. Читатель никогда не видит наполовину записанный файл.
func (c *Conf) Save(path string) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return fmt.Errorf("awg: temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		tmp.Close()
		os.Remove(tmpName)
	}
	if err := tmp.Chmod(filePerm); err != nil {
		cleanup()
		return fmt.Errorf("awg: chmod %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(c.Bytes()); err != nil {
		cleanup()
		return fmt.Errorf("awg: write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("awg: sync %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("awg: close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("awg: rename %s: %w", path, err)
	}
	// fsync каталога — чтобы rename пережил сбой питания; невозможность
	// открыть каталог не критична (f_sync уже выполнен), поэтому best-effort.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
