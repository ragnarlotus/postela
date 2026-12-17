//go:build !linux && !freebsd

package resources

import "context"

func detectPlatform(_ context.Context, s *Snapshot) {
	s.warn("resource limit detection is not implemented for this platform")
}
