// Prints the identity of the service behind a mount as the product reads it.
package main

import (
	"fmt"
	"os"

	"github.com/jstar0/codexfold/internal/mountid"
)

func main() {
	value, err := mountid.Read(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Stdout.Write(value)
}
