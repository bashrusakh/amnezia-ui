package awg

import (
	"fmt"
	"strings"
)

// Правка одного параметра секции [Interface] (ТЗ §5: редактирование основных
// и Advanced-параметров серверного конфига).
//
// Байтовая дисциплина (конракт §12): правка затрагивает ТОЛЬКО строки
// редактируемых параметров; все остальные строки [Interface] и все [Peer]-
// секции остаются байт-в-байт (roundtrip сохраняется).
type InterfaceEdit struct {
	// Key — точное CamelCase-имя параметра: "ListenPort", "Address", "MTU",
	// "Jc", "HeaderProtectionKey", "I1"… Неизвестное имя дописывается новой
	// строкой (валидация имён — на стороне домена настроек).
	Key string
	// Value — новое значение; пустая строка удаляет строку параметра
	// (например, MTU → «значение по умолчанию awg-quick»).
	Value string
	// Commented — официальный формат I1–I5 серверного конфига: строка пишется
	// с ведущим "# " ("# I1 = …", configure_container.sh:37-41). Сервер такие
	// параметры НЕ применяет (amneziawg-tools config.c отбрасывает комментарии),
	// а клиентский шаблон читает их по ключу "# I1" — семантика не меняется.
	Commented bool
}

// SetInterfaceParams применяет правки к секции [Interface].
//
// Гарантии:
//   - строки, не совпавшие с Key, не меняются (в т.ч. PrivateKey и
//     закомментированные I1–I5 при правке соседних параметров);
//   - [Peer]-секции не затрагиваются вовсе;
//   - отсутствующая строка дописывается в конец [Interface] в официальном
//     формате "Key = Value" / "# Key = Value";
//   - Value == "" удаляет строку параметра (новая строка при этом не создаётся).
//
// Ошибка возвращается до изменения состояния: несогласованный edit (пустой
// Key) отклоняется целиком.
func (c *Conf) SetInterfaceParams(edits ...InterfaceEdit) error {
	for _, e := range edits {
		if strings.TrimSpace(e.Key) == "" {
			return fmt.Errorf("%w: empty interface parameter key", ErrConfFormat)
		}
	}

	lines := strings.SplitAfter(c.head, "\n")
	// Хвост [Interface] без перевода строки — при дописывании новой строки
	// перевод приходится добавить самим (иначе строка склеилась бы с последней).
	tailNoNL := !strings.HasSuffix(c.head, "\n")

	for _, e := range edits {
		key := strings.TrimSpace(e.Key)
		found := -1
		for i, line := range lines {
			k, _, ok := lineParamKey(line)
			if ok && k == key {
				found = i
				break
			}
		}
		if e.Value == "" {
			if found >= 0 {
				lines = append(lines[:found], lines[found+1:]...)
			}
			continue
		}
		newLine := formatParamLine(key, e.Value, e.Commented)
		switch {
		case found >= 0:
			lines[found] = newLine
		default:
			if tailNoNL {
				lines[len(lines)-1] += "\n"
				tailNoNL = false
			}
			lines = append(lines, newLine)
		}
	}

	c.head = strings.Join(lines, "")
	return nil
}

// lineParamKey — ключ параметра из строки [Interface] ("Jc = 3" → "Jc",
// "# I1 = …" → "I1"). Секции, пустые строки и не-параметры (нет "=") — ok=false.
func lineParamKey(line string) (key string, commented, ok bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return "", false, false
	}
	if strings.HasPrefix(trimmed, "#") {
		commented = true
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "#"))
	}
	if trimmed == "" || strings.HasPrefix(trimmed, "[") {
		return "", commented, false
	}
	k, _, found := strings.Cut(trimmed, "=")
	if !found {
		return "", commented, false
	}
	return strings.TrimSpace(k), commented, true
}

// formatParamLine — строка параметра в официальном формате ("Key = Value",
// для закомментированных — "# Key = Value").
func formatParamLine(key, value string, commented bool) string {
	prefix := ""
	if commented {
		prefix = "# "
	}
	return prefix + key + " = " + value + "\n"
}

// RedactedInterface — секция [Interface] исходными байтами с замаскированными
// секретами для read-only просмотра (ТЗ §5 «просмотр актуальной конфигурации»,
// §13): PrivateKey и HeaderProtectionKey подменяются литералом "(hidden)"
// (та же маска, что у `awg show`), значения не покидают панель.
func (c *Conf) RedactedInterface() string {
	var b strings.Builder
	for _, line := range strings.SplitAfter(c.head, "\n") {
		key, _, ok := lineParamKey(line)
		if ok && (key == "PrivateKey" || key == "HeaderProtectionKey") {
			eol := "\n"
			if strings.HasSuffix(line, "\r\n") {
				eol = "\r\n"
			}
			prefix := ""
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				prefix = "# "
			}
			b.WriteString(prefix + key + " = (hidden)" + eol)
			continue
		}
		b.WriteString(line)
	}
	return b.String()
}
