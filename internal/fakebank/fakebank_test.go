package fakebank

import (
	"path/filepath"
	"testing"

	"payments-platform/internal/bank"
)

func TestBankRemembersKeysAfterRestart(t *testing.T) {
	opts := Options{File: filepath.Join(t.TempDir(), "bank.jsonl")}
	req := bank.ChargeRequest{Amount: 1000, Card: "test_ok"}
	for range 2 { // the second round is a restarted bank
		s, err := New(opts)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.record("key-1", req); err != nil {
			t.Fatal(err)
		}
		if n := len(s.Report().Charges); n != 1 {
			t.Errorf("%d charges, want 1", n)
		}
		if _, err := s.record("key-1", bank.ChargeRequest{Amount: 2000, Card: "test_ok"}); err == nil {
			t.Error("same key with a new amount was accepted")
		}
	}
}

func TestRefundsNeverGiveBackMoreThanWasCharged(t *testing.T) {
	s, err := New(Options{File: filepath.Join(t.TempDir(), "bank.jsonl")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.record("pay-1", bank.ChargeRequest{Amount: 1000, Card: "test_ok"}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		key    string
		amount int64
		ok     bool
	}{{"ref-1", 600, true}, {"ref-1", 600, true}, {"ref-1", 500, false}, {"ref-2", 500, false}, {"ref-3", 400, true}} {
		if _, err := s.recordRefund(step.key, bank.RefundRequest{Charge: "pay-1", Amount: step.amount}); (err == nil) != step.ok {
			t.Errorf("%s for %d: err = %v, want ok = %v", step.key, step.amount, err, step.ok)
		}
	}
	if n := len(s.Report().Refunds); n != 2 {
		t.Errorf("%d refunds, want 2", n)
	}
}
