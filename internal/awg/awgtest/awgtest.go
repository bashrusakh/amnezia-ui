// Package awgtest — тестовый исполнитель awg.Runner: записывает вызовы,
// отдаёт заранее заданные ответы и умеет падать по конкретной команде.
// Используется тестами internal/clients и internal/panel; в боевом бинаре
// не участвует.
package awgtest

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Key возвращает валидный «ключ» X25519-формата: 32 байта в base64 (44
// символа) — такой же формат, как у настоящего `awg genkey`.
func Key(seed byte) string {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = seed ^ byte(i*7+3)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// DerivePub — детерминированная «публичная» часть пары (XOR-образ от
// приватного): разных приватных ключей дают разные публичные, как у настоящего
// `awg pubkey` (б injections store-проверка уникальности публичных ключей).
func DerivePub(priv string) string {
	raw, err := base64.StdEncoding.DecodeString(priv)
	if err != nil || len(raw) != 32 {
		// Невалидный вход из чужого теста: возвращаем детерминированный мусор
		// той же формы, чтобы падение случилось в валидации, а не здесь.
		raw = make([]byte, 32)
		for i := range raw {
			raw[i] = priv[(i+1)%len(priv)] ^ 0x5A
		}
	}
	for i := range raw {
		raw[i] ^= 0x5A
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// Call — записанный вызов Runner.Output.
type Call struct {
	Stdin string
	Name  string
	Args  []string
}

// KeyOf — ключ команды для Fail (name + args через пробел).
func KeyOf(name string, args ...string) string {
	return name + " " + strings.Join(args, " ")
}

// FakeRunner — реализация awg.Runner для тестов (безопасна для параллельных
// горутин теста).
type FakeRunner struct {
	mu sync.Mutex

	// GenKeySeed — база последовательности `awg genkey`: как у настоящей утилиты,
	// каждый вызов даёт новый детерминированный ключ (иначе параллельные
	// создания упирались бы в конфликт публичных ключей вместо аллокации IP).
	GenKeySeed  byte
	genKeyCalls int
	// ShowAll/Transfer — вывод `awg show all` и `awg show <iface> transfer`.
	ShowAll, Transfer string
	// IPLink/IPAddr — вывод `ip -o link|addr show dev <iface>` (LinkState,
	// Этап 4): пусто — команда успешна, но строк нет.
	IPLink, IPAddr string
	// Fail — ошибки по ключу KeyOf (например "bash -c awg syncconf …").
	Fail map[string]error
	// Hook — вызывается перед ответом, с удержанным внутренним мьютексом
	// (обращаться к самому FakeRunner нельзя): единственный способ смоделировать
	// вставку конкурентной записи в промежутке между syncconf и commit store.
	Hook func(Call)

	Calls []Call
}

// New — фейк с валидными ключами по умолчанию.
func New() *FakeRunner {
	return &FakeRunner{
		GenKeySeed: 1,
		Fail:       map[string]error{},
	}
}

// NextGenKey — какой ключ вернёт следующий `awg genkey`.
func (f *FakeRunner) NextGenKey() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return Key(f.GenKeySeed + byte(f.genKeyCalls+1))
}

func (f *FakeRunner) Output(_ context.Context, stdin, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Calls = append(f.Calls, Call{Stdin: stdin, Name: name, Args: append([]string(nil), args...)})
	if f.Hook != nil {
		f.Hook(Call{Stdin: stdin, Name: name, Args: append([]string(nil), args...)})
	}
	if err := f.Fail[KeyOf(name, args...)]; err != nil {
		return nil, err
	}

	if name == "awg" && len(args) > 0 {
		switch args[0] {
		case "genkey":
			f.genKeyCalls++
			return []byte(Key(f.GenKeySeed+byte(f.genKeyCalls)) + "\n"), nil
		case "pubkey":
			return []byte(DerivePub(strings.TrimSpace(stdin)) + "\n"), nil
		case "genpsk":
			return []byte(Key(2) + "\n"), nil
		case "show":
			if len(args) >= 2 && args[1] == "all" {
				return []byte(f.ShowAll), nil
			}
			if len(args) == 3 && args[2] == "transfer" {
				return []byte(f.Transfer), nil
			}
		}
	}
	if name == "ip" && len(args) > 1 && args[0] == "-o" {
		switch args[1] {
		case "addr":
			return []byte(f.IPAddr), nil
		case "link":
			return []byte(f.IPLink), nil
		}
	}
	return nil, nil
}

// SyncConfCalls — вызовы syncconf (для проверки шва применения).
func (f *FakeRunner) SyncConfCalls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Call
	for _, c := range f.Calls {
		if c.Name == "bash" && len(c.Args) == 2 && c.Args[0] == "-c" &&
			strings.Contains(c.Args[1], "syncconf") {
			out = append(out, c)
		}
	}
	return out
}

// SampleConf — реалистичный awg0.conf первичной инициализации: байты повторяют
// вывод официального configure_container.sh + scripts/init-container.sh
// (порядок ключей, закомментированный "# I1" со значением; строки I2–I5
// удалены sed'ом как строки с пустым значением — configure_container.sh:45).
func SampleConf() string {
	return `[Interface]
PrivateKey = ` + Key(11) + `
Address = 10.8.1.0/24
ListenPort = 55424
Jc = 3
Jmin = 10
Jmax = 30
S1 = 12
S2 = 12
S3 = 12
S4 = 12
H1 = 1
H2 = 2
H3 = 3
H4 = 4
HeaderProtectionKey = ` + Key(12) + `
ContentPaddingAddition = 10-100
RekeyAfterTime = 100-120
RekeyTimeout = 3-7
RejectAfterTime = 150-180
KeepaliveTimeout = 5-15
MaxHandshakeAttempts = 15-20
RandomTrailers = on
DisableCookies = on
# I1 = <r 2><b 0x858000010001000000000669636c6f756403636f6d0000010001c00c000100010000105a00044d583737>
`
}

// SeedServerFiles создаёт каталог состояния с awg0.conf и файлами ключей
// сервера (те же имена, что у configure_container.sh).
func SeedServerFiles(dataRoot string) error {
	if err := os.MkdirAll(dataRoot, 0o700); err != nil {
		return err
	}
	files := map[string]string{
		"awg0.conf":                       SampleConf(),
		"wireguard_server_public_key.key": Key(3) + "\n",
		"wireguard_psk.key":               Key(4) + "\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dataRoot, name), []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}
