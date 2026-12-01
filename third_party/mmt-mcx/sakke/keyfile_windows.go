// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build windows

package sakke

import (
	"errors"
)

func readMasterSecret(string) ([]byte, error) {
	return nil, errors.New("sakke: Windows master-key loading is disabled until a restrictive NTFS DACL can be verified; use the Linux secret-volume deployment")
}
