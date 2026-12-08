// Package cgroup probes Linux control-group resource limits and container
// identity for the current process: cgroup v1/v2 CPU and memory limit
// detection, Docker-vs-LXC distinction, container-ID lookup, a TTL cache for
// limit detection, and a ZFS ARC helper for memory accounting.
//
// All probes degrade gracefully on non-Linux hosts: the cgroup and procfs
// files simply fail to open and the functions report "not in a cgroup" /
// zero values.
package cgroup

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/shirou/gopsutil/v4/host"
)

type (
	// Limits holds the detected cgroup resource limits. Fields are -1 when the
	// corresponding limit is absent or unrestricted.
	Limits struct {
		MemoryLimit int64
		MemoryUsage int64
		CPUQuota    int64
		CPUPeriod   int64
		CPUCount    int
	}

	// procCgroup holds the process's cgroup paths from /proc/self/cgroup: one
	// per v1 controller and the v2 "0::" entry.
	procCgroup struct {
		Memory  string
		CPU     string
		Unified string
	}

	// cgroupMount is one cgroup or cgroup2 filesystem from
	// /proc/self/mountinfo. Root is the cgroup path mounted at Point.
	cgroupMount struct {
		Root        string
		Point       string
		Controllers []string
		V2          bool
	}
)

const (
	unrestricted = 9223372036854771712

	// cgroupV1MemoryRoot is the mount point of the cgroup v1 memory controller.
	cgroupV1MemoryRoot = "/sys/fs/cgroup/memory"
)

var (
	// Container ID detection patterns for cgroup v1 and v2
	// cgroup v1: "12:memory:/docker/abc123..." or "12:memory:/kubepods/.../docker/abc123..."
	cgroupV1ContainerPattern = regexp.MustCompile(`/docker/([a-f0-9]{64})`)
	// cgroup v2: "0::/system.slice/docker-abc123.scope"
	cgroupV2ContainerPattern = regexp.MustCompile(`docker-([a-f0-9]{64})\.scope`)

	mountInfoContainerPrefixes = []string{
		"/containers/",
		"/overlay-containers/",
		"/vfs-containers/",
		"/btrfs-containers/",
		"/zfs-containers/",
	}

	// IsDockerContainer reports whether the current process is running inside a
	// Docker or Podman container (as opposed to an LXC container, a VM, or bare metal).
	//
	// The distinction matters for host resource stats: in Docker/Podman the cgroup
	// limits (--cpus / --memory) are artificial constraints set by the operator
	// and should NOT be used as the host resource totals shown in a dashboard.
	// In LXC, by contrast, the cgroup limits represent the real hardware budget
	// assigned to the container — gopsutil reads the host's /proc values which are
	// higher, so the cgroup limits must be applied to show correct figures.
	//
	// Detection: Docker creates /.dockerenv and Podman creates /run/.containerenv
	// inside every container they start. LXC does not. We fall back to a
	// /proc/self/cgroup pattern check as a secondary signal.
	IsDockerContainer = sync.OnceValue(func() bool {
		for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
			if _, err := os.Stat(marker); err == nil {
				return true
			}
		}
		data, err := os.ReadFile("/proc/self/cgroup")
		if err != nil {
			return false
		}
		return containerIDFromCgroup(string(data)) != ""
	})

	// CurrentContainerID detects the current container ID using multiple detection methods.
	// It tries cgroup, mountinfo, and hostname in that order.
	CurrentContainerID = sync.OnceValues(func() (string, error) {
		// Try cgroup first (works on cgroup v1 and cgroupns=host mode)
		if data, err := os.ReadFile("/proc/self/cgroup"); err == nil {
			if id := containerIDFromCgroup(string(data)); id != "" {
				slog.DebugContext(context.Background(), "CurrentContainerID: found via cgroup", "containerId", id)
				return id, nil
			}
		}

		// Try mountinfo (works when cgroup namespace is private)
		if data, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
			if id := containerIDFromMountInfo(string(data)); id != "" {
				slog.DebugContext(context.Background(), "CurrentContainerID: found via mountinfo", "containerId", id)
				return id, nil
			}
		}

		// Try hostname (Docker often sets hostname to container ID)
		if hostname, err := os.Hostname(); err == nil && (len(hostname) == 12 || len(hostname) == 64) && isLowerHex(hostname) {
			slog.DebugContext(context.Background(), "CurrentContainerID: found via hostname", "containerId", hostname)
			return hostname, nil
		}

		return "", errors.New("no container ID found via cgroup, mountinfo, or hostname")
	})
)

