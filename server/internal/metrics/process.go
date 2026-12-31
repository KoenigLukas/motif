package metrics

import (
	"os"
	"runtime/metrics"
	"strconv"
	"strings"
	"time"
)

// clockTicks is USER_HZ, which Linux fixes at 100 for programs.
const clockTicks = 100

// cpuWindow is the least time between the two reads that give the use of the
// processor; a read within it repeats the last answer.
const cpuWindow = 5 * time.Second

type cpuSample struct {
	at      time.Time
	seconds float64
}

// Process is what the operating system and Go say about the server process.
type Process struct {
	// ResidentBytes is the memory the process holds; on a system without
	// /proc, what Go took from the system.
	ResidentBytes int64
	// CPUSeconds is the processor time used since the start; 0 without /proc.
	CPUSeconds float64
	HeapBytes  int64 // live and not yet swept objects
	GoBytes    int64 // all memory Go took from the system
	Goroutines int64
	GCCycles   int64
}

// runtimeSamples are read without stopping the program (runtime/metrics).
var runtimeSamples = [...]string{
	"/memory/classes/heap/objects:bytes", "/memory/classes/total:bytes", "/sched/goroutines:goroutines", "/gc/cycles/total:gc-cycles",
}

// ReadProcess reads the numbers of this process.
func ReadProcess() Process {
	var s [len(runtimeSamples)]metrics.Sample
	for i, name := range runtimeSamples {
		s[i].Name = name
	}
	metrics.Read(s[:])
	value := func(i int) int64 {
		if s[i].Value.Kind() != metrics.KindUint64 {
			return 0
		}
		return int64(s[i].Value.Uint64()) // #nosec G115 -- sizes and counts far below 2^63.
	}
	p := Process{HeapBytes: value(0), GoBytes: value(1), Goroutines: value(2), GCCycles: value(3)}
	p.ResidentBytes = p.GoBytes
	if b, err := os.ReadFile("/proc/self/statm"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 1 {
			if pages, err := strconv.ParseInt(f[1], 10, 64); err == nil {
				p.ResidentBytes = pages * int64(os.Getpagesize())
			}
		}
	}
	if b, err := os.ReadFile("/proc/self/stat"); err == nil {
		p.CPUSeconds = cpuSeconds(string(b))
	}
	return p
}

// cpuSeconds reads user and system time from /proc/<pid>/stat. The program's
// name, the second field, may hold blanks, so counting starts behind it.
func cpuSeconds(stat string) float64 {
	f := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	if len(f) < 13 {
		return 0
	}
	user, err1 := strconv.ParseFloat(f[11], 64)
	system, err2 := strconv.ParseFloat(f[12], 64)
	if err1 != nil || err2 != nil {
		return 0
	}
	return (user + system) / clockTicks
}

// CPUPercent returns the use of the processor between the read before and p,
// where 100 is one core, and whether two reads exist yet.
func (m *Metrics) CPUPercent(p Process) (float64, bool) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	switch passed := now.Sub(m.cpuBefore.at); {
	case m.cpuBefore.at.IsZero():
		m.cpuBefore = cpuSample{now, p.CPUSeconds}
	case passed >= cpuWindow:
		m.cpuPercent = max(0, (p.CPUSeconds-m.cpuBefore.seconds)/passed.Seconds()*100)
		m.cpuBefore = cpuSample{now, p.CPUSeconds}
	}
	return max(0, m.cpuPercent), m.cpuPercent >= 0
}
