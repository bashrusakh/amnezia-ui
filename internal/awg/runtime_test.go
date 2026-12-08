package awg

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"amnezia-ui/internal/awg/awgtest"
)

func testRuntime(f *awgtest.FakeRunner) *Runtime {
	return &Runtime{
		Runner:   f,
		Iface:    DefaultInterface,
		ConfPath: "/opt/amnezia/awg/awg0.conf",
		DataRoot: "/opt/amnezia/awg",
	}
}

// TestGenerateKeysViaOfficialCommands — генерация идёт ТОЛЬКО официальными
// командами awg genkey / awg pubkey (stdin = приватный) / awg genpsk, а
// значения-секреты не попадают ни в одну ошибку.
func TestGenerateKeysViaOfficialCommands(t *testing.T) {
	f := awgtest.New()
	rt := testRuntime(f)
	ctx := context.Background()

	kp, err := rt.GenerateClientKeys(ctx)
	if err != nil {
		t.Fatalf("GenerateClientKeys: %v", err)
	}
	if len(kp.PrivateKey) != keyLen || kp.PublicKey != awgtest.DerivePub(kp.PrivateKey) {
		t.Errorf("keypair = %+v", kp)
	}
	psk, err := rt.GeneratePSK(ctx)
	if err != nil || len(psk) != keyLen {
		t.Errorf("psk = %q err = %v", psk, err)
	}

	var sawGenkey, sawPubkey, sawGenpsk bool
	for _, c := range f.Calls {
		if c.Name != "awg" {
			t.Errorf("unexpected command %q", c.Name)
		}
		switch c.Args[0] {
		case "genkey":
			sawGenkey = true
			if c.Stdin != "" {
				t.Error("genkey must not receive stdin")
			}
		case "pubkey":
			sawPubkey = true
			if strings.TrimSpace(c.Stdin) != kp.PrivateKey {
				t.Error("pubkey stdin must be the generated private key")
			}
		case "genpsk":
			sawGenpsk = true
		}
	}
	if !sawGenkey || !sawPubkey || !sawGenpsk {
		t.Errorf("commands seen: genkey=%v pubkey=%v genpsk=%v", sawGenkey, sawPubkey, sawGenpsk)
	}

	// Сбой генерации: ошибка несёт только имя команды — без stdout/ключей.
	f.Fail["awg genkey"] = errors.New("boom")
	if _, err := rt.GenerateClientKeys(ctx); err == nil {
		t.Fatal("expected error")
	} else if strings.Contains(err.Error(), kp.PrivateKey) {
		t.Errorf("error leaks key material: %v", err)
	}
}

// TestSyncConfUsesOfficialCommand — точная команда upstream
// (wireguardConfigurator.cpp:199-200): bash -c 'awg syncconf awg0 <(awg-quick strip …)'.
func TestSyncConfUsesOfficialCommand(t *testing.T) {
	f := awgtest.New()
	rt := testRuntime(f)
	if err := rt.SyncConf(context.Background()); err != nil {
		t.Fatalf("SyncConf: %v", err)
	}
	calls := f.SyncConfCalls()
	if len(calls) != 1 {
		t.Fatalf("syncconf calls = %d, want 1", len(calls))
	}
	want := "awg syncconf awg0 <(awg-quick strip /opt/amnezia/awg/awg0.conf)"
	if calls[0].Args[0] != "-c" || calls[0].Args[1] != want {
		t.Errorf("command = %#v, want bash -c %q", calls[0].Args, want)
	}

	f.Fail["bash -c "+want] = errors.New("denied")
	if err := rt.SyncConf(context.Background()); err == nil {
		t.Error("expected syncconf failure")
	}
}

