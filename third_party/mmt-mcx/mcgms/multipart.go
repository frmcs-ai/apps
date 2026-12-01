// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcgms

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

// Part is one MIME body part of a SIP request.
type Part struct {
	ContentType string
	Data        []byte
}

// encodeBodies renders the SUBSCRIBE bodies: a single part as itself,
// several as multipart/mixed (RFC 2046 §5.1.3), the SIP body form of
// TS 24.481 6.3.13.2.1 items a and c.
func encodeBodies(parts []Part, boundary string) (contentType string, body []byte, err error) {
	switch len(parts) {
	case 0:
		return "", nil, errors.New("mcgms: no bodies to encode")
	case 1:
		return parts[0].ContentType, parts[0].Data, nil
	}
	if boundary == "" {
		return "", nil, errors.New("mcgms: multipart boundary is empty")
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.SetBoundary(boundary); err != nil {
		return "", nil, err
	}
	for _, p := range parts {
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", p.ContentType)
		pw, err := w.CreatePart(h)
		if err != nil {
			return "", nil, err
		}
		if _, err := pw.Write(p.Data); err != nil {
			return "", nil, err
		}
	}
	if err := w.Close(); err != nil {
		return "", nil, err
	}
	return "multipart/mixed; boundary=" + boundary, buf.Bytes(), nil
}

// decodeBodies splits a request body into its parts.
func decodeBodies(contentType string, body []byte) ([]Part, error) {
	if contentType == "" {
		return nil, errors.New("mcgms: request has no Content-Type")
	}
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, fmt.Errorf("mcgms: Content-Type %q: %w", contentType, err)
	}
	if !strings.HasPrefix(mt, "multipart/") {
		return []Part{{ContentType: mt, Data: body}}, nil
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, errors.New("mcgms: multipart body without boundary")
	}
	r := multipart.NewReader(bytes.NewReader(body), boundary)
	var parts []Part
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("mcgms: multipart: %w", err)
		}
		data, err := io.ReadAll(p)
		if err != nil {
			return nil, err
		}
		pmt, _, err := mime.ParseMediaType(p.Header.Get("Content-Type"))
		if err != nil {
			return nil, fmt.Errorf("mcgms: multipart part Content-Type: %w", err)
		}
		parts = append(parts, Part{ContentType: pmt, Data: data})
	}
	if len(parts) == 0 {
		return nil, errors.New("mcgms: multipart body has no parts")
	}
	return parts, nil
}

// findPart returns the first part of the given media type.
func findPart(parts []Part, mediaType string) ([]byte, bool) {
	for _, p := range parts {
		if strings.EqualFold(p.ContentType, mediaType) {
			return p.Data, true
		}
	}
	return nil, false
}

// header returns the first value of a header, case-insensitively.
func header(h map[string][]string, name string) string {
	for k, v := range h {
		if strings.EqualFold(k, name) && len(v) > 0 {
			return v[0]
		}
	}
	return ""
}

// eventPackage returns the event-type of an Event header value
// ("xcap-diff; diff-processing=aggregate" → "xcap-diff") and its
// parameters (RFC 6665 §8.2.1).
func eventPackage(v string) (string, map[string]string) {
	parts := strings.Split(v, ";")
	params := map[string]string{}
	for _, p := range parts[1:] {
		kv := strings.SplitN(strings.TrimSpace(p), "=", 2)
		if len(kv) == 2 {
			params[strings.ToLower(kv[0])] = strings.Trim(kv[1], `"`)
		} else if kv[0] != "" {
			params[strings.ToLower(kv[0])] = ""
		}
	}
	return strings.ToLower(strings.TrimSpace(parts[0])), params
}
