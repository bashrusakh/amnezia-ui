package awg

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"amnezia-ui/internal/awg/awgtest"
)

// TestRestartInterfaceOnlyDownUp — контролируемый перезапуск выполняет ТОЛЬКО
// `awg-quick down/up` и ни при каких условиях не трогает firewall: официальные
// 8 правил iptables из start.sh (команда `-A`, не идемпотентна) не должны
// дублироваться (ТЗ §5, docs/integration-decisions.md §2/§5).
func TestRestartInterfaceOnlyDownUp(t *testing.T) {
	fake := awgtest.New()
	rt := &Runtime{
		Runner:   fake,
		Iface:    DefaultInterface,
		ConfPath: "/opt/amnezia/awg/awg0.conf",
	}
	if err := rt.RestartInterface(context.Background()); err != nil {
		t.Fatalf("RestartInterface: %v", err)
	}

	if len(fake.Calls) != 2 {
		t.Fatalf("calls = %d, want exactly down+up: %+v", len(fake.Calls), fake.Calls)
	}
	want := [][2]string{
		{"awg-quick", "down"},
		{"awg-quick", "up"},
	}
	for i, w := range want {
		if fake.Calls[i].Name != w[0] || fake.Calls[i].Args[0] != w[1] ||
			fake.Calls[i].Args[1] != "/opt/amnezia/awg/awg0.conf" {
			t.Errorf("call %d = %s %v, want %s %s <conf>",
				i, fake.Calls[i].Name, fake.Calls[i].Args, w[0], w[1])
		}
	}
	// Ни iptables, ни официального start.sh — перезапуск firewall-части
	// удвоил бы правила в одном netns (доказано; §2 п.5).
	for _, c := range fake.Calls {
		joined := c.Name + " " + strings.Join(c.Args, " ")
		if strings.Contains(joined, "iptables") || strings.Contains(joined, "start.sh") {
			t.Errorf("restart must not touch firewall: %q", joined)
		}
	}
}

// TestRestartInterfaceToleratesFailedDown — неудачный down (интерфейс уже
// опущен) не отменяет up: состояние восстанавливается тем же перезапуском.
func TestRestartInterfaceToleratesFailedDown(t *testing.T) {
	fake := awgtest.New()
	fake.Fail[awgtest.KeyOf("awg-quick", "down", "/conf/awg0.conf")] = errTest
	rt := &Runtime{Runner: fake, Iface: DefaultInterface, ConfPath: "/conf/awg0.conf"}

	if err := rt.RestartInterface(context.Background()); err != nil {
		t.Fatalf("RestartInterface: %v", err)
	}
	var down, up int
	for _, c := range fake.Calls {
		if c.Name != "awg-quick" {
			continue
		}
		switch c.Args[0] {
		case "down":
			down++
		case "up":
			up++
		}
	}
	if down != 1 || up != 1 {
		t.Errorf("down=%d up=%d, want 1/1", down, up)
	}
}

// TestRestartInterfaceReportsUpFailure — ошибка шага up возвращается вызывающему
// (компенсация — зона домена настроек).
func TestRestartInterfaceReportsUpFailure(t *testing.T) {
	fake := awgtest.New()
	fake.Fail[awgtest.KeyOf("awg-quick", "up", "/conf/awg0.conf")] = errTest
	rt := &Runtime{Runner: fake, Iface: DefaultInterface, ConfPath: "/conf/awg0.conf"}
	if err := rt.RestartInterface(context.Background()); err == nil {
		t.Fatal("expected up failure")
	}
}

var errTest = errors.New("simulated failure")

