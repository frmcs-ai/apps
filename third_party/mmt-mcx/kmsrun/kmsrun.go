// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package kmsrun is the KMS service both planes run — the TS 33.180 §5.3
// key management server with its Annex D provisioning messages
// (D.2.3–D.2.8), ECCSI (RFC 6507) and SAKKE (RFC 6508) roots, the
// Transport Key that wraps user key material (D.3.3), persistent
// custody of the roots and a versioned TrK ring sealed by AWS KMS or an
// HSM helper (keycustody) with recipient-sealed TrK provisioning, and
// the HTTPS server (kmssrv). The plane's cmd owns its flags (the -kms-*
// names are the same on both planes), its defaults (KMS URI, key names,
// certificate issuer) and its bootstrap; the railway plane adds the
// SUBSET-137 Home KMC beside it.
package kmsrun

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/eccsi"
	"github.com/makemytechnology/mmt-mcx/keycustody"
	"github.com/makemytechnology/mmt-mcx/kmsmsg"
	"github.com/makemytechnology/mmt-mcx/kmssrv"
	"github.com/makemytechnology/mmt-mcx/mikey"
	"github.com/makemytechnology/mmt-mcx/sakke"
	"github.com/makemytechnology/mmt-mcx/xmlenc"
)

// Config is everything the service reads. Flags fills it from the
// command line; the plane supplies Defaults.
type Config struct {
	Listen, ServerCert, ServerKey  string
	URI                            string
	Issuer                         string // Issuer of the root KMS certificate
	SigningKey, SigningKeyName     string
	TransportKey, TransportKeyName string
	// TransportKeyFile is the file form of the TrK. It exists because the
	// alternative is a 32-byte secret on the command line, where `ps` shows
	// it to every user on the box; the MCPTT mount already takes the key
	// this way, and the KMS was the outlier.
	TransportKeyFile string
	SAKKEKeyFile     string
	RequireSAKKE     bool
	Custody          struct {
		File, Provider                                          string
		Create, Require                                         bool
		KEKFile                                                 string
		AWSCommand, AWSKeyID, AWSRegion, AWSProfile             string
		HSMHelper, HSMKeyRef                                    string
		TrKLifetime, TrKOverlap, TrKRotateBefore                time.Duration
		TrKProvisionDir                                         string
		TrKRecipientHelper, TrKRecipientRef, TrKRecipientAWSKey string
	}
}

// Defaults are the per-plane values of the flags that have one.
type Defaults struct {
	URI              string // KMS URI this server issues (TS 33.180 D.3.1)
	Issuer           string // root certificate Issuer
	SigningKeyName   string // <ds:KeyName> of signed responses
	TransportKeyName string // KeyName of the TrK
}

var cfg *Config

