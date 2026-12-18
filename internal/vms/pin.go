package vms

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Performance mode: every vCPU gets a hardware thread of its own, whole
// physical cores at a time, and QEMU's other threads stay off them. The
// first core always belongs to the NAS.

// cores lists the physical cores as their hardware threads ([0 8] [1 9] …).
func cores(sys string) [][]int {
	files, _ := filepath.Glob(filepath.Join(sys, "devices/system/cpu/cpu[0-9]*/topology/thread_siblings_list"))
	seen := map[int]bool{}
	var out [][]int
	for _, f := range files {
		b, _ := os.ReadFile(f)
		c := parseList(strings.TrimSpace(string(b)))
		if len(c) == 0 || seen[c[0]] {
			continue
		}
		seen[c[0]] = true
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b []int) int { return a[0] - b[0] })
	return out
}

// parseList reads "0-1,8".
func parseList(s string) []int {
	var out []int
	for _, p := range strings.Split(s, ",") {
		lo, hi, r := strings.Cut(p, "-")
		a, err := strconv.Atoi(lo)
		if err != nil {
			return nil
		}
		b := a
		if r {
			b, _ = strconv.Atoi(hi)
		}
		for ; a <= b; a++ {
			out = append(out, a)
		}
	}
	slices.Sort(out)
	return out
}

// pick chooses hardware threads for n vCPUs from the cores nobody has,
// from the end; host is what is left for everything else.
func pick(all [][]int, taken map[int]bool, n int) (cpus, host []int, err error) {
	for i := len(all) - 1; i >= 0; i-- {
		free := i > 0 && len(cpus) < n && !slices.ContainsFunc(all[i], func(c int) bool { return taken[c] })
		if free {
			cpus = append(cpus, all[i]...)
		}
	}
	if len(cpus) < n {
		return nil, nil, refuse("성능 모드에는 CPU %d개가 비어 있어야 하는데 %d개만 쓸 수 있습니다 (첫 코어는 NAS 가 씁니다) — CPU 수를 줄이거나 성능 모드를 끄세요", n, len(cpus))
	}
	for _, c := range all {
		for _, t := range c {
			if !slices.Contains(cpus, t) && !taken[t] {
				host = append(host, t)
			}
		}
	}
	return cpus[:n], host, nil
}

// choose picks the CPUs for v next to the other running performance VMs.
func (m *Manager) choose(ctx context.Context, v VM) (cpus, host []int, err error) {
	taken := map[int]bool{}
	for _, o := range m.all() {
		if (o.Performance || len(o.Pin) > 0) && o.Name != v.Name && m.state(ctx, o.Name) != "stopped" {
			b, _ := os.ReadFile(filepath.Join(m.run(o.Name), "cpus"))
			for _, c := range parseList(string(b)) {
				taken[c] = true
			}
		}
	}
	return pick(cores(m.Sys), taken, v.CPUs)
}

// pin binds the vCPU threads, then everything else of the process.
func (m *Manager) pin(ctx context.Context, name string, cpus, host []int) error {
	r, err := m.QMP(ctx, filepath.Join(m.run(name), "qmp.sock"), "query-cpus-fast")
	if err != nil {
		return err
	}
	list, _ := r["list"].([]any)
	if len(list) != len(cpus) {
		return fmt.Errorf("%d vCPUs, %d threads", len(cpus), len(list))
	}
	vcpu := map[int]int{}
	for i, x := range list {
		e, _ := x.(map[string]any)
		id, _ := e["thread-id"].(float64)
		vcpu[int(id)] = cpus[i]
	}
	hostSet := set(host)
	for tid := range vcpu { // any thread names its process
		tasks, _ := os.ReadDir(fmt.Sprintf("/proc/%d/task", tid))
		for _, t := range tasks {
			id, _ := strconv.Atoi(t.Name())
			s := hostSet
			if c, ok := vcpu[id]; ok {
				s = set([]int{c})
			}
			if err := unix.SchedSetaffinity(id, s); err != nil && err != unix.ESRCH {
				return err
			}
		}
		break
	}
	b := make([]string, len(cpus))
	for i, c := range cpus {
		b[i] = strconv.Itoa(c)
	}
	return os.WriteFile(filepath.Join(m.run(name), "cpus"), []byte(strings.Join(b, ",")), 0o600)
}

func set(cpus []int) *unix.CPUSet {
	s := &unix.CPUSet{}
	for _, c := range cpus {
		s.Set(c)
	}
	return s
}

// waitUp waits until QEMU answers (it locks the memory first).
func (m *Manager) waitUp(ctx context.Context, name string, d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if m.state(ctx, name) != "stopped" {
			return true
		}
		if r, err := m.Run(ctx, "systemctl", "is-active", "--quiet", unit(name)); err == nil && r.ExitCode != 0 {
			return false // it ended
		}
	}
	return false
}
