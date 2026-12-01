// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmssrv

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/makemytechnology/mmt-mcx/kmsmsg"
)

// BasePath is the root of the KMS resource tree per TS 33.180 D.2.1.
const BasePath = "/keymanagement/identity/v1"

// Handler serves KMS requests. Each method corresponds to one of the
// six subdirectories in TS 33.180 D.2.3–D.2.8.
//
// Implementations must populate resp (at minimum Version, UserUri,
// KmsUri, Time, ClientReqUrl, Message) and may return an error to
// trigger a 500 response with a generic error body. To return a
// KMS-layer error, set resp.KmsError and return nil — the server
// will write the response with its configured status code.
//
// The Handler SHOULD honour the spec's security extension (D.2.2)
// when a Signed* request arrives; at that point sig verification and
// decrypt happen before the request reaches this interface.
type Handler interface {
	// OnInit handles POST /keymanagement/identity/v1/init
	// — KMS Initialize (D.2.3). Response must contain a
	// kmsmsg.KmsInit message with the KMS root certificate.
	OnInit(ctx context.Context, req kmsmsg.KmsRequest) (kmsmsg.KmsResponse, error)

	// OnKeyProv handles POST /.../keyprov[/<userUri>][/<timeUri>]
	// — KMS KeyProvision (D.2.4). Optional path parts carry a
	// specific user URI and/or NTP-UTC timestamp; the server parses
	// them from the URL and passes them as userPath / timePath.
	OnKeyProv(ctx context.Context, req kmsmsg.KmsRequest, userPath, timePath string) (kmsmsg.KmsResponse, error)

	// OnCertCache handles POST /.../certcache[/<cacheNum>]
	// — KMS CertCache (D.2.5). cacheNum is -1 when the client did
	// not request a specific cache version.
	OnCertCache(ctx context.Context, req kmsmsg.KmsRequest, cacheNum int) (kmsmsg.KmsResponse, error)

	// OnCert handles POST /.../cert/<kmsUri>
	// — KMS Cert (D.2.6). Returns a KmsCertCache containing the
	// requested external KMS certificate.
	OnCert(ctx context.Context, req kmsmsg.KmsRequest, kmsUri string) (kmsmsg.KmsResponse, error)

	// OnLookup handles POST /.../lookup/<userUri>
	// — KMS Discovery Lookup (D.2.7).
	OnLookup(ctx context.Context, req kmsmsg.KmsRequest, userUri string) (kmsmsg.KmsResponse, error)

	// OnRedirect handles POST /.../redirect/<userUri>
	// — KMS Redirect Upload (D.2.8). The request body carries one or
	// more KRRs in req.KrrList. KMS does not respond unless an error
	// occurs; return a response with KmsError set for non-nil errors.
	OnRedirect(ctx context.Context, req kmsmsg.KmsRequest, userUri string) (kmsmsg.KmsResponse, error)
}

// Options configures a KMS HTTP handler.
type Options struct {
	// Handler supplies the business logic for each KMS request type.
	Handler Handler

	// SignResponses, when non-nil, is called to optionally wrap each
	// outgoing KmsResponse in a SignedKmsResponse. Returning nil
	// leaves the response unsigned. Typical implementations check
	// whether the incoming request was itself signed with a known
	// key and sign the response with the matching key.
	SignResponses func(resp kmsmsg.KmsResponse, req kmsmsg.KmsRequest) (*kmsmsg.SignedKmsResponse, error)
}

// NewHandler builds an http.Handler dispatching POSTs under BasePath
// to the supplied Handler. Equivalent to New(Options{Handler: h}).
func NewHandler(h Handler) http.Handler { return New(Options{Handler: h}) }

// New builds an http.Handler with the full option set.
func New(opts Options) http.Handler {
	if opts.Handler == nil {
		panic("kmssrv: Handler is required")
	}
	mux := http.NewServeMux()
	mux.HandleFunc(BasePath+"/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required (TS 33.180 D.2.1)", http.StatusMethodNotAllowed)
			return
		}
		dispatch(r.Context(), w, r, opts)
	})
	mux.HandleFunc(BasePath, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "use a KMS subdirectory: /init, /keyprov, /certcache, /cert, /lookup, /redirect", http.StatusNotFound)
	})
	return mux
}