// Flags registers the -kms-* flags on the default FlagSet and returns
// the Config they fill after flag.Parse.
func Flags(d Defaults) *Config {
	c := &Config{Issuer: d.Issuer}
	flag.StringVar(&c.Listen, "kms-listen", "", "HTTPS listen address for the KMS provisioning server (e.g. :8443). Empty = disabled.")
	flag.StringVar(&c.ServerCert, "kms-server-cert", "", "Server certificate PEM for -kms-listen")
	flag.StringVar(&c.ServerKey, "kms-server-key", "", "Server private key PEM for -kms-listen")
	flag.StringVar(&c.URI, "kms-uri", d.URI, "KMS URI this server issues (TS 33.180 D.3.1)")
	flag.StringVar(&c.SigningKey, "kms-signing-key", "", "Shared Integrity Key for signing responses (ASCII). Empty = responses are not signed.")
	flag.StringVar(&c.SigningKeyName, "kms-signing-keyname", d.SigningKeyName, "KeyName emitted in <ds:KeyInfo><KeyName> when -kms-signing-key is set (TS 33.180 D.2.2)")
	flag.StringVar(&c.TransportKey, "kms-transport-key", "", "Shared Transport Key (TrK) — 32 bytes ASCII — used to AES-KW-wrap user key material (TS 33.180 D.3.3). Empty = user keys are emitted unwrapped (scaffold only).")
	flag.StringVar(&c.TransportKeyFile, "kms-transport-key-file", os.Getenv("FRMCS_KMS_TRK_FILE"), "Path to a 0600 file holding the 32-byte Shared Transport Key (default FRMCS_KMS_TRK_FILE). Preferred over -kms-transport-key, which puts the key in the process command line.")
	flag.StringVar(&c.TransportKeyName, "kms-transport-keyname", d.TransportKeyName, "KeyName for the TrK (CarriedKeyName parent in EncryptedKey payloads)")
	flag.StringVar(&c.SAKKEKeyFile, "kms-sakke-key-file", os.Getenv("FRMCS_SAKKE_KEY_FILE"), "Path to the 0600 native RFC 6508 Parameter Set 1 master-secret file (default FRMCS_SAKKE_KEY_FILE). Empty = SAKKE unavailable; no RSK is issued.")
	flag.BoolVar(&c.RequireSAKKE, "kms-require-sakke", false, "Fail startup unless -kms-sakke-key-file loads and the native RFC 6508 Appendix A self-test passes")
	flag.StringVar(&c.Custody.File, "kms-custody-file", os.Getenv("FRMCS_KMS_CUSTODY_FILE"), "Encrypted persistent ECCSI/SAKKE/TrK custody envelope")
	flag.StringVar(&c.Custody.Provider, "kms-custody-provider", "aws-kms", "Custody sealer: aws-kms, helper, or file")
	flag.BoolVar(&c.Custody.Create, "kms-custody-create", false, "Create custody material if the envelope does not exist")
	flag.BoolVar(&c.Custody.Require, "kms-require-custody", false, "Fail unless persistent custody and recipient-sealed TrK provisioning are configured")
	flag.StringVar(&c.Custody.KEKFile, "kms-custody-kek-file", "", "0600 raw 32-byte KEK for file provider (non-production fallback)")
	flag.StringVar(&c.Custody.AWSCommand, "kms-aws-command", "aws", "AWS CLI executable for the aws-kms provider")
	flag.StringVar(&c.Custody.AWSKeyID, "kms-aws-kms-key-id", os.Getenv("FRMCS_KMS_AWS_KEY_ID"), "AWS KMS customer-managed key ID/ARN")
	flag.StringVar(&c.Custody.AWSRegion, "kms-aws-region", os.Getenv("AWS_REGION"), "AWS KMS region")
	flag.StringVar(&c.Custody.AWSProfile, "kms-aws-profile", "", "Optional AWS CLI profile; instance roles are preferred on EC2")
	flag.StringVar(&c.Custody.HSMHelper, "kms-hsm-helper", os.Getenv("FRMCS_KMS_HSM_HELPER"), "PKCS#11/CNG/TPM helper implementing the keycustody JSON protocol")
	flag.StringVar(&c.Custody.HSMKeyRef, "kms-hsm-key-ref", os.Getenv("FRMCS_KMS_HSM_KEY_REF"), "Opaque HSM key label/URI")
	flag.DurationVar(&c.Custody.TrKLifetime, "kms-trk-lifetime", 30*24*time.Hour, "Active TrK lifetime")
	flag.DurationVar(&c.Custody.TrKOverlap, "kms-trk-retention-overlap", 48*time.Hour, "Retain a retired TrK for in-flight decrypt/unwrapping")
	flag.DurationVar(&c.Custody.TrKRotateBefore, "kms-trk-rotate-before", 7*24*time.Hour, "Rotate the active TrK this long before expiry")
	flag.StringVar(&c.Custody.TrKProvisionDir, "kms-trk-provision-dir", "", "Directory for recipient-sealed TrK provisioning envelopes")
	flag.StringVar(&c.Custody.TrKRecipientHelper, "kms-trk-recipient-helper", os.Getenv("FRMCS_TRK_RECIPIENT_HELPER"), "Recipient HSM helper used to seal TrK provisioning artifacts")
	flag.StringVar(&c.Custody.TrKRecipientRef, "kms-trk-recipient-key-ref", os.Getenv("FRMCS_TRK_RECIPIENT_KEY_REF"), "Recipient HSM public/wrapping key reference")
	flag.StringVar(&c.Custody.TrKRecipientAWSKey, "kms-trk-recipient-aws-key-id", os.Getenv("FRMCS_TRK_RECIPIENT_AWS_KEY_ID"), "Optional recipient AWS KMS key for TrK provisioning")
	cfg = c
	return c
}

// KMS is the running service.
type KMS struct {
	st      *store
	custody *custodyRuntime
}

// Start initialises the store (from custody or the command-line TrK /
// SAKKE key), starts TrK rotation when custody is active and the HTTPS
// provisioning server when -kms-listen is set.
func Start(ctx context.Context, c *Config, logger *log.Logger) (*KMS, error) {
	if c == nil || logger == nil {
		return nil, fmt.Errorf("kmsrun: a Config and a logger are required")
	}
	cfg = c
	if cfg.Issuer == "" {
		return nil, fmt.Errorf("kmsrun: Config.Issuer (the root certificate issuer) is required")
	}
	st, custody, err := initialiseKMSStore(ctx, logger)
	if err != nil {
		return nil, err
	}
	if custody != nil {
		custody.startRotation(ctx, logger, st)
	}
	if err := startKMSServer(ctx, logger, st); err != nil {
		return nil, err
	}
	return &KMS{st: st, custody: custody}, nil
}

// Snapshot is the /status view of the store.
func (k *KMS) Snapshot() map[string]any { return k.st.snapshot() }

// ProvisionUser issues (or returns the cached) key set of a user — the
// KeyProv procedure, exposed for tests and tooling.
func (k *KMS) ProvisionUser(userURI string) (kmsmsg.KmsKeySet, error) {
	return k.st.provisionUser(userURI)
}

