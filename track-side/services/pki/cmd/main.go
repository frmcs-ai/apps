// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// pki — Public Key Infrastructure trackside FRMCS application.
//
// Specs: UIC FRMCS FIS Fig 2; SRS §15.4 defence in depth; FIS §4.1.7 /
// §4.2.7 "Handling of a PKI and KMS Sessions"; FFFIS §6.3.2 / §6.6.1
// mutual certificate authentication on OB_APP / TS_APP over TLS 1.3;
// TS 33.180 §6.1.1 certificate-based HTTP-1 authentication; the
// certificate, CRL and OCSP profiles of TS 33.310 §6.1.1, §6.1.3a,
// §6.1.4a, §6.1a, §6.1b (implemented by mmt-mcx/mcpki).
//
// Runs two planes:
//
//   - TS_APP: accepts incoming sessions whose CommunicationCategory
//     matches `-pki-accept-category` (default "mcx-pki").
//   - HTTP CA at `-status-addr`: GET /ca.pem, POST /enroll (PKCS#10,
//     authenticated by the enrolment secret of the identity being
//     enrolled — RFC 2986 proof of possession, policy CN = requester),
//     GET /crl.der|/crl.pem, POST /ocsp + GET /ocsp/<b64>, POST /revoke
//     and GET /issued (administrator secret). No endpoint returns a
//     private key: subjects generate their own.
//
// The CA is persistent: its key is sealed under a custody boundary
// (local KEK file, AWS KMS, or an HSM helper) in `-pki-state-dir`
// together with the durable serial/CRL counters and the append-only
// issuance and revocation records. A new root is created only with
// `-pki-create`.
package main

