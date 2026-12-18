// Package seal: a member's BVN and date of birth, sealed by the API for the
// wallet worker alone (0055; the reviewer, 2026-12-04: "BVN sealed for the
// worker").
//
// The API holds only the worker's PUBLIC key (ARGON_SEAL_PUBLIC_KEY): it can
// seal, never open. The worker holds the private key (ARGON_SEAL_PRIVATE_KEY),
// opens the sealed copy, sends the BVN to VFD, and records a keyed hash of it
// so one BVN never opens two accounts. The hash key is derived from the
// private key, so there is one secret to keep, on the wallet's side only.
//
// An anonymous sealed box (NaCl, X25519 + XSalsa20-Poly1305): nobody but the
// private key's holder can read it, and a changed byte is refused.
package seal

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"golang.org/x/crypto/nacl/box"
)

// Details: what is sealed. Never logged, never stored whole.
type Details struct {
	BVN string    `json:"bvn"`
	DOB time.Time `json:"dob"`
}

var bvnShape = regexp.MustCompile(`^[0-9]{11}$`)

// ValidBVN: eleven digits.
func ValidBVN(s string) bool { return bvnShape.MatchString(s) }

// Last4: the BVN's last four digits, the only part kept in the clear.
func Last4(bvn string) string {
	if len(bvn) < 4 {
		return ""
	}
	return bvn[len(bvn)-4:]
}

type sealed struct {
	BVN string `json:"bvn"`
	DOB string `json:"dob"`
}

// Sealer: the API's side. Seal only.
type Sealer struct{ pub *[32]byte }

// NewSealer from the worker's public key, base64 (standard, 32 bytes).
func NewSealer(publicB64 string) (Sealer, error) {
	k, err := key(publicB64, "ARGON_SEAL_PUBLIC_KEY")
	if err != nil {
		return Sealer{}, err
	}
	return Sealer{pub: k}, nil
}

// Seal: the details, sealed to the worker.
func (s Sealer) Seal(d Details) ([]byte, error) {
	if s.pub == nil {
		return nil, errors.New("seal: no public key")
	}
	if !ValidBVN(d.BVN) {
		return nil, errors.New("seal: a BVN is eleven digits")
	}
	msg, err := json.Marshal(sealed{BVN: d.BVN, DOB: d.DOB.Format("2006-01-02")})
	if err != nil {
		return nil, err
	}
	return box.SealAnonymous(nil, msg, s.pub, rand.Reader)
}

// Opener: the wallet worker's side.
type Opener struct {
	pub, priv *[32]byte
	hashKey   []byte
}

// NewOpener from the private key, base64 (standard, 32 bytes).
func NewOpener(privateB64 string) (Opener, error) {
	priv, err := key(privateB64, "ARGON_SEAL_PRIVATE_KEY")
	if err != nil {
		return Opener{}, err
	}
	pub := new([32]byte)
	curvePublic(pub, priv)
	m := hmac.New(sha256.New, priv[:])
	m.Write([]byte("argon bvn hash v1"))
	return Opener{pub: pub, priv: priv, hashKey: m.Sum(nil)}, nil
}

// Open: the details, or an error if the copy was not sealed to this key or
// was changed.
func (o Opener) Open(b []byte) (Details, error) {
	msg, ok := box.OpenAnonymous(nil, b, o.pub, o.priv)
	if !ok {
		return Details{}, errors.New("seal: not sealed to this key, or changed")
	}
	var s sealed
	if err := json.Unmarshal(msg, &s); err != nil {
		return Details{}, fmt.Errorf("seal: unreadable: %w", err)
	}
	dob, err := time.Parse("2006-01-02", s.DOB)
	if err != nil || !ValidBVN(s.BVN) {
		return Details{}, errors.New("seal: the sealed details are malformed")
	}
	return Details{BVN: s.BVN, DOB: dob}, nil
}

// Hash: the BVN's keyed hash (32 bytes). Unique among opened accounts.
func (o Opener) Hash(bvn string) []byte {
	m := hmac.New(sha256.New, o.hashKey)
	m.Write([]byte(bvn))
	return m.Sum(nil)
}

// PublicKey: the public half, base64, for the API's configuration.
func (o Opener) PublicKey() string { return base64.StdEncoding.EncodeToString(o.pub[:]) }

// NewKeyPair: a fresh pair, base64 (the operator's one-time step).
func NewKeyPair() (publicB64, privateB64 string, err error) {
	pub, priv, err := box.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(pub[:]), base64.StdEncoding.EncodeToString(priv[:]), nil
}

func key(b64, name string) (*[32]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) != 32 {
		return nil, fmt.Errorf("seal: %s is not a 32-byte base64 key", name)
	}
	k := new([32]byte)
	copy(k[:], raw)
	return k, nil
}

// ---- 0080: a member's NIN, sealed for the worker the same way ----------------

var ninShape = regexp.MustCompile(`^[0-9]{11}$`)

// ValidNIN: eleven digits.
func ValidNIN(s string) bool { return ninShape.MatchString(s) }

// sealedNIN: what a NIN is sealed as. Its own field name, so a sealed NIN is
// never read as a BVN's details (Open refuses it: no BVN), nor a BVN as a NIN.
type sealedNIN struct {
	NIN string `json:"nin"`
}

// SealNIN: the NIN, sealed to the worker.
func (s Sealer) SealNIN(nin string) ([]byte, error) {
	if s.pub == nil {
		return nil, errors.New("seal: no public key")
	}
	if !ValidNIN(nin) {
		return nil, errors.New("seal: a NIN is eleven digits")
	}
	msg, err := json.Marshal(sealedNIN{NIN: nin})
	if err != nil {
		return nil, err
	}
	return box.SealAnonymous(nil, msg, s.pub, rand.Reader)
}

// OpenNIN: the NIN, or an error if the copy was not sealed to this key, was
// changed, or is not a sealed NIN.
func (o Opener) OpenNIN(b []byte) (string, error) {
	msg, ok := box.OpenAnonymous(nil, b, o.pub, o.priv)
	if !ok {
		return "", errors.New("seal: not sealed to this key, or changed")
	}
	var s sealedNIN
	if err := json.Unmarshal(msg, &s); err != nil || !ValidNIN(s.NIN) {
		return "", errors.New("seal: the sealed NIN is malformed")
	}
	return s.NIN, nil
}

// HashNIN: the NIN's keyed hash (32 bytes), in its own domain: a NIN and a BVN
// with the same digits never share a hash.
func (o Opener) HashNIN(nin string) []byte {
	m := hmac.New(sha256.New, o.hashKey)
	m.Write([]byte("nin:"))
	m.Write([]byte(nin))
	return m.Sum(nil)
}
