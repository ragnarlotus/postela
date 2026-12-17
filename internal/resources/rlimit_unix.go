//go:build linux || freebsd

package resources

import (
	"fmt"

	"golang.org/x/sys/unix"
)

func detectProcessLimits(s *Snapshot) {
	for _, resource := range []struct {
		id int
		name string
		dst **uint64
	}{
		{unix.RLIMIT_NOFILE, "RLIMIT_NOFILE", &s.OpenFiles},
		{unix.RLIMIT_AS, "RLIMIT_AS", &s.AddressSpaceBytes},
	} {
		var r unix.Rlimit
		if err := unix.Getrlimit(resource.id, &r); err != nil {
			s.warn(fmt.Sprintf("%s unavailable: %v", resource.name, err))
			continue
		}
		if r.Cur != unix.RLIM_INFINITY {
			limit(resource.dst, uint64(r.Cur))
		}
	}
}
