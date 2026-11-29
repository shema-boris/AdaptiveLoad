package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/benchsuite"
	"github.com/shema-boris/AdaptiveLoad/internal/loadgen"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("loadgen", flag.ContinueOnError)
	var options loadgen.Options
	flags.StringVar(&options.URL, "url", "http://127.0.0.1:8080/demo", "target for a standalone run")
	flags.IntVar(&options.Rate, "rate", 80, "mean offered requests per second")
	flags.IntVar(&options.Concurrency, "concurrency", 32, "maximum outstanding requests")
	flags.DurationVar(&options.Duration, "duration", 2*time.Second, "measurement arrival window")
	flags.DurationVar(&options.Warmup, "warmup", 400*time.Millisecond, "unmeasured warm-up arrival window")
	flags.DurationVar(&options.Timeout, "timeout", 500*time.Millisecond, "per-request timeout, including body")
	flags.BoolVar(&options.Burst, "burst", false, "schedule each second's arrivals in its first half (standalone)")
	jsonPath := flags.String("json", "", "standalone JSON output path")
	csvPath := flags.String("csv", "", "standalone CSV output path")
	mock := flags.String("mock", "./bin/mockserver.exe", "mock server executable for suite")
	out := flags.String("out", "benchmarks/results/latest", "suite output directory (must be new or empty)")
	repetitions := flags.Int("repetitions", 5, "suite repetitions per scenario and strategy (at least five)")
	var suite bool
	if len(args) > 0 && args[0] == "suite" {
		suite, args = true, args[1:]
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	if suite {
		return benchsuite.Run(ctx, benchsuite.Options{Load: options, Mock: *mock, Output: *out, Repetitions: *repetitions})
	}
	if *jsonPath != "" && *csvPath != "" {
		jsonAbs, _ := filepath.Abs(*jsonPath)
		csvAbs, _ := filepath.Abs(*csvPath)
		if jsonAbs == csvAbs {
			return fmt.Errorf("JSON and CSV output paths must differ")
		}
	}
	result, err := loadgen.Run(ctx, options, loadgen.Hooks{})
	if err != nil {
		return err
	}
	if err := write(*jsonPath, func(w io.Writer) error { return loadgen.WriteJSON(w, result) }); err != nil {
		return err
	}
	if *csvPath != "" {
		return write(*csvPath, func(w io.Writer) error { return loadgen.WriteCSV(w, []loadgen.Result{result}, nil) })
	}
	return nil
}

func write(path string, encode func(io.Writer) error) error {
	if path == "" {
		return encode(os.Stdout)
	}
	file, err := os.Create(path)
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
