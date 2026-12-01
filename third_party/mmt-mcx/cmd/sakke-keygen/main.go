// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// sakke-keygen creates a native RFC 6508 Parameter Set 1 KMS master secret.
// It refuses to overwrite an existing file and never prints the secret.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/makemytechnology/mmt-mcx/sakke"
)

func main() {
	out := flag.String("out", "", "new master-secret file; must not already exist")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "-out is required")
		os.Exit(2)
	}
	if err := sakke.WriteNewMasterSecret(*out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("created native RFC 6508 Parameter Set 1 master key: %s\n", *out)
}