type custodyRuntime struct {
	store     *keycustody.Store
	recipient keycustody.Sealer
}

func configuredCustodySealer() (keycustody.Sealer, error) {
	switch cfg.Custody.Provider {
	case "aws-kms":
		return keycustody.NewAWSKMSSealer(cfg.Custody.AWSCommand, cfg.Custody.AWSKeyID, cfg.Custody.AWSRegion, cfg.Custody.AWSProfile)
	case "helper":
		return keycustody.NewHelperSealer(cfg.Custody.HSMHelper, cfg.Custody.HSMKeyRef)
	case "file":
		if cfg.Custody.Require {
			return nil, fmt.Errorf("-kms-require-custody does not permit the local file KEK provider")
		}
		return keycustody.NewFileSealer(cfg.Custody.KEKFile)
	default:
		return nil, fmt.Errorf("unknown -kms-custody-provider %q", cfg.Custody.Provider)
	}
}

func configuredRecipientSealer() (keycustody.Sealer, error) {
	if cfg.Custody.TrKRecipientHelper != "" || cfg.Custody.TrKRecipientRef != "" {
		return keycustody.NewHelperSealer(cfg.Custody.TrKRecipientHelper, cfg.Custody.TrKRecipientRef)
	}
	if cfg.Custody.TrKRecipientAWSKey != "" {
		return keycustody.NewAWSKMSSealer(cfg.Custody.AWSCommand, cfg.Custody.TrKRecipientAWSKey, cfg.Custody.AWSRegion, cfg.Custody.AWSProfile)
	}
	return nil, nil
}

func validateCustodyConfiguration() error {
	if cfg.Custody.TrKLifetime <= 0 {
		return fmt.Errorf("-kms-trk-lifetime must be positive")
	}
	if cfg.Custody.TrKOverlap < 0 || cfg.Custody.TrKOverlap >= cfg.Custody.TrKLifetime {
		return fmt.Errorf("-kms-trk-retention-overlap must be non-negative and less than the TrK lifetime")
	}
	if cfg.Custody.TrKRotateBefore <= 0 || cfg.Custody.TrKRotateBefore >= cfg.Custody.TrKLifetime {
		return fmt.Errorf("-kms-trk-rotate-before must be positive and less than the TrK lifetime")
	}
	return nil
}

func initialiseKMSStore(ctx context.Context, logger *log.Logger) (*store, *custodyRuntime, error) {
	if cfg.Custody.File == "" {
		if cfg.Custody.Require {
			return nil, nil, fmt.Errorf("-kms-require-custody requires -kms-custody-file")
		}
		trk, err := transportKey()
		if err != nil {
			return nil, nil, err
		}
		var sp sakke.Provider
		if cfg.SAKKEKeyFile != "" {
			p, err := sakke.LoadNativeProvider(cfg.SAKKEKeyFile)
			if err != nil {
				return nil, nil, err
			}
			sp = p
		}
		if cfg.RequireSAKKE && sp == nil {
			return nil, nil, fmt.Errorf("-kms-require-sakke requires -kms-sakke-key-file or persistent custody")
		}
		st, err := newStore(ctx, cfg.URI, trk, cfg.TransportKeyName, sp)
		return st, nil, err
	}
	if cfg.TransportKey != "" || cfg.SAKKEKeyFile != "" {
		return nil, nil, fmt.Errorf("persistent custody cannot be combined with command-line TrK or standalone SAKKE key files")
	}
	if err := validateCustodyConfiguration(); err != nil {
		return nil, nil, err
	}
	sealer, err := configuredCustodySealer()
	if err != nil {
		return nil, nil, err
	}
	custodyStore, material, err := keycustody.OpenOrCreate(ctx, cfg.Custody.File, sealer, cfg.Custody.Create, time.Now().UTC(), cfg.Custody.TrKLifetime)
	if err != nil {
		return nil, nil, err
	}
	defer clearCustodyMaterial(material)
	root, err := eccsi.NewKMSKeyFromSecret(material.ECCSIKSAK)
	if err != nil {
		return nil, nil, err
	}
	sp, err := sakke.NewNativeProvider(material.SAKKEMaster)
	if err != nil {
		return nil, nil, err
	}
	active, err := material.ActiveTransportKey(time.Now().UTC())
	if err != nil {
		return nil, nil, err
	}
	defer wipeSecret(active.Key)
	recipient, err := configuredRecipientSealer()
	if err != nil {
		return nil, nil, err
	}
	if cfg.Custody.Require && (recipient == nil || cfg.Custody.TrKProvisionDir == "") {
		return nil, nil, fmt.Errorf("-kms-require-custody requires a recipient sealer and -kms-trk-provision-dir")
	}
	runtime := &custodyRuntime{store: custodyStore, recipient: recipient}
	if err := runtime.provision(ctx, active); err != nil {
		return nil, nil, err
	}
	trk := append([]byte(nil), active.Key...)
	st, err := newStoreWithRoot(ctx, cfg.URI, trk, active.Name, sp, root)
	if err != nil {
		wipeSecret(trk)
		return nil, nil, err
	}
	st.custody = sealer.ID()
	logger.Printf("KMS custody ready: provider=%s envelope=%s activeTrK=%s", sealer.ID(), cfg.Custody.File, active.Name)
	return st, runtime, nil
}

