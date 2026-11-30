//go:build ignore

// Prints the CPU capacity Go test binaries see, once per backend gate
// (https://github.com/Rekenraam/rekenraam/issues/94).
// scripts/test-backend.sh runs it from backend/ with the same go launcher and
// environment as the tests, so the reported GOMAXPROCS is the one the test
// processes start with: GOMAXPROCS from the environment when set, otherwise
// Go's default from the CPU affinity mask and any cgroup CPU quota. The line
// is a snapshot of that setting, not of the quota itself: Go rounds a quota up
// and counts it as at least two (runtime adjustCgroupGOMAXPROCS), so a one-CPU
// and a two-CPU quota both print gomaxprocs=2 on a wider affinity mask.
package main

import (
	"bufio"
	"fmt"
	"os"
	"runtime"
	"strings"
)

func main() {
	fmt.Printf("Go runtime capacity: cpus=%d gomaxprocs=%d model=%q go=%s %s/%s\n",
		runtime.NumCPU(), runtime.GOMAXPROCS(0), cpuModel(), runtime.Version(), runtime.GOOS, runtime.GOARCH)
}

// cpuModel reads the first model name from /proc/cpuinfo. Other platforms
// report "unknown"; the gate runs on Linux in CI and on the measurement hosts.
func cpuModel() string {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return "unknown"
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		key, value, ok := strings.Cut(scanner.Text(), ":")
		if ok && strings.TrimSpace(key) == "model name" {
			return strings.TrimSpace(value)
		}
	}
	return "unknown"
}
