package metrics

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/prometheus/prompb"
)

const (
	maxConfigBytes = 256 << 10
	maxFiles       = 32
	maxInputs      = 64
	minInterval    = time.Second
	maxInterval    = 24 * time.Hour
)

type Options struct {
	ManagedWorkspace string
	CategrafDir      string
	WriteURL         string
	TokenFile        string
	HostID           string
}

type configFile struct {
	name string
	data []byte
}

type collector struct {
	name             string
	interval, jitter time.Duration
	align            bool
	gather           func() ([]prompb.TimeSeries, error)
}

type localConfig struct {
	categraf []configFile
	hash     [32]byte
}

// Runner owns Categraf collectors in either local directory mode or control-plane managed mode.
type Runner struct {
	opts         Options
	logger       *slog.Logger
	write        func(context.Context, []prompb.TimeSeries) error
	pollInterval time.Duration
	managed      managedCollector
}

// New constructs a Categraf metrics runner.
// When CategrafDir and WriteURL are both empty, the runner operates in zero-config managed mode
// and pushes collected metrics directly to each registered workspace's control plane.
func New(opts Options, logger *slog.Logger) (*Runner, error) {
	if logger == nil {
		logger = slog.Default()
	}
	var writeFn func(context.Context, []prompb.TimeSeries) error
	if opts.WriteURL != "" {
		w, err := newWriter(opts.WriteURL, opts.TokenFile)
		if err != nil {
			return nil, err
		}
		writeFn = w.write
	}
	if opts.CategrafDir != "" {
		if opts.ManagedWorkspace != "" {
			return nil, errors.New("configure either local Categraf inputs or one managed workspace")
		}
		if writeFn == nil {
			return nil, errors.New("local Categraf inputs require write_url")
		}
	}
	return &Runner{opts: opts, logger: logger, write: writeFn, pollInterval: 5 * time.Second}, nil
}

// Run keeps the last valid collector configuration active when a reload fails.
func (r *Runner) Run(ctx context.Context) {
	if r.opts.CategrafDir == "" {
		r.runManaged(ctx)
		return
	}
	var active, attempted [32]byte
	var hasAttempt bool
	var lastReadError string
	stop := func() {}
	defer func() { stop() }()
	ticker := time.NewTicker(r.pollInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		snapshot, err := loadLocal(r.opts)
		switch {
		case err != nil:
			if lastReadError != err.Error() {
				r.logger.Warn("metrics_config_read_failed", "error", err)
			}
			lastReadError = err.Error()
		case !hasAttempt || snapshot.hash != attempted:
			lastReadError = ""
			attempted, hasAttempt = snapshot.hash, true
			if snapshot.hash != active {
				jobs, err := prepare(snapshot)
				if err != nil {
					r.logger.Warn("metrics_config_rejected", "error", err)
				} else {
					stop()
					if ctx.Err() != nil {
						return
					}
					active = snapshot.hash
					stop = r.startWithWriter(ctx, jobs, r.write)
					r.logger.Info("metrics_config_applied", "inputs", len(jobs), "revision", fmt.Sprintf("%x", active[:8]))
				}
			}
		default:
			lastReadError = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *Runner) startWithWriter(ctx context.Context, jobs []collector, writeFn func(context.Context, []prompb.TimeSeries) error) func() {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	// Limit collection concurrency without allowing overlapping runs of any input.
	slots := make(chan struct{}, 4)
	for _, job := range jobs {
		wg.Go(func() {
			timer := time.NewTimer(0)
			defer timer.Stop()
			var lastError string
			for {
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
				select {
				case <-ctx.Done():
					return
				case slots <- struct{}{}:
				}
				started := time.Now()
				if ctx.Err() != nil {
					<-slots
					return
				}
				series, err := gatherSafely(job)
				if err == nil && len(series) > 0 && ctx.Err() == nil {
					err = labelSeries(series, job.name, r.opts.HostID)
					if err == nil && writeFn != nil {
						err = writeFn(ctx, series)
					}
				}
				<-slots
				if err != nil {
					if ctx.Err() == nil && err.Error() != lastError {
						r.logger.Warn("metrics_input_failed", "input", job.name, "error", err)
					}
					lastError = err.Error()
				} else if lastError != "" {
					r.logger.Info("metrics_input_recovered", "input", job.name)
					lastError = ""
				}
				timer.Reset(nextDelay(job, started))
			}
		})
	}
	return func() { cancel(); wg.Wait() }
}

func gatherSafely(job collector) (series []prompb.TimeSeries, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("input panicked during collection")
		}
	}()
	return job.gather()
}

func nextDelay(job collector, started time.Time) time.Duration {
	var next time.Time
	if job.align {
		next = started.Truncate(job.interval).Add(job.interval)
	} else {
		next = started.Add(job.interval)
	}
	if job.jitter > 0 {
		next = next.Add(rand.N(job.jitter))
	}
	if delay := time.Until(next); delay > 0 {
		return delay
	}
	return job.interval
}

func prepare(c localConfig) ([]collector, error) {
	jobs, err := prepareCategraf(c.categraf)
	if err != nil {
		return nil, err
	}
	if len(jobs) == 0 || len(jobs) > maxInputs {
		return nil, fmt.Errorf("configure between 1 and %d metrics inputs", maxInputs)
	}
	return jobs, nil
}

func loadLocal(opts Options) (localConfig, error) {
	var c localConfig
	if opts.CategrafDir != "" {
		root := opts.CategrafDir
		conf, err := readLocal(filepath.Join(root, "config.toml"))
		if err != nil {
			return c, err
		}
		c.categraf = []configFile{{name: "config.toml", data: conf}}
		entries, err := os.ReadDir(root)
		if err != nil {
			return c, err
		}
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasPrefix(name, "input.") {
				continue
			}
			if !entry.IsDir() {
				return c, fmt.Errorf("%s must be a directory", name)
			}
			files, err := loadFiles(filepath.Join(root, name), ".toml")
			if err != nil {
				return c, err
			}
			for _, f := range files {
				c.categraf = append(c.categraf, configFile{name: filepath.Join(name, f.name), data: f.data})
			}
			if len(c.categraf) > maxFiles {
				return c, errors.New("too many Categraf configuration files")
			}
		}
	}
	h := sha256.New()
	fmt.Fprintf(h, "%d:", len(c.categraf))
	for _, file := range c.categraf {
		fmt.Fprintf(h, "%d:%s%d:", len(file.name), file.name, len(file.data))
		h.Write(file.data)
	}
	h.Sum(c.hash[:0])
	return c, nil
}

func loadFiles(path, suffix string) ([]configFile, error) {
	stat, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !stat.IsDir() {
		data, err := readLocal(path)
		if err != nil {
			return nil, err
		}
		return []configFile{{name: filepath.Base(path), data: data}}, nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	var files []configFile
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), suffix) {
			continue
		}
		if len(files) == maxFiles {
			return nil, fmt.Errorf("too many %s files in %s", suffix, path)
		}
		data, err := readLocal(filepath.Join(path, entry.Name()))
		if err != nil {
			return nil, err
		}
		files = append(files, configFile{name: entry.Name(), data: data})
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no %s files in %s", suffix, path)
	}
	return files, nil
}

func readLocal(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err == nil && len(b) > maxConfigBytes {
		err = fmt.Errorf("%s exceeds %d bytes", path, maxConfigBytes)
	}
	return b, err
}
