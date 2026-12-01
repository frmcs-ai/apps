// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmssrv

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/kmsmsg"
)

// recorder is a test Handler that records incoming calls and returns
// a canned response.
type recorder struct {
	init     int
	keyProv  int
	kpUser   string
	kpTime   string
	certNum  int
	cert     string
	lookup   string
	redirect string
}

func (r *recorder) OnInit(ctx context.Context, req kmsmsg.KmsRequest) (kmsmsg.KmsResponse, error) {
	r.init++
	return initResponse(req), nil
}

func (r *recorder) OnKeyProv(ctx context.Context, req kmsmsg.KmsRequest, user, ts string) (kmsmsg.KmsResponse, error) {
	r.keyProv++
	r.kpUser, r.kpTime = user, ts
	return kmsmsg.NewKmsResponse(req.UserUri, req.KmsUri), nil
}

func (r *recorder) OnCertCache(ctx context.Context, req kmsmsg.KmsRequest, n int) (kmsmsg.KmsResponse, error) {
	r.certNum = n
	return kmsmsg.NewKmsResponse(req.UserUri, req.KmsUri), nil
}

func (r *recorder) OnCert(ctx context.Context, req kmsmsg.KmsRequest, kmsUri string) (kmsmsg.KmsResponse, error) {
	r.cert = kmsUri
	return kmsmsg.NewKmsResponse(req.UserUri, req.KmsUri), nil
}

func (r *recorder) OnLookup(ctx context.Context, req kmsmsg.KmsRequest, userUri string) (kmsmsg.KmsResponse, error) {
	r.lookup = userUri
	return kmsmsg.NewKmsResponse(req.UserUri, req.KmsUri), nil
}

func (r *recorder) OnRedirect(ctx context.Context, req kmsmsg.KmsRequest, userUri string) (kmsmsg.KmsResponse, error) {
	r.redirect = userUri
	return kmsmsg.NewKmsResponse(req.UserUri, req.KmsUri), nil
}

func initResponse(req kmsmsg.KmsRequest) kmsmsg.KmsResponse {
	resp := kmsmsg.NewKmsResponse(req.UserUri, req.KmsUri)
	resp.KmsId = "test-kms"
	resp.ClientReqUrl = req.ClientReqUrl
	resp.Message = &kmsmsg.KMSMessage{
		Init: &kmsmsg.KmsInit{
			Version: kmsmsg.VersionKmsInit,
			Certificate: &kmsmsg.KmsCertificate{
				Version:       kmsmsg.VersionKmsCert11,
				Role:          kmsmsg.RoleRoot,
				KmsUri:        req.KmsUri,
				UserIdFormat:  "2",
				UserKeyPeriod: 2592000,
				UserKeyOffset: 0,
				PubEncKey:     "029A2F",
				PubAuthKey:    "029A2F",
				ParameterSet:  1,
			},
		},
	}
	return resp
}

func TestKMSServer_InitFlow(t *testing.T) {
	h := &recorder{}
	srv := httptest.NewServer(NewHandler(h))
	defer srv.Close()

	body := marshalRequest(t, kmsmsg.KmsRequest{
		Version:      kmsmsg.VersionKmsRequest,
		UserUri:      "example.user@example.org",
		KmsUri:       "kms.example.org",
		Time:         time.Now().UTC(),
		ClientReqUrl: srv.URL + BasePath + "/init",
	})

	resp, err := http.Post(srv.URL+BasePath+"/init", "application/xml", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: %d", resp.StatusCode)
	}
	if h.init != 1 {
		t.Fatalf("OnInit called %d times, want 1", h.init)
	}

	var got kmsmsg.KmsResponse
	if err := xml.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.KmsId != "test-kms" || got.Message == nil || got.Message.Init == nil {
		t.Fatalf("response: %+v", got)
	}
	if got.Message.Init.Certificate.KmsUri != "kms.example.org" {
		t.Fatalf("cert kmsUri: %q", got.Message.Init.Certificate.KmsUri)
	}
}

func TestKMSServer_Routing(t *testing.T) {
	h := &recorder{}
	srv := httptest.NewServer(NewHandler(h))
	defer srv.Close()

	cases := []struct {
		path string
		hit  func() bool
	}{
		{BasePath + "/keyprov", func() bool { return h.keyProv == 1 && h.kpUser == "" }},
		{BasePath + "/keyprov/sip%3Auser%40example.org", func() bool {
			return h.keyProv == 2 && h.kpUser == "sip:user@example.org" && h.kpTime == ""
		}},
		{BasePath + "/keyprov/sip%3Auser%40example.org/D6B4323200000000", func() bool {
			return h.keyProv == 3 && h.kpUser == "sip:user@example.org" && h.kpTime == "D6B4323200000000"
		}},
		{BasePath + "/certcache/12345", func() bool { return h.certNum == 12345 }},
		{BasePath + "/cert/kms.example.org", func() bool { return h.cert == "kms.example.org" }},
		{BasePath + "/lookup/user%40example.org", func() bool { return h.lookup == "user@example.org" }},
		{BasePath + "/redirect/user%40example.org", func() bool { return h.redirect == "user@example.org" }},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			body := marshalRequest(t, kmsmsg.NewKmsRequest("user@ex.org", "kms.ex.org", srv.URL+tc.path))
			resp, err := http.Post(srv.URL+tc.path, "application/xml", bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status: %d", resp.StatusCode)
			}
			if !tc.hit() {
				t.Fatalf("handler state not updated as expected")
			}
		})
	}
}

func TestKMSServer_RejectsNonPost(t *testing.T) {
	srv := httptest.NewServer(NewHandler(&recorder{}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + BasePath + "/init")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status: %d", resp.StatusCode)
	}
}

func TestKMSServer_BadBody(t *testing.T) {
	srv := httptest.NewServer(NewHandler(&recorder{}))
	defer srv.Close()

	resp, err := http.Post(srv.URL+BasePath+"/init", "application/xml", strings.NewReader("<Bogus/>"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status: %d", resp.StatusCode)
	}
}

func marshalRequest(t *testing.T, req kmsmsg.KmsRequest) []byte {
	t.Helper()
	b, err := xml.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>%s`, b))
}
