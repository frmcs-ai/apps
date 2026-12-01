// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import "encoding/base64"

func base64Decode(s string) ([]byte, error) {
	if s == "" {
		return nil, nil
	}
	return base64.StdEncoding.DecodeString(s)
}