func (c *custodyRuntime) provision(ctx context.Context, key keycustody.TransportKey) error {
	if c == nil || c.recipient == nil {
		return nil
	}
	if cfg.Custody.TrKProvisionDir == "" {
		return fmt.Errorf("recipient sealer configured without -kms-trk-provision-dir")
	}
	path := filepath.Join(cfg.Custody.TrKProvisionDir, key.Name+".json")
	if _, err := os.Stat(path); err == nil {
		envelope, err := keycustody.ReadProvisioningEnvelope(path)
		if err != nil {
			return fmt.Errorf("read existing TrK provisioning envelope: %w", err)
		}
		opened, err := keycustody.OpenTransportKey(ctx, envelope, c.recipient)
		if err != nil {
			return fmt.Errorf("authenticate existing TrK provisioning envelope: %w", err)
		}
		defer wipeSecret(opened.Key)
		if opened.Name != key.Name || !opened.NotBefore.Equal(key.NotBefore) ||
			!opened.NotAfter.Equal(key.NotAfter) || !bytes.Equal(opened.Key, key.Key) {
			return fmt.Errorf("existing TrK provisioning envelope does not match active custody key")
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	envelope, err := keycustody.SealTransportKey(ctx, key, c.recipient, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("seal TrK provisioning envelope: %w", err)
	}
	if err := keycustody.WriteProvisioningEnvelope(path, envelope); err != nil {
		return fmt.Errorf("write TrK provisioning envelope: %w", err)
	}
	return nil
}

func (c *custodyRuntime) startRotation(ctx context.Context, logger *log.Logger, st *store) {
	interval := time.Hour
	if candidate := cfg.Custody.TrKRotateBefore / 4; candidate > 0 && candidate < interval {
		interval = candidate
	}
	if interval < time.Minute {
		interval = time.Minute
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				material, err := c.store.Load(ctx)
				if err != nil {
					logger.Printf("KMS custody reload failed: %v", err)
					continue
				}
				active, err := material.ActiveTransportKey(now.UTC())
				clearCustodyMaterial(material)
				if err != nil {
					logger.Printf("KMS custody has no unique active TrK: %v", err)
					continue
				}
				if st.transportKeyName() != active.Name {
					if err := c.provision(ctx, active); err != nil {
						logger.Printf("KMS TrK provisioning failed closed: %v", err)
						wipeSecret(active.Key)
						st.disableTransportKey()
						continue
					}
					st.setTransportKey(active)
					logger.Printf("KMS activated provisioned TrK %s", active.Name)
				}
				if active.NotAfter.Sub(now) > cfg.Custody.TrKRotateBefore {
					wipeSecret(active.Key)
					continue
				}
				wipeSecret(active.Key)
				next, rotated, err := c.store.RotateTransportKey(ctx, now.UTC(), cfg.Custody.TrKLifetime, cfg.Custody.TrKOverlap)
				if err != nil {
					logger.Printf("KMS TrK rotation failed: %v", err)
					continue
				}
				clearCustodyMaterial(rotated)
				if err := c.provision(ctx, next); err != nil {
					logger.Printf("KMS rotated TrK but provisioning failed closed: %v", err)
					wipeSecret(next.Key)
					st.disableTransportKey()
					continue
				}
				st.setTransportKey(next)
				logger.Printf("KMS rotated and activated TrK %s", next.Name)
				wipeSecret(next.Key)
			}
		}
	}()
}

func wipeSecret(value []byte) {
	for i := range value {
		value[i] = 0
	}
}

func clearCustodyMaterial(material *keycustody.Material) {
	if material == nil {
		return
	}
	wipeSecret(material.ECCSIKSAK)
	wipeSecret(material.SAKKEMaster)
	for i := range material.TransportKeys {
		wipeSecret(material.TransportKeys[i].Key)
	}
}

// ─────────────────────────────────────────────────────────────
// In-memory KMS state
// ─────────────────────────────────────────────────────────────

type store struct {
	mu       sync.RWMutex
	kmsURI   string
	rootCert *kmsmsg.KmsCertificate
	external []kmsmsg.KmsCertificate
	users    map[string]*kmsmsg.KmsKeySet

	// eccsiKey is the KMS root ECCSI key-pair (RFC 6507 §4.1) —
	// KSAK (private) + KPAK (public). KPAK is published in the root
	// certificate's PubAuthKey field.
	eccsiKey    *eccsi.KMSKey
	sakke       sakke.Provider
	sakkeHealth *sakke.Health

	// trk is the Transport Key used to wrap user key material per
	// TS 33.180 D.3.3 (UserDecryptKey / UserSigningKeySSK / PVT).
	// Empty disables wrapping (dev mode).
	trk     []byte
	trkName string
	custody string
}