// TestLinkStateParsesIPOutput — LinkState читает IPv4-адрес и MTU интерфейса;
// источник истины — сам интерфейс (§3.4).
func TestLinkStateParsesIPOutput(t *testing.T) {
	fake := awgtest.New()
	fake.IPAddr = "3: awg0    inet 10.8.1.1/24 scope global awg0\\       valid_lft forever preferred_lft forever\n" +
		"3: awg0    inet6 fe80::1/64 scope link \\       valid_lft forever\n"
	fake.IPLink = "3: awg0: <POINTOPOINT,MULTICAST,NOARP,UP,LOWER_UP> mtu 1400 qdisc fq_codel state UNKNOWN mode DEFAULT group default qlen 500\\    link/none \n"
	rt := &Runtime{Runner: fake, Iface: DefaultInterface}

	st, err := rt.LinkState(context.Background())
	if err != nil {
		t.Fatalf("LinkState: %v", err)
	}
	if !st.OK || st.Addr != "10.8.1.1/24" || st.MTU != "1400" {
		t.Errorf("LinkState = %+v", st)
	}
}

// TestLinkStateClassifiesConfirmedAbsence — канонический stderr iproute2 об
// отсутствующем устройстве означает известное состояние (ErrInterfaceAbsent),
// а не обычный сбой опроса: UI обязан показать «не обнаружен», не «нет опроса»
// (§5). Оба канонических текста классифицируются одинаково.
func TestLinkStateClassifiesConfirmedAbsence(t *testing.T) {
	commands := [][]string{
		{"ip", "-o", "addr", "show", "dev", DefaultInterface},
		{"ip", "-o", "link", "show", "dev", DefaultInterface},
	}
	for _, cmd := range commands {
		for _, stderr := range []string{
			fmt.Sprintf("Device %q does not exist.", DefaultInterface),
			fmt.Sprintf("ip: can't find device '%s'", DefaultInterface),
		} {
			t.Run(strings.Join(cmd, " ")+"/"+stderr, func(t *testing.T) {
				fake := awgtest.New()
				fake.Fail[awgtest.KeyOf(cmd[0], cmd[1:]...)] =
					&CommandError{Command: strings.Join(cmd, " "), Stderr: stderr, Err: errTest}
				rt := &Runtime{Runner: fake, Iface: DefaultInterface}

				if _, err := rt.LinkState(context.Background()); !errors.Is(err, ErrInterfaceAbsent) {
					t.Fatalf("err = %v, want ErrInterfaceAbsent", err)
				}
			})
		}
	}
}

// TestLinkStateKeepsOrdinaryProbeErrors — права, exec, таймаут и чужой
// интерфейс не выдаются за подтверждённое отсутствие: состояние остаётся
// неизвестным, а не «absent».
func TestLinkStateKeepsOrdinaryProbeErrors(t *testing.T) {
	cases := map[string]error{
		"permission":      errors.New("RTNETLINK answers: Operation not permitted"),
		"exec":            &exec.Error{Name: "ip", Err: exec.ErrNotFound},
		"timeout":         context.DeadlineExceeded,
		"other interface": &CommandError{Command: "ip", Stderr: `ip: can't find device 'awg1'`, Err: errTest},
	}
	for name, cause := range cases {
		t.Run(name, func(t *testing.T) {
			fake := awgtest.New()
			fake.Fail[awgtest.KeyOf("ip", "-o", "link", "show", "dev", DefaultInterface)] = cause
			rt := &Runtime{Runner: fake, Iface: DefaultInterface}

			_, err := rt.LinkState(context.Background())
			if err == nil || errors.Is(err, ErrInterfaceAbsent) {
				t.Fatalf("err = %v, want an ordinary probe failure", err)
			}
		})
	}
}

// TestGenerateHPKUsesGenkey — регенерация HPK идёт официальным `awg genkey`
// и даёт валидный 32-байтовый base64-ключ.
func TestGenerateHPKUsesGenkey(t *testing.T) {
	fake := awgtest.New()
	rt := &Runtime{Runner: fake, Iface: DefaultInterface}
	key, err := rt.GenerateHPK(context.Background())
	if err != nil {
		t.Fatalf("GenerateHPK: %v", err)
	}
	if len(fake.Calls) != 1 || fake.Calls[0].Name != "awg" || fake.Calls[0].Args[0] != "genkey" {
		t.Errorf("calls = %+v, want single awg genkey", fake.Calls)
	}
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(raw) != 32 {
		t.Errorf("key is not a base64 X25519 key: len=%d err=%v", len(key), err)
	}
}
