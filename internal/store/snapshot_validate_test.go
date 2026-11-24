package store

import (
	"encoding/json"
	"strings"
	"testing"
)

// baseSnapshot — штатный снапшот, отражающий гарантии писателей: orphan-ключи
// невозможны (DeleteClient чистит quota/limits/counters), class_id выдан
// генератором (tc.MinMinor..tc.MaxMinor либо 0 — не назначен), скорости из
// диапазона parseRate, period из набора quota. Он ДОЛЖЕН проходить.
func baseSnapshot() Snapshot {
	now := testNow
	return Snapshot{
		Meta:    Meta{SchemaVersion: 1, CreatedAt: now},
		Admin:   &Admin{Username: "admin", CreatedAt: now},
		Clients: []Client{{ID: "c1", Name: "Alice", VPNIP: "10.8.0.2", Enabled: true, CreatedAt: now}},
		IPAlloc: map[string]string{"10.8.0.2": "c1"},
		Quota: map[string]Quota{
			"c1": {LimitBytes: 1 << 40, Period: QuotaPeriodMonthly, PeriodStart: now, UsedRX: 1, UsedTX: 2},
		},
		Limits:   map[string]Limits{"c1": {DownMbps: 100, UpMbps: 50, Enabled: true, ClassID: 7}},
		Counters: map[string]Counters{"c1": {RXBytes: 1111, TXBytes: 2222, UpdatedAt: now}},
		Events:   []Event{},
		Settings: map[string]string{},
	}
}

// TestValidateSnapshotDomainInvariants — таблица отказов доменных инвариантов
// (S6-2): ValidateSnapshot — единственный владелец проверок, которых штатные
// писатели достигают своими средствами. Контрпримеры сирот/мусора/дублей
// class_id (HTB-коллизия в ядре) обязаны быть отклонены; штатный снапшот —
// пройти.
func TestValidateSnapshotDomainInvariants(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(*Snapshot)
		wantErr string // "" — ожидается успех
	}{
		{"штатный снапшот проходит", func(*Snapshot) {}, ""},
		{"границы class_id генератора (1 и 0xFFF)", func(s *Snapshot) {
			s.Limits["c1"] = Limits{DownMbps: 1, Enabled: true, ClassID: 0x001}
			s.Clients = append(s.Clients, Client{ID: "c2", VPNIP: "10.8.0.3"})
			s.IPAlloc["10.8.0.3"] = "c2"
			s.Limits["c2"] = Limits{DownMbps: 1, Enabled: true, ClassID: 0xFFF}
		}, ""},
		{"сирота quota (нет клиента)", func(s *Snapshot) {
			s.Quota["ghost"] = Quota{Period: QuotaPeriodDaily}
		}, "quota for unknown client"},
		{"сирота limits (нет клиента)", func(s *Snapshot) {
			s.Limits["ghost"] = Limits{DownMbps: 1}
		}, "limits for unknown client"},
		{"сирота counters (нет клиента)", func(s *Snapshot) {
			s.Counters["ghost"] = Counters{RXBytes: 1}
		}, "counters for unknown client"},
		{"дубль class_id=2 (контрпример: HTB-коллизия/вечный цикл)", func(s *Snapshot) {
			l := s.Limits["c1"]
			l.ClassID = 2
			s.Limits["c1"] = l
			s.Clients = append(s.Clients, Client{ID: "c2", VPNIP: "10.8.0.3"})
			s.IPAlloc["10.8.0.3"] = "c2"
			s.Limits["c2"] = Limits{DownMbps: 10, Enabled: true, ClassID: 2}
		}, "share class_id"},
		{"class_id вне диапазона генератора (0x1000)", func(s *Snapshot) {
			l := s.Limits["c1"]
			l.ClassID = 0x1000
			s.Limits["c1"] = l
		}, "out of generator range"},
		{"class_id=0 (не назначен) валиден", func(s *Snapshot) {
			l := s.Limits["c1"]
			l.ClassID = 0
			s.Limits["c1"] = l
		}, ""},
		{"отрицательный down_mbps", func(s *Snapshot) {
			l := s.Limits["c1"]
			l.DownMbps = -1
			s.Limits["c1"] = l
		}, "down_mbps"},
		{"down_mbps выше MaxRateMbps", func(s *Snapshot) {
			l := s.Limits["c1"]
			l.DownMbps = MaxRateMbps + 1
			s.Limits["c1"] = l
		}, "down_mbps"},
		{"отрицательный up_mbps", func(s *Snapshot) {
			l := s.Limits["c1"]
			l.UpMbps = -5
			s.Limits["c1"] = l
		}, "up_mbps"},
		{"up_mbps выше MaxRateMbps", func(s *Snapshot) {
			l := s.Limits["c1"]
			l.UpMbps = MaxRateMbps + 1
			s.Limits["c1"] = l
		}, "up_mbps"},
		{"мусорный period квоты", func(s *Snapshot) {
			q := s.Quota["c1"]
			q.Period = "yearly"
			s.Quota["c1"] = q
		}, "invalid period"},
		{"пустой period квоты", func(s *Snapshot) {
			q := s.Quota["c1"]
			q.Period = ""
			s.Quota["c1"] = q
		}, "invalid period"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := baseSnapshot()
			tc.mutate(&s)
			err := ValidateSnapshot(s)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("ValidateSnapshot = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateSnapshot = nil, want error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want substring %q", err, tc.wantErr)
			}
		})
	}
}

// TestSnapshotNegativeCounterRejectedByDecode — пункт (д): used/счётчики —
// uint64, отрицательное значение не декодируется из JSON payload вообще —
// отказ валидации происходит ещё до ValidateSnapshot, без мутаций.
func TestSnapshotNegativeCounterRejectedByDecode(t *testing.T) {
	var s Snapshot
	err := json.Unmarshal([]byte(
		`{"clients":[],"ip_alloc":{},"quota":{},"limits":{},`+
			`"counters":{"c1":{"rx_bytes":-1}},"events":[],"settings":{}}`), &s)
	if err == nil {
		t.Fatal("negative counter must be rejected by JSON decoding")
	}
}
