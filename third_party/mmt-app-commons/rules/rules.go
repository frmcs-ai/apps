// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package rules is the rule grammar of the railway plane's
// frmcs-bridge (track-side/services/frmcs-bridge, rules.example.json),
// lifted out so every bridge on both planes — sensor events, incidents
// from a traffic-management or CAD system, alert feeds — turns an
// event into calls on the plane's conformant services the same way:
//
//	{ "name": ..., "source": { "topic": "tms/+section/incident",
//	  "all_of": [ {"path": "kind", "op": "eq", "value": "derailment"} ] },
//	  "action": { "service": "advisory-messaging", "endpoint": "/advisory",
//	  "body": { "kind": "critical", "text": "{{.text}} at {{.match.section}}",
//	  "targets": ["fa:trains-on-{{.match.section}}"] } } }
//
// Topic patterns use MQTT-style segments: "+name" captures one segment
// under name, "#tail" captures the rest; captures are available to
// conditions and templates as .match.<name>. Conditions are declarative
// (all_of / any_of / not over {path, op, value}; ops eq ne lt le gt ge
// in regex). Body strings are Go text/template rendered over the event
// data. A rule never actuates by itself: the consumer's fan-out does,
// against the services it maps.
package rules

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"text/template"
)

// Set is a rule file.
type Set struct {
	Schema string `json:"$schema,omitempty"`
	Rules  []Rule `json:"rules"`
}

// Rule is one source → action pair.
type Rule struct {
	Name   string `json:"name"`
	Source Source `json:"source"`
	Action Action `json:"action"`
}

// Source selects the events a rule applies to.
type Source struct {
	Topic string      `json:"topic"` // MQTT-style pattern over the event topic
	AllOf []Condition `json:"all_of,omitempty"`
	AnyOf []Condition `json:"any_of,omitempty"`
	Not   *Condition  `json:"not,omitempty"`
}

// Condition is one leaf comparison.
type Condition struct {
	Path  string `json:"path"`  // dotted path into the event data, e.g. "severity" or "match.section"
	Op    string `json:"op"`    // eq, ne, lt, le, gt, ge, in, regex
	Value any    `json:"value"` // scalar, list (in) or regex string
}

// Action names the service call to make.
type Action struct {
	Service  string         `json:"service"`  // key in the consumer's services map
	Endpoint string         `json:"endpoint"` // e.g. "/advisory"
	Body     map[string]any `json:"body"`     // string leaves are text/template
}

var ops = map[string]bool{"eq": true, "ne": true, "lt": true, "le": true, "gt": true, "ge": true, "in": true, "regex": true}

// Load reads and validates a rule file. services, when non-empty, is
// the consumer's service map: an action naming an unmapped service is
// an error at load time, not a silent skip at event time.
func Load(path string, services map[string]string) (*Set, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("rules: read %s: %w", path, err)
	}
	return Parse(b, services)
}

// Parse is Load over bytes.
func Parse(b []byte, services map[string]string) (*Set, error) {
	var rs Set
	if err := json.Unmarshal(b, &rs); err != nil {
		return nil, fmt.Errorf("rules: parse: %w", err)
	}
	if errs := rs.Validate(services); len(errs) > 0 {
		msgs := make([]string, len(errs))
		for i, e := range errs {
			msgs[i] = e.Error()
		}
		return nil, fmt.Errorf("rules: %s", strings.Join(msgs, "; "))
	}
	return &rs, nil
}

