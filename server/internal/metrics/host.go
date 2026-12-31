package metrics

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Host is what the machine says about itself. In a container /proc and /sys
// still tell of the whole machine. A zero value was not to be had.
type Host struct {
	Cores int
	// CPUBusy and CPUAll are the times of all cores since the start, in
	// seconds.
	CPUBusy, CPUAll         float64
	MemoryUsed, MemoryTotal int64
	DiskUsed, DiskTotal     int64
	// Temperature is that of the warmest sensor of the processor in Celsius.
	Temperature float64
	Started     time.Time
}

// ReadHost reads the numbers of the machine; dir is a folder on the disk whose
// space counts.
func ReadHost(dir string) Host { return readHost("/", dir) }

func readHost(root, dir string) Host {
	read := func(path string) string {
		b, err := os.ReadFile(filepath.Join(root, path)) //nolint:gosec // fixed paths under /proc and /sys
		if err != nil {
			return ""
		}
		return string(b)
	}
	h := Host{Cores: runtime.NumCPU()}
	h.cpu(read("proc/stat"))
	h.memory(read("proc/meminfo"))
	h.DiskUsed, h.DiskTotal = disk(dir)
	zones, _ := filepath.Glob(filepath.Join(root, "sys/class/thermal/thermal_zone*"))
	for _, z := range zones {
		zone := strings.TrimPrefix(z, root)
		kind := strings.ToLower(read(filepath.Join(zone, "type")))
		// "cpu-thermal" on a Raspberry Pi, "x86_pkg_temp" on Intel.
		if !strings.Contains(kind, "cpu") && !strings.Contains(kind, "x86_pkg") && !strings.Contains(kind, "soc") {
			continue
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(read(filepath.Join(zone, "temp"))), 64); err == nil && v > 0 && v < 150_000 {
			h.Temperature = max(h.Temperature, v/1000)
		}
	}
	return h
}

// cpu reads the first line of /proc/stat (user nice system idle iowait irq
// softirq steal, in ticks) and the time of the start.
func (h *Host) cpu(stat string) {
	for line := range strings.Lines(stat) {
		f := strings.Fields(line)
		if len(f) > 8 && f[0] == "cpu" {
			for i, x := range f[1:9] {
				v, err := strconv.ParseFloat(x, 64)
				if err != nil {
					h.CPUBusy, h.CPUAll = 0, 0
					break
				}
				h.CPUAll += v / clockTicks
				if i != 3 && i != 4 { // idle and waiting for a disk
					h.CPUBusy += v / clockTicks
				}
			}
		}
		if len(f) == 2 && f[0] == "btime" {
			if s, err := strconv.ParseInt(f[1], 10, 64); err == nil {
				h.Started = time.Unix(s, 0)
			}
		}
	}
}

func (h *Host) memory(info string) {
	value := map[string]int64{}
	for line := range strings.Lines(info) {
		if f := strings.Fields(line); len(f) > 1 {
			if kb, err := strconv.ParseInt(f[1], 10, 64); err == nil {
				value[f[0]] = kb * 1024
			}
		}
	}
	if total, free := value["MemTotal:"], value["MemAvailable:"]; total > 0 && free > 0 {
		h.MemoryTotal, h.MemoryUsed = total, max(0, total-free)
	}
}

// Write writes the numbers of the machine.
func (h Host) Write(t *Text) {
	if h.CPUAll > 0 {
		t.Family("motif_host_cpu_seconds_total", "counter", "Time of all cores of the machine.")
		t.Sample("motif_host_cpu_seconds_total", h.CPUBusy, "mode", "busy")
		t.Sample("motif_host_cpu_seconds_total", h.CPUAll, "mode", "all")
	}
	for _, g := range []struct {
		name, help string
		value      float64
	}{
		{"motif_host_memory_used_bytes", "Memory of the machine that programs hold.", float64(h.MemoryUsed)},
		{"motif_host_memory_bytes", "Memory of the machine.", float64(h.MemoryTotal)},
		{"motif_host_disk_used_bytes", "Used space of the disk with motif's data.", float64(h.DiskUsed)},
		{"motif_host_disk_bytes", "Size of the disk with motif's data.", float64(h.DiskTotal)},
		{"motif_host_temperature_celsius", "Temperature of the processor.", h.Temperature},
	} {
		if g.value > 0 {
			t.Single(g.name, "gauge", g.help, g.value)
		}
	}
}

// HostCPUPercent returns how busy the machine was between the read before and
// h, where 100 is all its cores, and whether two reads exist yet.
func (m *Metrics) HostCPUPercent(h Host) (float64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	busy, all := h.CPUBusy-m.hostBefore.CPUBusy, h.CPUAll-m.hostBefore.CPUAll
	switch {
	case h.CPUAll == 0:
		return 0, false
	case m.hostBefore.CPUAll == 0:
		m.hostBefore = h
	case all >= cpuWindow.Seconds()*float64(max(1, h.Cores)):
		m.hostPercent = min(100, max(0, 100*busy/all))
		m.hostBefore = h
	}
	return max(0, m.hostPercent), m.hostPercent >= 0 && !math.IsNaN(m.hostPercent)
}
