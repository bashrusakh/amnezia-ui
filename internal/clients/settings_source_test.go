package clients

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"amnezia-ui/internal/store"
)

// setInterfaceAddress — правка Address в [Interface] (модель конфига, в котором
// адрес сервера имеет ненулевую host-часть, например 10.8.1.1/24).
func setInterfaceAddress(t *testing.T, path, from, to string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}
	out := strings.Replace(string(data), from, to, 1)
	if out == string(data) {
		t.Fatalf("address %q not found in conf", from)
	}
	if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
		t.Fatalf("write conf: %v", err)
	}
}

// TestCreateExcludesInterfaceAddress — latent-находка ревью Этапа 3 (закрыта
// пакетом 4.1): адрес самого [Interface] (host-часть Address) аллокатор клиентам
// не выдаёт. При Address с ненулевой host-частью первая аллокация ≠ адресу
// сервера.
func TestCreateExcludesInterfaceAddress(t *testing.T) {
	h := newHarness(t, "vpn.example.test")
	ctx := context.Background()
	setInterfaceAddress(t, h.confPath, "Address = 10.8.1.0/24", "Address = 10.8.1.1/24")

	first, err := h.svc.Create(ctx, CreateInput{Name: "alice"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if first.VPNIP == "10.8.1.1" {
		t.Fatalf("allocator handed out the interface address %s", first.VPNIP)
	}
	if first.VPNIP != "10.8.1.2" {
		t.Errorf("first allocation = %s, want 10.8.1.2", first.VPNIP)
	}

	second, err := h.svc.Create(ctx, CreateInput{Name: "bravo"})
	if err != nil {
		t.Fatalf("Create #2: %v", err)
	}
	if second.VPNIP != "10.8.1.3" {
		t.Errorf("second allocation = %s, want 10.8.1.3", second.VPNIP)
	}
	// Ни одна запись не заняла адрес сервера.
	for _, c := range []store.Client{first, second} {
		if c.VPNIP == "10.8.1.1" {
			t.Errorf("client %s got the interface address", c.Name)
		}
	}
}

// TestExportEndpointFollowsPanelSetting — endpoint теперь настройка панели
// (store), env SERVER_ENDPOINT — только начальное значение (контракт §12.6).
func TestExportEndpointFollowsPanelSetting(t *testing.T) {
	h := newHarness(t, "vpn.example.test")
	ctx := context.Background()

	c, err := h.svc.Create(ctx, CreateInput{Name: "alice"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Настройки нет → действующее значение = env.
	file, err := h.svc.ClientConf(ctx, c.ID)
	if err != nil {
		t.Fatalf("ClientConf: %v", err)
	}
	if !strings.Contains(file.Content, "Endpoint = vpn.example.test:55424") {
		t.Errorf("conf lacks env endpoint:\n%s", file.Content)
	}

	// Настройка задана → экспорт использует её (включая override порта).
	if err := h.st.PutSetting(store.KeyServerEndpoint, "vpn2.example.test:60000"); err != nil {
		t.Fatalf("PutSetting: %v", err)
	}
	file2, err := h.svc.ClientConf(ctx, c.ID)
	if err != nil {
		t.Fatalf("ClientConf: %v", err)
	}
	if !strings.Contains(file2.Content, "Endpoint = vpn2.example.test:60000") {
		t.Errorf("conf lacks configured endpoint:\n%s", file2.Content)
	}

	// Явная очистка настройки → экспорт недоступен (§11.2: 409 err.endpoint_unset).
	if err := h.st.PutSetting(store.KeyServerEndpoint, ""); err != nil {
		t.Fatalf("PutSetting: %v", err)
	}
	if _, err := h.svc.ClientConf(ctx, c.ID); !errors.Is(err, ErrEndpointUnset) {
		t.Errorf("err = %v, want ErrEndpointUnset", err)
	}
}

// TestExportDNSFollowsPanelSetting — DNS хранится панелью и уходит только в
// клиентские .conf; без настройки — дефолты официального клиента (§11.3/§12.6).
func TestExportDNSFollowsPanelSetting(t *testing.T) {
	h := newHarness(t, "vpn.example.test")
	ctx := context.Background()

	c, err := h.svc.Create(ctx, CreateInput{Name: "alice"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	file, err := h.svc.ClientConf(ctx, c.ID)
	if err != nil {
		t.Fatalf("ClientConf: %v", err)
	}
	if !strings.Contains(file.Content, "DNS = 8.8.8.8, 8.8.4.4") {
		t.Errorf("default DNS missing:\n%s", file.Content)
	}

	if err := h.st.PutSetting(store.KeyServerDNS, "9.9.9.9, 1.1.1.1"); err != nil {
		t.Fatalf("PutSetting: %v", err)
	}
	file2, err := h.svc.ClientConf(ctx, c.ID)
	if err != nil {
		t.Fatalf("ClientConf: %v", err)
	}
	if !strings.Contains(file2.Content, "DNS = 9.9.9.9, 1.1.1.1") {
		t.Errorf("configured DNS missing:\n%s", file2.Content)
	}
	if strings.Contains(file2.Content, "8.8.8.8") {
		t.Errorf("default DNS still present:\n%s", file2.Content)
	}
	// DNS остаётся чисто клиентским параметром: серверный конфиг не менялся.
	if strings.Contains(h.confText(), "DNS =") {
		t.Error("DNS must not be written into the server [Interface]")
	}
}
