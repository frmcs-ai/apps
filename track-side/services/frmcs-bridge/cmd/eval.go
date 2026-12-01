// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Condition evaluator + body template renderer. Stdlib-only:
// declarative comparisons over a map[string]any, text/template for
// string interpolation in the action body.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"text/template"
)

// EvalSource returns true when the source's combined conditions all
// hold (AllOf), at least one holds (AnyOf), and the Not branch does
// not hold. Empty branches are vacuously satisfied.
func EvalSource(s Source, data map[string]any) bool {
	for _, c := range s.AllOf {
		if !evalCondition(c, data) {
			return false
		}
	}
	if len(s.AnyOf) > 0 {
		any := false
		for _, c := range s.AnyOf {
			if evalCondition(c, data) {
				any = true
				break
			}
		}
		if !any {
			return false
		}
	}
	if s.Not != nil && evalCondition(*s.Not, data) {
		return false
	}
	return true
}

// RenderBody walks the action body and renders any string leaf as a
// Go text/template against data. Non-string leaves pass through.
// Returns a fresh map suitable for json.Marshal.
func RenderBody(body map[string]any, data map[string]any) (map[string]any, error) {
	out, err := renderAny(body, data)
	if err != nil {
		return nil, err
	}
	m, ok := out.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("rendered body is not an object")
	}
	return m, nil
}

func renderAny(v any, data map[string]any) (any, error) {
	switch x := v.(type) {
	case string:
		return renderString(x, data)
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

func renderString(s string, data map[string]any) (string, error) {
	t, err := template.New("body").Option("missingkey=zero").Parse(s)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func evalCondition(c Condition, data map[string]any) bool {
	got := resolvePath(data, c.Path)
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
		case "ge":
			return gn >= vn
		}
	case "in":
		list, ok := c.Value.([]any)
		if !ok {
			return false
		}
		for _, item := range list {
			if equal(got, item) {
				return true
			}
		}
	case "regex":
		pat, ok := c.Value.(string)
		if !ok {
			return false
		}
		s, ok := got.(string)
		if !ok {
			return false
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return false
		}
		return re.MatchString(s)
	}
	return false
}

// resolvePath walks a dotted path. Numeric segments index slices.
// Returns nil when any segment is missing.
func resolvePath(root any, path string) any {
	if path == "" {
		return root
	}
	cur := root
	for _, seg := range splitDotted(path) {
		switch x := cur.(type) {
		case map[string]any:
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

func splitDotted(s string) []string {
	out := []string{}
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '.' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

func equal(a, b any) bool {
	if a == nil || b == nil {
		return a == b
	}
	if as, aok := a.(string); aok {
		if bs, bok := b.(string); bok {
			return as == bs
		}
	}
	if ab, ok := a.(bool); ok {
		if bb, ok2 := b.(bool); ok2 {
			return ab == bb
		}
	}
	an, aok := toFloat(a)
	bn, bok := toFloat(b)
	if aok && bok {
		return an == bn
	}
	return false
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
	case uint:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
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

// parseLabels turns an oneM2M lbl array (["key=value", "key2=value2",
// "freestanding"]) into a map. Entries without '=' map to themselves.
func parseLabels(raw any) map[string]string {
	out := map[string]string{}
	arr, ok := raw.([]any)
	if !ok {
		return out
	}
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			continue
		}
		eq := -1
		for i := 0; i < len(s); i++ {
			if s[i] == '=' {
				eq = i
				break
			}
		}
		if eq > 0 {
			out[s[:eq]] = s[eq+1:]
		} else {
			out[s] = s
		}
	}
	return out
}
