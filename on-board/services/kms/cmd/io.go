// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"bytes"
	"io"
)

// httpBody wraps a byte slice in an io.ReadCloser for http.Request.Body.
func httpBody(b []byte) io.ReadCloser { return io.NopCloser(bytes.NewReader(b)) }

// readAllLimited reads up to max bytes, returning an error if the
// source exceeds that limit. Used to bound untrusted KMS responses.
func readAllLimited(r io.Reader, max int64) ([]byte, error) {
	buf, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) > max {
		return nil, io.ErrShortBuffer
	}
	return buf, nil
}
