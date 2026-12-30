//go:build ignore

// Generate a pair with matching content using the encoder included in this tree.
package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"math/rand/v2"
	"os"

	"github.com/jstar0/codexfold/internal/codexzstd"
)

func main() {
	random := make([]byte, 256<<10)
	rand.NewChaCha8([32]byte{}).Read(random)
	content := []byte("{\"generated\":\"" + hex.EncodeToString(random) + "\"}\n")
	var packed bytes.Buffer
	if err := codexzstd.Encode(context.Background(), &packed, bytes.NewReader(content), int64(len(content))); err != nil {
		panic(err)
	}
	if err := os.WriteFile(os.Args[1], content, 0600); err != nil {
		panic(err)
	}
	if err := os.WriteFile(os.Args[2], packed.Bytes(), 0600); err != nil {
		panic(err)
	}
}