func newStore(ctx context.Context, kmsURI string, trk []byte, trkName string, sp sakke.Provider) (*store, error) {
	ek, err := eccsi.GenerateKMSKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("kms: generate ECCSI KMS key: %w", err)
	}
	return newStoreWithRoot(ctx, kmsURI, trk, trkName, sp, ek)
}

func newStoreWithRoot(ctx context.Context, kmsURI string, trk []byte, trkName string, sp sakke.Provider, ek *eccsi.KMSKey) (*store, error) {
	if ek == nil {
		return nil, fmt.Errorf("kms: persistent ECCSI root is required")
	}
	validFrom := time.Now().UTC().Truncate(24 * time.Hour)
	validTo := validFrom.AddDate(1, 0, 0)

	var sakkeHealth *sakke.Health
	var pubEncKey string
	if sp != nil {
		h, err := sp.Health(ctx)
		if err != nil {
			return nil, fmt.Errorf("kms: native SAKKE self-test: %w", err)
		}
		pub, err := sp.PublicKey(ctx)
		if err != nil {
			return nil, fmt.Errorf("kms: SAKKE public key: %w", err)
		}
		pubEncKey = hex.EncodeToString(pub)
		sakkeHealth = &h
	}

	return &store{
		kmsURI:      kmsURI,
		trk:         trk,
		trkName:     trkName,
		eccsiKey:    ek,
		sakke:       sp,
		sakkeHealth: sakkeHealth,
		rootCert: &kmsmsg.KmsCertificate{
			Version:       kmsmsg.VersionKmsCert11,
			Role:          kmsmsg.RoleRoot,
			CertUri:       "cert1." + kmsURI,
			KmsUri:        kmsURI,
			Issuer:        issuerName(),
			ValidFrom:     kmsmsg.TimePtr(validFrom),
			ValidTo:       kmsmsg.TimePtr(validTo),
			Revoked:       kmsmsg.BoolPtr(false),
			UserIdFormat:  "2",
			UserKeyPeriod: 2592000,
			UserKeyOffset: 0,
			// SAKKE Z_T is emitted only after the configured native provider has
			// passed the native Parameter Set 1 / RFC 6508 Appendix A self-test.
			PubEncKey: pubEncKey,
			// ECCSI KPAK — real P-256 public key as SEC1 uncompressed.
			PubAuthKey:   hex.EncodeToString(ek.KPAK.Bytes()),
			ParameterSet: 1,
		},
		users: make(map[string]*kmsmsg.KmsKeySet),
	}, nil
}

func (s *store) transportKeyName() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.trkName
}
func (s *store) disableTransportKey() {
	s.mu.Lock()
	defer s.mu.Unlock()
	wipeSecret(s.trk)
	s.trk = nil
	s.trkName = ""
	s.users = make(map[string]*kmsmsg.KmsKeySet)
}