// TestStatusParsesShowAllAndTransfer — join `awg show all` + `awg show <iface>
// transfer` по PublicKey: handshake парсится, счётчики НЕ инвертируются
// (RX = received первым полем, TX = sent вторым — §16.4 остаётся открытой),
// чужой интерфейс отфильтровывается.
func TestStatusParsesShowAllAndTransfer(t *testing.T) {
	pubA, pubB, pubOther := awgtest.Key(41), awgtest.Key(42), awgtest.Key(43)
	show := "interface: other0\n" +
		"  public key: " + awgtest.Key(44) + "\n" +
		"  private key: (hidden)\n" +
		"\n" +
		"peer: " + pubOther + "\n" +
		"  endpoint: 192.0.2.9:1111\n" +
		"  allowed ips: 10.9.0.2/32\n" +
		"\n" +
		"interface: awg0\n" +
		"  public key: " + awgtest.Key(45) + "\n" +
		"  private key: (hidden)\n" +
		"  listening port: 55424\n" +
		"\n" +
		"peer: " + pubA + "\n" +
		"  endpoint: 198.51.100.7:52100\n" +
		"  allowed ips: 10.8.1.5/32\n" +
		"  latest handshake: 1 minute, 2 seconds ago\n" +
		"  transfer: 1.23 KiB received, 4.56 KiB sent\n" +
		"\n" +
		"peer: " + pubB + "\n" +
		"  allowed ips: 10.8.1.6/32\n" +
		"  latest handshake: 2 days, 3 hours ago\n"

	f := awgtest.New()
	f.ShowAll = show
	f.Transfer = pubA + "\t12345\t67890\n" // pubB отсутствует: учёт доступен, rate неполон
	rt := testRuntime(f)

	st, err := rt.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(st.Peers) != 2 {
		t.Fatalf("peers = %d, want 2 (other0 filtered out)", len(st.Peers))
	}
	a := st.Peers[0]
	if a.PublicKey != pubA || a.Endpoint != "198.51.100.7:52100" || a.AllowedIPs != "10.8.1.5/32" {
		t.Errorf("peer A = %+v", a)
	}
	if !a.HandshakeOK || a.HandshakeAgo != 62*time.Second {
		t.Errorf("handshake A = %v ok=%v, want 62s", a.HandshakeAgo, a.HandshakeOK)
	}
	if !a.CountersOK || a.RXBytes != 12345 || a.TXBytes != 67890 {
		t.Errorf("counters A = rx %d tx %d ok %v — направления обязаны совпасть с transfer (received, sent)",
			a.RXBytes, a.TXBytes, a.CountersOK)
	}
	b := st.Peers[1]
	if !a.RateCountersOK || b.RateCountersOK {
		t.Errorf("per-peer rate validity = A:%v B:%v, want A valid and missing B invalid", a.RateCountersOK, b.RateCountersOK)
	}
	if !b.HandshakeOK || b.HandshakeAgo != 48*time.Hour+3*time.Hour {
		t.Errorf("handshake B = %v ok=%v", b.HandshakeAgo, b.HandshakeOK)
	}
	if b.CountersOK || b.RXBytes != 0 {
		t.Errorf("peer B counters = %+v, want none", b)
	}
	if !st.CountersKnown {
		t.Error("CountersKnown = false, want true")
	}
	if st.RateCountersKnown {
		t.Error("RateCountersKnown = true for incomplete transfer peer set")
	}
}

func TestStatusMarksTransferPeerSetMismatchUnavailableForRates(t *testing.T) {
	pubA, pubB, extra := awgtest.Key(61), awgtest.Key(62), awgtest.Key(63)
	f := awgtest.New()
	f.ShowAll = "interface: awg0\n\npeer: " + pubA + "\n\npeer: " + pubB + "\n"
	for _, transfer := range []string{
		pubA + "\t0\t0\n" + extra + "\t1\t0\n",
		pubA + "\t0\t0\nmalformed\n" + pubB + "\tbroken\t0\n",
	} {
		f.Transfer = transfer
		st, err := testRuntime(f).Status(context.Background())
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
		if !st.CountersKnown || st.RateCountersKnown {
			t.Fatalf("mismatched transfer = %+v, want accounting available/rate incomplete", st)
		}
	}
	f.Transfer = pubA + "\t0\t0\n" + pubB + "\t0\t0\n"
	st, err := testRuntime(f).Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.CountersKnown || !st.RateCountersKnown {
		t.Fatalf("complete zero transfer = %+v, want measurable rate baseline", st)
	}
}

func TestStatusMarksDuplicateTransferPeerIncomplete(t *testing.T) {
	pub := awgtest.Key(65)
	f := awgtest.New()
	f.ShowAll = "interface: awg0\n\npeer: " + pub + "\n"
	f.Transfer = pub + "\t1000000\t1000000\n" + pub + "\t0\t0\n"

	st, err := testRuntime(f).Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.CountersKnown || st.RateCountersKnown {
		t.Fatalf("duplicate transfer = %+v, want counters available but observation incomplete", st)
	}
	if len(st.Peers) != 1 || !st.Peers[0].CountersOK || st.Peers[0].RateCountersOK ||
		st.Peers[0].RXBytes != 0 || st.Peers[0].TXBytes != 0 {
		t.Fatalf("duplicate must preserve the prior last-row numeric projection: %+v", st.Peers)
	}
}

func TestStatusRejectsMalformedExtraTransferRowForRates(t *testing.T) {
	pub := awgtest.Key(64)
	f := awgtest.New()
	f.ShowAll = "interface: awg0\n\npeer: " + pub + "\n"
	f.Transfer = pub + "\t0\t0\nextra\tbroken\t0\n"

	st, err := testRuntime(f).Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.CountersKnown || !st.Peers[0].CountersOK || !st.Peers[0].RateCountersOK {
		t.Fatalf("valid peer counters should remain available: %+v", st)
	}
	if st.RateCountersKnown {
		t.Fatal("malformed extra row must make aggregate completeness unknown")
	}
}

