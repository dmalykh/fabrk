// Package procs tells processes apart. A process id can be used again by another program, its start time cannot.
package procs

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Start returns the start time of a process, or an empty text when it is gone.
func Start(pid int) string {
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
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
	if err != nil || pid <= 1 || started == "" {
		return 0, false
	}
	return pid, Start(pid) == started
}