import (
	"context"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/makemytechnology/mmt-mcx/keycustody"
	"github.com/makemytechnology/mmt-mcx/mcpki"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

var (
	acceptCats = flag.String("pki-accept-category", "mcx-pki", "Comma-separated CommunicationCategory values accepted for incoming sessions")
	localAppIP = flag.String("pki-local-ip", "127.0.0.1", "Local application IPv4 address for Accept responses (TS_APP §10.10.5)")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz + CA address (e.g. :8080). Empty = disabled.")

	stateDir  = flag.String("pki-state-dir", "", "Directory holding the sealed CA key, certificate, counters and records (required)")
	createCA  = flag.Bool("pki-create", false, "Create a new root CA when the state directory holds none")
	kekFile   = flag.String("pki-kek-file", "", "32-octet KEK file sealing the CA key (local custody; Linux only)")
	awsKeyID  = flag.String("pki-aws-key-id", "", "AWS KMS key id sealing the CA key")
	awsCmd    = flag.String("pki-aws-command", "aws", "AWS CLI command for -pki-aws-key-id")
	awsRegion = flag.String("pki-aws-region", "", "AWS region for -pki-aws-key-id")
	awsProf   = flag.String("pki-aws-profile", "", "AWS profile for -pki-aws-key-id")
	helperCmd = flag.String("pki-custody-helper", "", "HSM helper executable sealing the CA key")
	helperRef = flag.String("pki-custody-key-ref", "", "Key reference for -pki-custody-helper")

	caCN       = flag.String("pki-ca-cn", "", "CA subject CN (TS 33.310 §6.1.1; required with -pki-create)")
	caOrg      = flag.String("pki-ca-org", "", "CA subject O (required with -pki-create)")
	caCountry  = flag.String("pki-ca-country", "", "CA subject C (optional)")
	caValidity = flag.Duration("pki-ca-validity", 0, "Root certificate lifetime when created (e.g. 43800h)")
	crlDP      = flag.String("pki-crl-dp", "", "HTTP URI of the CRL distribution point placed in issued certificates (TS 33.310 §6.1.3a; required)")
	ocspURL    = flag.String("pki-ocsp-url", "", "HTTP URI of the OCSP responder placed in issued certificates (TS 33.310 §6.1b; optional)")
	maxLeaf    = flag.Duration("pki-max-leaf-validity", 0, "Longest validity an enrolment may request (≤ 3 years per TS 33.310 §6.1.3c.3; required)")
	crlValid   = flag.Duration("pki-crl-validity", 0, "CRL nextUpdate − thisUpdate (required)")

	enrolSecretsFile = flag.String("pki-enrol-secrets-file", "", `JSON {"<identity>": "<secret>"} of enrolment secrets (TS 33.180 §6.1.1 pre-shared key authentication; required)`)
	adminSecretsFile = flag.String("pki-admin-secrets-file", "", `JSON {"<administrator>": "<secret>"} authorising /revoke and /issued (required)`)
)

func main() {
	frmcsapp.App{
		Name:            "pki",
		Description:     "Trackside Public Key Infrastructure (UIC FRMCS FIS Fig 2; SRS §15; FIS §4.1.7, §4.2.7; TS 33.310 §6.1)",
		AppCategory:     "ext.pki",
		DefaultStaticID: "pki-trackside-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				tsapp.V4From(tsapp.Ipv4Address(*localAppIP)),
				frmcsapp.SplitCategories(*acceptCats)...,
			)
			sealer, err := chooseSealer()
			if err != nil {
				return err
			}
			enrol, err := loadSecrets(*enrolSecretsFile, "-pki-enrol-secrets-file")
			if err != nil {
				return err
			}
			admin, err := loadSecrets(*adminSecretsFile, "-pki-admin-secrets-file")
			if err != nil {
				return err
			}
			subject := pkix.Name{CommonName: *caCN}
			if *caOrg != "" {
				subject.Organization = []string{*caOrg}
			}
			if *caCountry != "" {
				subject.Country = []string{*caCountry}
			}
			if *createCA && (*caCN == "" || *caOrg == "" || *caValidity <= 0) {
				return errors.New("pki: -pki-create needs -pki-ca-cn, -pki-ca-org and -pki-ca-validity")
			}
			ca, err := mcpki.Open(ctx, mcpki.Config{
				StateDir: *stateDir, Sealer: sealer, Subject: subject, CAValidity: *caValidity,
				CRLDistributionPoint: *crlDP, OCSPResponder: *ocspURL,
				MaxLeafValidity: *maxLeaf, CRLValidity: *crlValid,
				Policy: mcpki.PolicyFunc(mcpki.CNMustEqualRequester), Now: time.Now,
			}, *createCA)
			if err != nil {
				return err
			}
			c := ca.Certificate()
			rt.Log.Printf("PKI CA ready: subject=%q serial=%s validTo=%s custody=%s issued=%d", c.Subject.String(), c.SerialNumber, c.NotAfter.Format(time.RFC3339), sealer.ID(), len(ca.Issued()))
			h := ca.Handler(enrol, admin)
			routes := map[string]http.Handler{}
			for _, p := range []string{"/ca.pem", "/enroll", "/crl.der", "/crl.pem", "/ocsp", "/ocsp/", "/revoke", "/issued"} {
				routes[p] = h
			}
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "pki",
				Extra:   func() map[string]any { return map[string]any{"ca": ca.Snapshot()} },
				Routes:  routes,
			}.Start(ctx, rt)
		},
	}.Main()
}

// chooseSealer selects exactly one custody boundary for the CA key.
func chooseSealer() (keycustody.Sealer, error) {
	n := 0
	for _, v := range []string{*kekFile, *awsKeyID, *helperCmd} {
		if v != "" {
			n++
		}
	}
	if n != 1 {
		return nil, errors.New("pki: exactly one of -pki-kek-file, -pki-aws-key-id or -pki-custody-helper must seal the CA key")
	}
	switch {
	case *kekFile != "":
		return keycustody.NewFileSealer(*kekFile)
	case *awsKeyID != "":
		return keycustody.NewAWSKMSSealer(*awsCmd, *awsKeyID, *awsRegion, *awsProf)
	default:
		return keycustody.NewHelperSealer(*helperCmd, *helperRef)
	}
}

// loadSecrets reads a JSON object of identity → secret. Empty
// identities or short secrets are refused.
func loadSecrets(path, flagName string) (mcpki.BearerSecrets, error) {
	if path == "" {
		return nil, fmt.Errorf("pki: %s is required", flagName)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("pki: %s: %w", flagName, err)
	}
	var m map[string]string
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("pki: %s is not a JSON object of identity → secret: %w", flagName, err)
	}
	if len(m) == 0 {
		return nil, fmt.Errorf("pki: %s holds no identities", flagName)
	}
	for id, s := range m {
		if strings.TrimSpace(id) == "" || len(s) < 16 {
			return nil, fmt.Errorf("pki: %s: identity %q needs a secret of at least 16 characters", flagName, id)
		}
	}
	return mcpki.BearerSecrets(m), nil
}
