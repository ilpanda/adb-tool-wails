// Package apps coordinates Android package synchronization for the selected device.
package apps

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"adb-tool-wails/internal/actions"
	"adb-tool-wails/internal/adb"
	"adb-tool-wails/internal/aya"
)

const (
	packageDebounce = 300 * time.Millisecond
	maxPending      = 200
	maxRemembered   = 512
	minWatchRetry   = time.Second
	maxWatchRetry   = 30 * time.Second
)

type PackageEvent struct {
	DeviceId    string           `json:"deviceId"`
	Kind        string           `json:"kind"` // "upsert", "removed", or "reconcile"
	PackageName string           `json:"packageName,omitempty"`
	App         *aya.PackageInfo `json:"app,omitempty"`
}

type WatchStatus struct {
	Serial string `json:"serial"`
	State  string `json:"state"` // "off", "starting", "watching", or "error"
	Error  string `json:"error,omitempty"`
}

type PackageWatcher struct {
	ctx      context.Context
	cancel   context.CancelFunc
	dexPath  string
	emit     func(PackageEvent)
	onStatus func(WatchStatus)

	watchControl sync.Mutex
	watchMu      sync.Mutex
	status       WatchStatus
	// run is owned by watchControl. Its device stays fixed even while the watch retries.
	run *watchRun

	watch func(adb.ExecuteParams, string, func(), func(aya.PackageWatchEvent) error) error
	fetch func(context.Context, adb.ExecuteParams, string, []string) ([]aya.PackageInfo, error)
	list  func(adb.ExecuteParams) ([]string, error)
}

type watchRun struct {
	serial string
	cancel context.CancelFunc
	done   chan struct{}
}

// NewPackageWatcher accepts optional, synchronous event callbacks. Callbacks should
// return promptly and must not call Start, Stop, or Close synchronously.
func NewPackageWatcher(ctx context.Context, dexPath string, emit func(PackageEvent), onStatus func(WatchStatus)) *PackageWatcher {
	ctx, cancel := context.WithCancel(ctx)
	return &PackageWatcher{
		ctx: ctx, cancel: cancel, dexPath: dexPath, emit: emit, onStatus: onStatus,
		status: WatchStatus{State: "off"},
		watch:  aya.WatchPackages, fetch: aya.FetchPackageInfos, list: actions.ListInstalledPackages,
	}
}

func (w *PackageWatcher) Status() WatchStatus {
	w.watchMu.Lock()
	defer w.watchMu.Unlock()
	return w.status
}

func (w *PackageWatcher) setStatus(status WatchStatus) {
	w.watchMu.Lock()
	changed := w.status != status
	w.status = status
	w.watchMu.Unlock()
	if changed && w.onStatus != nil {
		w.onStatus(status)
	}
}

// Start selects one device and starts its handshake in the background.
// While selected, a failed watch is retried with bounded exponential backoff.
func (w *PackageWatcher) Start(param adb.ExecuteParams) error {
	if strings.TrimSpace(param.DeviceId) == "" {
		return errors.New("device serial required")
	}
	w.watchControl.Lock()
	defer w.watchControl.Unlock()
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if w.run != nil && w.run.serial == param.DeviceId {
		return nil
	}
	w.stopWatch("")
	if err := w.ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(w.ctx)
	param.Ctxt = ctx
	run := &watchRun{serial: param.DeviceId, cancel: cancel, done: make(chan struct{})}
	w.run = run
	go func() {
		defer close(run.done)
		defer w.setStatus(WatchStatus{State: "off"})
		w.runWatch(param)
	}()
	return nil
}

// Stop stops the selected device if its serial matches. An empty serial
// stops whichever watch is selected.
func (w *PackageWatcher) Stop(deviceID string) {
	w.watchControl.Lock()
	defer w.watchControl.Unlock()
	w.stopWatch(deviceID)
}

func (w *PackageWatcher) stopWatch(deviceID string) {
	if w.run != nil && (deviceID == "" || w.run.serial == deviceID) {
		w.run.cancel()
		<-w.run.done
		w.run = nil
	}
}

func (w *PackageWatcher) Close() {
	w.cancel()
	w.Stop("")
}

func (w *PackageWatcher) runWatch(param adb.ExecuteParams) {
	w.setStatus(WatchStatus{Serial: param.DeviceId, State: "starting"})
	retry := minWatchRetry
	inOutage := false
	for param.Ctxt.Err() == nil {
		readyAt, err := w.watchOnce(param, func() {
			inOutage = false
			w.setStatus(WatchStatus{Serial: param.DeviceId, State: "watching"})
			// Cover changes before registration, including those during reconnect.
			w.publish(param.Ctxt, PackageEvent{DeviceId: param.DeviceId, Kind: "reconcile"})
		})
		if param.Ctxt.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("package watch disconnected")
		}
		w.setStatus(WatchStatus{Serial: param.DeviceId, State: "error", Error: err.Error()})
		if !inOutage {
			w.publish(param.Ctxt, PackageEvent{DeviceId: param.DeviceId, Kind: "reconcile"})
			inOutage = true
		}
		if !readyAt.IsZero() && time.Since(readyAt) >= maxWatchRetry {
			retry = minWatchRetry
		}
		timer := time.NewTimer(retry)
		select {
		case <-param.Ctxt.Done():
			timer.Stop()
			return
		case <-timer.C:
			retry = min(retry*2, maxWatchRetry)
		}
	}
}

