// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package keycustody provides encrypted, persistent KMS root material and a
// versioned transport-key lifecycle. It deliberately separates at-rest
// sealing from cryptographic use so deployments can select an AWS KMS key, an
// HSM helper, or a tightly permissioned local KEK without changing KMS logic.
package keycustody

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/eccsi"
	"github.com/makemytechnology/mmt-mcx/sakke"
)

const (
	envelopeSchema     = "frmcs-kms-custody/v1"
	materialSchema     = "frmcs-kms-material/v1"
	provisioningSchema = "frmcs-trk-provisioning/v1"
	rootContext        = "frmcs-kms-root-material/v1"
)

// Sealer protects and recovers bytes using an external custody boundary.
type Sealer interface {
	ID() string
	Seal(context.Context, string, []byte) ([]byte, error)
	Open(context.Context, string, []byte) ([]byte, error)
}

// TransportKey is a versioned TS 33.180 transport key. The key bytes are
// serialized only inside the encrypted custody envelope.
type TransportKey struct {
	Name        string    `json:"name"`
	Key         []byte    `json:"key"`
	NotBefore   time.Time `json:"notBefore"`
	NotAfter    time.Time `json:"notAfter"`
	RetainUntil time.Time `json:"retainUntil"`
	CreatedAt   time.Time `json:"createdAt"`
}

// Material contains persistent root secrets. Public certificates and public
// keys remain derived outputs and are not authoritative custody records.
type Material struct {
	Schema           string         `json:"schema"`
	ECCSIKSAK        []byte         `json:"eccsiKsak"`
	SAKKEMaster      []byte         `json:"sakkeMaster"`
	TransportKeys    []TransportKey `json:"transportKeys"`
	CreatedAt        time.Time      `json:"createdAt"`
	LastRotationTime time.Time      `json:"lastRotationTime"`
}

