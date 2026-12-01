# OB_APP Gateway

Independent on-board FRMCS gateway DUT for railway applications and black-box
FFFIS testing.

It exposes two profiles on one mutual-TLS listener:

- ERA FFFIS-7950 v1.0 message API at `/obapp/v1`: stream-first `appOBId`,
  registration, loose session FIRST/FINAL answers, status, auxiliary
  subscriptions, incoming sessions and ordered teardown.
- Resource-oriented `/obapp/v0.1` compatibility API used by the current Go
  railway applications.

The listener requires TLS 1.3 client certificates and advertises `h2` before
`http/1.1` through ALPN. The separate plain-HTTP control listener must remain
loopback-only; it exists to inject remote-side session and auxiliary events
during deterministic conformance campaigns.

```bash
go build -o obapp-gateway .
./obapp-gateway \
  -listen 127.0.0.1:9443 -control 127.0.0.1:9080 \
  -server-cert server.pem -server-key server.key -client-ca ca.pem
```

The Apps Tester starts this binary automatically for `TC-OBA-310..319`. Set
`FFFIS_OBAPP_URL`, certificate variables, and `FFFIS_OBAPP_CONTROL_URL` to run
the same procedures against a vendor gateway instead.
