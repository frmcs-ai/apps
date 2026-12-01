// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// sakke-check validates the in-repository RFC 6508 Parameter Set 1 runtime.
// With -key-file it also proves KMS key loading, RSK issuance, encapsulation,
// and derivation without printing private material.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/makemytechnology/mmt-mcx/sakke"
)

func main() {
	keyFile := flag.String("key-file", os.Getenv("FRMCS_SAKKE_KEY_FILE"), "path to the native SAKKE KMS master key (default FRMCS_SAKKE_KEY_FILE)")
	selfTestOnly := flag.Bool("self-test-only", false, "run only the RFC 6508 Appendix A known-answer tests")
	identity := flag.String("identity", "sip:sakke-self-test@invalid;period=0", "disposable identity used to validate RSK issuance")
	flag.Parse()

	ctx := context.Background()
	kem := sakke.NewNativeKEM()
	h, err := kem.Health(ctx)
	if err != nil {
		fatal(err)
	}
	result := map[string]any{
		"ok":                    true,
		"implementation":        h.Implementation,
		"implementationVersion": h.Version,
		"parameterSet":          h.ParameterSet,
		"rfc6508AppendixA":      h.RFC6508AppendixA,
		"selfTestOnly":          *selfTestOnly,
	}
	if !*selfTestOnly {
		if *keyFile == "" {
			fatal(fmt.Errorf("-key-file is required unless -self-test-only is set"))
		}
		p, err := sakke.LoadNativeProvider(*keyFile)
		if err != nil {
			fatal(err)
		}
		pub, err := p.PublicKey(ctx)
		if err != nil {
			fatal(err)
		}
		rsk, err := p.IssueRSK(ctx, []byte(*identity))
		if err != nil {
			fatal(err)
		}
		ssv := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
		enc, err := p.Encapsulate(ctx, pub, []byte(*identity), ssv)
		if err != nil {
			fatal(err)
		}
		got, err := p.Derive(ctx, pub, rsk, []byte(*identity), enc.EncryptedSSV, enc.Auth)
		if err != nil {
			fatal(err)
		}
		if !bytes.Equal(got, ssv) {
			fatal(fmt.Errorf("SAKKE KEM round trip returned the wrong SSV"))
		}
		for i := range got {
			got[i] = 0
		}
		fingerprint := sha256.Sum256(pub)
		result["keyFileLoaded"] = true
		result["publicKeyFingerprint"] = hex.EncodeToString(fingerprint[:12])
		result["rskIssuance"] = len(rsk) == sakke.RawPointSize
		result["kemRoundTrip"] = true
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