type envelope struct {
	Schema     string    `json:"schema"`
	Sealer     string    `json:"sealer"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
	Ciphertext string    `json:"ciphertext"`
}

// Store persists one encrypted material envelope using atomic replacement.
type Store struct {
	path   string
	sealer Sealer
	mu     sync.Mutex
}

func OpenOrCreate(ctx context.Context, path string, sealer Sealer, create bool, now time.Time, trkLifetime time.Duration) (*Store, *Material, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil, errors.New("keycustody: custody path is required")
	}
	if sealer == nil {
		return nil, nil, errors.New("keycustody: sealer is required")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	st := &Store{path: filepath.Clean(path), sealer: sealer}
	material, err := st.load(ctx)
	if err == nil {
		return st, material, nil
	}
	if !errors.Is(err, os.ErrNotExist) || !create {
		return nil, nil, err
	}
	material, err = NewMaterial(now, trkLifetime)
	if err != nil {
		return nil, nil, err
	}
	if err := st.save(ctx, material, now); err != nil {
		wipeMaterial(material)
		return nil, nil, err
	}
	return st, material, nil
}

func NewMaterial(now time.Time, trkLifetime time.Duration) (*Material, error) {
	if trkLifetime <= 0 {
		return nil, errors.New("keycustody: TrK lifetime must be positive")
	}
	root, err := eccsi.GenerateKMSKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("keycustody: generate ECCSI root: %w", err)
	}
	ksak, err := root.SecretBytes()
	if err != nil {
		return nil, err
	}
	sakkeMaster, err := sakke.GenerateMasterSecret()
	if err != nil {
		wipe(ksak)
		return nil, fmt.Errorf("keycustody: generate SAKKE root: %w", err)
	}
	key, err := generateTransportKey(now, trkLifetime)
	if err != nil {
		wipe(ksak)
		wipe(sakkeMaster)
		return nil, err
	}
	return &Material{
		Schema: materialSchema, ECCSIKSAK: ksak, SAKKEMaster: sakkeMaster,
		TransportKeys: []TransportKey{key}, CreatedAt: now.UTC(), LastRotationTime: now.UTC(),
	}, nil
}

func (s *Store) Load(ctx context.Context) (*Material, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load(ctx)
}

func (s *Store) load(ctx context.Context) (*Material, error) {
	info, err := os.Lstat(s.path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New("keycustody: custody envelope must be a regular non-symlink file")
	}
	// Windows does not carry POSIX mode bits: every file reports 0666, so this
	// check would refuse every envelope and the custody path could not be
	// exercised on a development host at all. The guarantee is a POSIX one and
	// is enforced where it means something — the same exemption the
	// provisioning envelope below already makes.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("keycustody: custody envelope permissions %o are broader than 0600", info.Mode().Perm())
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("keycustody: decode envelope: %w", err)
	}
	if env.Schema != envelopeSchema {
		return nil, fmt.Errorf("keycustody: unsupported envelope schema %q", env.Schema)
	}
	if env.Sealer != s.sealer.ID() {
		return nil, fmt.Errorf("keycustody: envelope sealer %q does not match configured %q", env.Sealer, s.sealer.ID())
	}
	cipher, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("keycustody: decode ciphertext: %w", err)
	}
	plain, err := s.sealer.Open(ctx, rootContext, cipher)
	wipe(cipher)
	if err != nil {
		return nil, fmt.Errorf("keycustody: open root material: %w", err)
	}
	defer wipe(plain)
	var material Material
	if err := json.Unmarshal(plain, &material); err != nil {
		return nil, fmt.Errorf("keycustody: decode root material: %w", err)
	}
	if err := material.Validate(time.Time{}); err != nil {
		wipeMaterial(&material)
		return nil, err
	}
	return &material, nil
}

func (s *Store) save(ctx context.Context, material *Material, now time.Time) error {
	if err := material.Validate(time.Time{}); err != nil {
		return err
	}
	plain, err := json.Marshal(material)
	if err != nil {
		return err
	}
	defer wipe(plain)
	cipher, err := s.sealer.Seal(ctx, rootContext, plain)
	if err != nil {
		return fmt.Errorf("keycustody: seal root material: %w", err)
	}
	defer wipe(cipher)
	created := material.CreatedAt
	env := envelope{Schema: envelopeSchema, Sealer: s.sealer.ID(), CreatedAt: created, UpdatedAt: now.UTC(), Ciphertext: base64.StdEncoding.EncodeToString(cipher)}
	encoded, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	dir := filepath.Dir(s.path)
	if err := ensurePrivateDirectory(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".kms-custody-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(encoded); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("keycustody: atomically replace envelope: %w", err)
	}
	if err := syncDirectory(dir); err != nil {
		return fmt.Errorf("keycustody: sync custody directory: %w", err)
	}
	ok = true
	return nil
}

func (m *Material) Validate(at time.Time) error {
	if m == nil || m.Schema != materialSchema {
		return errors.New("keycustody: invalid material schema")
	}
	if len(m.ECCSIKSAK) != 32 {
		return fmt.Errorf("keycustody: ECCSI KSAK is %d bytes, want 32", len(m.ECCSIKSAK))
	}
	if _, err := eccsi.NewKMSKeyFromSecret(m.ECCSIKSAK); err != nil {
		return err
	}
	if len(m.SAKKEMaster) != 128 {
		return fmt.Errorf("keycustody: SAKKE master is %d bytes, want 128", len(m.SAKKEMaster))
	}
	if _, err := sakke.NewNativeProvider(m.SAKKEMaster); err != nil {
		return err
	}
	names := map[string]bool{}
	active := 0
	for i := range m.TransportKeys {
		key := &m.TransportKeys[i]
		if strings.TrimSpace(key.Name) == "" || names[key.Name] {
			return fmt.Errorf("keycustody: empty or duplicate TrK name %q", key.Name)
		}
		names[key.Name] = true
		if len(key.Key) != 32 {
			return fmt.Errorf("keycustody: TrK %s is %d bytes, want 32", key.Name, len(key.Key))
		}
		if !key.NotAfter.After(key.NotBefore) || key.RetainUntil.Before(key.NotAfter) {
			return fmt.Errorf("keycustody: TrK %s has invalid validity/retention interval", key.Name)
		}
		if !at.IsZero() && !at.Before(key.NotBefore) && at.Before(key.NotAfter) {
			active++
		}
	}
	if !at.IsZero() && active != 1 {
		return fmt.Errorf("keycustody: %d active TrKs at %s, want exactly one", active, at.UTC().Format(time.RFC3339))
	}
	return nil
}

func (m *Material) ActiveTransportKey(at time.Time) (TransportKey, error) {
	candidates := []TransportKey{}
	for _, key := range m.TransportKeys {
		if !at.Before(key.NotBefore) && at.Before(key.NotAfter) {
			candidates = append(candidates, key)
		}
	}
	if len(candidates) != 1 {
		return TransportKey{}, fmt.Errorf("keycustody: %d active TrKs, want exactly one", len(candidates))
	}
	return copyTransportKey(candidates[0]), nil
}

func (s *Store) RotateTransportKey(ctx context.Context, now time.Time, lifetime, overlap time.Duration) (TransportKey, *Material, error) {
	if lifetime <= 0 || overlap < 0 || overlap >= lifetime {
		return TransportKey{}, nil, errors.New("keycustody: rotation requires lifetime>overlap>=0")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	material, err := s.load(ctx)
	if err != nil {
		return TransportKey{}, nil, err
	}
	current, err := material.ActiveTransportKey(now)
	if err != nil {
		wipeMaterial(material)
		return TransportKey{}, nil, err
	}
	for i := range material.TransportKeys {
		if material.TransportKeys[i].Name == current.Name {
			material.TransportKeys[i].NotAfter = now.UTC()
			material.TransportKeys[i].RetainUntil = now.Add(overlap).UTC()
			if material.TransportKeys[i].RetainUntil.Before(material.TransportKeys[i].NotAfter) {
				material.TransportKeys[i].RetainUntil = material.TransportKeys[i].NotAfter
			}
		}
	}
	next, err := generateTransportKey(now, lifetime)
	if err != nil {
		wipeMaterial(material)
		return TransportKey{}, nil, err
	}
	material.TransportKeys = append(material.TransportKeys, next)
	sort.Slice(material.TransportKeys, func(i, j int) bool {
		return material.TransportKeys[i].CreatedAt.Before(material.TransportKeys[j].CreatedAt)
	})
	material.LastRotationTime = now.UTC()
	if err := s.save(ctx, material, now); err != nil {
		wipeMaterial(material)
		return TransportKey{}, nil, err
	}
	return copyTransportKey(next), material, nil
}

func generateTransportKey(now time.Time, lifetime time.Duration) (TransportKey, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return TransportKey{}, err
	}
	now = now.UTC()
	return TransportKey{Name: "trk-" + now.Format("20060102T150405.000000000Z"), Key: raw, NotBefore: now, NotAfter: now.Add(lifetime), RetainUntil: now.Add(lifetime), CreatedAt: now}, nil
}

// ProvisioningEnvelope carries a TrK encrypted for one recipient custody key.
// It contains no command-line or clear-text development key material.
type ProvisioningEnvelope struct {
	Schema      string    `json:"schema"`
	KeyName     string    `json:"keyName"`
	NotBefore   time.Time `json:"notBefore"`
	NotAfter    time.Time `json:"notAfter"`
	Recipient   string    `json:"recipient"`
	Ciphertext  string    `json:"ciphertext"`
	Provisioned time.Time `json:"provisionedAt"`
}

func SealTransportKey(ctx context.Context, key TransportKey, recipient Sealer, now time.Time) (ProvisioningEnvelope, error) {
	if recipient == nil {
		return ProvisioningEnvelope{}, errors.New("keycustody: recipient sealer is required")
	}
	payload, err := json.Marshal(struct {
		Schema    string    `json:"schema"`
		Name      string    `json:"name"`
		Key       []byte    `json:"key"`
		NotBefore time.Time `json:"notBefore"`
		NotAfter  time.Time `json:"notAfter"`
	}{provisioningSchema, key.Name, key.Key, key.NotBefore, key.NotAfter})
	if err != nil {
		return ProvisioningEnvelope{}, err
	}
	defer wipe(payload)
	cipher, err := recipient.Seal(ctx, "frmcs-trk/"+key.Name, payload)
	if err != nil {
		return ProvisioningEnvelope{}, err
	}
	defer wipe(cipher)
	return ProvisioningEnvelope{Schema: provisioningSchema, KeyName: key.Name, NotBefore: key.NotBefore, NotAfter: key.NotAfter, Recipient: recipient.ID(), Ciphertext: base64.StdEncoding.EncodeToString(cipher), Provisioned: now.UTC()}, nil
}

// OpenTransportKey authenticates and opens a recipient provisioning envelope.
// A cab-radio or on-board gateway stores the returned key in its own custody
// boundary and selects it by the EncryptedKey CarriedKeyName.
func OpenTransportKey(ctx context.Context, env ProvisioningEnvelope, recipient Sealer) (TransportKey, error) {
	if env.Schema != provisioningSchema || recipient == nil || env.Recipient != recipient.ID() {
		return TransportKey{}, errors.New("keycustody: provisioning recipient/schema mismatch")
	}
	cipher, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return TransportKey{}, err
	}
	defer wipe(cipher)
	plain, err := recipient.Open(ctx, "frmcs-trk/"+env.KeyName, cipher)
	if err != nil {
		return TransportKey{}, err
	}
	defer wipe(plain)
	var payload struct {
		Schema    string    `json:"schema"`
		Name      string    `json:"name"`
		Key       []byte    `json:"key"`
		NotBefore time.Time `json:"notBefore"`
		NotAfter  time.Time `json:"notAfter"`
	}
	if err := json.Unmarshal(plain, &payload); err != nil {
		return TransportKey{}, err
	}
	if payload.Schema != provisioningSchema || payload.Name != env.KeyName || len(payload.Key) != 32 ||
		!payload.NotBefore.Equal(env.NotBefore) || !payload.NotAfter.Equal(env.NotAfter) {
		wipe(payload.Key)
		return TransportKey{}, errors.New("keycustody: provisioning payload metadata mismatch")
	}
	return TransportKey{Name: payload.Name, Key: payload.Key, NotBefore: payload.NotBefore,
		NotAfter: payload.NotAfter, RetainUntil: payload.NotAfter, CreatedAt: env.Provisioned}, nil
}

// ReadProvisioningEnvelope reads and structurally validates a recipient artifact
// without trusting its filename. Call OpenTransportKey to authenticate its payload.
func ReadProvisioningEnvelope(path string) (ProvisioningEnvelope, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return ProvisioningEnvelope{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return ProvisioningEnvelope{}, errors.New("keycustody: provisioning envelope must be a regular non-symlink file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return ProvisioningEnvelope{}, fmt.Errorf("keycustody: provisioning envelope permissions %o are broader than 0600", info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ProvisioningEnvelope{}, err
	}
	var env ProvisioningEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return ProvisioningEnvelope{}, fmt.Errorf("keycustody: decode provisioning envelope: %w", err)
	}
	if env.Schema != provisioningSchema || strings.TrimSpace(env.KeyName) == "" ||
		strings.TrimSpace(env.Recipient) == "" || strings.TrimSpace(env.Ciphertext) == "" ||
		!env.NotAfter.After(env.NotBefore) || env.Provisioned.IsZero() {
		return ProvisioningEnvelope{}, errors.New("keycustody: invalid provisioning envelope")
	}
	if _, err := base64.StdEncoding.DecodeString(env.Ciphertext); err != nil {
		return ProvisioningEnvelope{}, fmt.Errorf("keycustody: invalid provisioning ciphertext: %w", err)
	}
	return env, nil
}

func WriteProvisioningEnvelope(path string, env ProvisioningEnvelope) error {
	if env.Schema != provisioningSchema || strings.TrimSpace(env.Ciphertext) == "" {
		return errors.New("keycustody: invalid provisioning envelope")
	}
	raw, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(path)
	if err := ensurePrivateDirectory(dir); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(path)
		}
	}()
	if _, err := f.Write(raw); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := syncDirectory(dir); err != nil {
		return fmt.Errorf("keycustody: sync provisioning directory: %w", err)
	}
	ok = true
	return nil
}

func ensurePrivateDirectory(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("keycustody: create private directory: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("keycustody: private directory must be a non-symlink directory")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("keycustody: private directory permissions %o are broader than 0700", info.Mode().Perm())
	}
	return nil
}

func syncDirectory(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	handle, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer handle.Close()
	return handle.Sync()
}

func copyTransportKey(key TransportKey) TransportKey {
	key.Key = append([]byte(nil), key.Key...)
	return key
}
func wipe(value []byte) {
	for i := range value {
		value[i] = 0
	}
}
func wipeMaterial(material *Material) {
	if material == nil {
		return
	}
	wipe(material.ECCSIKSAK)
	wipe(material.SAKKEMaster)
	for i := range material.TransportKeys {
		wipe(material.TransportKeys[i].Key)
	}
}
