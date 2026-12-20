package sysmon

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func readProcFS(dir string, rootPID int, extraPIDs []int, known map[int]rawProcStat) (rawReading, error) {
	var out rawReading

	if raw, err := os.ReadFile(dir + "/stat"); err == nil {
		out.sysTotalTicks, out.sysBusyTicks, _ = parseProcStatCPU(string(raw))
	}
	if raw, err := os.ReadFile(dir + "/meminfo"); err == nil {
		out.memTotalKB, out.memAvailKB = parseMemInfoKB(string(raw))
	}
	if raw, err := os.ReadFile(dir + "/loadavg"); err == nil {
		out.loadAvg = parseLoadAvg(string(raw))
	}

	all := make(map[int]rawProcStat)
	var candidates []int
	if known == nil {
		entries, err := os.ReadDir(dir)
		if err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				pid, convErr := strconv.Atoi(e.Name())
				if convErr != nil || pid <= 0 {
					continue
				}
				candidates = append(candidates, pid)
			}
		}
	} else {
		for pid := range known {
			candidates = append(candidates, pid)
		}
		if _, ok := known[rootPID]; !ok {
			candidates = append(candidates, rootPID)
		}
		for _, pid := range extraPIDs {
			if _, ok := known[pid]; !ok {
				candidates = append(candidates, pid)
			}
		}
	}
	for _, pid := range candidates {
		rawStat, rerr := os.ReadFile(fmt.Sprintf(dir+"/%d/stat", pid))
		if rerr != nil {
			continue
		}
		p, ppid, comm, ticks, started, ok := parsePIDStat(string(rawStat))
		if !ok {
			continue
		}
		all[p] = rawProcStat{pid: p, ppid: ppid, comm: comm, ticks: ticks, startedTicks: started}
	}

	targetPIDs := collectDescendantPIDs(rootPID, all)
	for _, ep := range extraPIDs {
		if ep > 0 {
			targetPIDs[ep] = true
		}
	}

	pageSizeKB := uint64(os.Getpagesize()) / 1024
	if pageSizeKB == 0 {
		pageSizeKB = 4
	}

	out.procs = make(map[int]rawProcStat, len(targetPIDs))
	for pid := range targetPIDs {
		st, ok := all[pid]
		if !ok {
			continue
		}
		if rawStatus, serr := os.ReadFile(fmt.Sprintf(dir+"/%d/status", pid)); serr == nil {
			if rss, rok := parseStatusRSSKB(string(rawStatus)); rok {
				st.rssKB = rss
			}
		}
		if st.rssKB == 0 {
			if rawStatm, merr := os.ReadFile(fmt.Sprintf(dir+"/%d/statm", pid)); merr == nil {
				fields := strings.Fields(string(rawStatm))
				if len(fields) >= 2 {
					if pages, perr := strconv.ParseUint(fields[1], 10, 64); perr == nil {
						st.rssKB = pages * pageSizeKB
					}
				}
			}
		}
		out.procs[pid] = st
	}

	return out, nil
}

// Only called by an active developer recording. Missing counters are unknown.
func readChildWrites(dir string, refs map[int]ProcessRef) map[int]uint64 {
	var out map[int]uint64
	for pid := range refs {
		raw, err := os.ReadFile(dir + "/" + strconv.Itoa(pid) + "/io")
		if err != nil {
			continue
		}
		for line := range strings.SplitSeq(string(raw), "\n") {
			if v, ok := strings.CutPrefix(line, "write_bytes:"); ok {
				n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
				if err == nil {
					if out == nil {
						out = make(map[int]uint64)
					}
					out[pid] = n
				}
				break
			}
		}
	}
	return out
}
func (p *ProcessStats) addWrites(prev, next map[int]uint64) {
	a, ok := prev[p.PID]
	b, valid := next[p.PID]
	if ok && valid && b >= a {
		p.IOIntervals++
		p.WriteBytes += b - a
	}
}

// AvailableMemoryKB reads just the memory counters for allocation preflight.
// Zero indicates that procfs counters are unavailable.
func AvailableMemoryKB() uint64 {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	_, avail := parseMemInfoKB(string(raw))
	return avail
}
