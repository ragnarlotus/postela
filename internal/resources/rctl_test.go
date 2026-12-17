package resources

import "testing"

func TestRCTLApplicableLimits(t *testing.T) {
	s := Snapshot{LogicalCPUs: 8, CPUCapacity: 8}
	limit(&s.MemoryBytes, 16<<30)
	limit(&s.OpenFiles, 4096)
	applyRCTL(&s, "jail:mail:memoryuse:deny=536870912/jail\n"+
		"user:1001:memoryuse:deny=268435456/user\n"+
		"jail:mail:pcpu:deny=150/jail\n"+
		"process:12:openfiles:deny=1024/process\n"+
		"loginclass:daemon:vmemoryuse:deny=2147483648/process\n"+
		"jail:mail:memoryuse:log=100/jail\n")
	if *s.MemoryBytes != 268435456 || s.CPUCapacity != 1.5 || *s.OpenFiles != 1024 ||
		s.AddressSpaceBytes == nil || *s.AddressSpaceBytes != 2147483648 || len(s.Warnings) != 0 {
		t.Fatalf("unexpected RCTL limits: %+v", s)
	}
}

func TestRCTLUnknownLimit(t *testing.T) {
	s := Snapshot{CPUCapacity: 8}
	applyRCTL(&s, "jail:mail:memoryuse:deny=invalid/jail\n")
	if s.MemoryBytes != nil || len(s.Warnings) != 1 {
		t.Fatal("invalid limit accepted")
	}
}
