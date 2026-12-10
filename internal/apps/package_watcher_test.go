package apps

import (
	"context"
	"errors"
	"fmt"

	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"adb-tool-wails/internal/adb"
	"adb-tool-wails/internal/aya"
)

const testPackage = "com.example.test"

func testWatcher(t *testing.T) (*PackageWatcher, chan aya.PackageWatchEvent, chan PackageEvent) {
	t.Helper()
	hints := make(chan aya.PackageWatchEvent, maxPending+1)
	events := make(chan PackageEvent, 16)
	w := NewPackageWatcher(t.Context(), "test.dex", func(event PackageEvent) { events <- event }, nil)
	w.watch = func(param adb.ExecuteParams, _ string, ready func(), receive func(aya.PackageWatchEvent) error) error {
		ready()
		for {
			select {
			case <-param.Ctxt.Done():
				return param.Ctxt.Err()
			case event := <-hints:
				if err := receive(event); err != nil {
					return err
				}
			}
		}
	}
	return w, hints, events
}

func startTestWatch(t *testing.T, w *PackageWatcher, events <-chan PackageEvent) {
	t.Helper()
	if err := w.Start(adb.ExecuteParams{DeviceId: "device"}); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	assertEvent(t, events, PackageEvent{DeviceId: "device", Kind: "reconcile"})
}

func assertEvent(t *testing.T, events <-chan PackageEvent, want PackageEvent) {
	t.Helper()
	select {
	case got := <-events:
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("event = %+v, want %+v", got, want)
		}
	default:
		t.Fatalf("missing event %+v", want)
	}
}

func assertNoEvent(t *testing.T, events <-chan PackageEvent) {
	t.Helper()
	select {
	case event := <-events:
		t.Fatalf("unexpected event %+v", event)
	default:
	}
}

func TestPackageWatcherDebouncesAndFiltersUsers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, hints, events := testWatcher(t)
		defer w.Close()
		info := aya.PackageInfo{PackageName: testPackage, VersionCode: 2}
		var calls [][]string
		w.fetch = func(_ context.Context, _ adb.ExecuteParams, _ string, packages []string) ([]aya.PackageInfo, error) {
			calls = append(calls, packages)
			return []aya.PackageInfo{info}, nil
		}
		startTestWatch(t, w, events)
		hints <- aya.PackageWatchEvent{Action: "added", PackageName: testPackage}
		synctest.Wait()
		time.Sleep(packageDebounce / 2)
		hints <- aya.PackageWatchEvent{Action: "changed", PackageName: testPackage}
		hints <- aya.PackageWatchEvent{Action: "removed", PackageName: "com.example.other", UserId: 10}
		synctest.Wait()
		time.Sleep(packageDebounce - time.Millisecond)
		synctest.Wait()
		assertNoEvent(t, events)
		time.Sleep(packageDebounce + time.Millisecond)
		synctest.Wait()
		assertEvent(t, events, PackageEvent{DeviceId: "device", Kind: "upsert", PackageName: testPackage, App: &info})
		assertNoEvent(t, events)
		if want := [][]string{{testPackage}}; !reflect.DeepEqual(calls, want) {
			t.Fatalf("fetch calls = %v, want %v", calls, want)
		}
	})
}