// watchOnce drains watch events independently of detail queries. Cancellation of
// the shell session also cancels any in-flight lookups and invalidates its hints.
func (w *PackageWatcher) watchOnce(param adb.ExecuteParams, onReady func()) (time.Time, error) {
	ctx, cancel := context.WithCancel(param.Ctxt)
	defer cancel()
	param.Ctxt = ctx
	ready := make(chan struct{})
	events := make(chan aya.PackageWatchEvent, 64)
	finished := make(chan error, 1)
	go func() {
		err := w.watch(param, w.dexPath, func() { close(ready) }, func(event aya.PackageWatchEvent) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case events <- event:
				return nil
			}
		})
		cancel()
		finished <- err
	}()

	select {
	case <-ctx.Done():
		return time.Time{}, <-finished
	case <-ready:
		if ctx.Err() != nil {
			return time.Time{}, <-finished
		}
	}
	readyAt := time.Now()
	onReady()
	w.processChanges(param, events)
	return readyAt, <-finished
}

func (w *PackageWatcher) processChanges(param adb.ExecuteParams, events <-chan aya.PackageWatchEvent) {
	pending := make(map[string]time.Time)
	emitted := make(map[string]aya.PackageInfo)
	timer := time.NewTimer(packageDebounce)
	timer.Stop()
	defer timer.Stop()
	for param.Ctxt.Err() == nil {
		var name string
		var due time.Time
		for pkg, deadline := range pending {
			if name == "" || deadline.Before(due) {
				name, due = pkg, deadline
			}
		}
		var tick <-chan time.Time
		if name != "" {
			timer.Reset(time.Until(due))
			tick = timer.C
		}
		select {
		case <-param.Ctxt.Done():
			return
		case event := <-events:
			timer.Stop()
			if event.UserId != 0 {
				continue
			}
			switch event.Action {
			case "added", "changed", "removed":
				if !adb.ValidPackageName(event.PackageName) {
					continue
				}
				if _, exists := pending[event.PackageName]; exists || len(pending) < maxPending {
					pending[event.PackageName] = time.Now().Add(packageDebounce)
					continue
				}
			case "reconcile":
			default:
				continue
			}
			clear(pending)
			clear(emitted)
			w.publish(param.Ctxt, PackageEvent{DeviceId: param.DeviceId, Kind: "reconcile"})
		case <-tick:
			delete(pending, name)
			resolved := w.resolvePackage(param, name)
			switch resolved.Kind {
			case "upsert":
				if resolved.App != nil {
					next := *resolved.App
					prev, exists := emitted[name]
					if exists && samePackageInfo(prev, next) {
						continue
					}
					if !exists && len(emitted) == maxRemembered {
						clear(emitted)
					}
					next.SignatureSha256s = slices.Clone(next.SignatureSha256s)
					emitted[name] = next
				}
			case "removed":
				delete(emitted, name)
			case "reconcile":
				clear(emitted)
			}
			w.publish(param.Ctxt, resolved)
		}
	}
}

func samePackageInfo(prev, next aya.PackageInfo) bool {
	if !slices.Equal(prev.SignatureSha256s, next.SignatureSha256s) {
		return false
	}
	// A missing signature list and an empty list carry the same information.
	prev.SignatureSha256s, next.SignatureSha256s = nil, nil
	return reflect.DeepEqual(prev, next)
}

func (w *PackageWatcher) resolvePackage(param adb.ExecuteParams, name string) PackageEvent {
	result := PackageEvent{DeviceId: param.DeviceId, Kind: "reconcile"}
	ctx, cancel := context.WithTimeout(param.Ctxt, 35*time.Second)
	lookup := param
	lookup.Ctxt = ctx
	infos, err := w.fetch(ctx, lookup, w.dexPath, []string{name})
	cancel()
	if err == nil {
		for _, info := range infos {
			if info.PackageName == name {
				return PackageEvent{DeviceId: param.DeviceId, Kind: "upsert", PackageName: name, App: &info}
			}
		}
	}

	ctx, cancel = context.WithTimeout(param.Ctxt, 5*time.Second)
	defer cancel()
	param.Ctxt = ctx
	packages, err := w.list(param)
	if err == nil && !slices.Contains(packages, name) {
		return PackageEvent{DeviceId: param.DeviceId, Kind: "removed", PackageName: name}
	}
	return result
}

func (w *PackageWatcher) publish(ctx context.Context, event PackageEvent) {
	if ctx.Err() == nil && w.emit != nil {
		w.emit(event)
	}
}
