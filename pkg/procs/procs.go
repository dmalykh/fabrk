// Package procs tells processes apart. A process id can be used again by another program, its start time cannot.
package procs

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Start returns the start of a process, or an empty text when it is gone. It does not change when the clock does.
func Start(pid int) string {
	if stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
		boot, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
		if ticks := startTicks(string(stat)); ticks != "" {
			return ticks + " " + strings.TrimSpace(string(boot))
		}
	}
	return startTime(pid)
}

// startTicks is the 22nd field of /proc/<pid>/stat. The second one is a name that can have spaces and brackets.
func startTicks(stat string) string {
	const afterName = 19
	fields := strings.Fields(stat[strings.LastIndex(stat, ")")+1:])
	if !strings.Contains(stat, ")") || len(fields) <= afterName {
		return ""
	}
	return fields[afterName]
}

// startTime is what fabrk 0.1 wrote down everywhere. macOS has no /proc, and always has ps.
func startTime(pid int) string {
	program := "ps"
	if _, err := os.Stat("/bin/ps"); err == nil {
		program = "/bin/ps" // PATH can be short in a service
	}
	cmd := exec.Command(program, "-o", "lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

// Describe is the text that Parse reads.
func Describe(pid int) string { return strconv.Itoa(pid) + "\n" + Start(pid) + "\n" }

// Parse returns the process of a text from Describe. It returns ok = false when that process is gone.
func Parse(text string) (pid int, ok bool) {
	first, started, _ := strings.Cut(strings.TrimSpace(text), "\n")
	pid, err := strconv.Atoi(first)
	if err != nil || pid < 1 || started == "" {
		return 0, false
	}
	return pid, Start(pid) == started || startTime(pid) == started
}
