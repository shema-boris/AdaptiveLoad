// Package benchsuite runs the same controlled workloads against each routing strategy.
package benchsuite

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/balancer"
	"github.com/shema-boris/AdaptiveLoad/internal/config"
	"github.com/shema-boris/AdaptiveLoad/internal/loadgen"
	"github.com/shema-boris/AdaptiveLoad/internal/proxy"
)

type Options struct {
	Load        loadgen.Options
	Mock        string
	Output      string
	Repetitions int
}

type workload struct {
	Name     string           `json:"name"`
	Delays   [3]time.Duration `json:"delays_ns"`
	Capacity [3]int           `json:"capacity"`
	Burst    bool             `json:"burst"`
	Fault    string           `json:"fault,omitempty"`
}

var workloads = []workload{
	{Name: "equal", Delays: delays(8, 8, 8)},
	{Name: "slow_backend", Delays: delays(8, 8, 60)},
	{Name: "unequal_capacity", Delays: delays(55, 55, 55), Capacity: [3]int{1, 3, 6}},
	{Name: "terminated", Delays: delays(8, 8, 8), Fault: "terminate"},
	{Name: "bursty", Delays: delays(8, 8, 8), Burst: true},
	{Name: "recovery", Delays: delays(8, 8, 8), Fault: "degrade_restore"},
}

var strategies = []string{balancer.StrategyRoundRobin, balancer.StrategyLeastConnections, balancer.StrategyEWMA}

func delays(a, b, c time.Duration) [3]time.Duration {
	return [3]time.Duration{a * time.Millisecond, b * time.Millisecond, c * time.Millisecond}
}

type trial struct {
	Scenario   string         `json:"scenario"`
	Strategy   string         `json:"strategy"`
	Repetition int            `json:"repetition"`
	Order      int            `json:"strategy_order"`
	ConfigFile string         `json:"proxy_config"`
	Load       loadgen.Result `json:"load"`
	Fault      *faultResult   `json:"fault,omitempty"`
}

func Run(ctx context.Context, options Options) error {
	if err := options.Load.Validate(); err != nil {
		return err
	}
	if options.Repetitions < 5 || options.Repetitions > 100 || options.Load.Duration < 2*time.Second || options.Load.Duration%time.Second != 0 || options.Load.Warmup <= 0 {
		return fmt.Errorf("suite requires 5..100 repetitions, a positive warm-up, and a whole-second duration of at least 2s")
	}
	exe, err := filepath.Abs(options.Mock)
	if err != nil {
		return err
	}
	if _, err := os.Stat(exe); err != nil {
		return err
	}
	if err := os.MkdirAll(options.Output, 0755); err != nil {
		return err
	}
	entries, err := os.ReadDir(options.Output)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return fmt.Errorf("suite output directory must be empty: %s", options.Output)
	}
	if err := writeFile(options.Output, "environment.json", func(w io.Writer) error {
		data := map[string]any{
			"host": hostInfo(), "go_version": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH,
			"logical_cpus_available": runtime.NumCPU(), "gomaxprocs": runtime.GOMAXPROCS(0),
			"go_memory_limit_bytes": debug.SetMemoryLimit(-1), "gogc": os.Getenv("GOGC"),
			"load_concurrency_limit": options.Load.Concurrency, "mock_executable": exe,
			"host_resource_caps":       "no affinity, CPU quota or process memory limit applied by the suite; external caps are unknown",
			"repetitions_per_strategy": options.Repetitions, "workloads": workloads,
			"load_settings": options.Load, "started_at": time.Now().UTC(),
		}
		return loadgen.WriteJSON(w, data)
	}); err != nil {
		return err
	}
	var trials []trial
	for repetition := 0; repetition < options.Repetitions; repetition++ {
		for scenarioIndex, scenario := range workloads {
			for order := range strategies {
				if err := ctx.Err(); err != nil {
					return err
				}
				strategy := strategies[(repetition+scenarioIndex+order)%len(strategies)]
				name := fmt.Sprintf("%02d-%s-%s", repetition+1, scenario.Name, strategy)
				log.Printf("trial %d/%d %s", len(trials)+1, options.Repetitions*len(workloads)*len(strategies), name)
				item, err := runTrial(ctx, options.Load, scenario, strategy, exe, options.Output, name)
				if err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
				item.Repetition, item.Order = repetition+1, order+1
				if err := writeFile(options.Output, name+".json", func(w io.Writer) error { return loadgen.WriteJSON(w, item) }); err != nil {
					return err
				}
				trials = append(trials, item)
			}
		}
	}
	return writeResults(options.Output, trials)
}

type child struct {
	process *os.Process
	done    chan struct{}
}