func TestPackageWatcherSuppressesIdenticalUpserts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, hints, events := testWatcher(t)
		defer w.Close()
		info := aya.PackageInfo{PackageName: testPackage, VersionCode: 1, Enabled: true,
			LastUpdateTime: 100, SignatureSha256s: []string{"first"}}
		installed := true
		calls := 0
		w.fetch = func(context.Context, adb.ExecuteParams, string, []string) ([]aya.PackageInfo, error) {
			calls++
			if !installed {
				return nil, nil
			}
			return []aya.PackageInfo{info}, nil
		}
		w.list = func(adb.ExecuteParams) ([]string, error) {
			if installed {
				return []string{testPackage}, nil
			}
			return nil, nil
		}
		startTestWatch(t, w, events)
		send := func(action string) {
			hints <- aya.PackageWatchEvent{Action: action, PackageName: testPackage}
			synctest.Wait()
			time.Sleep(packageDebounce + time.Millisecond)
			synctest.Wait()
		}
		assertUpsert := func() {
			assertEvent(t, events, PackageEvent{DeviceId: "device", Kind: "upsert", PackageName: testPackage, App: &info})
			assertNoEvent(t, events)
		}
		assertReconcile := func() {
			assertEvent(t, events, PackageEvent{DeviceId: "device", Kind: "reconcile"})
			send("changed")
			assertUpsert()
		}

		send("added")
		assertUpsert()
		info.SignatureSha256s = []string{"first"}
		send("changed")
		assertNoEvent(t, events)
		if calls != 2 {
			t.Fatalf("expected two lookups across debounce windows, got %d", calls)
		}

		for _, change := range []func(){
			func() { info.LastUpdateTime++ },
			func() { info.VersionCode++ },
			func() { info.Enabled = false },
			func() { info.SignatureSha256s[0] = "second" },
			func() { info.Icon = "new icon" },
		} {
			change()
			send("changed")
			assertUpsert()
		}

		installed = false
		send("removed")
		assertEvent(t, events, PackageEvent{DeviceId: "device", Kind: "removed", PackageName: testPackage})
		installed = true
		send("added")
		assertUpsert()
		send("reconcile")
		assertReconcile()

		// A reconcile produced by a detail lookup also forgets the last upsert.
		fetch := w.fetch
		w.fetch = func(context.Context, adb.ExecuteParams, string, []string) ([]aya.PackageInfo, error) {
			return nil, nil
		}
		send("changed")
		w.fetch = fetch
		assertReconcile()
	})
}

func TestPackageWatcherConfirmsPackageState(t *testing.T) {
	factory := aya.PackageInfo{PackageName: testPackage, System: true, VersionCode: 1}
	lookupErr := errors.New("lookup failed")
	for _, tc := range []struct {
		name      string
		action    string
		info      []aya.PackageInfo
		fetchErr  error
		installed []string
		listErr   error
		want      PackageEvent
	}{
		{name: "system update removed", action: "removed", info: []aya.PackageInfo{factory}, want: PackageEvent{Kind: "upsert", PackageName: testPackage, App: &factory}},
		{name: "uninstalled", action: "removed", want: PackageEvent{Kind: "removed", PackageName: testPackage}},
		{name: "installed then removed", action: "added", want: PackageEvent{Kind: "removed", PackageName: testPackage}},
		{name: "details missing for installed package", action: "changed", installed: []string{testPackage}, want: PackageEvent{Kind: "reconcile"}},
		{name: "failed details query with confirmed absence", action: "removed", fetchErr: lookupErr, want: PackageEvent{Kind: "removed", PackageName: testPackage}},
		{name: "failed package listing", action: "removed", listErr: lookupErr, want: PackageEvent{Kind: "reconcile"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, hints, events := testWatcher(t)
				defer w.Close()
				w.fetch = func(context.Context, adb.ExecuteParams, string, []string) ([]aya.PackageInfo, error) {
					return tc.info, tc.fetchErr
				}
				w.list = func(adb.ExecuteParams) ([]string, error) { return tc.installed, tc.listErr }
				startTestWatch(t, w, events)
				hints <- aya.PackageWatchEvent{Action: tc.action, PackageName: testPackage}
				synctest.Wait()
				time.Sleep(packageDebounce + time.Millisecond)
				synctest.Wait()
				want := tc.want
				want.DeviceId = "device"
				assertEvent(t, events, want)
				assertNoEvent(t, events)
			})
		})
	}
}