// DetectLimits detects the cgroup (v1 or v2) CPU and memory limits applied to
// the current process. It returns an error when the process is not running
// under a cgroup with explicit limits.
func DetectLimits() (*Limits, error) {
	system, role, err := host.Virtualization()
	guest := err == nil && system != "" && strings.EqualFold(role, "guest")

	paths, err := readProcFile("/proc/self/cgroup", parseProcCgroup)
	mounts, _ := readProcFile("/proc/self/mountinfo", parseCgroupMounts) // unresolved paths fall back to the hierarchy roots

	if _, statErr := os.Stat("/sys/fs/cgroup/cgroup.controllers"); statErr == nil {
		limits := detectCgroupV2Limits(cmp.Or(resolveCgroupDir(mounts, "", paths.Unified), "/sys/fs/cgroup"))
		if !guest && !isFiniteLimit(limits.MemoryLimit) && limits.CPUCount < 0 {
			return nil, errors.New("not running in a cgroup")
		}
		return limits, nil
	}

	if err != nil {
		if !guest {
			return nil, errors.New("not running in a cgroup")
		}
		return &Limits{
			MemoryLimit: -1,
			MemoryUsage: -1,
			CPUQuota:    -1,
			CPUPeriod:   -1,
			CPUCount:    -1,
		}, err
	}

	memoryDir := cmp.Or(resolveCgroupDir(mounts, "memory", paths.Memory), filepath.Join(cgroupV1MemoryRoot, paths.Memory))
	cpuDirs := func() []string {
		if dir := resolveCgroupDir(mounts, "cpu", paths.CPU); dir != "" {
			return []string{dir}
		}
		dirs := make([]string, 0, 3)
		for _, base := range []string{"/sys/fs/cgroup/cpu,cpuacct", "/sys/fs/cgroup/cpu", "/sys/fs/cgroup/cpuacct"} {
			dirs = append(dirs, filepath.Join(base, paths.CPU))
		}
		return dirs
	}()
	quota := readCgroupV1CPUControllerInt64(cpuDirs, "cpu.cfs_quota_us")
	period := readCgroupV1CPUControllerInt64(cpuDirs, "cpu.cfs_period_us")

	limits := &Limits{
		MemoryLimit: func() int64 {
			memLimit, limitErr := readCgroupInt64(filepath.Join(memoryDir, "memory.limit_in_bytes"), false)
			if limitErr != nil || memLimit >= unrestricted {
				return -1
			}
			return memLimit
		}(),
		// memory.usage_in_bytes includes reclaimable page cache; subtract
		// total_inactive_file (from memory.stat) to match `docker stats`.
		MemoryUsage: readCgroupMemoryUsage(memoryDir, "memory.usage_in_bytes", "total_inactive_file", false),
		CPUQuota:    quota,
		CPUPeriod:   period,
		CPUCount:    cpuCount(quota, period),
	}
	if !guest && !isFiniteLimit(limits.MemoryLimit) && limits.CPUCount < 0 {
		return nil, errors.New("not running in a cgroup")
	}
	return limits, nil
}

// parseProcCgroup reads /proc/self/cgroup content and returns the path of the
// memory and cpu v1 controllers and of the v2 hierarchy. Controllers are
// matched exactly, so cpuset does not count as cpu; cpuacct is used for cpu
// when no cpu entry exists.
func parseProcCgroup(r io.Reader) (procCgroup, error) {
	var memory, cpu, cpuacct, unified string
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		parts := strings.SplitN(scanner.Text(), ":", 3)
		if len(parts) != 3 {
			continue
		}
		if parts[0] == "0" && parts[1] == "" {
			unified = cmp.Or(unified, parts[2])
			continue
		}
		for controller := range strings.SplitSeq(parts[1], ",") {
			switch controller {
			case "memory":
				memory = cmp.Or(memory, parts[2])
			case "cpu":
				cpu = cmp.Or(cpu, parts[2])
			case "cpuacct":
				cpuacct = cmp.Or(cpuacct, parts[2])
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return procCgroup{}, fmt.Errorf("error scanning cgroup file: %w", err)
	}
	if memory == "" && cpu == "" && cpuacct == "" && unified == "" {
		return procCgroup{}, errors.New("cgroup path not found")
	}
	return procCgroup{
		Memory:  memory,
		CPU:     cmp.Or(cpu, cpuacct),
		Unified: unified,
	}, nil
}

// parseCgroupMounts reads /proc/self/mountinfo content and returns its cgroup
// and cgroup2 mounts.
func parseCgroupMounts(r io.Reader) ([]cgroupMount, error) {
	var mounts []cgroupMount
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		// id parent major:minor root point options [optional...] - fstype source superoptions
		fields := strings.Fields(scanner.Text())
		dash := slices.Index(fields, "-")
		if dash < 6 || dash+3 >= len(fields) {
			continue
		}
		switch fields[dash+1] {
		case "cgroup2":
			mounts = append(mounts, cgroupMount{
				Root:  fields[3],
				Point: fields[4],
				V2:    true,
			})
		case "cgroup":
			mounts = append(mounts, cgroupMount{
				Root:        fields[3],
				Point:       fields[4],
				Controllers: strings.Split(fields[dash+3], ","),
			})
		}
	}
	return mounts, scanner.Err()
}

