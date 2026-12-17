package resources

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

func detectPlatform(ctx context.Context, s *Snapshot) {
	detectProcessLimits(s)
	if n, err := unix.SysctlUint64("hw.physmem"); err != nil || n == 0 {
		s.warn("hw.physmem unavailable or invalid")
	} else {
		limit(&s.MemoryBytes, n)
	}
	// Go's logical CPU count is sampled separately from any RCTL CPU rule.
	// Query the rules applicable to this process (including jail/user/class).
	if enabled, err := unix.SysctlRaw("kern.racct.enable"); err == nil && len(enabled) > 0 {
		disabled := true
		for _, b := range enabled { if b != 0 { disabled = false } }
		if disabled { return }
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/rctl", "-ln", "process:"+strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		s.warn("RCTL limits unavailable; system ceilings may exceed jail or user allocations: " + err.Error())
		return
	}
	applyRCTL(s, string(out))
}
