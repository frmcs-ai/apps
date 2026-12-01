# MC media protection

This package implements both SRTP profiles used by the railway applications:

- `Session`: RFC 3711 AES-CM with HMAC-SHA1-80, retained for legacy and lab
  interoperability.
- `GCM`: RFC 7714 AEAD-AES-128-GCM with a 16-byte tag and explicit MKI, the
  mandatory current 3GPP MCX profile.

The AES-CM KDF is validated against RFC 3711 Appendix B.3. The GCM transform,
nonce construction, RTP AAD handling, tag, and packet format are validated
against RFC 7714 section 16.1.1. `Unprotect` checks the MKI and authentication
tag before releasing plaintext.

`../mikey` bridges a 16-byte GMK/PCK transported as the MIKEY-SAKKE SSV to
SRTP. It implements the RFC 3830/RFC 6043 HMAC-SHA-256 TEK and salt derivation,
the TS 33.180 private/group CS-ID rules, PCK-ID/GMK-ID handling, per-sender
GUK-ID, and MKI construction.

`../sakke` is the repository-owned, standard-library-only RFC 6508 and RFC 6509
Parameter Set 1 runtime. It validates canonical points, the curve equation and
order-q subgroup, validates each RSK with the pairing, and runs the RFC 6508
Appendix A known-answer tests in-process. The on-board CCTV publisher exercises
the complete post-authentication path: native SAKKE SSV derivation -> GMK/PCK
media KDF -> AEAD SRTP packet protection.

The boundary intentionally starts after successful ECCSI authentication of the
MIKEY `I_MESSAGE`. A production MIKEY wire parser must verify the exact message
before setting `authenticatedProvisioning`; the boolean is not itself a
cryptographic proof.
