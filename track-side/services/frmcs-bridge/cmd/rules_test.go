// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestMatchContainer(t *testing.T) {
	cases := []struct {
		name        string
		pattern     string
		path        string
		wantOK      bool
		wantCapture map[string]string
	}{
		{
			name:    "literal exact",
			pattern: "wayside/hotbox/site-1/temp",
			path:    "wayside/hotbox/site-1/temp",
			wantOK:  true, wantCapture: map[string]string{},
		},
		{
			name:    "literal mismatch on last segment",
			pattern: "wayside/hotbox/site-1/temp",
			path:    "wayside/hotbox/site-1/humidity",
			wantOK:  false,
		},
		{
			name:    "plus captures named segment",
			pattern: "wayside/hotbox/+site/temp",
			path:    "wayside/hotbox/site-42/temp",
			wantOK:  true, wantCapture: map[string]string{"site": "site-42"},
		},
		{
			name:    "anonymous plus does not capture",
			pattern: "wayside/hotbox/+/temp",
			path:    "wayside/hotbox/site-42/temp",
			wantOK:  true, wantCapture: map[string]string{},
		},
		{
			name:    "plus does not match across segments",
			pattern: "wayside/+x",
			path:    "wayside/foo/bar",
			wantOK:  false,
		},
		{
			name:    "hash captures tail",
			pattern: "wayside/#rest",
			path:    "wayside/hotbox/site-42/temp",
			wantOK:  true, wantCapture: map[string]string{"rest": "hotbox/site-42/temp"},
		},
		{
			name:    "leading/trailing slashes normalised",
			pattern: "/wayside/hotbox/+s/temp/",
			path:    "wayside/hotbox/s1/temp",
			wantOK:  true, wantCapture: map[string]string{"s": "s1"},
		},
		{
			name:    "shorter path fails",
			pattern: "wayside/hotbox/+s/temp",
			path:    "wayside/hotbox/s1",
			wantOK:  false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotOK, gotCap := MatchContainer(tc.pattern, tc.path)
			if gotOK != tc.wantOK {
				t.Fatalf("ok = %v, want %v", gotOK, tc.wantOK)
			}
			if tc.wantOK && !reflect.DeepEqual(gotCap, tc.wantCapture) {
				t.Fatalf("captures = %v, want %v", gotCap, tc.wantCapture)
			}
		})
	}
}

func TestStaticPrefixAndParent(t *testing.T) {
	cases := []struct {
		pattern    string
		wantPrefix string
		wantParent string
	}{
		{"wayside/hotbox/+s/temp", "wayside/hotbox", "wayside/hotbox/+s"},
		{"wayside/hotbox/site-1/temp", "wayside/hotbox/site-1/temp", "wayside/hotbox/site-1"},
		{"+x/y", "", "+x"},
		{"single", "single", ""},
	}
	for _, tc := range cases {
		t.Run(tc.pattern, func(t *testing.T) {
			if got := StaticPrefix(tc.pattern); got != tc.wantPrefix {
				t.Errorf("StaticPrefix = %q, want %q", got, tc.wantPrefix)
			}
			if got := ParentContainerPattern(tc.pattern); got != tc.wantParent {
				t.Errorf("ParentContainerPattern = %q, want %q", got, tc.wantParent)
			}
		})
	}
}

func TestEvalSourceAllOf(t *testing.T) {
	src := Source{
		AllOf: []Condition{
			{Path: "con.celsius", Op: "gt", Value: 100.0},
			{Path: "con.label", Op: "eq", Value: "hotbox"},
		},
	}
	data := map[string]any{
		"con": map[string]any{"celsius": 118.0, "label": "hotbox"},
	}
	if !EvalSource(src, data) {
		t.Fatal("want true")
	}
	data["con"].(map[string]any)["celsius"] = 99.9
	if EvalSource(src, data) {
		t.Fatal("want false on celsius < 100")
	}
}

func TestEvalSourceAnyOf(t *testing.T) {
	src := Source{
		AnyOf: []Condition{
			{Path: "con.fault", Op: "eq", Value: true},
			{Path: "con.heater_temp_c", Op: "lt", Value: -10.0},
		},
	}
	t.Run("first hit", func(t *testing.T) {
		if !EvalSource(src, map[string]any{"con": map[string]any{"fault": true, "heater_temp_c": 5.0}}) {
			t.Fatal("want true")
		}
	})
	t.Run("second hit", func(t *testing.T) {
		if !EvalSource(src, map[string]any{"con": map[string]any{"fault": false, "heater_temp_c": -25.0}}) {
			t.Fatal("want true")
		}
	})
	t.Run("neither", func(t *testing.T) {
		if EvalSource(src, map[string]any{"con": map[string]any{"fault": false, "heater_temp_c": 5.0}}) {
			t.Fatal("want false")
		}
	})
}

func TestEvalSourceNot(t *testing.T) {
	not := Condition{Path: "con.silent", Op: "eq", Value: true}
	src := Source{Not: &not}
	if !EvalSource(src, map[string]any{"con": map[string]any{"silent": false}}) {
		t.Fatal("want true when not-condition false")
	}
	if EvalSource(src, map[string]any{"con": map[string]any{"silent": true}}) {
		t.Fatal("want false when not-condition true")
	}
}

