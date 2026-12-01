// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mikey

import (
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/kmsmsg"
)

func TestKMSParamsFromCertificate(t *testing.T) {
	d := newTestDomain(t)
	good := func() *kmsmsg.KmsCertificate {
		return &kmsmsg.KmsCertificate{
			KmsUri: d.kms.URI, UserIdFormat: "2", UserKeyPeriod: 2592000, UserKeyOffset: 0, ParameterSet: 1,
			PubAuthKey: hex.EncodeToString(d.kms.KPAK.Bytes()), PubEncKey: hex.EncodeToString(d.kms.Z),
		}
	}
	p, err := KMSParamsFromCertificate(good(), d.now)
	if err != nil {
		t.Fatal(err)
	}
	if p.URI != d.kms.URI || p.KeyPeriod != 2592000 || len(p.Z) != sakkePointSize || p.KPAK.X.Cmp(d.kms.KPAK.X) != 0 {
		t.Fatalf("params = %+v", p)
	}
	past := d.now.Add(-time.Hour)
	cases := []struct {
		name string
		mut  func(c *kmsmsg.KmsCertificate)
		want string
	}{
		{"UserIDFormat 1", func(c *kmsmsg.KmsCertificate) { c.UserIdFormat = "1" }, "UserIDFormat"},
		{"parameter set 2", func(c *kmsmsg.KmsCertificate) { c.ParameterSet = 2 }, "Parameter Set 1"},
		{"revoked", func(c *kmsmsg.KmsCertificate) { c.Revoked = kmsmsg.BoolPtr(true) }, "revoked"},
		{"expired", func(c *kmsmsg.KmsCertificate) { c.ValidTo = &past }, "expired"},
		{"bad KPAK", func(c *kmsmsg.KmsCertificate) { c.PubAuthKey = "04ff" }, "PubAuthKey"},
		{"bad Z", func(c *kmsmsg.KmsCertificate) { c.PubEncKey = "0401" }, "Z is"},
		{"zero period", func(c *kmsmsg.KmsCertificate) { c.UserKeyPeriod = 0 }, "UserKeyPeriod"},
	}
	for _, c := range cases {
		cert := good()
		c.mut(cert)
		if _, err := KMSParamsFromCertificate(cert, d.now); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want containing %q", c.name, err, c.want)
		}
	}
}
