package main

import (
	"fmt"
	"os"

	"github.com/argon/backend/internal/seal"
)

// runSealKeygen: argon-api seal-keygen. Prints a fresh key pair as two env
// lines: ARGON_SEAL_PUBLIC_KEY (the API's) and ARGON_SEAL_PRIVATE_KEY (the
// wallet worker's alone). Stores nothing.
func runSealKeygen() int {
	pub, priv, err := seal.NewKeyPair()
	if err != nil {
		fmt.Fprintln(os.Stderr, "seal-keygen:", err)
		return 1
	}
	fmt.Printf("ARGON_SEAL_PUBLIC_KEY=%s\nARGON_SEAL_PRIVATE_KEY=%s\n", pub, priv)
	return 0
}
