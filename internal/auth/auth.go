// Package auth — обёртка над golang.org/x/crypto/argon2 для паролей (ТЗ §2.1,
// §7.2): алгоритм самостоятельно не реализуется, здесь только соль, параметры,
// PHC-подобная сериализация и constant-time проверка.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// Параметры хеширования (ТЗ-пакет 2.3): m=64MiB, t=3, p=4, соль 16B,
// ключ 32B. Фактическое время verify фиксируется бенчмарком BenchmarkVerify.
const (
	Algorithm          = "argon2id"
	Time        uint32 = 3
	Memory      uint32 = 64 * 1024 // KiB
	Parallelism uint8  = 4
	SaltLen            = 16
	KeyLen             = 32
	// Version — ID-вариант argon2 (0x13), он же v= в PHC-строке.
	Version = argon2.Version
)

// Prefix — префикс PHC-подобной строки хеша (v=19 = argon2.Version = 0x13).
const Prefix = "argon2id$v=19"

// Hash возвращает PHC-подобную строку:
// argon2id$v=19$m=65536,t=3,p=4$<salt>$<hash> (salt/hash — base64 raw std).
func Hash(password string) (string, error) {
	salt := make([]byte, SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: salt: %w", err)
	}
	return encode(password, salt, Memory, Time, Parallelism), nil
}

func encode(password string, salt []byte, memory, time uint32, parallelism uint8) string {
	sum := argon2.IDKey([]byte(password), salt, time, memory, parallelism, KeyLen)
	return fmt.Sprintf("%s$m=%d,t=%d,p=%d$%s$%s",
		Prefix, memory, time, parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(sum))
}

// Verify сравнивает пароль с сохранённым хешем (subtle.ConstantTimeCompare).
// Любая неправильная/повреждённая строка хеша — false без паники.
func Verify(password, encoded string) bool {
	// Формат: algo$v=19$m=…,t=…,p=…$salt$hash — ровно пять сегментов.
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != Algorithm || parts[1] != "v="+strconv.Itoa(Version) {
		return false
	}
	var memory, time uint32
	var parallelism uint8
	for _, kv := range strings.Split(parts[2], ",") {
		key, val, ok := strings.Cut(kv, "=")
		if !ok {
			return false
		}
		n, err := strconv.ParseUint(val, 10, 32)
		if err != nil {
			return false
		}
		switch key {
		case "m":
			memory = uint32(n)
		case "t":
			time = uint32(n)
		case "p":
			if n == 0 || n > 255 {
				return false
			}
			parallelism = uint8(n)
		default:
			return false
		}
	}
	if memory == 0 || time == 0 || parallelism == 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(salt) == 0 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(want) != KeyLen {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, time, memory, parallelism, KeyLen)
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash — хеш для проверки при неизвестном логине (анти-enumeration):
// verify выполняется с той же стоимостью, ответ неотличим от неверного пароля.
var (
	dummyOnce sync.Once
	dummyHash string
)

// VerifyDummy выполняет «пустую» проверку пароля (unknown user path).
func VerifyDummy(password string) bool {
	dummyOnce.Do(func() {
		// Случайный маĸовый пароль: сгенерированный хеш никогда не совпадёт.
		nonce := make([]byte, 16)
		if _, err := rand.Read(nonce); err != nil {
			nonce = []byte("dummy-hash-nonce")
		}
		salt := make([]byte, SaltLen)
		if _, err := rand.Read(salt); err != nil {
			salt = make([]byte, SaltLen)
		}
		dummyHash = encode(string(nonce), salt, Memory, Time, Parallelism)
	})
	return Verify(password, dummyHash)
}