// Validate reports every problem in the set.
func (rs *Set) Validate(services map[string]string) []error {
	var errs []error
	seen := map[string]bool{}
	for i := range rs.Rules {
		r := &rs.Rules[i]
		where := fmt.Sprintf("rules[%d]", i)
		if r.Name == "" {
			errs = append(errs, fmt.Errorf("%s: missing name", where))
		} else if seen[r.Name] {
			errs = append(errs, fmt.Errorf("%s: duplicate name %q", where, r.Name))
		}
		seen[r.Name] = true
		r.Source.Topic = strings.Trim(r.Source.Topic, "/")
		if r.Source.Topic == "" {
			errs = append(errs, fmt.Errorf("%s (%q): empty source.topic", where, r.Name))
		}
		if r.Action.Service == "" {
			errs = append(errs, fmt.Errorf("%s (%q): empty action.service", where, r.Name))
		} else if _, ok := services[r.Action.Service]; !ok && len(services) > 0 {
			errs = append(errs, fmt.Errorf("%s (%q): action.service %q is not a mapped service", where, r.Name, r.Action.Service))
		}
		if !strings.HasPrefix(r.Action.Endpoint, "/") {
			errs = append(errs, fmt.Errorf("%s (%q): action.endpoint must start with /", where, r.Name))
		}
		if r.Action.Body == nil {
			r.Action.Body = map[string]any{}
		}
		for j, c := range r.Source.AllOf {
			if err := c.validate(); err != nil {
				errs = append(errs, fmt.Errorf("%s (%q) all_of[%d]: %w", where, r.Name, j, err))
			}
		}
		for j, c := range r.Source.AnyOf {
			if err := c.validate(); err != nil {
				errs = append(errs, fmt.Errorf("%s (%q) any_of[%d]: %w", where, r.Name, j, err))
			}
		}
		if r.Source.Not != nil {
			if err := r.Source.Not.validate(); err != nil {
				errs = append(errs, fmt.Errorf("%s (%q) not: %w", where, r.Name, err))
			}
		}
		if err := checkTemplates(r.Action.Body); err != nil {
			errs = append(errs, fmt.Errorf("%s (%q) body template: %w", where, r.Name, err))
		}
	}
	return errs
}

func (c Condition) validate() error {
	if c.Path == "" {
		return fmt.Errorf("empty path")
	}
	if !ops[c.Op] {
		return fmt.Errorf("unknown op %q", c.Op)
	}
	if c.Op == "in" {
		if _, ok := c.Value.([]any); !ok {
			return fmt.Errorf("op in needs a list value")
		}
	}
	if c.Op == "regex" {
		s, ok := c.Value.(string)
		if !ok {
			return fmt.Errorf("op regex needs a string value")
		}
		if _, err := regexp.Compile(s); err != nil {
			return fmt.Errorf("regex: %w", err)
		}
	}
	return nil
}

// Match is one rule that applies to an event, with its rendered body.
type Match struct {
	Rule     *Rule
	Captures map[string]string
	Body     map[string]any
}

// Apply evaluates every rule against an event: topic pattern first,
// then the conditions over data (with .match filled from the topic
// captures), then the body templates. data is not modified.
func (rs *Set) Apply(topic string, data map[string]any) ([]Match, error) {
	var out []Match
	for i := range rs.Rules {
		r := &rs.Rules[i]
		ok, caps := MatchTopic(r.Source.Topic, topic)
		if !ok {
			continue
		}
		view := make(map[string]any, len(data)+1)
		for k, v := range data {
			view[k] = v
		}
		m := make(map[string]any, len(caps))
		for k, v := range caps {
			m[k] = v
		}
		view["match"] = m
		view["topic"] = topic
		if !evalSource(r.Source, view) {
			continue
		}
		body, err := render(r.Action.Body, view)
		if err != nil {
			return nil, fmt.Errorf("rules: %q: %w", r.Name, err)
		}
		out = append(out, Match{Rule: r, Captures: caps, Body: body})
	}
	return out, nil
}

// MatchTopic matches an MQTT-style pattern ("+name" one segment,
// "#tail" the rest) against a slash-separated topic.
func MatchTopic(pattern, topic string) (bool, map[string]string) {
	ps := strings.Split(strings.Trim(pattern, "/"), "/")
	ts := strings.Split(strings.Trim(topic, "/"), "/")
	caps := map[string]string{}
	for i, seg := range ps {
		if strings.HasPrefix(seg, "#") {
			if i < len(ts) {
				caps[strings.TrimPrefix(seg, "#")] = strings.Join(ts[i:], "/")
			} else {
				caps[strings.TrimPrefix(seg, "#")] = ""
			}
			return true, caps
		}
		if i >= len(ts) {
			return false, nil
		}
		if strings.HasPrefix(seg, "+") {
			caps[strings.TrimPrefix(seg, "+")] = ts[i]
			continue
		}
		if seg != ts[i] {
			return false, nil
		}
	}
	return len(ps) == len(ts), caps
}

