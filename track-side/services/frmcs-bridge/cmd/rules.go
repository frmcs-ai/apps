// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Declarative rule set: pattern-matches oneM2M container paths,
// filters events by leaf conditions, dispatches to FRMCS service
// endpoints with a templated JSON body.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// RuleSet is the on-disk JSON shape — { "rules": [ ... ] }.
type RuleSet struct {
	Schema string `json:"$schema,omitempty"`
	Rules  []Rule `json:"rules"`
}

// Rule binds a sensor stream (Source) to a downstream FRMCS call (Action).
type Rule struct {
	Name   string `json:"name"`
	Source Source `json:"source"`
	Action Action `json:"action"`
}

// Source selects which container(s) to subscribe to and which events
// to forward.
type Source struct {
	// ContainerPattern uses MQTT-style segments:
	//   - literal segment        - matches exactly
	//   - "+"                    - matches one segment (no capture)
	//   - "+name"                - matches one segment, captured as match[name]
	//   - "#"                    - matches the remaining tail (no capture)
	//   - "#name"                - matches the tail, captured as match[name]
	// Paths are matched relative to the CSE base (without the leading
	// /<cse-base>/<ae-rn>/ prefix).
	ContainerPattern string `json:"container_pattern"`

	// AllOf/AnyOf/Not are evaluated against the notification payload.
	// All are optional — an empty Source matches every event.
	AllOf []Condition `json:"all_of,omitempty"`
	AnyOf []Condition `json:"any_of,omitempty"`
	Not   *Condition  `json:"not,omitempty"`
}

// Condition is a leaf comparison.
type Condition struct {
	Path  string `json:"path"`  // dotted, e.g. "con.celsius"
	Op    string `json:"op"`    // eq, ne, lt, le, gt, ge, in, regex
	Value any    `json:"value"` // scalar, list (for in), or regex string
}

// Action describes the downstream FRMCS call.
type Action struct {
	Service  string         `json:"service"`  // key in -services-map
	Endpoint string         `json:"endpoint"` // e.g. "/advisory"
	Body     map[string]any `json:"body"`     // template values; string leaves are text/template
}

// LoadRules parses a rule file from disk.
func LoadRules(path string) (*RuleSet, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var rs RuleSet
	if err := json.Unmarshal(b, &rs); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	for i := range rs.Rules {
		if err := rs.Rules[i].normalise(); err != nil {
			return nil, fmt.Errorf("rule %q: %w", rs.Rules[i].Name, err)
		}
	}
	return &rs, nil
}

// Validate runs static checks against the loaded rule set: every
// rule has a name, a non-empty container pattern, a valid action
// targeting a known service, and condition operators that the
// evaluator understands.
func (rs *RuleSet) Validate(services map[string]string) []error {
	var errs []error
	seen := map[string]bool{}
	for i, r := range rs.Rules {
		where := fmt.Sprintf("rules[%d]", i)
		if r.Name == "" {
			errs = append(errs, fmt.Errorf("%s: missing name", where))
		} else if seen[r.Name] {
			errs = append(errs, fmt.Errorf("%s: duplicate name %q", where, r.Name))
		}
		seen[r.Name] = true
		if r.Source.ContainerPattern == "" {
			errs = append(errs, fmt.Errorf("%s (%q): empty source.container_pattern", where, r.Name))
		}
		if r.Action.Service == "" {
			errs = append(errs, fmt.Errorf("%s (%q): empty action.service", where, r.Name))
		} else if _, ok := services[r.Action.Service]; !ok && len(services) > 0 {
			errs = append(errs, fmt.Errorf("%s (%q): action.service %q not in -services-map", where, r.Name, r.Action.Service))
		}
		if r.Action.Endpoint == "" || !strings.HasPrefix(r.Action.Endpoint, "/") {
			errs = append(errs, fmt.Errorf("%s (%q): action.endpoint must start with /", where, r.Name))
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
	}
	return errs
}

func (r *Rule) normalise() error {
	r.Source.ContainerPattern = strings.Trim(r.Source.ContainerPattern, "/")
	if r.Action.Body == nil {
		r.Action.Body = map[string]any{}
	}
	return nil
}

// MatchContainer applies the rule's container_pattern to a path and
// returns (true, captures) on match, (false, nil) otherwise. The path
// must be in the same relative form as ContainerPattern (no leading
// slash, no CSE / AE prefix).
func MatchContainer(pattern, path string) (bool, map[string]string) {
	patSegs := splitPath(pattern)
	pathSegs := splitPath(path)
	captures := map[string]string{}
	for i, p := range patSegs {
		// Multi-segment tail.
		if strings.HasPrefix(p, "#") {
			name := strings.TrimPrefix(p, "#")
			tail := strings.Join(pathSegs[i:], "/")
			if name != "" {
				captures[name] = tail
			}
			return true, captures
		}
		if i >= len(pathSegs) {
			return false, nil
		}
		if strings.HasPrefix(p, "+") {
			name := strings.TrimPrefix(p, "+")
			if name != "" {
				captures[name] = pathSegs[i]
			}
			continue
		}
		if p != pathSegs[i] {
			return false, nil
		}
	}
	if len(pathSegs) != len(patSegs) {
		return false, nil
	}
	return true, captures
}

// ParentContainerPattern returns the pattern with its final segment
// removed. Used for bulk discovery — the bridge enumerates Containers
// under the parent then applies the full pattern as a filter.
func ParentContainerPattern(pattern string) string {
	segs := splitPath(strings.Trim(pattern, "/"))
	if len(segs) <= 1 {
		return ""
	}
	return strings.Join(segs[:len(segs)-1], "/")
}

// StaticPrefix returns the longest leading run of literal segments
// from a pattern (everything before the first +/# wildcard). The
// bridge uses this to scope a discovery scan and to validate that
// at least the prefix exists in the CSE.
func StaticPrefix(pattern string) string {
	out := []string{}
	for _, s := range splitPath(strings.Trim(pattern, "/")) {
		if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "#") {
			break
		}
		out = append(out, s)
	}
	return strings.Join(out, "/")
}

func splitPath(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

func (c Condition) validate() error {
	switch c.Op {
	case "eq", "ne", "lt", "le", "gt", "ge", "in", "regex":
	default:
		return fmt.Errorf("unknown op %q", c.Op)
	}
	if c.Path == "" {
		return fmt.Errorf("empty path")
	}
	return nil
}
