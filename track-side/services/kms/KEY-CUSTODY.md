# KMS production key custody

The KMS supports encrypted persistent custody for the RFC 6507 ECCSI KSAK,
RFC 6508 Parameter Set 1 SAKKE master secret, and the versioned TS 33.180
Transport Key ring. Plaintext root or TrK values are never command-line
arguments in custody mode.

## AWS KMS / HSM-backed mode

Use a symmetric customer-managed AWS KMS key in the deployment region and an
EC2 instance role permitted only for `kms:Encrypt` and `kms:Decrypt` on that
key. The provider performs envelope encryption: a random AES-256-GCM data key
seals the custody document and AWS KMS encrypts only that data key. The EBS
volume retains the ciphertext document; deleting or detaching it does not
expose key material.

```text
kms \
  -kms-custody-file /var/lib/frmcs-kms/root-custody.json \
  -kms-custody-provider aws-kms \
  -kms-aws-kms-key-id arn:aws:kms:us-east-1:ACCOUNT:key/KEY_ID \
  -kms-aws-region us-east-1 \
  -kms-custody-create \
  -kms-require-custody \
  -kms-trk-lifetime 720h \
  -kms-trk-rotate-before 168h \
  -kms-trk-retention-overlap 48h \
  -kms-trk-recipient-aws-key-id arn:aws:kms:us-east-1:RECIPIENT:key/KEY_ID \
  -kms-trk-provision-dir /var/lib/frmcs-kms/provisioning
```

Remove `-kms-custody-create` after first initialization. A restart loads the
same ECCSI/SAKKE roots and TrK history. Every TrK rotation atomically updates
the custody envelope, seals the new TrK to the recipient key, writes a
non-overwriting `trk-*.json` provisioning artifact, and only then activates it
for new user credentials. Existing artifacts are reopened, authenticated, and
matched byte-for-byte to custody before activation. If recipient provisioning
fails after rotation, the service wipes the runtime TrK and refuses credential
issuance until provisioning succeeds. The previous TrK is retained for the configured
in-flight overlap but is no longer used to encrypt.

## External HSM helper

`-kms-custody-provider helper` uses an executable named by
`-kms-hsm-helper` and an opaque label/URI named by `-kms-hsm-key-ref`. The same
protocol is used by `-kms-trk-recipient-helper` and
`-kms-trk-recipient-key-ref` for cab-radio or gateway provisioning.

The helper reads one JSON object from standard input and writes one JSON
object to standard output. No secret is placed in argv or environment:

```json
{"version":1,"operation":"seal","keyRef":"pkcs11:object=frmcs-root","context":"frmcs-kms-root-material/v1","data":"BASE64"}
```

Success response:

```json
{"version":1,"data":"BASE64"}
```

`operation` is `seal` or `open`. Implementations may use PKCS#11, a network
HSM, Windows CNG, TPM, or another approved custody service. The helper must
authenticate the operation, bind `context` as associated data, never log
`data`, and fail closed.

## Development fallback

The `file` provider reads a raw 32-byte KEK from a non-symlink regular file
with mode 0600 on Unix. It is rejected by `-kms-require-custody` and disabled
on Windows because this repository does not implement native DACL validation.
The legacy `-kms-transport-key` and `-kms-sakke-key-file` flags remain only for
existing development benches and cannot be combined with custody mode.

## Remaining KMS boundaries

This document's production-custody claim is limited to the ECCSI/SAKKE roots
and the versioned TrK ring described above. It does not imply that every KMS
service secret or record is already durable:

- `-kms-signing-key` still accepts the response-HMAC secret as command-line
  text. Production deployment must replace it with an HSM/KMS reference or a
  protected input that does not expose the secret in process arguments.
- Externally registered certificates and issued user key sets are currently
  process-memory state. Production needs versioned durable records, issuance
  audit, recovery, retention, and rotation policy.
- The separate PKI service is still a bench CA. Root/TrK custody does not turn
  its ephemeral CA or private-key-export endpoint into a production PKI.

These boundaries are tracked as `GAP-OPS-001` and `GAP-SEC-001` in
[`../../../docs/GAP-AUDIT.md`](../../../docs/GAP-AUDIT.md).
