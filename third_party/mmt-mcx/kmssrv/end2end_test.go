// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmssrv

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/kmsmsg"
	"github.com/makemytechnology/mmt-mcx/xmlenc"
)

// TestE2E_SignedProvisioning exercises the full KMS crypto stack:
//
//  1. Client sends a signed KmsRequest (HMAC-SHA256 with InK).
//  2. Server verifies the signature.
//  3. Server responds with a KmsKeyProv containing wrapped user key
//     material (AES-KW with TrK).
//  4. Server signs the response.
//  5. Client verifies the signature and unwraps the keys.
func TestE2E_SignedProvisioning(t *testing.T) {
	const (
		inkName = "ink.42.user@example.org"
		trkName = "tk.42.user@example.org"
	)
	ink := []byte("integrity-key-0123456789ABCDEF01")
	trk := make([]byte, 32)
	for i := range trk {
		trk[i] = byte(0x20 + i)
	}

	// Server: KeyProv handler that returns a KmsKeyProv with a
	// single user keyset, with all three key slots wrapped under the
	// TrK.
	wrap := func(label string) *kmsmsg.EncKeyContent {
		plain := make([]byte, 32)
		copy(plain, []byte(label))
		ek, err := xmlenc.WrapEncryptedKey(plain, trk, trkName, "uk."+label)
		if err != nil {
			t.Fatal(err)
		}
		return &kmsmsg.EncKeyContent{XsiType: "EncKeyContentType", EncryptedKey: &ek}
	}

	handler := funcHandler{
		onKeyProv: func(ctx context.Context, req kmsmsg.KmsRequest, user, ts string) (kmsmsg.KmsResponse, error) {
			target := user
			if target == "" {
				target = req.UserUri
			}
			resp := kmsmsg.NewKmsResponse(req.UserUri, "kms.test.example.org")
			resp.ClientReqUrl = req.ClientReqUrl
			resp.Message = &kmsmsg.KMSMessage{
				KeyProv: &kmsmsg.KmsKeyProv{
					Version: kmsmsg.VersionKmsKeyProv,
					KeySets: []kmsmsg.KmsKeySet{{
						Version:     kmsmsg.VersionKmsKeySet,
						KmsUri:      "kms.test.example.org",
						UserUri:     target,
						UserID:      "abc123",
						KeyPeriodNo: 1514,
						UserDecryptKey:    wrap("decrypt"),
						UserSigningKeySSK: wrap("signing"),
						UserPubTokenPVT:   wrap("pvt"),
					}},
				},
			}
			return resp, nil
		},
	}

	// Wrap the server Handler with a SignResponses option so the
	// server signs every outgoing response.
	opts := Options{
		Handler: handler,
		SignResponses: func(resp kmsmsg.KmsResponse, _ kmsmsg.KmsRequest) (*kmsmsg.SignedKmsResponse, error) {
			sr, err := kmsmsg.SignResponse(resp, inkName, ink)
			return &sr, err
		},
	}
	srv := httptest.NewServer(New(opts))
	defer srv.Close()

	// Client: build + sign a KmsRequest.
	req := kmsmsg.NewKmsRequest("example.user@example.org", "kms.test.example.org", srv.URL+BasePath+"/keyprov")
	req.Time = time.Now().UTC()
	signedReq, err := kmsmsg.SignRequest(req, inkName, ink)
	if err != nil {
		t.Fatal(err)
	}
	body, err := xml.Marshal(signedReq)
	if err != nil {
		t.Fatal(err)
	}
	body = append([]byte(xml.Header), body...)

	// POST.
	resp, err := http.Post(srv.URL+BasePath+"/keyprov", "application/xml", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: %d", resp.StatusCode)
	}

	// Decode as SignedKmsResponse and verify.
	var signedResp kmsmsg.SignedKmsResponse
	if err := xml.NewDecoder(resp.Body).Decode(&signedResp); err != nil {
		t.Fatal(err)
	}
	if err := kmsmsg.VerifyResponse(signedResp, ink); err != nil {
		t.Fatalf("verify response: %v", err)
	}

	// Extract keyset and unwrap each key slot.
	msg := signedResp.Response.Message
	if msg == nil || msg.KeyProv == nil || len(msg.KeyProv.KeySets) != 1 {
		t.Fatalf("unexpected KmsMessage: %+v", msg)
	}
	set := msg.KeyProv.KeySets[0]
	for _, f := range []struct {
		name string
		k    *kmsmsg.EncKeyContent
		want string
	}{
		{"UserDecryptKey", set.UserDecryptKey, "decrypt"},
		{"UserSigningKeySSK", set.UserSigningKeySSK, "signing"},
		{"UserPubTokenPVT", set.UserPubTokenPVT, "pvt"},
	} {
		if f.k == nil || f.k.EncryptedKey == nil {
			t.Fatalf("%s missing on keyset", f.name)
		}
		plain, err := f.k.EncryptedKey.Unwrap(trk)
		if err != nil {
			t.Fatalf("%s unwrap: %v", f.name, err)
		}
		if !bytes.HasPrefix(plain, []byte(f.want)) {
			t.Fatalf("%s plaintext mismatch: got %q", f.name, plain)
		}
	}
}

