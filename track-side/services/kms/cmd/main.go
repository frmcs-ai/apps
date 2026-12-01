// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// kms — Key Management System trackside FRMCS application.
// UIC FRMCS FIS Fig 2; FRS §11.18 "Key Management System data
// communication"; SRS §15 cybersecurity; FIS §4.1.7 "Handling of a
// PKI and KMS Sessions"; 3GPP TS 33.180 §5.3 KMS functional model +
// Annex D KMS provisioning messages.
//
// The service combines three roles:
//
//   - Trackside FRMCS application — TS_APP Local Binding, accepts
//     incoming sessions of CommunicationCategory "mcx-kms" (default;
//     configurable via -kms-accept-category).
//   - KMS provisioning server — the shared mmt-mcx/kmsrun mount (the
//     same code the public-safety control-room KMS runs): HTTPS at
//     /keymanagement/identity/v1 with the six request types
//     (D.2.3–D.2.8), ECCSI / SAKKE roots, TrK wrapping, persistent
//     custody with recipient-sealed TrK provisioning and rotation.
//   - SUBSET-137 Home KMC — binary key add/update/check/delete toward
//     authenticated KMAC entities over mutual TLS 1.3 (subset137.go,
//     railway only).
//
// This binary owns the TS_APP bootstrap, the railway defaults (KMS URI,
// key names, certificate issuer) and the SUBSET-137 side.
package main

import (
	"context"
	"flag"

	"github.com/makemytechnology/mmt-mcx/kmsrun"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

var (
	acceptCats = flag.String("kms-accept-category", "mcx-kms", "Comma-separated CommunicationCategory values accepted on the TS_APP side (FRS §11.18)")
	localAppIP = flag.String("kms-local-ip", "127.0.0.1", "Local application IPv4 address returned on TS_APP session accept")
	statusAddr = flag.String("status-addr", "", "HTTP address for /status and /healthz, e.g. :8080. Empty = disabled.")

	// cfg carries the -kms-* flags of the shared KMS runtime.
	cfg = kmsrun.Flags(kmsrun.Defaults{
		URI:              "kms.trackside.example.org",
		Issuer:           "MMT Studio Railway Apps Trackside KMS",
		SigningKeyName:   "ink.trackside",
		TransportKeyName: "tk.trackside",
	})
)

func main() {
	subsetState := &subset137ServerState{}
	frmcsapp.App{
		Name:            "kms",
		Description:     "Trackside Key Management System (UIC FRMCS FRS §11.18; 3GPP TS 33.180 Annex D)",
		AppCategory:     "ext.kms",
		DefaultStaticID: "kms-trackside-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				tsapp.V4From(tsapp.Ipv4Address(*localAppIP)),
				frmcsapp.SplitCategories(*acceptCats)...,
			)
			k, err := kmsrun.Start(ctx, cfg, rt.Log)
			if err != nil {
				return err
			}
			if err := startSubset137Server(ctx, rt.Log, subsetState); err != nil {
				return err
			}
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "kms",
				Extra: func() map[string]any {
					return map[string]any{
						"kms":       k.Snapshot(),
						"subset137": subsetState.snapshot(),
					}
				},
			}.Start(ctx, rt)
		},
	}.Main()
}
