package awg

import "errors"

// Ошибки environment-класса (пакет 6.1d, принятое решение Этапа 4): известные
// операционные отказы окружения типизированы, чтобы UI-слой отвечал понятным
// переводимым сообщением, а не голым 500. Сообщения UI — ключи i18n в ОБОИХ
// каталогах; детали причины (в т.ч. пути) идут только в лог панели (ТЗ §13).
var (
	// ErrKeygen — сбой генерации ключей официальными командами
	// `awg genkey`/`pubkey`/`genpsk` (runtime-шов keyCommand): команда не
	// выполнена либо её stdout не ключ. UI: err.keygen.
	ErrKeygen = errors.New("awg: key generation failed")
	// ErrServerKeysMissing — серверные файлы ключей (PSK/публичный ключ)
	// отсутствуют, нечитаемы или повреждены: операции, которым они нужны
	// (создание клиента, экспорт), явно отказывают. UI: err.server_keys_missing
	// (без имён путей и содержимого, ТЗ §13).
	ErrServerKeysMissing = errors.New("awg: server key files missing or invalid")
	// ErrInterfaceAbsent confirms that the interface does not exist (iproute2
	// reported the canonical missing-device stderr). It is a known state
	// ("absent"), not an unavailable poll ("unknown"); UI must not show it as
	// "no polling".
	ErrInterfaceAbsent = errors.New("awg: interface absent")
)
