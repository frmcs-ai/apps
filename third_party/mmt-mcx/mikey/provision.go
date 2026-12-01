// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mikey

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/makemytechnology/mmt-mcx/eccsi"
	"github.com/makemytechnology/mmt-mcx/kmsmsg"
)

// KMSParamsFromCertificate extracts the MIKEY-SAKKE parameters of a
// KMS from its KmsCertificate (TS 33.180 Table D.3.2.2-1): KmsUri,
// PubAuthKey (ECCSI KPAK), PubEncKey (SAKKE Z_T), UserKeyPeriod and
// UserKeyOffset. The certificate must declare UserIDFormat '2' (the
// F.2.1 UID scheme, D.3.2.3) and, when it states a parameter set, it
// must be 1 (RFC 6509 Appendix A). A revoked or expired certificate
// is refused.
func KMSParamsFromCertificate(cert *kmsmsg.KmsCertificate, now time.Time) (KMSParams, error) {
	if cert == nil {
		return KMSParams{}, errors.New("mikey: nil KMS certificate")
	}
	if cert.Revoked != nil && *cert.Revoked {
		return KMSParams{}, errors.New("mikey: KMS certificate is revoked")
	}
	if cert.ValidFrom != nil && now.Before(*cert.ValidFrom) {
		return KMSParams{}, fmt.Errorf("mikey: KMS certificate not valid before %s", cert.ValidFrom.Format(time.RFC3339))
	}
	if cert.ValidTo != nil && now.After(*cert.ValidTo) {
		return KMSParams{}, fmt.Errorf("mikey: KMS certificate expired at %s", cert.ValidTo.Format(time.RFC3339))
	}
	if cert.UserIdFormat != "2" {
		return KMSParams{}, fmt.Errorf("mikey: KMS certificate UserIDFormat %q, MC requires '2' (TS 33.180 D.3.2.3)", cert.UserIdFormat)
	}
	if cert.ParameterSet != 0 && cert.ParameterSet != 1 {
		return KMSParams{}, fmt.Errorf("mikey: KMS certificate parameter set %d, only Parameter Set 1 is defined (RFC 6509 Appendix A)", cert.ParameterSet)
	}
	if cert.UserKeyPeriod <= 0 || cert.UserKeyOffset < 0 {
		return KMSParams{}, errors.New("mikey: KMS certificate UserKeyPeriod/UserKeyOffset are invalid (TS 33.180 D.3.2.2)")
	}
	kpakRaw, err := hex.DecodeString(cert.PubAuthKey)
	if err != nil {
		return KMSParams{}, fmt.Errorf("mikey: KMS certificate PubAuthKey: %w", err)
	}
	kpak, err := eccsi.ParsePoint(kpakRaw)
	if err != nil {
		return KMSParams{}, fmt.Errorf("mikey: KMS certificate PubAuthKey: %w", err)
	}
	z, err := hex.DecodeString(cert.PubEncKey)
	if err != nil {
		return KMSParams{}, fmt.Errorf("mikey: KMS certificate PubEncKey: %w", err)
	}
	p := KMSParams{URI: cert.KmsUri, KPAK: kpak, Z: z, KeyPeriod: uint32(cert.UserKeyPeriod), KeyOffset: uint32(cert.UserKeyOffset)}
	if err := p.validate(); err != nil {
		return KMSParams{}, err
	}
	return p, nil
}

// Provision runs KMS Initialize and KeyProvision for the client's user
// (TS 33.180 D.2.3, D.2.4), unwraps the user's key set under trk
// (D.3.3) and checks that the keys are bound to the UID this KMS
// yields for the user at now (F.2.1.1) — a key set from another key
// period, or for another user, is refused rather than used.
func Provision(ctx context.Context, client *kmsmsg.Client, trk []byte, now time.Time) (KMSParams, *kmsmsg.UserKeys, error) {
	if client == nil {
		return KMSParams{}, nil, errors.New("mikey: nil KMS client")
	}
	cert, _, err := client.Init(ctx)
	if err != nil {
		return KMSParams{}, nil, err
	}
	params, err := KMSParamsFromCertificate(cert, now)
	if err != nil {
		return KMSParams{}, nil, err
	}
	if params.URI != client.KMSURI {
		return KMSParams{}, nil, fmt.Errorf("mikey: KMS certificate is for %q, client expected %q", params.URI, client.KMSURI)
	}
	sets, _, err := client.KeyProv(ctx)
	if err != nil {
		return KMSParams{}, nil, err
	}
	var keys *kmsmsg.UserKeys
	for i := range sets {
		if sets[i].UserUri != client.UserURI || sets[i].KmsUri != params.URI {
			continue
		}
		keys, err = kmsmsg.UnwrapKeySet(sets[i], trk)
		if err != nil {
			return KMSParams{}, nil, err
		}
		break
	}
	if keys == nil {
		return KMSParams{}, nil, fmt.Errorf("mikey: KMS KeyProvision returned no key set for %q under %q", client.UserURI, params.URI)
	}
	ntp := NTPSeconds(now)
	period, err := KeyPeriodNo(params.KeyPeriod, params.KeyOffset, ntp)
	if err != nil {
		return KMSParams{}, nil, err
	}
	if keys.KeyPeriodNo != period {
		return KMSParams{}, nil, fmt.Errorf("mikey: key set is for key period %d, the current period is %d", keys.KeyPeriodNo, period)
	}
	want, err := params.UIDAt(client.UserURI, ntp)
	if err != nil {
		return KMSParams{}, nil, err
	}
	if !bytes.Equal(keys.UID[:], want[:]) {
		return KMSParams{}, nil, errors.New("mikey: key set UserID is not the UID this KMS yields for the user in the current period (TS 33.180 F.2.1.1)")
	}
	return params, keys, nil
}
