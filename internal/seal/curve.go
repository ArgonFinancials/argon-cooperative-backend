package seal

import "golang.org/x/crypto/curve25519"

// curvePublic: the public key of a private one (X25519 base-point multiplication).
func curvePublic(pub, priv *[32]byte) {
	p, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		panic("seal: " + err.Error()) // only for a low-order private key, which box.GenerateKey never makes
	}
	copy(pub[:], p)
}