func startMock(ctx context.Context, exe string, origin url.URL, index int, scenario workload, statusPath string) (*child, error) {
	args := []string{"-listen", origin.Host, "-id", fmt.Sprintf("backend-%d", index+1),
		"-delay", scenario.Delays[index].String(), "-health-delay", "0s",
		"-max-concurrency", strconv.Itoa(scenario.Capacity[index])}
	if statusPath != "" {
		args = append(args, "-health-status-file", statusPath, "-status-file", statusPath)
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &child{process: cmd.Process, done: make(chan struct{})}
	go func() {
		cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

func (p *child) stop() {
	p.process.Kill()
	<-p.done
}

func runTrial(ctx context.Context, options loadgen.Options, scenario workload, strategy, exe, output, name string) (trial, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return trial{}, err
	}
	defer listener.Close()
	view := trial{Scenario: scenario.Name, Strategy: strategy, ConfigFile: name + ".yaml"}

	var origins []url.URL
	var mocks []*child
	var statusPath string
	if scenario.Fault == "degrade_restore" {
		f, err := os.CreateTemp(output, "status-*.txt")
		if err != nil {
			return trial{}, err
		}
		statusPath = f.Name()
		f.Close()
		defer os.Remove(statusPath)
		if err := os.WriteFile(statusPath, []byte("200\n"), 0600); err != nil {
			return trial{}, err
		}
	}
	for i := range 3 {
		reservation, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return trial{}, err
		}
		origin := url.URL{Scheme: "http", Host: reservation.Addr().String()}
		reservation.Close()
		path := ""
		if i == 2 {
			path = statusPath
		}
		p, err := startMock(ctx, exe, origin, i, scenario, path)
		if err != nil {
			return trial{}, err
		}
		defer p.stop()
		mocks = append(mocks, p)
		origins = append(origins, origin)
	}
	if err := writeConfig(output, view.ConfigFile, listener.Addr().String(), origins, strategy); err != nil {
		return trial{}, err
	}
	configuration, err := config.Load(filepath.Join(output, view.ConfigFile))
	if err != nil {
		return trial{}, err
	}
	h := proxy.NewWithRouting(configuration.Backends, configuration.Health, configuration.Routing, configuration.Breaker)
	monitorDone := make(chan struct{})
	go func() {
		h.Monitor(ctx)
		close(monitorDone)
	}()
	// Suppress expected data-plane fault logs in the timing process.
	oldLog := log.Writer()
	log.SetOutput(io.Discard)
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 2 * time.Second}
	serverDone := make(chan struct{})
	go func() {
		srv.Serve(listener)
		close(serverDone)
	}()
	defer func() {
		srv.Close()
		<-serverDone
		cancel()
		<-monitorDone
		h.CloseIdleConnections()
		log.SetOutput(oldLog)
	}()
	if err := waitHealthy(ctx, h, mocks); err != nil {
		return trial{}, err
	}
	options.URL = "http://" + listener.Addr().String() + "/demo"
	options.Burst = scenario.Burst
	fault := newFault(scenario.Fault, mocks[2], statusPath, h)
	var hooks loadgen.Hooks
	if fault != nil {
		// Join the observer before closing the HTTP server or tearing down mocks.
		faultCtx, stopFault := context.WithCancel(ctx)
		defer stopFault()
		hooks.Measure = func(start time.Time) { fault.start(faultCtx, start, options.Duration) }
		hooks.Complete = fault.complete
		view.Load, err = loadgen.Run(ctx, options, hooks)
		stopFault()
		view.Fault = fault.finish()
		if err == nil {
			err = fault.err
		}
	} else {
		view.Load, err = loadgen.Run(ctx, options, hooks)
	}
	return view, err
}

func waitHealthy(ctx context.Context, h *proxy.Handler, children []*child) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		all := true
		for i, b := range h.Snapshot().Backends {
			select {
			case <-children[i].done:
				return fmt.Errorf("mock exited before becoming healthy: %s", b.Origin)
			default:
			}
			all = all && b.Healthy
		}
		if all {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for initial backend health: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func writeConfig(dir, name, listen string, origins []url.URL, strategy string) error {
	return writeFile(dir, name, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "listen: %q\nbackends:\n  - %q\n  - %q\n  - %q\nhealth:\n  interval: 75ms\n  timeout: 100ms\n  failure_threshold: 2\n  success_threshold: 2\nrouting:\n  strategy: %s\n  ewma_alpha: 0.2\n  load_sensitivity: 1\ncircuit_breaker:\n  failure_threshold: 3\n  cooldown: 350ms\n  half_open_limit: 1\n  half_open_successes: 2\n",
			listen, origins[0].String(), origins[1].String(), origins[2].String(), strategy)
		return err
	})
}

func writeFile(dir, name string, encode func(io.Writer) error) error {
	file, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	err = encode(file)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}
