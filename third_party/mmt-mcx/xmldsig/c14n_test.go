// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xmldsig

import (
	"strings"
	"testing"
)

func TestCanonicalise_SortsAttributes(t *testing.T) {
	in := []byte(`<Root xmlns="urn:test" b="2" a="1"/>`)
	got, err := Canonicalise(in)
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	// Attributes sorted; namespaces first.
	want := `<Root xmlns="urn:test" a="1" b="2"></Root>`
	if s != want {
		t.Fatalf("got  %q\nwant %q", s, want)
	}
}

func TestCanonicalise_DropsComments(t *testing.T) {
	in := []byte(`<R xmlns="urn:t"><!-- comment -->text</R>`)
	got, err := Canonicalise(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "comment") {
		t.Fatalf("comment not stripped: %s", got)
	}
}

func TestCanonicalise_InheritedNamespace(t *testing.T) {
	in := []byte(`<R xmlns="urn:t"><Child><Leaf/></Child></R>`)
	got, err := Canonicalise(in)
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	// xmlns only on root; children inherit.
	if strings.Count(s, `xmlns="urn:t"`) != 1 {
		t.Fatalf("namespace declared more than once:\n%s", s)
	}
	// Leaf emitted as open/close, not self-closing.
	if !strings.Contains(s, "<Leaf></Leaf>") {
		t.Fatalf("self-closing tag not normalised: %s", s)
	}
}

func TestCanonicalise_AttributeEscaping(t *testing.T) {
	in := []byte(`<R xmlns="urn:t" v='a&amp;b"c&#xA;d'/>`)
	got, err := Canonicalise(in)
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	// & → &amp;, " → &quot;, LF → &#xA;.
	if !strings.Contains(s, `v="a&amp;b&quot;c&#xA;d"`) {
		t.Fatalf("attribute escaping wrong:\n%s", s)
	}
}

func TestCanonicalise_PrefixedNamespace(t *testing.T) {
	in := []byte(`<r:Root xmlns:r="urn:r"><r:Child/></r:Root>`)
	got, err := Canonicalise(in)
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	// Prefix preserved, xmlns:r declared on root.
	if !strings.Contains(s, `xmlns:r="urn:r"`) {
		t.Fatalf("namespace prefix not declared: %s", s)
	}
}