func TestPackageWatcherOverflowReconciles(t *testing.T) {
	for _, kind := range []string{"device sentinel", "local backlog"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, hints, events := testWatcher(t)
				defer w.Close()
				fetched := false
				w.fetch = func(context.Context, adb.ExecuteParams, string, []string) ([]aya.PackageInfo, error) {
					fetched = true
					return []aya.PackageInfo{{PackageName: testPackage}}, nil
				}
				startTestWatch(t, w, events)
				hints <- aya.PackageWatchEvent{Action: "added", PackageName: testPackage}
				if kind == "device sentinel" {
					hints <- aya.PackageWatchEvent{Action: "reconcile"}
				} else {
					for i := range maxPending {
						hints <- aya.PackageWatchEvent{Action: "added", PackageName: fmt.Sprintf("com.example.test%d", i)}
					}
				}
				synctest.Wait()
				assertEvent(t, events, PackageEvent{DeviceId: "device", Kind: "reconcile"})
				time.Sleep(packageDebounce + time.Millisecond)
				synctest.Wait()
				assertNoEvent(t, events)
				if fetched {
					t.Fatal("reconciled hints should have been cleared")
				}
			})
		})
	}
}

func TestPackageWatcherDelayedStopAndClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := NewPackageWatcher(t.Context(), "", nil, nil)
		defer w.Close()
		var started, stopped []string
		w.watch = func(param adb.ExecuteParams, _ string, ready func(), _ func(aya.PackageWatchEvent) error) error {
			started = append(started, param.DeviceId)
			ready()
			<-param.Ctxt.Done()
			stopped = append(stopped, param.DeviceId)
			return param.Ctxt.Err()
		}
		for _, serial := range []string{"old", "new", "new"} {
			if err := w.Start(adb.ExecuteParams{DeviceId: serial}); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		w.Stop("old")
		synctest.Wait()
		if got := w.Status(); got != (WatchStatus{Serial: "new", State: "watching"}) {
			t.Fatalf("status after delayed stop = %+v", got)
		}
		if !reflect.DeepEqual(started, []string{"old", "new"}) || !reflect.DeepEqual(stopped, []string{"old"}) {
			t.Fatalf("started %v, stopped %v", started, stopped)
		}
		w.Close()
		if got := w.Status(); got.State != "off" || !reflect.DeepEqual(stopped, []string{"old", "new"}) {
			t.Fatalf("status after close = %+v, stopped %v", got, stopped)
		}
		if err := w.Start(adb.ExecuteParams{DeviceId: "new"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("start after close = %v, want context.Canceled", err)
		}
	})
}

func TestPackageWatcherReconcilesAfterDisconnectAndRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, _, events := testWatcher(t)
		defer w.Close()
		disconnect := make(chan struct{})
		calls := 0
		w.watch = func(param adb.ExecuteParams, _ string, ready func(), _ func(aya.PackageWatchEvent) error) error {
			calls++
			ready()
			if calls == 1 {
				<-disconnect
				return errors.New("device disconnected")
			}
			<-param.Ctxt.Done()
			return param.Ctxt.Err()
		}
		startTestWatch(t, w, events)
		close(disconnect)
		synctest.Wait()
		assertEvent(t, events, PackageEvent{DeviceId: "device", Kind: "reconcile"})
		if got := w.Status(); got.State != "error" || got.Error != "device disconnected" {
			t.Fatalf("status on disconnect = %+v", got)
		}
		time.Sleep(minWatchRetry + time.Millisecond)
		synctest.Wait()
		assertEvent(t, events, PackageEvent{DeviceId: "device", Kind: "reconcile"})
		if got := w.Status(); got.State != "watching" || got.Error != "" {
			t.Fatalf("status on recovery = %+v", got)
		}
	})
}

func TestPackageWatcherStopsInFlightLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, hints, events := testWatcher(t)
		defer w.Close()
		fetchStarted := make(chan struct{})
		w.fetch = func(ctx context.Context, _ adb.ExecuteParams, _ string, _ []string) ([]aya.PackageInfo, error) {
			close(fetchStarted)
			<-ctx.Done()
			return []aya.PackageInfo{{PackageName: testPackage}}, nil
		}
		startTestWatch(t, w, events)
		hints <- aya.PackageWatchEvent{Action: "added", PackageName: testPackage}
		synctest.Wait()
		time.Sleep(packageDebounce + time.Millisecond)
		synctest.Wait()
		select {
		case <-fetchStarted:
		default:
			t.Fatal("expected an in-flight lookup")
		}
		w.Stop("device")
		assertNoEvent(t, events)
	})
}