func (s *store) setTransportKey(key keycustody.TransportKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.trk {
		s.trk[i] = 0
	}
	s.trk = append([]byte(nil), key.Key...)
	s.trkName = key.Name
	// A new TrK requires freshly wrapped user credentials. Retired key names
	// remain in custody for the configured receiver overlap.
	s.users = make(map[string]*kmsmsg.KmsKeySet)
}
func (s *store) provisionUser(userURI string) (kmsmsg.KmsKeySet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.custody != "" && len(s.trk) != 32 {
		return kmsmsg.KmsKeySet{}, fmt.Errorf("kms: TrK is unavailable until recipient provisioning succeeds")
	}
	if set, ok := s.users[userURI]; ok {
		return *set, nil
	}
	// The user's keys are bound to the MIKEY-SAKKE UID of the current
	// key period (TS 33.180 F.2.1.1): SHA-256 over the user URI, this
	// KMS's URI (P2), UserKeyPeriod (P3), UserKeyOffset (P4) and the
	// period number P5 = floor((TIME − P4)/P3) with TIME in NTP
	// seconds. KeyPeriodNo carries P5 and UserID the base64 UID
	// (Table D.3.3.2-1) so a client can check what it was issued.
	now := time.Now().UTC()
	if s.rootCert.UserKeyPeriod <= 0 || s.rootCert.UserKeyOffset < 0 {
		return kmsmsg.KmsKeySet{}, fmt.Errorf("kms: certificate UserKeyPeriod/UserKeyOffset are invalid (TS 33.180 D.3.2.2)")
	}
	keyPeriodLen, keyOffset := uint32(s.rootCert.UserKeyPeriod), uint32(s.rootCert.UserKeyOffset)
	ntpNow := mikey.NTPSeconds(now)
	keyPeriod, err := mikey.KeyPeriodNo(keyPeriodLen, keyOffset, ntpNow)
	if err != nil {
		return kmsmsg.KmsKeySet{}, fmt.Errorf("kms: %w", err)
	}
	uid, err := mikey.UID(userURI, s.kmsURI, keyPeriodLen, keyOffset, ntpNow)
	if err != nil {
		return kmsmsg.KmsKeySet{}, fmt.Errorf("kms: %w", err)
	}
	// The key set is valid for exactly its key period.
	periodStart := time.Unix(int64(keyPeriod*uint64(keyPeriodLen)+uint64(keyOffset))-2208988800, 0).UTC()
	validFrom := periodStart
	validTo := periodStart.Add(time.Duration(keyPeriodLen) * time.Second)
	set := &kmsmsg.KmsKeySet{
		Version:     kmsmsg.VersionKmsKeySet,
		KmsUri:      s.kmsURI,
		CertUri:     s.rootCert.CertUri,
		Issuer:      s.rootCert.Issuer,
		UserUri:     userURI,
		UserID:      mikey.UIDBase64(uid),
		ValidFrom:   kmsmsg.TimePtr(validFrom),
		ValidTo:     kmsmsg.TimePtr(validTo),
		KeyPeriodNo: int(keyPeriod),
		Revoked:     kmsmsg.BoolPtr(false),
	}
	if len(s.trk) == 32 {
		// Issue a real ECCSI user credential (RFC 6507 §4.2): per-user
		// SSK (secret signing scalar) and PVT (public validation
		// token as an EC point). AES-KW-wrap both under the TrK so
		// only the intended client can unwrap them (TS 33.180 D.3.3).
		// UserDecryptKey is issued only by a validated RFC 6508 Parameter
		// Set 1 provider below. Never substitute random or generic-curve
		// bytes for a SAKKE Receiver Secret Key.
		identifier := uid[:]
		userKey, err := eccsi.IssueUserKey(s.eccsiKey, identifier, rand.Reader)
		if err != nil {
			return kmsmsg.KmsKeySet{}, fmt.Errorf("kms: ECCSI issue: %w", err)
		}
		// SSK is a big.Int scalar; encode as 32-byte big-endian.
		sskBytes := make([]byte, 32)
		userKey.SSK.FillBytes(sskBytes)
		if wrapped, err := s.wrapBytes(sskBytes, "uk.signing."+userURI); err == nil {
			set.UserSigningKeySSK = wrapped
		} else {
			return kmsmsg.KmsKeySet{}, err
		}
		// PVT is an EC point; encode as SEC1 uncompressed (65 bytes
		// on P-256). AES-KW requires 8-byte alignment — pad to 72.
		pvtBytes := userKey.PVT.Bytes()
		pvtPadded := make([]byte, 72)
		copy(pvtPadded, pvtBytes)
		if wrapped, err := s.wrapBytes(pvtPadded, "uk.pvt."+userURI); err == nil {
			set.UserPubTokenPVT = wrapped
		} else {
			return kmsmsg.KmsKeySet{}, err
		}
		if s.sakke != nil {
			rsk, err := s.sakke.IssueRSK(context.Background(), identifier)
			if err != nil {
				return kmsmsg.KmsKeySet{}, fmt.Errorf("kms: SAKKE issue RSK: %w", err)
			}
			// RFC 6508 Parameter Set 1 uncompressed points are 257 bytes;
			// AES-KW requires a multiple of 8, so zero-pad to 264. The
			// receiver consumes the canonical first 257 bytes.
			rskPadded := make([]byte, 264)
			copy(rskPadded, rsk)
			if wrapped, err := s.wrapBytes(rskPadded, "uk.decrypt."+userURI); err == nil {
				set.UserDecryptKey = wrapped
			} else {
				return kmsmsg.KmsKeySet{}, err
			}
		}
	}
	s.users[userURI] = set
	return *set, nil
}

// wrapBytes AES-KW-wraps plaintext under the store's TrK and returns
// an EncKeyContent carrying the <xenc:EncryptedKey>. carriedName
// identifies the wrapped key to the receiver per TS 33.180 D.3.3.
func (s *store) wrapBytes(plaintext []byte, carriedName string) (*kmsmsg.EncKeyContent, error) {
	ek, err := xmlenc.WrapEncryptedKey(plaintext, s.trk, s.trkName, carriedName)
	if err != nil {
		return nil, err
	}
	return &kmsmsg.EncKeyContent{
		XsiType:      "EncKeyContentType",
		EncryptedKey: &ek,
	}, nil
}

