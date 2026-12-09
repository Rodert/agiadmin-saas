package alerting

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// readHost samples the API host. Linux containers are the deployment
// target; on other systems the /proc fields stay empty (nil percent)
// instead of failing the snapshot.
func readHost() HostStats {
	stats := HostStats{CPUCores: runtime.NumCPU(), DiskPath: "/"}
	if pct, ok := cpuPercent(); ok {
		stats.CPUPercent = &pct
	}
	if load, err := os.ReadFile("/proc/loadavg"); err == nil {
		stats.Load1, stats.Load5, stats.Load15 = parseLoadAvg(string(load))
	}
	if mem, err := os.ReadFile("/proc/meminfo"); err == nil {
		total, available := parseMemInfo(string(mem))
		stats.MemTotalBytes = total
		if total > 0 && available <= total {
			stats.MemUsedBytes = total - available
			pct := float64(stats.MemUsedBytes) / float64(total) * 100
			stats.MemPercent = &pct
		}
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(stats.DiskPath, &fs); err == nil && fs.Blocks > 0 {
		stats.DiskTotalByte = fs.Blocks * uint64(fs.Bsize)
		stats.DiskUsedBytes = (fs.Blocks - fs.Bfree) * uint64(fs.Bsize)
		pct := float64(stats.DiskUsedBytes) / float64(stats.DiskTotalByte) * 100
		stats.DiskPercent = &pct
	}
	return stats
}

// cpuPercent samples /proc/stat twice 100ms apart; a since-boot
// average would hide current saturation.
func cpuPercent() (float64, bool) {
	first, ok := readCPUTimes()
	if !ok {
		return 0, false
	}
	time.Sleep(100 * time.Millisecond)
	second, ok := readCPUTimes()
	if !ok {
		return 0, false
	}
	return cpuPercentBetween(first, second)
}

type cpuTimes struct{ total, idle uint64 }

func readCPUTimes() (cpuTimes, bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTimes{}, false
	}
	return parseCPUStat(string(data))
}

// parseCPUStat parses the aggregate "cpu" line of /proc/stat:
// user nice system idle iowait irq softirq steal ...
func parseCPUStat(content string) (cpuTimes, bool) {
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || fields[0] != "cpu" {
			continue
		}
		var times cpuTimes
		for i, field := range fields[1:] {
			value, err := strconv.ParseUint(field, 10, 64)
			if err != nil {
				return cpuTimes{}, false
			}
			times.total += value
			if i == 3 || i == 4 { // idle + iowait
				times.idle += value
			}
		}
		return times, times.total > 0
	}
	return cpuTimes{}, false
}

func cpuPercentBetween(first, second cpuTimes) (float64, bool) {
	total := second.total - first.total
	if total == 0 || second.idle < first.idle {
		return 0, false
	}
	busy := total - (second.idle - first.idle)
	return float64(busy) / float64(total) * 100, true
}

func parseLoadAvg(content string) (load1, load5, load15 *float64) {
	fields := strings.Fields(content)
	values := make([]*float64, 3)
	for i := 0; i < 3 && i < len(fields); i++ {
		if value, err := strconv.ParseFloat(fields[i], 64); err == nil {
			v := value
			values[i] = &v
		}
	}
	return values[0], values[1], values[2]
}

// parseMemInfo returns MemTotal and MemAvailable in bytes.
func parseMemInfo(content string) (total, available uint64) {
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total = value * 1024
		case "MemAvailable:":
			available = value * 1024
		}
	}
	return total, available
}
