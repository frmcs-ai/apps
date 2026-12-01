// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcdata

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"strings"
)

// MIME types and SIP identifiers of standalone SDS over the signalling
// control plane.
const (
	MIMESignalling = "application/vnd.3gpp.mcdata-signalling" // TS 24.282 Annex E.1
	MIMEPayload    = "application/vnd.3gpp.mcdata-payload"    // Annex E.2
	MIMEInfo       = "application/vnd.3gpp.mcdata-info+xml"   // Annex D.1
	MIMEResourceL  = "application/resource-lists+xml"         // RFC 4826
	MIMEMikey      = "application/mikey"                      // TS 33.180; RFC 3830 §7

	// FeatureTagSDS is the g.3gpp.mcdata.sds media feature tag (Annex B.2).
	FeatureTagSDS = "g.3gpp.mcdata.sds"
	// ICSISDS is the SDS ICSI (Annex C, §6.2.4.1).
	ICSISDS = "urn:urn-7:3gpp-service.ims.icsi.mcdata.sds"
)

// Bodies is the set of MIME bodies of a standalone SDS SIP MESSAGE
// (TS 24.282 §6.2.2.1, §9.2.2.2.1): mcdata-info, the SDS SIGNALLING
// PAYLOAD, the DATA PAYLOAD, optionally the resource list naming a
// one-to-one target and a MIKEY-SAKKE I_MESSAGE.
type Bodies struct {
	Info         []byte
	Signalling   []byte
	Payload      []byte
	ResourceList []byte
	Mikey        []byte
}

// Validate checks the three bodies the controlling function requires
// of a standalone SDS request (§9.2.2.4.2 item 2: "199 expected MIME
// bodies not in the request").
func (b Bodies) Validate() error {
	if len(b.Info) == 0 || len(b.Signalling) == 0 || len(b.Payload) == 0 {
		return errors.New("199 expected MIME bodies not in the request")
	}
	return nil
}

// ValidateNotification checks the bodies of a disposition notification
// request (§12.2.1.1): mcdata-info plus the SDS NOTIFICATION in the
// signalling body; there is no DATA PAYLOAD.
func (b Bodies) ValidateNotification() error {
	if len(b.Info) == 0 || len(b.Signalling) == 0 {
		return errors.New("199 expected MIME bodies not in the request")
	}
	return nil
}

// boundary is fixed per message by the caller; RFC 2046 §5.1.1.
const defaultBoundary = "mcdata-sds"

// Encode renders the bodies as multipart/mixed (RFC 2046 §5.1) in the
// order the procedures list them: resource list, mcdata-info, MIKEY,
// signalling, payload. It returns the Content-Type header value and
// the body.
func (b Bodies) Encode(boundary string) (contentType string, body []byte, err error) {
	if err := b.ValidateNotification(); err != nil {
		return "", nil, err
	}
	if boundary == "" {
		boundary = defaultBoundary
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.SetBoundary(boundary); err != nil {
		return "", nil, err
	}
	parts := []struct {
		ct   string
		data []byte
	}{{MIMEResourceL, b.ResourceList}, {MIMEInfo, b.Info}, {MIMEMikey, b.Mikey}, {MIMESignalling, b.Signalling}, {MIMEPayload, b.Payload}}
	for _, p := range parts {
		if len(p.data) == 0 {
			continue
		}
		h := textproto.MIMEHeader{"Content-Type": {p.ct}}
		if p.ct == MIMESignalling || p.ct == MIMEPayload || p.ct == MIMEMikey {
			h.Set("Content-Transfer-Encoding", "binary")
		}
		pw, err := w.CreatePart(h)
		if err != nil {
			return "", nil, err
		}
		if _, err := pw.Write(p.data); err != nil {
			return "", nil, err
		}
	}
	if err := w.Close(); err != nil {
		return "", nil, err
	}
	return "multipart/mixed; boundary=" + boundary, buf.Bytes(), nil
}

// Decode parses a SIP body by its Content-Type: either a
// multipart/mixed carrying the MCData bodies or a single body.
func Decode(contentType string, body []byte) (*Bodies, error) {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, fmt.Errorf("mcdata: Content-Type: %w", err)
	}
	var out Bodies
	if !strings.HasPrefix(mt, "multipart/") {
		if err := out.place(mt, body); err != nil {
			return nil, err
		}
		return &out, nil
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, errors.New("mcdata: multipart Content-Type without boundary (RFC 2046 §5.1.1)")
	}
	r := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("mcdata: multipart: %w", err)
		}
		pt, _, err := mime.ParseMediaType(p.Header.Get("Content-Type"))
		if err != nil {
			return nil, fmt.Errorf("mcdata: part Content-Type: %w", err)
		}
		data, err := io.ReadAll(io.LimitReader(p, 1<<20))
		if err != nil {
			return nil, err
		}
		if err := out.place(pt, data); err != nil {
			return nil, err
		}
	}
	return &out, nil
}

func (b *Bodies) place(mt string, data []byte) error {
	var slot *[]byte
	switch mt {
	case MIMEInfo:
		slot = &b.Info
	case MIMESignalling:
		slot = &b.Signalling
	case MIMEPayload:
		slot = &b.Payload
	case MIMEResourceL:
		slot = &b.ResourceList
	case MIMEMikey:
		slot = &b.Mikey
	default:
		return fmt.Errorf("mcdata: body %q is not one of the SDS MIME types (TS 24.282 §6.2.2.1, §9.2.2.2.1)", mt)
	}
	if len(*slot) != 0 {
		return fmt.Errorf("mcdata: body %q present more than once", mt)
	}
	*slot = data
	return nil
}

// ClientHeaders are the header field values an MCData client sets on
// a SIP MESSAGE toward its participating function (TS 24.282
// §6.2.4.1): two Accept-Contact values with the SDS feature tag and
// the ICSI, both with "require" and "explicit" (RFC 3841), and the
// P-Preferred-Service ICSI (RFC 6050).
func ClientHeaders() map[string][]string {
	return map[string][]string{
		"Accept-Contact": {
			"*;+" + FeatureTagSDS + ";require;explicit",
			`*;+g.3gpp.icsi-ref="` + ICSISDS + `";require;explicit`,
		},
		"P-Preferred-Service": {ICSISDS},
	}
}

// ServerHeaders are the header field values the controlling function
// sets on the SIP MESSAGE it sends to a terminating client
// (TS 24.282 §9.2.2.4.1.1 items 2, 3, 7, 8).
func ServerHeaders(controllingPSI string) map[string][]string {
	return map[string][]string{
		"Accept-Contact": {
			"*;+" + FeatureTagSDS + ";require;explicit",
			`*;+g.3gpp.icsi-ref="` + ICSISDS + `";require;explicit`,
		},
		"P-Asserted-Identity": {"<" + controllingPSI + ">"},
		"P-Asserted-Service":  {ICSISDS},
	}
}

// HasSDSFeature reports whether an Accept-Contact header set names the
// SDS feature tag (RFC 3841 feature-parameter form).
func HasSDSFeature(acceptContact []string) bool {
	for _, v := range acceptContact {
		if strings.Contains(v, "+"+FeatureTagSDS) {
			return true
		}
	}
	return false
}
