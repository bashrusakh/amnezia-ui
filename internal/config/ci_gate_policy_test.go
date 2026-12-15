package config

import "testing"

// Temporary negative control: this branch must never be merged.
func TestCIGateNegativeControl(t *testing.T) {
	t.Fatal("intentional CI gate policy test: expected failure")
}