func dispatch(ctx context.Context, w http.ResponseWriter, r *http.Request, opts Options) {
	h := opts.Handler
	req, err := decodeRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	rest := strings.TrimPrefix(r.URL.Path, BasePath+"/")
	rest = strings.TrimSuffix(rest, "/")
	segs := strings.SplitN(rest, "/", 3)
	if len(segs) == 0 || segs[0] == "" {
		http.Error(w, "missing KMS subdirectory", http.StatusNotFound)
		return
	}

	var (
		resp kmsmsg.KmsResponse
		hErr error
	)
	switch segs[0] {
	case kmsmsg.PathInit:
		resp, hErr = h.OnInit(ctx, *req)
	case kmsmsg.PathKeyprov:
		var user, ts string
		if len(segs) > 1 {
			user = urlDecode(segs[1])
		}
		if len(segs) > 2 {
			ts = segs[2]
		}
		resp, hErr = h.OnKeyProv(ctx, *req, user, ts)
	case kmsmsg.PathCertCache:
		cacheNum := -1
		if len(segs) > 1 && segs[1] != "" {
			fmt.Sscanf(segs[1], "%d", &cacheNum)
		}
		resp, hErr = h.OnCertCache(ctx, *req, cacheNum)
	case kmsmsg.PathCert:
		if len(segs) < 2 || segs[1] == "" {
			http.Error(w, "KMS Cert requires a KMS URI path segment", http.StatusBadRequest)
			return
		}
		resp, hErr = h.OnCert(ctx, *req, urlDecode(segs[1]))
	case kmsmsg.PathLookup:
		if len(segs) < 2 || segs[1] == "" {
			http.Error(w, "KMS Lookup requires a user URI path segment", http.StatusBadRequest)
			return
		}
		resp, hErr = h.OnLookup(ctx, *req, urlDecode(segs[1]))
	case kmsmsg.PathRedirect:
		if len(segs) < 2 || segs[1] == "" {
			http.Error(w, "KMS Redirect requires a user URI path segment", http.StatusBadRequest)
			return
		}
		resp, hErr = h.OnRedirect(ctx, *req, urlDecode(segs[1]))
	default:
		http.Error(w, "unknown KMS subdirectory: "+segs[0], http.StatusNotFound)
		return
	}
	if hErr != nil {
		http.Error(w, hErr.Error(), http.StatusInternalServerError)
		return
	}
	if opts.SignResponses != nil {
		signed, signErr := opts.SignResponses(resp, *req)
		if signErr != nil {
			http.Error(w, fmt.Sprintf("kmssrv: sign response: %v", signErr), http.StatusInternalServerError)
			return
		}
		if signed != nil {
			writeValue(w, signed)
			return
		}
	}
	writeValue(w, resp)
}

func decodeRequest(r *http.Request) (*kmsmsg.KmsRequest, error) {
	defer r.Body.Close()
	// Cap body at 1 MiB — signed requests with embedded KRRs can be
	// large, but above 1 MB is almost certainly a bug or abuse.
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("kmssrv: read body: %w", err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("kmssrv: empty request body")
	}
	// Accept both SignedKmsRequest and bare KmsRequest. Peek at the
	// root element name.
	root, err := peekRoot(raw)
	if err != nil {
		return nil, err
	}
	switch root {
	case "SignedKmsRequest":
		var sr kmsmsg.SignedKmsRequest
		if err := xml.Unmarshal(raw, &sr); err != nil {
			return nil, fmt.Errorf("kmssrv: decode SignedKmsRequest: %w", err)
		}
		return &sr.Request, nil
	case "KmsRequest":
		var req kmsmsg.KmsRequest
		if err := xml.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("kmssrv: decode KmsRequest: %w", err)
		}
		return &req, nil
	default:
		return nil, fmt.Errorf("kmssrv: unexpected root element %q", root)
	}
}

// writeValue marshals any XML-tagged value and writes it with the
// XML declaration + application/xml Content-Type.
func writeValue(w http.ResponseWriter, v any) {
	body, err := xml.Marshal(v)
	if err != nil {
		http.Error(w, fmt.Sprintf("kmssrv: encode response: %v", err), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(xml.Header))
	_, _ = w.Write(body)
}

// peekRoot returns the local name of the XML root element in raw.
func peekRoot(raw []byte) (string, error) {
	dec := xml.NewDecoder(strings.NewReader(string(raw)))
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", fmt.Errorf("kmssrv: peek root: %w", err)
		}
		if se, ok := tok.(xml.StartElement); ok {
			return se.Name.Local, nil
		}
	}
}

// urlDecode decodes %xx escapes in a path segment, leaving other
// content unchanged. Falls back to the input on parse error.
func urlDecode(s string) string {
	// path.Clean helps normalise "/./" etc; individual segments don't
	// typically need that but it's safe.
	cleaned, err := decodeOnce(s)
	if err != nil {
		return s
	}
	return path.Clean(cleaned)
}

func decodeOnce(s string) (string, error) {
	return decodeSegment(s)
}

// decodeSegment percent-decodes a single URL path segment. Written
// explicitly instead of using net/url to avoid its "+" → space
// substitution which only applies to form-encoded values.
func decodeSegment(s string) (string, error) {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '%' {
			out = append(out, c)
			continue
		}
		if i+2 >= len(s) {
			return "", fmt.Errorf("truncated %% escape at %d", i)
		}
		hi, err := hexNibble(s[i+1])
		if err != nil {
			return "", err
		}
		lo, err := hexNibble(s[i+2])
		if err != nil {
			return "", err
		}
		out = append(out, hi<<4|lo)
		i += 2
	}
	return string(out), nil
}

func hexNibble(c byte) (byte, error) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', nil
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, nil
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, nil
	}
	return 0, fmt.Errorf("invalid hex digit %q", c)
}
