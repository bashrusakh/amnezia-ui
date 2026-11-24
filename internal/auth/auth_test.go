package auth

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var phcRe = regexp.MustCompile(`^argon2id\$v=19\$m=65536,t=3,p=4\$[A-Za-z0-9+/]+\$[A-Za-z0-9+/]+$`)

func TestHashVerifyRoundtrip(t *testing.T) {
	const password = "CorrectHorseBattery9!"
	hash, err := Hash(password)
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if !phcRe.MatchString(hash) {
		t.Fatalf("hash %q does not match PHC format argon2id$v=19$m=65536,t=3,p=4$salt$hash", hash)
	}
	if !Verify(password, hash) {
		t.Error("Verify(correct) = false")
	}
	if Verify("correcthorsebattery9!", hash) {
		t.Error("Verify(wrong case) = true")
	}
	if Verify("", hash) {
		t.Error("Verify(empty) = true")
	}

	// Соль уникальна: два хеша одного пароля различаются.
	hash2, err := Hash(password)
	if err != nil {
		t.Fatalf("Hash#2: %v", err)
	}
	if hash == hash2 {
		t.Error("two hashes of the same password are identical (salt reuse)")
	}
}

func TestVerifyMalformed(t *testing.T) {
	cases := []string{
		"",
		"plaintext",
		"argon2id$v=19$m=65536,t=3,p=4$onlyfour",
		"argon2id$v=19$m=0,t=3,p=4$c2FsdA$aGFzaA",
		"argon2id$v=19$m=65536,t=3,p=4$!!!$aGFzaA",
		"argon2i$v=19$m=65536,t=3,p=4$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaA",
		"argon2id$v=16$m=65536,t=3,p=4$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaA",
		"argon2id$v=19$nonsense$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaA",
	}
	for _, enc := range cases {
		if Verify("whatever", enc) {
			t.Errorf("Verify with malformed hash %q = true", enc)
		}
	}
}

func TestVerifyDummy(t *testing.T) {
	if VerifyDummy("any-password-at-all-12") {
		t.Error("VerifyDummy returned true for arbitrary password")
	}
	// Стоимость/формат неотличимы от обычного пути: dummyHash существует и валиден.
	if dummyHash == "" || !strings.HasPrefix(dummyHash, Prefix+"$") {
		t.Fatalf("dummy hash not initialized properly: %q", dummyHash)
	}
}

func TestVersionConsistency(t *testing.T) {
	if strconv.Itoa(int(Version)) != "19" {
		t.Fatalf("Version = %d, Prefix assumes v=19", Version)
	}
}

// BenchmarkVerify фиксирует фактическое время verify на хосте (m=64MiB,t=3,p=4).
func BenchmarkVerify(b *testing.B) {
	hash, err := Hash("CorrectHorseBattery9!")
	if err != nil {
		b.Fatalf("Hash: %v", err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !Verify("CorrectHorseBattery9!", hash) {
			b.Fatal("Verify failed")
		}
	}
}

func BenchmarkHash(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if _, err := Hash("CorrectHorseBattery9!"); err != nil {
			b.Fatalf("Hash: %v", err)
		}
	}
}
