// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcqos

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClient_InvokeRelease(t *testing.T) {
	var gotBody map[string]any
	var deleted string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/naf-session/v1/sessions":
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &gotBody)
			w.Header().Set("Location", "/naf-session/v1/sessions/afsess-9")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/delete"):
			deleted = strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/naf-session/v1/sessions/"), "/delete")
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, 0)
	id, err := c.Invoke(context.Background(), Request{
		Service: MCVideo, NotifURI: "u", Supi: "imsi-1", Dnn: "frmcs",
		McID: "mcvideo-cctv-1", ResPrio: "PRIO_12",
		Flows: []Flow{{Proto: 17, Dst: "10.45.0.20/32", DstPort: 5004}},
	})
	if err != nil || id != "afsess-9" {
		t.Fatalf("Invoke = (%q,%v), want afsess-9", id, err)
	}
	if gotBody["mcVideoId"] != "mcvideo-cctv-1" || gotBody["mediaType"] != "VIDEO" {
		t.Fatalf("invoke body = %v, want MCVideo profile", gotBody)
	}

	if err := c.Release(context.Background(), id); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if deleted != "afsess-9" {
		t.Fatalf("deleted = %q, want afsess-9", deleted)
	}

	// Empty id release is a no-op (no request).
	if err := c.Release(context.Background(), ""); err != nil {
		t.Fatalf("Release(\"\") = %v, want nil", err)
	}
}
