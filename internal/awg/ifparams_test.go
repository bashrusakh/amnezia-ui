package awg

import (
	"strings"
	"testing"

	"amnezia-ui/internal/awg/awgtest"
)

// ifaceOnly — часть файла до первой [Peer]-секции (для сравнения строк).
func ifaceLines(t *testing.T, text string) []string {
	t.Helper()
	return strings.SplitAfter(text, "\n")
}

// TestSetInterfaceParamsKeepsPeersByteForByte — правка параметров [Interface]
// не трогает [Peer]-секции (байт-в-байт) и не переписывает незатронутые строки
// секции (инвариант байтовой стабильности, контракт §12).
func TestSetInterfaceParamsKeepsPeersByteForByte(t *testing.T) {
	src := sampleWithPeer()
	c, err := ParseConf([]byte(src))
	if err != nil {
		t.Fatalf("ParseConf: %v", err)
	}
	peersBefore := c.Peers()

	// Правим device-level параметр, вставляем отсутствующий MTU, удаляем его
	// снова, обновляем закомментированный I1.
	if err := c.SetInterfaceParams(
		InterfaceEdit{Key: "ListenPort", Value: "60000"},
		InterfaceEdit{Key: "Jc", Value: "7"},
		InterfaceEdit{Key: "MTU", Value: "1400"},
		InterfaceEdit{Key: "I1", Value: "<t><r 4>", Commented: true},
	); err != nil {
		t.Fatalf("SetInterfaceParams: %v", err)
	}

	out := string(c.Bytes())
	peersAfter := c.Peers()
	if len(peersAfter) != len(peersBefore) {
		t.Fatalf("peer count changed: %d → %d", len(peersBefore), len(peersAfter))
	}
	for i := range peersAfter {
		if peersAfter[i].Raw() != peersBefore[i].Raw() {
			t.Errorf("peer %d bytes changed:\n--- before ---\n%s\n--- after ---\n%s",
				i, peersBefore[i].Raw(), peersAfter[i].Raw())
		}
	}
	// Всё после начала [Peer] — точная копия исходных байтов.
	srcPeerPart := src[strings.Index(src, "[Peer]"):]
	if got := out[strings.Index(out, "[Peer]"):]; got != srcPeerPart {
		t.Errorf("[Peer] part changed:\n--- want ---\n%s\n--- got ---\n%s", srcPeerPart, got)
	}

	params := c.InterfaceParams()
	if params["ListenPort"] != "60000" || params["Jc"] != "7" || params["MTU"] != "1400" {
		t.Errorf("params = %v", params)
	}
	if params["# I1"] != "<t><r 4>" {
		t.Errorf(`params["# I1"] = %q, want updated commented value`, params["# I1"])
	}
	// Незатронутые строки не изменились: каждая строка исходного файла,
	// кроме правимых параметров, присутствует в выводе байт-в-байт.
	editedKeys := map[string]bool{"ListenPort": true, "Jc": true, "MTU": true, "I1": true}
	for _, line := range ifaceLines(t, src) {
		if key, _, ok := lineParamKey(line); ok && editedKeys[key] {
			continue
		}
		if !strings.Contains(out, line) {
			t.Errorf("untouched line lost: %q", line)
		}
	}
	for _, line := range []string{
		"ListenPort = 60000\n", "Jc = 7\n", "MTU = 1400\n",
		"# I1 = <t><r 4>\n",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("edited line missing: %q", line)
		}
	}

	// Удаление: MTU исчезает, остальное не меняется.
	if err := c.SetInterfaceParams(InterfaceEdit{Key: "MTU", Value: ""}); err != nil {
		t.Fatalf("remove MTU: %v", err)
	}
	if _, ok := c.InterfaceParams()["MTU"]; ok {
		t.Error("MTU line still present after removal")
	}
	if !strings.Contains(string(c.Bytes()), "ListenPort = 60000") {
		t.Error("ListenPort lost while removing MTU")
	}
}

// TestSetInterfaceParamsInsertsInOfficialFormat — отсутствующий параметр
// дописывается в официальном формате "Key = Value" / "# Key = Value".
func TestSetInterfaceParamsInsertsInOfficialFormat(t *testing.T) {
	src := awgtest.SampleConf()
	if strings.Contains(src, "MTU") {
		t.Fatal("sample must not contain MTU")
	}
	c, err := ParseConf([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetInterfaceParams(
		InterfaceEdit{Key: "MTU", Value: "1380"},
		InterfaceEdit{Key: "I2", Value: "<b 0x0102>", Commented: true},
	); err != nil {
		t.Fatalf("SetInterfaceParams: %v", err)
	}
	out := string(c.Bytes())
	if !strings.Contains(out, "MTU = 1380\n") || !strings.Contains(out, "# I2 = <b 0x0102>\n") {
		t.Errorf("inserted lines missing:\n%s", out)
	}
	// Новый файл парсится и воспроизводит те же байты (roundtrip после правки).
	c2, err := ParseConf([]byte(out))
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	if string(c2.Bytes()) != out {
		t.Error("roundtrip after edit is not byte-identical")
	}
}

// TestSetInterfaceParamsRejectsEmptyKey — несогласованный edit отклоняется
// целиком, состояние не меняется.
func TestSetInterfaceParamsRejectsEmptyKey(t *testing.T) {
	src := awgtest.SampleConf()
	c, err := ParseConf([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetInterfaceParams(
		InterfaceEdit{Key: "ListenPort", Value: "1"},
		InterfaceEdit{Key: "  ", Value: "x"},
	); err == nil {
		t.Fatal("expected error for empty key")
	}
	if string(c.Bytes()) != src {
		t.Error("config changed despite rejected edit")
	}
}

// TestRedactedInterfaceMasksSecrets — read-only просмотр [Interface] маскирует
// PrivateKey и HeaderProtectionKey (§13), остальные строки не меняет.
func TestRedactedInterfaceMasksSecrets(t *testing.T) {
	c, err := ParseConf([]byte(sampleWithPeer()))
	if err != nil {
		t.Fatal(err)
	}
	view := c.RedactedInterface()
	if strings.Contains(view, awgtest.Key(11)) {
		t.Error("PrivateKey leaked into the config view")
	}
	if strings.Contains(view, awgtest.Key(12)) {
		t.Error("HeaderProtectionKey leaked into the config view")
	}
	if !strings.Contains(view, "PrivateKey = (hidden)") ||
		!strings.Contains(view, "HeaderProtectionKey = (hidden)") {
		t.Errorf("masks missing:\n%s", view)
	}
	// Не-секретные параметры остаются читаемыми.
	for _, want := range []string{"Address = 10.8.1.0/24", "ListenPort = 55424", "Jc = 3"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lost %q:\n%s", want, view)
		}
	}
	// [Peer]-секции в просмотр не входят.
	if strings.Contains(view, "[Peer]") {
		t.Error("config view must contain only [Interface]")
	}
}
