// Package traffic contains byte balance rules independent of time and remote SDKs.
package traffic

import "errors"

var ErrInvalidCounter = errors.New("invalid_traffic_counter")

// Remaining never expires purchased bytes and never subtracts signed negatives.
func Remaining(purchased, used int64) (int64, error) {
	if purchased < 0 || used < 0 {
		return 0, ErrInvalidCounter
	}
	if used >= purchased {
		return 0, nil
	}
	return purchased - used, nil
}
