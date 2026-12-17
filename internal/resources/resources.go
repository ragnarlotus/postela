// Package resources detects runtime resource ceilings without choosing
// application sizing policies.
package resources

import (
	"context"
	"runtime"
)

// Snapshot describes observed ceilings, not currently free or reserved
// resources. Shared cgroup/RCTL budgets are not exclusive to Postela.
// Nil limits are not observed finite limits; consult Warnings before sizing.
type Snapshot struct {
	MemoryBytes *uint64
	LogicalCPUs int
	CPUCapacity float64
	GoMaxProcs int
	OpenFiles *uint64
	AddressSpaceBytes *uint64
	Warnings []string
}

// Detect samples the current process environment without modifying its
// limits. Detection is separate from application sizing and benchmarking.
func Detect(ctx context.Context) Snapshot {
	s := Snapshot{
		LogicalCPUs: runtime.NumCPU(),
		GoMaxProcs: runtime.GOMAXPROCS(0),
	}
	s.CPUCapacity = float64(s.LogicalCPUs)
	detectPlatform(ctx, &s)
	return s
}

func (s *Snapshot) warn(message string) {
	s.Warnings = append(s.Warnings, message)
}

func limit(dst **uint64, n uint64) {
	if *dst == nil || n < **dst {
		*dst = &n
	}
}

func (s *Snapshot) limitCPU(quota float64) {
	if quota < s.CPUCapacity {
		s.CPUCapacity = quota
	}
}
