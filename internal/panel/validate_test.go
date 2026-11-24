package panel

import (
	"testing"

	"amnezia-ui/internal/i18n"
)

func TestValidateSetup(t *testing.T) {
	const tok = "awgb_tokenvalue"
	cases := []struct {
		name     string
		username string
		password string
		confirm  string
		wantKey  string
	}{
		{"valid", "admin01", "correct-horse-battery", "correct-horse-battery", ""},
		{"username empty", "", "correct-horse-battery", "correct-horse-battery", "username"},
		{"username too short", "ab", "correct-horse-battery", "correct-horse-battery", "username"},
		{"username too long", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "correct-horse-battery", "correct-horse-battery", "username"},
		{"username bad chars", "admin user", "correct-horse-battery", "correct-horse-battery", "username"},
		{"username chars ok", "ad-min_0.9", "correct-horse-battery", "correct-horse-battery", ""},
		{"password empty", "admin01", "", "", "password"},
		{"password short", "admin01", "short12", "short12", "password"},
		{"password == username", "admin01abcdef", "admin01abcdef", "admin01abcdef", "password"},
		{"password == token", "admin01", tok, tok, "password"},
		{"confirm empty", "admin01", "correct-horse-battery", "", "confirm"},
		{"confirm mismatch", "admin01", "correct-horse-battery", "correct-horse-batteries", "confirm"},
		{"password runes", "admin01", "парольдлиннеевосемнадцать", "парольдлиннеевосемнадцать", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs := validateSetup(i18n.LangRU, tok, tc.username, tc.password, tc.confirm)
			if tc.wantKey == "" {
				if len(errs) != 0 {
					t.Fatalf("errors = %v, want none", errs)
				}
				return
			}
			msg, ok := errs[tc.wantKey]
			if !ok {
				t.Fatalf("errors = %v, want key %q", errs, tc.wantKey)
			}
			if msg == "" {
				t.Errorf("error message for %q is empty", tc.wantKey)
			}
		})
	}
}

func TestValidatePasswordChange(t *testing.T) {
	cases := []struct {
		name    string
		current string
		next    string
		confirm string
		wantKey string
	}{
		{"valid", "OldPassword12345", "new-correct-horse", "new-correct-horse", ""},
		{"current empty", "", "new-correct-horse", "new-correct-horse", "current_password"},
		{"new empty", "OldPassword12345", "", "", "new_password"},
		{"new short", "OldPassword12345", "short12", "short12", "new_password"},
		{"new == username", "OldPassword12345", "admin01abcdef", "admin01abcdef", "new_password"},
		{"confirm mismatch", "OldPassword12345", "new-correct-horse", "other-correct-horse", "confirm_password"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs := validatePasswordChange(i18n.LangEN, "admin01abcdef", tc.current, tc.next, tc.confirm)
			if tc.wantKey == "" {
				if len(errs) != 0 {
					t.Fatalf("errors = %v, want none", errs)
				}
				return
			}
			if _, ok := errs[tc.wantKey]; !ok {
				t.Fatalf("errors = %v, want key %q", errs, tc.wantKey)
			}
		})
	}
}

func TestValidNext(t *testing.T) {
	valid := []string{"/dashboard", "/settings?tab=1", "/"}
	invalid := []string{"", "//evil.com", "/\\evil", "http://evil.com", "https://evil.com",
		"//evil", "/path\nX-Injected: 1", "\\", "evil"}
	for _, p := range valid {
		if !validNext(p) {
			t.Errorf("validNext(%q) = false, want true", p)
		}
	}
	for _, p := range invalid {
		if validNext(p) {
			t.Errorf("validNext(%q) = true, want false", p)
		}
	}
}
