// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sakke

import (
	"strings"
	"testing"
)

func TestValidateHealthRejectsGenericCurve(t *testing.T) {
	err := ValidateHealth(Health{Implementation: "generic-bls", ParameterSet: 0, RFC6508AppendixA: true})
	if err == nil || !strings.Contains(err.Error(), "Parameter Set 1") {
		t.Fatalf("generic curve must be rejected: %v", err)
	}
}

func TestValidateHealthRequiresKnownAnswerTest(t *testing.T) {
	err := ValidateHealth(Health{Implementation: "MMT pure-Go RFC 6508", ParameterSet: 1})
	if err == nil || !strings.Contains(err.Error(), "known-answer") {
		t.Fatalf("untested implementation must be rejected: %v", err)
	}
}
