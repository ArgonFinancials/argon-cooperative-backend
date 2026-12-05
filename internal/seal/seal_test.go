package seal

import (
	"bytes"
	"testing"
	"time"
)

func pair(t *testing.T) (Sealer, Opener) {
	t.Helper()
	pub, priv, err := NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSealer(pub)
	if err != nil {
		t.Fatal(err)
	}
	o, err := NewOpener(priv)
	if err != nil {
		t.Fatal(err)
	}
	if o.PublicKey() != pub {
		t.Fatalf("WRONG PUBLIC KEY — the opener derives %s from the private key; the pair's public key is %s", o.PublicKey(), pub)
	}
	return s, o
}

var dob = time.Date(1990, 3, 14, 0, 0, 0, 0, time.UTC)

func TestSealOpensOnlyWithItsKey(t *testing.T) {
	s, o := pair(t)
	b, err := s.Seal(Details{BVN: "22212345678", DOB: dob})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("22212345678")) || bytes.Contains(b, []byte("1990-03-14")) {
		t.Fatal("IN THE CLEAR — the sealed copy carries the BVN or the date of birth readably")
	}
	if n := len(b); n < 48 || n > 512 {
		t.Fatalf("SIZE — %d bytes; the database takes 48 to 512 (opening_sealed_sized)", n)
	}
	d, err := o.Open(b)
	if err != nil || d.BVN != "22212345678" || !d.DOB.Equal(dob) {
		t.Fatalf("NOT OPENED — %+v, %v; want the BVN and date of birth sealed", d, err)
	}
	_, other := pair(t)
	if _, err := other.Open(b); err == nil {
		t.Fatal("OPENED BY ANOTHER KEY — a copy sealed to one worker opened with another's private key")
	}
	b[len(b)-1] ^= 1
	if _, err := o.Open(b); err == nil {
		t.Fatal("CHANGED, ACCEPTED — a sealed copy with a changed byte opened")
	}
}

func TestSealRefusesABadBVN(t *testing.T) {
	s, _ := pair(t)
	for _, bvn := range []string{"", "2221234567", "222123456789", "2221234567x"} {
		if _, err := s.Seal(Details{BVN: bvn, DOB: dob}); err == nil {
			t.Fatalf("SEALED %q — a BVN is eleven digits", bvn)
		}
	}
}

func TestHashIsKeyedAndStable(t *testing.T) {
	_, o := pair(t)
	_, o2 := pair(t)
	a, b := o.Hash("22212345678"), o.Hash("22212345678")
	if len(a) != 32 || !bytes.Equal(a, b) {
		t.Fatal("UNSTABLE — the same BVN hashes differently with the same key (the database could not refuse it twice)")
	}
	if bytes.Equal(a, o.Hash("22212345679")) {
		t.Fatal("COLLIDES — two BVNs hash alike")
	}
	if bytes.Equal(a, o2.Hash("22212345678")) {
		t.Fatal("UNKEYED — another key gives the same hash: anyone could test a guessed BVN against the record")
	}
}

func TestLast4(t *testing.T) {
	if Last4("22212345678") != "5678" || Last4("12") != "" {
		t.Fatal("LAST4 — want the last four digits, and nothing for a short value")
	}
}
