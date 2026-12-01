// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import (
	"testing"
	"time"
)

func TestStoreGetMissingIsNotFound(t *testing.T) {
	s := NewStore()
	_, err := s.Get("org.example.foo/global/bar")
	f, ok := err.(*Fault)
	if !ok || f.Status != 404 || f.Element != "not-found" {
		t.Fatalf("expected a 404 not-found fault, got %v", err)
	}
}

func TestStoreVersioningAndStaleness(t *testing.T) {
	s := NewStore()
	now := time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC)

	sd1, err := s.Put("sel", "auid", "text/plain", []byte("v1"), "", now)
	if err != nil {
		t.Fatalf("initial Put: %v", err)
	}
	if sd1.Version != 1 {
		t.Fatalf("expected version 1 on creation, got %d", sd1.Version)
	}

	// A conditional PUT naming a version that does not exist yet must
	// be refused, not silently accepted as a create.
	if _, err := s.Put("brand-new", "auid", "text/plain", []byte("x"), `"1"`, now); err == nil {
		t.Fatal("expected a PreconditionFailed fault for If-Match against a document that does not exist")
	} else if f, ok := err.(*Fault); !ok || f.Status != 412 {
		t.Fatalf("expected 412, got %v", err)
	}

	// A stale If-Match against an existing document is refused.
	if _, err := s.Put("sel", "auid", "text/plain", []byte("v2-attempt"), `"99"`, now); err == nil {
		t.Fatal("expected a PreconditionFailed fault for a stale If-Match")
	} else if f, ok := err.(*Fault); !ok || f.Status != 412 {
		t.Fatalf("expected 412, got %v", err)
	}
	// The stale write must not have applied.
	back, err := s.Get("sel")
	if err != nil || string(back.Body) != "v1" {
		t.Fatalf("stale write leaked through: body=%q err=%v", back.Body, err)
	}

	// The correct If-Match succeeds and bumps the version.
	sd2, err := s.Put("sel", "auid", "text/plain", []byte("v2"), sd1.ETag(), now)
	if err != nil {
		t.Fatalf("conditional Put with the correct ETag: %v", err)
	}
	if sd2.Version != 2 {
		t.Fatalf("expected version 2, got %d", sd2.Version)
	}
	if sd1.ETag() == sd2.ETag() {
		t.Fatal("ETag did not change across a replace")
	}
}

func TestStoreDeleteMissingIsNotFound(t *testing.T) {
	s := NewStore()
	err := s.Delete("nope", "")
	f, ok := err.(*Fault)
	if !ok || f.Status != 404 {
		t.Fatalf("expected 404 not-found, got %v", err)
	}
}

func TestStoreDeleteStaleIfMatch(t *testing.T) {
	s := NewStore()
	now := time.Now()
	sd, err := s.Put("sel", "auid", "text/plain", []byte("v1"), "", now)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := s.Delete("sel", `"999"`); err == nil {
		t.Fatal("expected PreconditionFailed for a stale If-Match on delete")
	}
	if err := s.Delete("sel", sd.ETag()); err != nil {
		t.Fatalf("Delete with the correct ETag: %v", err)
	}
	if _, err := s.Get("sel"); err == nil {
		t.Fatal("document should be gone after Delete")
	}
}

func TestStoreGetGroup(t *testing.T) {
	s := NewStore()
	g := validGroupConfig("sip:alpha@mcx.example.org")
	body, err := g.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if _, err := s.Put(GroupSelector(g.GroupID), AUIDGroup, MIMEGroup, body, "", time.Now()); err != nil {
		t.Fatalf("Put: %v", err)
	}
	back, err := s.GetGroup(g.GroupID)
	if err != nil {
		t.Fatalf("GetGroup: %v", err)
	}
	if back.GroupID != g.GroupID {
		t.Fatalf("GetGroup returned %+v", back)
	}
	if _, err := s.GetGroup("sip:unknown@mcx.example.org"); err == nil {
		t.Fatal("expected NotFound for an unregistered group")
	}
}