func (s *store) snapshot() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	users := make([]string, 0, len(s.users))
	for u := range s.users {
		users = append(users, u)
	}
	sakkeState := map[string]any{"ready": false, "parameterSet": sakke.ParameterSet1}
	if s.sakkeHealth != nil {
		sakkeState = map[string]any{
			"ready":                 true,
			"implementation":        s.sakkeHealth.Implementation,
			"implementationVersion": s.sakkeHealth.Version,
			"parameterSet":          s.sakkeHealth.ParameterSet,
			"rfc6508AppendixA":      s.sakkeHealth.RFC6508AppendixA,
		}
	}
	return map[string]any{
		"kmsUri":             s.kmsURI,
		"rootCertUri":        s.rootCert.CertUri,
		"externalCertsCount": len(s.external),
		"usersProvisioned":   users,
		"sakke":              sakkeState,
		"custodyProvider":    s.custody,
		"transportKeyName":   s.trkName,
		"transportKeyReady":  len(s.trk) == 32,
	}
}

// ─────────────────────────────────────────────────────────────
// KMS HTTPS server handlers
// ─────────────────────────────────────────────────────────────

func startKMSServer(ctx context.Context, logger *log.Logger, st *store) error {
	if cfg.Listen == "" {
		logger.Println("KMS HTTPS server disabled (-kms-listen empty)")
		return nil
	}
	if cfg.ServerCert == "" || cfg.ServerKey == "" {
		return fmt.Errorf("-kms-listen requires -kms-server-cert and -kms-server-key")
	}
	opts := kmssrv.Options{Handler: &handler{store: st, log: logger}}
	if cfg.SigningKey != "" {
		key := []byte(cfg.SigningKey)
		keyName := cfg.SigningKeyName
		opts.SignResponses = func(resp kmsmsg.KmsResponse, _ kmsmsg.KmsRequest) (*kmsmsg.SignedKmsResponse, error) {
			sr, err := kmsmsg.SignResponse(resp, keyName, key)
			if err != nil {
				return nil, err
			}
			return &sr, nil
		}
		logger.Printf("KMS responses will be HMAC-SHA256 signed with keyName=%s (TS 33.180 D.2.2)", keyName)
	}
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           kmssrv.New(opts),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		logger.Printf("KMS HTTPS server listening on %s (KMS URI: %s)", cfg.Listen, st.kmsURI)
		err := srv.ListenAndServeTLS(cfg.ServerCert, cfg.ServerKey)
		if err != nil && err != http.ErrServerClosed {
			logger.Printf("KMS server: %v", err)
		}
	}()
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()
	return nil
}

type handler struct {
	store *store
	log   *log.Logger
}

func (h *handler) OnInit(ctx context.Context, req kmsmsg.KmsRequest) (kmsmsg.KmsResponse, error) {
	h.log.Printf("KMS Init: user=%s", req.UserUri)
	h.store.mu.RLock()
	cert := *h.store.rootCert
	h.store.mu.RUnlock()
	resp := kmsmsg.NewKmsResponse(req.UserUri, h.store.kmsURI)
	resp.ClientReqUrl = req.ClientReqUrl
	resp.Message = &kmsmsg.KMSMessage{
		Init: &kmsmsg.KmsInit{
			Version:     kmsmsg.VersionKmsInit,
			Certificate: &cert,
		},
	}
	return resp, nil
}

func (h *handler) OnKeyProv(ctx context.Context, req kmsmsg.KmsRequest, user, ts string) (kmsmsg.KmsResponse, error) {
	target := user
	if target == "" {
		target = req.UserUri
	}
	h.log.Printf("KMS KeyProv: target=%s timestamp=%s", target, ts)
	set, err := h.store.provisionUser(target)
	if err != nil {
		return kmsmsg.KmsResponse{}, err
	}
	resp := kmsmsg.NewKmsResponse(req.UserUri, h.store.kmsURI)
	resp.ClientReqUrl = req.ClientReqUrl
	resp.Message = &kmsmsg.KMSMessage{
		KeyProv: &kmsmsg.KmsKeyProv{
			Version: kmsmsg.VersionKmsKeyProv,
			KeySets: []kmsmsg.KmsKeySet{set},
		},
	}
	return resp, nil
}

func (h *handler) OnCertCache(ctx context.Context, req kmsmsg.KmsRequest, cacheNum int) (kmsmsg.KmsResponse, error) {
	h.log.Printf("KMS CertCache: cacheNum=%d", cacheNum)
	h.store.mu.RLock()
	certs := make([]kmsmsg.KmsCertificate, len(h.store.external))
	copy(certs, h.store.external)
	h.store.mu.RUnlock()
	resp := kmsmsg.NewKmsResponse(req.UserUri, h.store.kmsURI)
	resp.ClientReqUrl = req.ClientReqUrl
	resp.Message = &kmsmsg.KMSMessage{
		CertCache: &kmsmsg.KmsCertCache{
			Version:      kmsmsg.VersionKmsCertCache,
			Certificates: certs,
		},
	}
	return resp, nil
}

