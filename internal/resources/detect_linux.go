package resources

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func detectPlatform(_ context.Context, s *Snapshot) {
	detectProcessLimits(s)
	var cpus unix.CPUSet
	if err := unix.SchedGetaffinity(0, &cpus); err != nil {
		s.warn("CPU affinity unavailable: " + err.Error())
	} else if n := cpus.Count(); n > 0 {
		s.limitCPU(float64(n))
	}
	detectLinux(s, os.ReadFile)
}

// readFile is injectable for realistic procfs and cgroup fixtures.
func detectLinux(s *Snapshot, readFile func(string) ([]byte, error)) {
	mem, err := readFile("/proc/meminfo")
	if err != nil {
		s.warn("memory information unavailable: " + err.Error())
	} else {
		n, err := memTotal(string(mem))
		if err != nil {
			s.warn(err.Error())
		} else {
			limit(&s.MemoryBytes, n)
		}
	}
	groups, err := readFile("/proc/self/cgroup")
	if err != nil {
		s.warn("cgroup membership unavailable: " + err.Error())
		return
	}
	mounts, err := readFile("/proc/self/mountinfo")
	if err != nil {
		s.warn("cgroup mounts unavailable: " + err.Error())
		return
	}
	membership := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(groups)), "\n") {
		if line == "" { continue }
		p := strings.SplitN(line, ":", 3)
		if len(p) != 3 || !filepath.IsAbs(p[2]) || filepath.Clean(p[2]) != p[2] {
			s.warn("unrecognized cgroup membership")
			continue
		}
		if p[0] == "0" && p[1] == "" {
			membership["v2"] = p[2]
		} else {
			for _, name := range strings.Split(p[1], ",") {
				if name == "memory" || name == "cpu" { membership[name] = p[2] }
			}
		}
	}
	seen := make(map[string]bool)
	for _, line := range strings.Split(string(mounts), "\n") {
		left, right, ok := strings.Cut(line, " - ")
		if !ok { continue }
		pre, post := strings.Fields(left), strings.Fields(right)
		if len(pre) < 6 || len(post) < 3 { continue }
		var controllers []string
		switch post[0] {
		case "cgroup2":
			controllers = []string{"v2"}
		case "cgroup":
			controllers = strings.Split(post[2], ",")
		default:
			continue
		}
		root, mount := unescapeMount(pre[3]), unescapeMount(pre[4])
		for _, controller := range controllers {
			group, ok := membership[controller]
			if !ok { continue }
			dir, ok := groupDirectory(root, mount, group)
			if !ok { continue }
			seen[controller] = true
			if root != "/" {
				s.warn("cgroup mount exposes only part of its hierarchy: " + controller)
			}
			// A namespaced v2 root may be a non-root cgroup in the host.
			// The actual hierarchy root has neither memory.max nor cpu.max.
			if controller == "v2" && root == "/" {
				_, memErr := readFile(filepath.Join(mount, "memory.max"))
				_, cpuErr := readFile(filepath.Join(mount, "cpu.max"))
				if memErr == nil || cpuErr == nil {
					s.warn("cgroup v2 namespace may hide stricter ancestor limits")
				}
			}
			if controller == "memory" {
				// memory.stat already accounts for v1 hierarchy policy.
				readV1Memory(s, readFile, dir)
				continue
			}
			// Walk only visible ancestors, including the mounted root.
			for {
				switch controller {
				case "v2":
					if _, v1 := membership["memory"]; !v1 {
						readMemoryLimit(s, readFile, filepath.Join(dir, "memory.max"))
					}
					if _, v1 := membership["cpu"]; !v1 {
						readCPUQuota(s, readFile, dir, true)
					}
				case "cpu":
					readCPUQuota(s, readFile, dir, false)
				}
				if dir == mount { break }
				dir = filepath.Dir(dir)
			}
		}
	}
	for _, controller := range []string{"v2", "memory", "cpu"} {
		if _, ok := membership[controller]; ok && !seen[controller] {
			s.warn("cgroup controller mount not visible: " + controller)
		}
	}
}

