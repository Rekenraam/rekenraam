//go:build ignore

// Prints the CPU capacity Go test binaries see, once per backend gate (#94).
// scripts/test-backend.sh runs it with the toolchain that compiles the tests,
// in the same environment, so the reported GOMAXPROCS is the one the test
// processes get: GOMAXPROCS from the environment when set, otherwise Go's own
// choice from the CPU affinity mask and any cgroup CPU limit.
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
