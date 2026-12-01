// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcsigsec

import (
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/makemytechnology/mmt-mcx/mikey"
	"github.com/makemytechnology/mmt-mcx/xmldsig"
	"github.com/makemytechnology/mmt-mcx/xmlenc"
)

// DocumentType names a family of MC signalling XML document TS
// 33.180's application plane requires CSK/SPK protection for. See the
// package doc for how confident this list is: Protect/Unprotect place
// no cryptographic weight on it, it is carried only so a caller and a
// log line can say what kind of document was protected.
type DocumentType string

const (
	// DocumentAccessToken is an OAuth-style access-token document (TS
	// 24.484 configuration management) presented for MC service
	// authorisation.
	DocumentAccessToken DocumentType = "access-token"
	// DocumentLocation is a location information document (TS 24.379
	// clause 13; this estate's mclocation).
	DocumentLocation DocumentType = "location-info"
	// DocumentAlert is an MC emergency/warning alert document.
	DocumentAlert DocumentType = "alert"
	// DocumentGroup is an MC group configuration document (TS 24.481
	// clause 7.2; this estate's mcgms group document).
	DocumentGroup DocumentType = "group-document"
)

// ProtectedDocument bundles the XML Encryption and XML Signature
// elements one CSK/SPK-protected MC signalling document is wrapped in
// (see the package doc for the construction: encrypt, then sign the
// ciphertext).
type ProtectedDocument struct {
	Type      DocumentType
	Data      xmlenc.EncryptedData
	Signature xmldsig.Signature
}

// keyName renders a K-ID as the KeyInfo/KeyName carried on the wire:
// eight hex digits, from which Unprotect recovers both the K-ID and
// (via mikey.KeyID.Purpose) the purpose tag — there is no separate
// place on the wire for the purpose to disagree with the key it names.
func keyName(id mikey.KeyID) string { return hex.EncodeToString(id.Bytes()) }

func parseKeyName(name string) (mikey.KeyID, error) {
	raw, err := hex.DecodeString(name)
	if err != nil || len(raw) != mikey.KeyIDSize {
		return 0, fmt.Errorf("mcsigsec: KeyName %q is not an %d-octet K-ID in hex", name, mikey.KeyIDSize)
	}
	id, err := mikey.KeyIDFromBytes(raw)
	if err != nil {
		return 0, err
	}
	if err := validPurpose(id.Purpose()); err != nil {
		return 0, fmt.Errorf("mcsigsec: KeyName %s: %w", name, err)
	}
	return id, nil
}

// Protect confidentiality- and integrity-protects doc under key (TS
// 33.180 clause 9 signalling protection): AES-128-GCM content
// encryption (xmlenc.EncryptContent), then an HMAC-SHA256 signature
// over the resulting <EncryptedData> (xmldsig.SignHMAC) — encrypt,
// then MAC, so Unprotect authenticates before it ever decrypts
// untrusted ciphertext. key must not be expired or revoked.
func Protect(doc []byte, key Key, docType DocumentType, now time.Time) (*ProtectedDocument, error) {
	if err := validPurpose(key.Purpose); err != nil {
		return nil, err
	}
	if len(key.Value) == 0 {
		return nil, errors.New("mcsigsec: key has no value")
	}
	if key.Expired(now) {
		return nil, fmt.Errorf("mcsigsec: %s %08x is expired or revoked: refusing to protect a document with it", key.Purpose, uint32(key.ID))
	}
	name := keyName(key.ID)
	ed, err := xmlenc.EncryptContent(doc, key.Value, name)
	if err != nil {
		return nil, fmt.Errorf("mcsigsec: encrypting document: %w", err)
	}
	edBytes, err := xmldsig.CanonicalElement(ed)
	if err != nil {
		return nil, fmt.Errorf("mcsigsec: canonicalising EncryptedData: %w", err)
	}
	sig, err := xmldsig.SignHMAC(edBytes, xmldsig.ReferenceDefault, name, key.Value)
	if err != nil {
		return nil, fmt.Errorf("mcsigsec: signing document: %w", err)
	}
	return &ProtectedDocument{Type: docType, Data: ed, Signature: sig}, nil
}

// Unprotect verifies pd's signature and decrypts its content, using a
// key resolved from store by the KeyName the wire itself carries. It
// refuses: a document whose EncryptedData and Signature name
// different keys (rather than trusting either claim on its own); a
// document whose key is unknown, expired, or revoked (Store.ByID); a
// document whose signature fails to verify; and, only once all of
// that has passed, returns the decrypted plaintext — a failed
// signature check never reaches the decrypt step.
func Unprotect(pd *ProtectedDocument, store *Store, now time.Time) ([]byte, error) {
	if pd == nil {
		return nil, errors.New("mcsigsec: nil protected document")
	}
	if pd.Data.KeyInfo == nil || pd.Data.KeyInfo.KeyName == "" {
		return nil, errors.New("mcsigsec: protected document's EncryptedData carries no KeyInfo/KeyName")
	}
	if pd.Signature.KeyInfo == nil || pd.Signature.KeyInfo.KeyName != pd.Data.KeyInfo.KeyName {
		return nil, errors.New("mcsigsec: the document's EncryptedData and Signature name different keys")
	}
	id, err := parseKeyName(pd.Data.KeyInfo.KeyName)
	if err != nil {
		return nil, err
	}
	key, err := store.ByID(id, now)
	if err != nil {
		return nil, err
	}
	edBytes, err := xmldsig.CanonicalElement(pd.Data)
	if err != nil {
		return nil, fmt.Errorf("mcsigsec: canonicalising EncryptedData: %w", err)
	}
	if err := xmldsig.VerifyHMAC(pd.Signature, edBytes, key.Value); err != nil {
		return nil, fmt.Errorf("mcsigsec: signature verification failed: %w", err)
	}
	plain, err := pd.Data.DecryptContent(key.Value)
	if err != nil {
		return nil, fmt.Errorf("mcsigsec: decrypting document: %w", err)
	}
	return plain, nil
}