// resolveCgroupDir maps a cgroup path from /proc/self/cgroup onto the mounted
// directory holding it by stripping the mount's root from the path, as runc
// does. controller selects a v1 hierarchy; an empty controller selects
// cgroup2. It returns "" when no mount contains path, including paths the
// kernel shows above the cgroup namespace root ("/../x").
func resolveCgroupDir(mounts []cgroupMount, controller, path string) string {
	if path == "" || slices.Contains(strings.Split(path, "/"), "..") {
		return ""
	}
	for _, m := range mounts {
		if (controller == "" && !m.V2) || (controller != "" && !slices.Contains(m.Controllers, controller)) {
			continue
		}
		rel, err := filepath.Rel(m.Root, path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		return filepath.Join(m.Point, rel)
	}
	return ""
}

// readProcFile opens path and parses it with parse.
func readProcFile[T any](path string, parse func(io.Reader) (T, error)) (T, error) {
	file, err := os.Open(path)
	if err != nil {
		var zero T
		return zero, err
	}
	defer func() { _ = file.Close() }()
	return parse(file)
}

// ZFSARCReclaimable returns the number of bytes of ZFS ARC (Adaptive
// Replacement Cache) that the kernel counts as used memory but that can be
// reclaimed under memory pressure.
//
// The kernel accounts ZFS ARC as used and excludes it from /proc/meminfo's
// MemAvailable, so gopsutil's Used (= Total - MemAvailable) counts the whole
// ARC as used. Tools like btop/htop instead treat ARC as reclaimable cache. We
// subtract the reclaimable portion so dashboards do not over-report usage
// on ZFS hosts.
//
// The arcstats file only exists when the ZFS kernel module is loaded, so the
// open fails cheaply on non-ZFS systems (including macOS dev machines) and this
// returns 0 there.
func ZFSARCReclaimable() uint64 {
	reclaimable, err := readProcFile("/proc/spl/kstat/zfs/arcstats", func(r io.Reader) (uint64, error) {
		return parseARCStats(r), nil
	})
	if err != nil {
		return 0
	}
	return reclaimable
}

func detectCgroupV2Limits(dir string) *Limits {
	cpuMax, err := os.ReadFile(filepath.Join(dir, "cpu.max"))
	parts := strings.Fields(string(cpuMax))
	quota := func() int64 {
		if err != nil || len(parts) < 2 || parts[0] == "max" {
			return -1
		}
		q, quotaErr := strconv.ParseInt(parts[0], 10, 64)
		if quotaErr != nil {
			return -1
		}
		return q
	}()
	period := func() int64 {
		if err != nil || len(parts) < 2 {
			return -1
		}
		p, periodErr := strconv.ParseInt(parts[1], 10, 64)
		if periodErr != nil {
			return -1
		}
		return p
	}()

	return &Limits{
		MemoryLimit: func() int64 {
			memLimit, limitErr := readCgroupInt64(filepath.Join(dir, "memory.max"), true)
			if limitErr != nil || memLimit == unrestricted {
				return -1
			}
			return memLimit
		}(),
		// memory.current includes reclaimable page cache; subtract inactive_file
		// to match what `docker stats` reports as usage.
		MemoryUsage: readCgroupMemoryUsage(dir, "memory.current", "inactive_file", true),
		CPUQuota:    quota,
		CPUPeriod:   period,
		CPUCount:    cpuCount(quota, period),
	}
}

func cpuCount(quota, period int64) int {
	if quota <= 0 || period <= 0 {
		return -1
	}
	return max(int((quota+period-1)/period), 1)
}

func readCgroupMemoryUsage(dir, usageFile, statKey string, allowMax bool) int64 {
	memUsage, err := readCgroupInt64(filepath.Join(dir, usageFile), allowMax)
	if err != nil {
		return -1
	}
	inactiveFile, statErr := readMemoryStatValue(filepath.Join(dir, "memory.stat"), statKey)
	if statErr != nil {
		return memUsage
	}
	return max(memUsage-inactiveFile, 0)
}

func readCgroupInt64(path string, allowMax bool) (int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}

	content := strings.TrimSpace(string(data))
	if allowMax && content == "max" {
		return unrestricted, nil
	}

	return strconv.ParseInt(content, 10, 64)
}