func (h *handler) OnCert(ctx context.Context, req kmsmsg.KmsRequest, target string) (kmsmsg.KmsResponse, error) {
	h.log.Printf("KMS Cert: target=%s", target)
	h.store.mu.RLock()
	defer h.store.mu.RUnlock()
	for _, c := range h.store.external {
		if c.KmsUri == target {
			cert := c
			resp := kmsmsg.NewKmsResponse(req.UserUri, h.store.kmsURI)
			resp.ClientReqUrl = req.ClientReqUrl
			resp.Message = &kmsmsg.KMSMessage{
				CertCache: &kmsmsg.KmsCertCache{
					Version:      kmsmsg.VersionKmsCertCache,
					Certificates: []kmsmsg.KmsCertificate{cert},
				},
			}
			return resp, nil
		}
	}
	resp := kmsmsg.NewKmsResponse(req.UserUri, h.store.kmsURI)
	resp.ClientReqUrl = req.ClientReqUrl
	resp.KmsError = &kmsmsg.ErrorType{ErrorCode: 404, ErrorMsg: "external KMS certificate not found: " + target}
	return resp, nil
}

func (h *handler) OnLookup(ctx context.Context, req kmsmsg.KmsRequest, userURI string) (kmsmsg.KmsResponse, error) {
	h.log.Printf("KMS Lookup: user=%s", userURI)
	kmsURI := h.store.kmsURI
	h.store.mu.RLock()
	for _, c := range h.store.external {
		if c.KmsDomainList == nil {
			continue
		}
		for _, d := range c.KmsDomainList.Domain {
			if strings.HasSuffix(userURI, "@"+d) || strings.HasSuffix(userURI, "."+d) {
				kmsURI = c.KmsUri
				break
			}
		}
	}
	h.store.mu.RUnlock()

	resp := kmsmsg.NewKmsResponse(req.UserUri, h.store.kmsURI)
	resp.ClientReqUrl = req.ClientReqUrl
	if kmsURI == h.store.kmsURI {
		resp.Message = &kmsmsg.KMSMessage{
			CertCache: &kmsmsg.KmsCertCache{
				Version:      kmsmsg.VersionKmsCertCache,
				Certificates: []kmsmsg.KmsCertificate{*h.store.rootCert},
			},
		}
	} else {
		h.store.mu.RLock()
		for _, c := range h.store.external {
			if c.KmsUri == kmsURI {
				resp.Message = &kmsmsg.KMSMessage{
					CertCache: &kmsmsg.KmsCertCache{
						Version:      kmsmsg.VersionKmsCertCache,
						Certificates: []kmsmsg.KmsCertificate{c},
					},
				}
				break
			}
		}
		h.store.mu.RUnlock()
	}
	return resp, nil
}

func (h *handler) OnRedirect(ctx context.Context, req kmsmsg.KmsRequest, userURI string) (kmsmsg.KmsResponse, error) {
	h.log.Printf("KMS Redirect: user=%s (KRR audit)", userURI)
	resp := kmsmsg.NewKmsResponse(req.UserUri, h.store.kmsURI)
	resp.ClientReqUrl = req.ClientReqUrl
	return resp, nil
}

// issuerName is the root certificate Issuer from the Config, or a
// neutral name when the store is built without one (unit tests).
func issuerName() string {
	if cfg != nil && cfg.Issuer != "" {
		return cfg.Issuer
	}
	return "MMT Studio KMS"
}

// transportKey resolves the Shared Transport Key from whichever form the
// operator supplied.
//
// Two forms exist because neither alone is right: the inline flag puts a
// 32-byte secret where `ps` shows it to every user on the box, and a file is
// awkward in a one-line container command. Supplying both is an operator
// error rather than a precedence question, so it is refused rather than
// resolved silently — a KMS that quietly used the key you did not mean is
// worse than one that will not start.
//
// An empty result is legitimate and means no TrK was configured; the caller
// decides whether that is allowed. TS 33.180 D.3.3.
func transportKey() ([]byte, error) {
	if cfg.TransportKey != "" && cfg.TransportKeyFile != "" {
		return nil, fmt.Errorf("-kms-transport-key and -kms-transport-key-file are both set; supply exactly one")
	}
	var trk []byte
	switch {
	case cfg.TransportKey != "":
		trk = []byte(cfg.TransportKey)
	case cfg.TransportKeyFile != "":
		info, err := os.Stat(cfg.TransportKeyFile)
		if err != nil {
			return nil, fmt.Errorf("-kms-transport-key-file: %w", err)
		}
		// The same 0600 expectation the SAKKE master secret carries: key
		// material readable by other users on the host is not key material.
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
			return nil, fmt.Errorf("-kms-transport-key-file %s has mode %#o; it must not be readable by group or other",
				cfg.TransportKeyFile, info.Mode().Perm())
		}
		b, err := os.ReadFile(cfg.TransportKeyFile)
		if err != nil {
			return nil, fmt.Errorf("-kms-transport-key-file: %w", err)
		}
		// An editor's trailing newline is not part of the key.
		trk = bytes.TrimRight(b, "\r\n")
	default:
		return nil, nil
	}
	if len(trk) != 32 {
		return nil, fmt.Errorf("the Shared Transport Key must be 32 bytes for kw-aes256, got %d", len(trk))
	}
	return trk, nil
}