// funcHandler lets a test implement just the methods it cares about.
// The other methods return an empty response.
type funcHandler struct {
	onInit      func(ctx context.Context, req kmsmsg.KmsRequest) (kmsmsg.KmsResponse, error)
	onKeyProv   func(ctx context.Context, req kmsmsg.KmsRequest, user, ts string) (kmsmsg.KmsResponse, error)
	onCertCache func(ctx context.Context, req kmsmsg.KmsRequest, n int) (kmsmsg.KmsResponse, error)
	onCert      func(ctx context.Context, req kmsmsg.KmsRequest, target string) (kmsmsg.KmsResponse, error)
	onLookup    func(ctx context.Context, req kmsmsg.KmsRequest, userURI string) (kmsmsg.KmsResponse, error)
	onRedirect  func(ctx context.Context, req kmsmsg.KmsRequest, userURI string) (kmsmsg.KmsResponse, error)
}

func (h funcHandler) OnInit(ctx context.Context, req kmsmsg.KmsRequest) (kmsmsg.KmsResponse, error) {
	if h.onInit != nil {
		return h.onInit(ctx, req)
	}
	return kmsmsg.NewKmsResponse(req.UserUri, "kms"), fmt.Errorf("OnInit not configured")
}
func (h funcHandler) OnKeyProv(ctx context.Context, req kmsmsg.KmsRequest, u, t string) (kmsmsg.KmsResponse, error) {
	if h.onKeyProv != nil {
		return h.onKeyProv(ctx, req, u, t)
	}
	return kmsmsg.NewKmsResponse(req.UserUri, "kms"), nil
}
func (h funcHandler) OnCertCache(ctx context.Context, req kmsmsg.KmsRequest, n int) (kmsmsg.KmsResponse, error) {
	return kmsmsg.NewKmsResponse(req.UserUri, "kms"), nil
}
func (h funcHandler) OnCert(ctx context.Context, req kmsmsg.KmsRequest, t string) (kmsmsg.KmsResponse, error) {
	return kmsmsg.NewKmsResponse(req.UserUri, "kms"), nil
}
func (h funcHandler) OnLookup(ctx context.Context, req kmsmsg.KmsRequest, u string) (kmsmsg.KmsResponse, error) {
	return kmsmsg.NewKmsResponse(req.UserUri, "kms"), nil
}
func (h funcHandler) OnRedirect(ctx context.Context, req kmsmsg.KmsRequest, u string) (kmsmsg.KmsResponse, error) {
	return kmsmsg.NewKmsResponse(req.UserUri, "kms"), nil
}
