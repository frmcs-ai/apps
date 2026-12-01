// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package mcpttsrv

import (
	"encoding/xml"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"sort"
	"strconv"
	"strings"

	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

func respondDetailed(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr, code int, reason, body string, extra map[string]string) {
	contentType := ""
	if body != "" {
		contentType = "application/sdp"
	}
	resp := &sipstack.SipResponse{
		SipMessage: sipstack.SipMessage{Headers: map[string][]string{}, Body: body},
		StatusCode: code,
		Reason:     reason,
	}
	for _, header := range []string{"Via", "From", "To", "Call-ID", "CSeq"} {
		if value := req.GetHeader(header); value != "" {
			resp.SetHeader(header, value)
		}
	}
	if contentType != "" {
		resp.SetHeader("Content-Type", contentType)
	}
	for key, value := range extra {
		resp.SetHeader(key, value)
	}
	resp.SetHeader("Content-Length", strconv.Itoa(len(body)))
	if listenSIP != nil {
		if err := listenSIP.SendMessage(resp, addr); err != nil {
			rt.Log.Printf("SIP respond: %v", err)
		}
		return
	}
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		rt.Log.Printf("SIP respond dial: %v", err)
		return
	}
	defer conn.Close()
	if _, err := conn.Write(resp.Serialize()); err != nil {
		rt.Log.Printf("SIP respond write: %v", err)
	}
}

func decodeMIME(contentType, body string) (map[string][][]byte, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, err
	}
	out := map[string][][]byte{}
	mediaType = strings.ToLower(mediaType)
	if strings.HasPrefix(mediaType, "multipart/") {
		boundary := params["boundary"]
		if boundary == "" {
			return nil, fmt.Errorf("multipart boundary missing")
		}
		reader := multipart.NewReader(strings.NewReader(body), boundary)
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			data, err := io.ReadAll(io.LimitReader(part, 1<<20))
			part.Close()
			if err != nil {
				return nil, err
			}
			partType, _, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
			if err != nil {
				continue
			}
			key := strings.ToLower(partType)
			out[key] = append(out[key], data)
		}
		return out, nil
	}
	out[mediaType] = append(out[mediaType], []byte(body))
	return out, nil
}

func firstPart(parts map[string][][]byte, mediaType string) []byte {
	values := parts[strings.ToLower(mediaType)]
	if len(values) == 0 {
		return nil
	}
	return values[0]
}

type xmlInspection struct {
	texts map[string][]string
	attrs map[string][]map[string]string
}

type xmlNode struct {
	name string
	text strings.Builder
}

func inspectXML(data []byte) (xmlInspection, error) {
	if len(data) == 0 {
		return xmlInspection{}, fmt.Errorf("XML body missing")
	}
	result := xmlInspection{
		texts: map[string][]string{},
		attrs: map[string][]map[string]string{},
	}
	decoder := xml.NewDecoder(strings.NewReader(string(data)))
	stack := []*xmlNode{}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return xmlInspection{}, err
		}
		switch value := token.(type) {
		case xml.StartElement:
			attrs := map[string]string{}
			for _, attr := range value.Attr {
				attrs[attr.Name.Local] = attr.Value
			}
			result.attrs[value.Name.Local] = append(result.attrs[value.Name.Local], attrs)
			stack = append(stack, &xmlNode{name: value.Name.Local})
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text.Write([]byte(value))
			}
		case xml.EndElement:
			if len(stack) == 0 {
				continue
			}
			node := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if text := strings.TrimSpace(node.text.String()); text != "" {
				result.texts[node.name] = append(result.texts[node.name], text)
			}
		}
	}
	return result, nil
}

func (x xmlInspection) firstText(name string) string {
	values := x.texts[name]
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func (x xmlInspection) textValues(name string) []string {
	return append([]string(nil), x.texts[name]...)
}

func (x xmlInspection) firstAttr(element, attribute string) string {
	values := x.attrs[element]
	if len(values) == 0 {
		return ""
	}
	for key, value := range values[0] {
		if strings.EqualFold(key, attribute) {
			return value
		}
	}
	return ""
}

func (x xmlInspection) attrValues(element, attribute string) []string {
	var out []string
	for _, attrs := range x.attrs[element] {
		for key, value := range attrs {
			if strings.EqualFold(key, attribute) && value != "" {
				out = append(out, value)
			}
		}
	}
	return uniqueStrings(out)
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	sort.Strings(out)
	return out
}

func alertKey(group, originator string) string {
	return group + string([]byte{0}) + originator
}

func safeToken(value string) string {
	var body strings.Builder
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '-' || char == '.' {
			body.WriteRune(char)
		}
	}
	if body.Len() == 0 {
		return "session"
	}
	return body.String()
}

func xmlEscape(value string) string {
	var body strings.Builder
	_ = xml.EscapeText(&body, []byte(value))
	return body.String()
}
