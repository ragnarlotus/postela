package resources

import (
	"context"
	"os"
	"strings"
	"testing"
)

func linuxFixture(t *testing.T, data map[string]string) Snapshot {
	t.Helper()
	s := Snapshot{LogicalCPUs: 8, CPUCapacity: 8, GoMaxProcs: 8}
	detectLinux(&s, func(path string) ([]byte, error) {
		if v, ok := data[path]; ok { return []byte(v), nil }
		return nil, os.ErrNotExist
	})
	return s
}

func TestLinuxV2NestedLimits(t *testing.T) {
	s := linuxFixture(t, map[string]string{
		"/proc/meminfo": "MemTotal: 16777216 kB\n",
		"/proc/self/cgroup": "0::/services/postela\n",
		"/proc/self/mountinfo": "31 20 0:28 / /sys/fs/cgroup rw - cgroup2 cgroup rw\n",
		"/sys/fs/cgroup/services/postela/memory.max": "max\n",
		"/sys/fs/cgroup/services/memory.max": "536870912\n",
		"/sys/fs/cgroup/services/postela/cpu.max": "150000 100000\n",
		"/sys/fs/cgroup/services/cpu.max": "50000 100000\n",
	})
	if s.MemoryBytes == nil || *s.MemoryBytes != 536870912 || s.CPUCapacity != 0.5 || len(s.Warnings) != 0 {
		t.Fatalf("unexpected detected limits: %+v", s)
	}
}

func TestLinuxV2NamespacedRoot(t *testing.T) {
	s := linuxFixture(t, map[string]string{
		"/proc/meminfo": "MemTotal: 16777216 kB",
		"/proc/self/cgroup": "0::/\n",
		"/proc/self/mountinfo": "31 20 0:28 / /sys/fs/cgroup rw - cgroup2 cgroup rw",
		"/sys/fs/cgroup/memory.max": "268435456",
		"/sys/fs/cgroup/cpu.max": "max 100000",
	})
	if s.MemoryBytes == nil || *s.MemoryBytes != 268435456 || s.CPUCapacity != 8 || len(s.Warnings) == 0 {
		t.Fatalf("namespace ceiling or visibility warning missing: %+v", s)
	}
}

func TestLinuxV1SplitControllers(t *testing.T) {
	s := linuxFixture(t, map[string]string{
		"/proc/meminfo": "MemTotal: 4194304 kB",
		"/proc/self/cgroup": "3:memory:/tenant/postela\n2:cpu,cpuacct:/tenant/postela\n",
		"/proc/self/mountinfo": "31 20 0:28 /tenant /cg/memory rw - cgroup cgroup rw,memory\n32 20 0:29 / /cg/cpu rw - cgroup cgroup rw,cpu,cpuacct",
		"/cg/memory/postela/memory.stat": "cache 0\nhierarchical_memory_limit 1073741824",
		"/cg/cpu/tenant/postela/cpu.cfs_quota_us": "-1",
		"/cg/cpu/tenant/cpu.cfs_quota_us": "200000",
		"/cg/cpu/tenant/cpu.cfs_period_us": "100000",
		"/cg/cpu/cpu.cfs_quota_us": "-1",
	})
	if s.MemoryBytes == nil || *s.MemoryBytes != 1073741824 || s.CPUCapacity != 2 || len(s.Warnings) == 0 {
		t.Fatalf("unexpected v1 limits: %+v", s)
	}
}

func TestLinuxMissingAndMalformedLimits(t *testing.T) {
	s := linuxFixture(t, map[string]string{
		"/proc/meminfo": "MemTotal: invalid kB",
		"/proc/self/cgroup": "0::/tenant",
		"/proc/self/mountinfo": "31 20 0:28 / /cg rw - cgroup2 cgroup rw",
		"/cg/tenant/memory.max": "not-a-number",
		"/cg/tenant/cpu.max": "10000 0",
	})
	if s.MemoryBytes != nil || s.CPUCapacity != 8 || len(s.Warnings) != 3 {
		t.Fatalf("malformed limits treated as valid: %+v", s)
	}
	s = linuxFixture(t, map[string]string{
		"/proc/meminfo": "MemTotal: 1024 kB",
		"/proc/self/cgroup": "0::/tenant",
		"/proc/self/mountinfo": "",
	})
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], "not visible") {
		t.Fatalf("invisible controller not reported: %+v", s)
	}
}

func TestLinuxMountRootMapping(t *testing.T) {
	mount := unescapeMount("/cg/my\\040mount")
	if got, ok := groupDirectory("/tenant", mount, "/tenant/postela"); !ok || got != "/cg/my mount/postela" {
		t.Fatalf("unexpected mount mapping: %q, %v", got, ok)
	}
	if _, ok := groupDirectory("/tenant", mount, "/tenant-other/postela"); ok {
		t.Fatal("unrelated group matched mount")
	}
	if _, ok := groupDirectory("/..", mount, "/tenant"); ok {
		t.Fatal("ambiguous namespace root accepted")
	}
}

func TestDetectLinuxRuntime(t *testing.T) {
	s := Detect(context.Background())
	if s.MemoryBytes == nil || *s.MemoryBytes == 0 || s.LogicalCPUs < 1 || s.CPUCapacity <= 0 ||
		s.CPUCapacity > float64(s.LogicalCPUs) || s.GoMaxProcs < 1 {
		t.Fatalf("invalid runtime snapshot: %+v", s)
	}
	t.Logf("memory=%d bytes, logical CPUs=%d, CPU capacity=%g, GOMAXPROCS=%d, warnings=%v",
		*s.MemoryBytes, s.LogicalCPUs, s.CPUCapacity, s.GoMaxProcs, s.Warnings)
}
