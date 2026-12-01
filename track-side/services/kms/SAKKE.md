# Native RFC 6508 SAKKE runtime

The railway applications use the repository-owned implementation in
`third_party/mmt-mcx/sakke` (moved from `track-side/libs/railway-common/sakke` on 2026-09-03). It implements RFC 6508 and RFC 6509
Parameter Set 1 without wolfSSL/wolfCrypt, CGO, a helper process, or a
commercial runtime licence.

## Build and self-test

On Linux:

```bash
bash track-side/tools/sakke-runtime/build.sh --output /opt/mmt/bin
/opt/mmt/bin/sakke-check -self-test-only
```

From Windows, build Linux binaries through WSL:

```powershell
.\track-side\tools\sakke-runtime\build.ps1 `
  -OutputDirectory C:\Work\frmcs-runtime\sakke
```

The build script runs Go tests and vet, builds static `sakke-check` and
`sakke-keygen` binaries, executes the RFC 6508 Appendix A self-test, and writes
SHA-256 provenance metadata. The SAKKE runtime itself adds no external source
tree, CGO component, or Go module dependency.

## Provision a KMS master key

Provision once on the Linux KMS secret volume. The command refuses to
overwrite an existing key:

```bash
sudo bash track-side/tools/sakke-runtime/provision-key.sh \
  --keygen /opt/mmt/bin/sakke-keygen \
  --key-file /var/lib/mmt/kms-sakke.key \
  --env-file /etc/mmt/kms-sakke.env
```

The generated environment file contains only:

```text
FRMCS_SAKKE_KEY_FILE=/var/lib/mmt/kms-sakke.key
```

Start KMS with the environment file and require SAKKE:

```bash
kms -kms-sakke-key-file /var/lib/mmt/kms-sakke.key -kms-require-sakke
```

The key file must be regular and `0600` or stricter. Windows loading fails
closed because portable Go permission bits cannot prove a restrictive NTFS
DACL; run the KMS on the AWS/Linux secret volume.

## Verify a provisioned deployment

```bash
bash track-side/tools/sakke-runtime/verify.sh \
  --bin-dir /opt/mmt/bin \
  --key-file /var/lib/mmt/kms-sakke.key
```

This verifies the published RFC vectors, key loading, public-key generation,
RSK issuance, SSV encapsulation, and SSV derivation without printing secrets.

## Application flow

KMS publishes its real Parameter Set 1 `Z_T` and wraps issued 257-byte RSKs
under the configured transport key. The on-board CCTV provisioning JSON carries
`publicKeyHex`, `rskHex`, `identityHex`, `encapsulatedSSVHex`, and `authHex`.
CCTV validates and derives the SSV in-process, derives GMK/PCK SRTP key/salt/MKI
material, and protects RTP with AEAD_AES_128_GCM. No external helper
process or helper environment variable is used.

See `track-side/tools/sakke-runtime/SECURITY-REVIEW.md` for the implemented
controls and the independent side-channel-review boundary.