func TestEvalOperators(t *testing.T) {
	data := map[string]any{"v": 5.0, "s": "hello"}
	cases := []struct {
		c    Condition
		want bool
	}{
		{Condition{"v", "eq", 5.0}, true},
		{Condition{"v", "ne", 5.0}, false},
		{Condition{"v", "lt", 6.0}, true},
		{Condition{"v", "le", 5.0}, true},
		{Condition{"v", "gt", 4.0}, true},
		{Condition{"v", "ge", 5.0}, true},
		{Condition{"v", "in", []any{1.0, 5.0, 9.0}}, true},
		{Condition{"v", "in", []any{1.0, 2.0}}, false},
		{Condition{"s", "regex", "^hel"}, true},
		{Condition{"s", "regex", "^bye"}, false},
		{Condition{"missing.path", "eq", "x"}, false},
	}
	for _, tc := range cases {
		if got := evalCondition(tc.c, data); got != tc.want {
			t.Errorf("%+v -> %v, want %v", tc.c, got, tc.want)
		}
	}
}

func TestEvalNumericCoercion(t *testing.T) {
	// JSON unmarshal yields float64; integers in literal Go config
	// may come through as int. Both must compare equal.
	c := Condition{"v", "eq", 5}
	if !evalCondition(c, map[string]any{"v": 5.0}) {
		t.Fatal("int vs float64 should compare equal via toFloat")
	}
}

func TestEvalJSONNumber(t *testing.T) {
	// Verify json.Number coercion works (used when the body is
	// parsed with UseNumber()).
	dec := json.NewDecoder(jsonReader(`{"v": 7}`))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatal(err)
	}
	if !evalCondition(Condition{"v", "gt", 5.0}, m) {
		t.Fatal("json.Number gt should work")
	}
}

func TestRenderBody(t *testing.T) {
	body := map[string]any{
		"kind":    "critical",
		"text":    "Hot axle at {{.match.site}} ({{.con.celsius}} C)",
		"targets": []any{"fa:trains-{{.labels.section}}"},
		"meta": map[string]any{
			"event":  "{{.event}}",
			"static": "literal",
		},
		"number_pass_through": 7,
	}
	data := map[string]any{
		"con":    map[string]any{"celsius": 118.0},
		"match":  map[string]any{"site": "site-42"},
		"labels": map[string]any{"section": "S12"},
		"event":  3,
	}
	got, err := RenderBody(body, data)
	if err != nil {
		t.Fatal(err)
	}
	if got["text"] != "Hot axle at site-42 (118 C)" {
		t.Errorf("text = %q", got["text"])
	}
	targets := got["targets"].([]any)
	if targets[0] != "fa:trains-S12" {
		t.Errorf("targets[0] = %v", targets[0])
	}
	meta := got["meta"].(map[string]any)
	if meta["event"] != "3" {
		t.Errorf("meta.event = %q", meta["event"])
	}
	if got["number_pass_through"] != 7 {
		t.Errorf("number pass-through broken: %v", got["number_pass_through"])
	}
}

func TestRulesValidate(t *testing.T) {
	rs := &RuleSet{Rules: []Rule{
		{
			Name:   "ok",
			Source: Source{ContainerPattern: "a/+x/c"},
			Action: Action{Service: "svc", Endpoint: "/x"},
		},
		{
			Name:   "missing pattern",
			Source: Source{},
			Action: Action{Service: "svc", Endpoint: "/x"},
		},
		{
			Name:   "bad op",
			Source: Source{ContainerPattern: "y", AllOf: []Condition{{Path: "p", Op: "wat", Value: 1}}},
			Action: Action{Service: "svc", Endpoint: "/x"},
		},
		{
			Name:   "unknown service",
			Source: Source{ContainerPattern: "z"},
			Action: Action{Service: "nope", Endpoint: "/x"},
		},
		{
			Name:   "ok", // duplicate
			Source: Source{ContainerPattern: "a"},
			Action: Action{Service: "svc", Endpoint: "/x"},
		},
	}}
	for i := range rs.Rules {
		_ = rs.Rules[i].normalise()
	}
	errs := rs.Validate(map[string]string{"svc": "http://localhost"})
	if len(errs) < 4 {
		t.Fatalf("expected at least 4 errors, got %d: %v", len(errs), errs)
	}
}

func TestLoadRulesExample(t *testing.T) {
	rs, err := LoadRules("../rules.example.json")
	if err != nil {
		t.Skipf("rules.example.json not reachable in test context: %v", err)
	}
	if len(rs.Rules) == 0 {
		t.Fatal("example file should have rules")
	}
	services := map[string]string{
		"advisory-messaging": "http://x",
		"trackside-warning":  "http://y",
		"pis":                "http://z",
	}
	if errs := rs.Validate(services); len(errs) != 0 {
		t.Fatalf("example rules should validate: %v", errs)
	}
}

func jsonReader(s string) *jsonStringReader { return &jsonStringReader{s: s} }

type jsonStringReader struct {
	s string
	i int
}

func (r *jsonStringReader) Read(p []byte) (int, error) {
	if r.i >= len(r.s) {
		return 0, errEOFTest
	}
	n := copy(p, r.s[r.i:])
	r.i += n
	return n, nil
}

var errEOFTest = errEOFType{}

type errEOFType struct{}

func (errEOFType) Error() string { return "EOF" }
