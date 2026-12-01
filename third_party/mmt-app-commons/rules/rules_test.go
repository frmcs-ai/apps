// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rules

import (
	"strings"
	"testing"
)

const example = `{"rules":[
 {"name":"derail","source":{"topic":"tms/+section/incident","all_of":[{"path":"kind","op":"eq","value":"derailment"}]},
  "action":{"service":"advisory-messaging","endpoint":"/advisory","body":{"kind":"critical","text":"{{.kind}} at {{.match.section}} ({{.severity}})","targets":["fa:trains-on-{{.match.section}}"]}}},
 {"name":"any-high","source":{"topic":"#all","any_of":[{"path":"severity","op":"in","value":["high","critical"]}],"not":{"path":"kind","op":"eq","value":"test"}},
  "action":{"service":"trackside-warning","endpoint":"/warn","body":{"severity":"{{.severity}}"}}}
]}`

func TestApply(t *testing.T) {
	rs, err := Parse([]byte(example), map[string]string{"advisory-messaging": "http://a", "trackside-warning": "http://w"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := rs.Apply("tms/S12/incident", map[string]any{"kind": "derailment", "severity": "high"})
	if err != nil || len(m) != 2 {
		t.Fatalf("matches %d %v", len(m), err)
	}
	if m[0].Body["text"] != "derailment at S12 (high)" || m[0].Body["targets"].([]any)[0] != "fa:trains-on-S12" {
		t.Fatalf("rendered %v", m[0].Body)
	}
	m, _ = rs.Apply("tms/S12/incident", map[string]any{"kind": "test", "severity": "high"})
	if len(m) != 0 {
		t.Fatalf("not-clause / kind mismatch must skip both rules, got %d", len(m))
	}
	m, _ = rs.Apply("cad/x", map[string]any{"severity": "critical"})
	if len(m) != 1 || m[0].Rule.Name != "any-high" {
		t.Fatalf("wildcard rule: %v", m)
	}
}

func TestValidation(t *testing.T) {
	_, err := Parse([]byte(`{"rules":[{"name":"x","source":{"topic":"a"},"action":{"service":"nope","endpoint":"/e"}}]}`), map[string]string{"a": "b"})
	if err == nil || !strings.Contains(err.Error(), "not a mapped service") {
		t.Fatalf("unmapped service must fail at load: %v", err)
	}
	_, err = Parse([]byte(`{"rules":[{"name":"x","source":{"topic":"a","all_of":[{"path":"p","op":"between","value":1}]},"action":{"service":"a","endpoint":"/e"}}]}`), nil)
	if err == nil || !strings.Contains(err.Error(), "unknown op") {
		t.Fatalf("unknown op must fail: %v", err)
	}
	_, err = Parse([]byte(`{"rules":[{"name":"x","source":{"topic":"a"},"action":{"service":"a","endpoint":"/e","body":{"t":"{{.x"}}}]}`), nil)
	if err == nil || !strings.Contains(err.Error(), "template") {
		t.Fatalf("bad template must fail at load: %v", err)
	}
}

func TestMatchTopic(t *testing.T) {
	ok, caps := MatchTopic("a/+b/c/#rest", "a/x/c/d/e")
	if !ok || caps["b"] != "x" || caps["rest"] != "d/e" {
		t.Fatalf("%v %v", ok, caps)
	}
	if ok, _ := MatchTopic("a/+b", "a/x/y"); ok {
		t.Fatal("length mismatch must not match")
	}
}