func evalSource(s Source, data map[string]any) bool {
	for _, c := range s.AllOf {
		if !evalCondition(c, data) {
			return false
		}
	}
	if len(s.AnyOf) > 0 {
		hit := false
		for _, c := range s.AnyOf {
			if evalCondition(c, data) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	if s.Not != nil && evalCondition(*s.Not, data) {
		return false
	}
	return true
}

func evalCondition(c Condition, data map[string]any) bool {
	got := Resolve(data, c.Path)
	switch c.Op {
	case "eq":
		return equal(got, c.Value)
	case "ne":
		return !equal(got, c.Value)
	case "lt", "le", "gt", "ge":
		gn, gok := toFloat(got)
		vn, vok := toFloat(c.Value)
		if !gok || !vok {
			return false
		}
		switch c.Op {
		case "lt":
			return gn < vn
		case "le":
			return gn <= vn
		case "gt":
			return gn > vn
		}
		return gn >= vn
	case "in":
		list, _ := c.Value.([]any)
		for _, item := range list {
			if equal(got, item) {
				return true
			}
		}
	case "regex":
		pat, _ := c.Value.(string)
		s, ok := got.(string)
		if !ok {
			return false
		}
		re, err := regexp.Compile(pat)
		return err == nil && re.MatchString(s)
	}
	return false
}

// Resolve walks a dotted path through maps and slices.
func Resolve(root any, path string) any {
	if path == "" {
		return root
	}
	cur := root
	for _, seg := range strings.Split(path, ".") {
		switch x := cur.(type) {
		case map[string]any:
			cur = x[seg]
		case map[string]string:
			cur = x[seg]
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(x) {
				return nil
			}
			cur = x[i]
		default:
			return nil
		}
		if cur == nil {
			return nil
		}
	}
	return cur
}

// checkTemplates parses every string leaf as a template (syntax only:
// the event data is not known at load time).
func checkTemplates(v any) error {
	switch x := v.(type) {
	case string:
		_, err := template.New("body").Option("missingkey=zero").Parse(x)
		return err
	case map[string]any:
		for k, vv := range x {
			if err := checkTemplates(vv); err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
		}
	case []any:
		for i, vv := range x {
			if err := checkTemplates(vv); err != nil {
				return fmt.Errorf("[%d]: %w", i, err)
			}
		}
	}
	return nil
}

func render(body map[string]any, data map[string]any) (map[string]any, error) {
	out, err := renderAny(body, data)
	if err != nil {
		return nil, err
	}
	return out.(map[string]any), nil
}

func renderAny(v any, data map[string]any) (any, error) {
	switch x := v.(type) {
	case string:
		t, err := template.New("body").Option("missingkey=zero").Parse(x)
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		if err := t.Execute(&buf, data); err != nil {
			return nil, err
		}
		return buf.String(), nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, vv := range x {
			rv, err := renderAny(vv, data)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
			out[k] = rv
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, vv := range x {
			rv, err := renderAny(vv, data)
			if err != nil {
				return nil, fmt.Errorf("[%d]: %w", i, err)
			}
			out[i] = rv
		}
		return out, nil
	default:
		return v, nil
	}
}

func equal(a, b any) bool {
	if a == nil || b == nil {
		return a == b
	}
	if as, ok := a.(string); ok {
		if bs, ok := b.(string); ok {
			return as == bs
		}
	}
	if ab, ok := a.(bool); ok {
		if bb, ok := b.(bool); ok {
			return ab == bb
		}
	}
	an, aok := toFloat(a)
	bn, bok := toFloat(b)
	return aok && bok && an == bn
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	}
	return 0, false
}
