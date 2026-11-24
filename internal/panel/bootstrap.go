package panel

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"log/slog"
	"os"
	"time"

	"amnezia-ui/internal/store"
)

// DefaultTokenPath — файл bootstrap-токена в каталоге данных по умолчанию
// (ТЗ-пакет 2.3: /opt/amnezia/awg/bootstrap.token, права 0600).
const DefaultTokenPath = "/opt/amnezia/awg/bootstrap.token"

// tokenPrefix + 32 байта crypto/rand → base64url (ТЗ §7.1).
const (
	tokenPrefix = "awgb_"
	tokenBytes  = 32
)

// GenerateToken — одноразовый bootstrap-токен awgb_<base64url>.
func GenerateToken() (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return tokenPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// TokenSHA256Hex — SHA-256 токена в hex: только эта форма попадает в store.
func TokenSHA256Hex(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// WriteTokenFile пишет токен на диск с правами 0600 (канал выдачи — файл,
// ТЗ §7.1; сам токен в логи не попадает никогда).
func WriteTokenFile(path, token string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(token + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// ReadTokenFile читает токен из файла (CLI-канал: сабкоманда
// bootstrap-token и проверка согласованности при старте).
func ReadTokenFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	// Ожидается ровно строка токена (возможно с \n).
	n := len(raw)
	for n > 0 && (raw[n-1] == '\n' || raw[n-1] == '\r') {
		n--
	}
	return string(raw[:n]), nil
}

// EnsureBootstrapToken — вызывается при каждом старте контейнера:
//
//   - admin существует → файл токена должен отсутствовать (удаляем остатки);
//   - admin нет → файл должен содержать токен, чей SHA-256 совпадает с
//     записью store; файл утерян/не соответствует → токен из файла
//     невосстановим (в store только хеш), выпускается новый.
//
// В логи попадает ТОЛЬКО указатель на канал выдачи, никогда сам токен
// (ТЗ §13, §7.5).
func EnsureBootstrapToken(st store.Store, path string, log *slog.Logger) error {
	_, adminFound, err := st.GetAdmin()
	if err != nil {
		return err
	}
	if adminFound {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			log.Warn("bootstrap token file cleanup failed",
				"component", "panel", "operation", "bootstrap", "result", "error",
				"path", path, "error", err.Error())
		}
		return nil
	}

	rec, found, err := st.GetBootstrapToken()
	if err != nil {
		return err
	}
	if found && rec.UsedAt == nil {
		if fileToken, err := ReadTokenFile(path); err == nil &&
			subtle.ConstantTimeCompare([]byte(TokenSHA256Hex(fileToken)), []byte(rec.TokenSHA256)) == 1 {
			return nil // файл и store согласованы
		}
	}

	token, err := GenerateToken()
	if err != nil {
		return err
	}
	if err := st.PutBootstrapToken(TokenSHA256Hex(token), time.Now()); err != nil {
		return err
	}
	if err := WriteTokenFile(path, token); err != nil {
		return err
	}
	log.Info("первичная настройка; токен: docker exec <container> cat "+path+
		" (или сабкоманда: awg-panel bootstrap-token)",
		"component", "panel", "operation", "bootstrap", "result", "issued",
		"path", path)
	return nil
}
