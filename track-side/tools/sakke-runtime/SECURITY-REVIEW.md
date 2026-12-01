# Native SAKKE security review

Scope: `third_party/mmt-mcx/sakke` (reviewed at its former path `track-side/libs/railway-common/sakke`) and the KMS/CCTV integration.

The runtime is repository-owned Go code and has no wolfSSL/wolfCrypt or other
commercial cryptographic dependency. It implements RFC 6508 and RFC 6509
Parameter Set 1 directly with `math/big`, `crypto/rand`, and `crypto/sha256`.
Startup health executes the RFC 6508 Appendix A known-answer test in-process.

Implemented controls:

- exact published Parameter Set 1 constants and canonical 257-byte points;
- field-range, curve-equation, and order-q subgroup validation on every point;
- receiver-secret-key pairing validation before decapsulation;
- re-encapsulation check before releasing a recovered SSV;
- constant-time byte comparison for authentication decisions;
- uniformly sampled KMS master secret, non-overwriting key generation, and
  Linux `O_NOFOLLOW` plus open-descriptor regular-file and `0600` checks;
- no private key or SSV values in checker output or command-line arguments;
- RFC known-answer, generated-key round-trip, and tamper-rejection tests.

Important review boundary:

Go `math/big` arithmetic is not constant-time. This implementation is suitable
for functional interoperability and controlled FRMCS testing, but production
use with hostile co-tenants requires an independent timing/cache side-channel
audit or migration of only the field/scalar primitives to a reviewed,
repository-owned constant-time implementation. Windows key loading currently
fails closed because portable Go permission bits cannot prove an NTFS DACL;
run the KMS on the Linux secret volume used by the AWS deployment.

Before a production security claim: run fuzzing for point parsing and KEM
inputs, static analysis, race tests, dependency/SBOM review, and independent
cryptographic review of the pairing and scalar arithmetic. RFC vector success
is interoperability evidence, not a safety or security certification.