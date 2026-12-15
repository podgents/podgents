package metrics

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/prometheus/prompb"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const managedLease = 2 * time.Minute

type workspaceSlot struct {
	desired   *v1.CollectorConfig
	attempted *v1.CollectorConfig
	expires   time.Time
	status    v1.CollectorStatus
	writerKey string
	writer    *controlPlaneWriter
	writeFn   func(context.Context, []prompb.TimeSeries) error
	stop      func()
}

type managedCollector struct {
	mu    sync.Mutex
	slots map[string]*workspaceSlot
}

func (r *Runner) acceptsWorkspace(workspace string) bool {
	if workspace == "" {
		return false
	}
	if r.opts.ManagedWorkspace != "" {
		return workspace == r.opts.ManagedWorkspace
	}
	return r.opts.CategrafDir == ""
}

func (r *Runner) slotLocked(workspace string) *workspaceSlot {
	if r.managed.slots == nil {
		r.managed.slots = map[string]*workspaceSlot{}
	}
	slot := r.managed.slots[workspace]
	if slot == nil {
		slot = &workspaceSlot{
			status: v1.CollectorStatus{State: "idle"},
			stop:   func() {},
		}
		r.managed.slots[workspace] = slot
	}
	return slot
}

// RegisterWorkspace binds a control-plane metrics writer for an enrolled workspace when no external sink is configured.
func (r *Runner) RegisterWorkspace(workspace, controlPlaneURL, machineToken, machineID string) {
	if !r.acceptsWorkspace(workspace) || controlPlaneURL == "" || machineToken == "" {
		return
	}
	key := strings.TrimRight(strings.TrimSpace(controlPlaneURL), "/") + "\x00" + strings.TrimSpace(machineToken) + "\x00" + strings.TrimSpace(machineID)
	var replaced *controlPlaneWriter
	r.managed.mu.Lock()
	slot := r.slotLocked(workspace)
	if r.write == nil && (slot.writer == nil || slot.writerKey != key) {
		replaced = slot.writer
		cpw := newControlPlaneWriter(controlPlaneURL, machineToken, machineID)
		slot.writer = cpw
		slot.writerKey = key
		slot.writeFn = cpw.write
	}
	r.managed.mu.Unlock()
	if replaced != nil {
		replaced.close()
	}
}

// UnregisterWorkspace stops metrics collection for a revoked or unenrolled workspace.
func (r *Runner) UnregisterWorkspace(workspace string) {
	r.managed.mu.Lock()
	slot := r.managed.slots[workspace]
	if slot != nil {
		delete(r.managed.slots, workspace)
	}
	r.managed.mu.Unlock()
	if slot != nil {
		if slot.stop != nil {
			slot.stop()
		}
		if slot.writer != nil {
			slot.writer.close()
		}
	}
}

// Report returns the daemon's current collector status for a workspace heartbeat.
func (r *Runner) Report(workspace string) *v1.CollectorStatus {
	if !r.acceptsWorkspace(workspace) {
		return nil
	}
	r.managed.mu.Lock()
	defer r.managed.mu.Unlock()
	slot := r.slotLocked(workspace)
	status := slot.status
	if status.State == "" {
		status.State = "idle"
	}
	return &status
}

// Offer updates the desired Categraf configuration received in a workspace heartbeat.
func (r *Runner) Offer(workspace string, cfg *v1.CollectorConfig) {
	if !r.acceptsWorkspace(workspace) {
		return
	}
	r.managed.mu.Lock()
	defer r.managed.mu.Unlock()
	slot := r.slotLocked(workspace)
	slot.desired = nil
	if cfg != nil {
		cp := *cfg
		if cfg.DefaultMetrics != nil {
			dm := *cfg.DefaultMetrics
			cp.DefaultMetrics = &dm
		}
		if len(cfg.Plugins) > 0 {
			cp.Plugins = append([]v1.CollectorPluginConfig(nil), cfg.Plugins...)
		}
		slot.desired = &cp
		slot.expires = time.Now().Add(managedLease)
	}
}

func (r *Runner) runManaged(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	defer func() {
		r.managed.mu.Lock()
		stops := make([]func(), 0, len(r.managed.slots))
		for _, slot := range r.managed.slots {
			if slot.stop != nil {
				stops = append(stops, slot.stop)
				slot.stop = func() {}
			}
		}
		r.managed.mu.Unlock()
		for _, stop := range stops {
			stop()
		}
	}()

	for {
		r.reconcileManaged(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *Runner) reconcileManaged(ctx context.Context) {
	now := time.Now()
	r.managed.mu.Lock()
	workspaces := make([]string, 0, len(r.managed.slots))
	for ws := range r.managed.slots {
		workspaces = append(workspaces, ws)
	}
	r.managed.mu.Unlock()

	for _, ws := range workspaces {
		r.managed.mu.Lock()
		slot := r.managed.slots[ws]
		if slot == nil {
			r.managed.mu.Unlock()
			continue
		}
		desired := slot.desired
		if now.After(slot.expires) {
			desired = nil
		}
		attempted := slot.attempted
		writeFn := r.write
		if writeFn == nil {
			writeFn = slot.writeFn
		}
		r.managed.mu.Unlock()

		if desired == nil {
			if attempted != nil {
				r.managed.mu.Lock()
				stop := slot.stop
				slot.stop = func() {}
				slot.attempted = nil
				slot.status = v1.CollectorStatus{Revision: 0, State: "idle"}
				r.managed.mu.Unlock()
				if stop != nil {
					stop()
				}
			}
			continue
		}

		if attempted != nil && reflect.DeepEqual(attempted, desired) {
			continue
		}

		jobs, pluginErrors, err := prepareManagedCategraf(*desired)
		if err != nil {
			r.managed.mu.Lock()
			if current, ok := r.managed.slots[ws]; ok {
				current.attempted = desired
				current.status = v1.CollectorStatus{Revision: desired.Revision, State: "rejected", Error: err.Error()}
			}
			r.managed.mu.Unlock()
			r.logger.Warn("managed_metrics_rejected", "workspace", ws, "revision", desired.Revision, "error", err)
			continue
		}
		if len(pluginErrors) > 0 {
			r.logger.Warn("managed_metrics_partial_plugin_errors", "workspace", ws, "revision", desired.Revision, "errors", strings.Join(pluginErrors, "; "))
		}

		r.managed.mu.Lock()
		stop := slot.stop
		slot.stop = func() {}
		r.managed.mu.Unlock()
		if stop != nil {
			stop()
		}

		r.managed.mu.Lock()
		current, ok := r.managed.slots[ws]
		if ok && current.desired != nil && reflect.DeepEqual(current.desired, desired) && time.Now().Before(current.expires) && ctx.Err() == nil {
			current.attempted = desired
			if len(jobs) > 0 && writeFn != nil {
				current.stop = r.startWithWriter(ctx, jobs, writeFn)
			}
			current.status = v1.CollectorStatus{
				Revision:      desired.Revision,
				State:         "applied",
				ActivePlugins: len(jobs),
				Error:         strings.Join(pluginErrors, "; "),
			}
		} else if ok {
			current.attempted = nil
			current.status = v1.CollectorStatus{State: "idle"}
		}
		r.managed.mu.Unlock()
	}
}