func memTotal(data string) (uint64, error) {
	for _, line := range strings.Split(data, "\n") {
		p := strings.Fields(line)
		if len(p) == 0 || p[0] != "MemTotal:" { continue }
		if len(p) != 3 || p[2] != "kB" { break }
		n, err := strconv.ParseUint(p[1], 10, 64)
		if err == nil && n > 0 && n <= math.MaxUint64/1024 {
			return n * 1024, nil
		}
		break
	}
	return 0, fmt.Errorf("invalid or missing MemTotal")
}

func unescapeMount(value string) string {
	return strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\").Replace(value)
}

func groupDirectory(root, mount, group string) (string, bool) {
	if !filepath.IsAbs(root) || !filepath.IsAbs(mount) ||
		filepath.Clean(root) != root || filepath.Clean(mount) != mount {
		return "", false
	}
	rel, err := filepath.Rel(root, group)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return filepath.Join(mount, rel), true
}

func readOptional(s *Snapshot, readFile func(string) ([]byte, error), path string) (string, bool) {
	b, err := readFile(path)
	if err != nil {
		// Controllers may be disabled or absent at the hierarchy root.
		if !errors.Is(err, os.ErrNotExist) {
			s.warn("cannot read " + path + ": " + err.Error())
		}
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

func readMemoryLimit(s *Snapshot, readFile func(string) ([]byte, error), path string) {
	value, ok := readOptional(s, readFile, path)
	if !ok || value == "max" { return }
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		s.warn("invalid memory limit: " + path)
		return
	}
	limit(&s.MemoryBytes, n)
}

func readV1Memory(s *Snapshot, readFile func(string) ([]byte, error), dir string) {
	path := filepath.Join(dir, "memory.stat")
	if value, ok := readOptional(s, readFile, path); ok {
		for _, line := range strings.Split(value, "\n") {
			p := strings.Fields(line)
			if len(p) == 2 && p[0] == "hierarchical_memory_limit" {
				n, err := strconv.ParseUint(p[1], 10, 64)
				if err != nil { s.warn("invalid hierarchical memory limit: " + path) } else { limit(&s.MemoryBytes, n) }
				return
			}
		}
	}
	// Older/missing accounting: retain the visible local ceiling, but
	// do not silently assume it reflects all applicable hierarchy limits.
	s.warn("cgroup v1 hierarchical memory limit unavailable: " + dir)
	readMemoryLimit(s, readFile, filepath.Join(dir, "memory.limit_in_bytes"))
}

func readCPUQuota(s *Snapshot, readFile func(string) ([]byte, error), dir string, v2 bool) {
	var quota, period string
	if v2 {
		value, ok := readOptional(s, readFile, filepath.Join(dir, "cpu.max"))
		if !ok { return }
		p := strings.Fields(value)
		if len(p) != 2 { s.warn("invalid cpu.max: " + dir); return }
		quota, period = p[0], p[1]
		if quota == "max" { return }
	} else {
		value, ok := readOptional(s, readFile, filepath.Join(dir, "cpu.cfs_quota_us"))
		if !ok {
			s.warn("cgroup v1 CPU quota unavailable: " + dir)
			return
		}
		if value == "-1" { return }
		quota = value
		period, ok = readOptional(s, readFile, filepath.Join(dir, "cpu.cfs_period_us"))
		if !ok { s.warn("CPU quota period unavailable: " + dir); return }
	}
	q, qerr := strconv.ParseUint(quota, 10, 64)
	p, perr := strconv.ParseUint(period, 10, 64)
	if qerr != nil || perr != nil || q == 0 || p == 0 {
		s.warn("invalid CPU quota: " + dir)
		return
	}
	s.limitCPU(float64(q) / float64(p))
}
