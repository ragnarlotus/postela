package resources

import (
	"strconv"
	"strings"
)

// applyRCTL reads numeric rules returned by rctl -ln process:PID.
// Log/notification/signal rules are not allocation-denial ceilings.
func applyRCTL(s *Snapshot, rules string) {
	for _, line := range strings.Split(strings.TrimSpace(rules), "\n") {
		if line == "" { continue }
		p := strings.SplitN(line, ":", 4)
		if len(p) != 4 { s.warn("unrecognized RCTL rule"); continue }
		action, value, ok := strings.Cut(p[3], "=")
		if !ok { s.warn("unrecognized RCTL action"); continue }
		if action != "deny" { continue }
		switch p[2] {
		case "memoryuse", "vmemoryuse", "openfiles", "pcpu":
			amount, _, _ := strings.Cut(value, "/")
			n, err := strconv.ParseUint(amount, 10, 64)
			if err != nil { s.warn("invalid RCTL limit: " + p[2]); continue }
			switch p[2] {
			case "memoryuse": limit(&s.MemoryBytes, n)
			case "vmemoryuse": limit(&s.AddressSpaceBytes, n)
			case "openfiles": limit(&s.OpenFiles, n)
			case "pcpu": s.limitCPU(float64(n) / 100)
			}
		}
	}
}