func TestStatusSeparatesPeerIntegrityFromGlobalCompleteness(t *testing.T) {
	pubA, pubB := awgtest.Key(71), awgtest.Key(72)
	f := awgtest.New()
	f.ShowAll = "interface: awg0\n\npeer: " + pubA + "\n\npeer: " + pubB + "\n"
	rt := testRuntime(f)
	cases := []struct {
		name         string
		transfer     string
		wantA, wantB bool
	}{
		{"missing peer", pubA + "\t0\t0\n", true, false},
		{"malformed peer row", pubA + "\t0\t0\n" + pubB + "\tbroken\t0\n", true, false},
		{"malformed unidentified row", pubA + "\t0\t0\nnoise\n" + pubB + "\t0\t0\n", true, true},
		{"extra valid row", pubA + "\t0\t0\n" + pubB + "\t0\t0\nextra\t1\t0\n", true, true},
		{"duplicate peer row", pubA + "\t0\t0\n" + pubA + "\t9\t0\n" + pubB + "\t0\t0\n", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f.Transfer = tc.transfer
			st, err := rt.Status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if st.RateCountersKnown {
				t.Fatal("incomplete transfer set must not certify aggregate totals")
			}
			if st.Peers[0].RateCountersOK != tc.wantA || st.Peers[1].RateCountersOK != tc.wantB {
				t.Fatalf("peer integrity = %v,%v; want %v,%v",
					st.Peers[0].RateCountersOK, st.Peers[1].RateCountersOK, tc.wantA, tc.wantB)
			}
		})
	}
}

func TestStatusDuplicateShowMembershipInvalidatesPeerRateIdentity(t *testing.T) {
	pub := awgtest.Key(73)
	f := awgtest.New()
	f.ShowAll = "interface: awg0\n\npeer: " + pub + "\n\npeer: " + pub + "\n"
	f.Transfer = pub + "\t0\t0\n"
	st, err := testRuntime(f).Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.RateCountersKnown || len(st.Peers) != 2 ||
		st.Peers[0].RateCountersOK || st.Peers[1].RateCountersOK ||
		len(st.RatePeers) != 1 || st.RatePeers[0].RateCountersOK {
		t.Fatalf("duplicate show membership must not establish peer identity: %+v", st)
	}
}

func TestStatusDoesNotInferCompleteEmptyMembershipFromMalformedShowAll(t *testing.T) {
	f := awgtest.New()
	for _, show := range []string{
		"",
		"interface: awg0\n\npeer:\n  allowed ips: 10.8.1.5/32\n",
	} {
		f.ShowAll, f.Transfer = show, ""
		st, err := testRuntime(f).Status(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !st.CountersKnown || st.RateCountersKnown {
			t.Fatalf("show all %q = %+v, want legacy successful zero projection but unknown completeness", show, st)
		}
	}
}

// TestStatusDegradesWithoutCounters — недоступность `transfer` не отменяет
// endpoint/handshake, но помечается явно (не выдаётся за нули).
func TestStatusDegradesWithoutCounters(t *testing.T) {
	pub := awgtest.Key(51)
	f := awgtest.New()
	f.ShowAll = "interface: awg0\n\npeer: " + pub + "\n  allowed ips: 10.8.1.9/32\n"
	f.Fail["awg show awg0 transfer"] = errors.New("nope")
	rt := testRuntime(f)

	st, err := rt.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(st.Peers) != 1 || st.Peers[0].CountersOK || st.CountersKnown {
		t.Errorf("result = %+v, want peers without counters", st)
	}

	// Полный сбой опроса — ошибка, а не «пустая правда».
	f.Fail["awg show all"] = errors.New("awg missing")
	if _, err := rt.Status(context.Background()); err == nil {
		t.Error("awg show all failure must propagate")
	}
}

func TestParseHandshakeFormats(t *testing.T) {
	cases := map[string]time.Duration{
		"34 seconds ago":                 34 * time.Second,
		"1 second ago":                   time.Second,
		"2 minutes, 3 seconds ago":       2*time.Minute + 3*time.Second,
		"1 day, 2 hours ago":             26 * time.Hour,
		"5 days, 1 minute, 1 second ago": 120*time.Hour + time.Minute + time.Second,
	}
	for in, want := range cases {
		got, ok := parseHandshake(in)
		if !ok || got != want {
			t.Errorf("parseHandshake(%q) = %v ok=%v, want %v", in, got, ok, want)
		}
	}
	for _, in := range []string{"none", "(none)", "", "garbage", "2 lightyears ago"} {
		if got, ok := parseHandshake(in); ok || got != 0 {
			t.Errorf("parseHandshake(%q) = %v ok=%v, want failure", in, got, ok)
		}
	}
}
