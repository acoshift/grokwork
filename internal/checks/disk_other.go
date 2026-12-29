//go:build !darwin && !linux

package checks

import "errors"

func freeDisk(string) (int64, error) { return 0, errors.New("not known on this system") }