// readMemoryStatValue reads a single "key value" line from a cgroup memory.stat
// file and returns the value for the given key.
func readMemoryStatValue(path, key string) (int64, error) {
	return readProcFile(path, func(r io.Reader) (int64, error) {
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) == 0 || fields[0] != key {
				continue
			}
			if len(fields) != 2 {
				return 0, fmt.Errorf("invalid %q entry in %s", key, path)
			}
			return strconv.ParseInt(fields[1], 10, 64)
		}
		if err := scanner.Err(); err != nil {
			return 0, err
		}
		return 0, fmt.Errorf("key %q not found in %s", key, path)
	})
}

func isFiniteLimit(value int64) bool {
	return value > 0 && value < unrestricted
}

func readCgroupV1CPUControllerInt64(dirs []string, filename string) int64 {
	for _, dir := range dirs {
		if value, err := readCgroupInt64(filepath.Join(dir, filename), false); err == nil {
			return value
		}
	}

	return -1
}

// parseARCStats parses the kstat-format arcstats content and returns the
// reclaimable ARC size in bytes: max(size-c_min, 0). The ARC cannot shrink
// below c_min, so only the portion above c_min is genuinely reclaimable — a
// slightly more conservative choice than btop's full-size treatment, which is
// the right call for a "used" metric.
//
// Each kstat row is "name type data"; the value is the third column.
func parseARCStats(r io.Reader) uint64 {
	var size, cMin uint64
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 3 {
			continue
		}
		switch fields[0] {
		case "size":
			if v, err := strconv.ParseUint(fields[2], 10, 64); err == nil {
				size = v
			}
		case "c_min":
			if v, err := strconv.ParseUint(fields[2], 10, 64); err == nil {
				cMin = v
			}
		}
	}
	if err := scanner.Err(); err != nil {
		slog.ErrorContext(context.Background(), "failed to parse ARC stats", "error", err)
	}
	if size <= cMin {
		return 0
	}
	return size - cMin
}

func containerIDFromCgroup(data string) string {
	if matches := cgroupV1ContainerPattern.FindStringSubmatch(data); len(matches) >= 2 {
		return matches[1]
	}
	if matches := cgroupV2ContainerPattern.FindStringSubmatch(data); len(matches) >= 2 {
		return matches[1]
	}

	// Podman places containers in libpod-<64-hex>.scope (systemd) or libpod-<64-hex> (cgroupfs),
	// while pods use libpod-pod-<64-hex>.slice and conmon uses libpod-conmon-<64-hex>.scope.
	for line := range strings.SplitSeq(data, "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 3)
		if len(parts) != 3 {
			continue
		}
		for segment := range strings.SplitSeq(parts[2], "/") {
			after, ok := strings.CutPrefix(segment, "libpod-")
			if !ok {
				continue
			}
			candidate := strings.TrimSuffix(after, ".scope")
			if len(candidate) == 64 && isLowerHex(candidate) {
				return candidate
			}
		}
	}
	return ""
}

func containerIDFromMountInfo(data string) string {
	var fallback string
	for line := range strings.SplitSeq(data, "\n") {
		if _, after, ok := strings.Cut(line, "/docker/containers/"); ok {
			if id, _, _ := strings.Cut(after, "/"); len(id) >= 12 {
				return id[:min(len(id), 64)]
			}
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		id := containerIDFromMountRoot(fields[3])
		if id == "" {
			continue
		}
		// In Podman pods, /etc/hosts and /etc/resolv.conf can come from the infra
		// container, while /run/.containerenv always belongs to this container.
		if fields[4] == "/run/.containerenv" {
			return id
		}
		fallback = cmp.Or(fallback, id)
	}
	return fallback
}

func containerIDFromMountRoot(root string) string {
	// TrueNAS SCALE mounts Docker's data-root on its own ZFS dataset (/containers/<64-hex>/...),
	// and Podman's containers/storage places runtime files under /<driver>-containers/<64-hex>/userdata/...
	for _, prefix := range mountInfoContainerPrefixes {
		if _, after, ok := strings.Cut(root, prefix); ok {
			candidate, _, _ := strings.Cut(after, "/")
			if len(candidate) == 64 && isLowerHex(candidate) {
				return candidate
			}
		}
	}
	return ""
}

func isLowerHex(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
