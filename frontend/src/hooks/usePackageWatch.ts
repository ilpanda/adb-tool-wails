import {useEffect, useRef} from 'react';
import {StartPackageWatch, StopPackageWatch} from '../../wailsjs/go/main/App';
import type {apps} from '../../wailsjs/go/models';
import {EventsOn} from '../../wailsjs/runtime/runtime';
import {useAppListStore} from '../store/appListStore';
import type {PackageInfo} from '../store/appListStore';
import {useDeviceStore} from '../store/deviceStore';
import {useNavStore, VIEW} from '../store/navStore';
import {usePackageListStore} from '../store/packageListStore';

interface PackageEvent {
    deviceId: string;
    kind: 'upsert' | 'removed' | 'reconcile';
    packageName?: string;
    app?: PackageInfo;
}

const COOLDOWN_MS = 2500;
let watchQueue = Promise.resolve();
let watchingSerial: string | undefined;
let selectionRevision = 0;

export function usePackageWatch() {
    const status = useRef<apps.WatchStatus>({serial: '', state: 'off'});

    useEffect(() => {
        const cooldowns = new Map<string, {last: number; timer?: number}>();
        const selected = () => useDeviceStore.getState().selectedDevice?.id;
        const connected = (serial: string) => useDeviceStore.getState().devices.some(device => device.id === serial);
        const activePage = () => {
            const {view} = useNavStore.getState();
            return view === VIEW.quickActions || view === VIEW.appList;
        };

        function reconcile(serial: string) {
            if (!connected(serial) || serial !== selected()) return;
            const cooldown = cooldowns.get(serial) ?? {last: -Infinity};
            cooldowns.set(serial, cooldown);
            const remaining = COOLDOWN_MS - (performance.now() - cooldown.last);
            if (remaining <= 0) {
                window.clearTimeout(cooldown.timer);
                cooldown.timer = undefined;
                cooldown.last = performance.now();
                void useAppListStore.getState().reconcile(serial);
            } else if (cooldown.timer === undefined) {
                cooldown.timer = window.setTimeout(() => {
                    cooldown.timer = undefined;
                    reconcile(serial);
                }, Math.ceil(remaining));
            }
        }

        function followSelection(serial?: string, previous?: string) {
            const revision = ++selectionRevision;
            status.current = serial ? {serial, state: 'starting'} : {serial: '', state: 'off'};
            watchQueue = watchQueue.then(async () => {
                if (watchingSerial && (watchingSerial === previous ||
                    (revision === selectionRevision && watchingSerial !== serial))) {
                    await StopPackageWatch(watchingSerial);
                    watchingSerial = undefined;
                }
                if (revision !== selectionRevision || !serial || !connected(serial) || selected() !== serial) return;
                if (watchingSerial !== serial) {
                    await StartPackageWatch(serial);
                    watchingSerial = serial;
                }
            }).catch(error => {
                if (revision === selectionRevision && serial && selected() === serial) {
                    status.current = {serial, state: 'error', error: String(error)};
                    reconcile(serial);
                }
            });
        }

        const offChanges = EventsOn('app-package-changed', (event: PackageEvent) => {
            const serial = event?.deviceId;
            if (!serial || serial !== selected() || !connected(serial)) return;
            const apps = useAppListStore.getState();
            const packages = usePackageListStore.getState();
            if (event.kind === 'upsert' && event.app?.packageName) {
                apps.upsertApp(serial, event.app);
                packages.addPackage(serial, event.app.packageName);
            } else if (event.kind === 'removed' && event.packageName) {
                apps.removeApp(serial, event.packageName);
                packages.removePackage(serial, event.packageName);
            } else if (event.kind === 'reconcile') {
                reconcile(serial);
            }
        });
        const offStatus = EventsOn('app-package-watch-status', (next: apps.WatchStatus) => {
            if (next?.serial === selected()) status.current = next;
        });

        const reconcileOnEntry = (serial = selected()) => {
            const {view} = useNavStore.getState();
            if (serial && (view === VIEW.quickActions ||
                (view === VIEW.appList && useAppListStore.getState().fullLoadedDevices.has(serial)))) {
                reconcile(serial);
            }
        };
        const offView = useNavStore.subscribe((next, previous) => {
            if (next.view !== previous.view) reconcileOnEntry();
        });
        const offDevice = useDeviceStore.subscribe((next, previous) => {
            if (next.devices !== previous.devices) {
                for (const [serial, cooldown] of cooldowns) {
                    if (connected(serial)) continue;
                    window.clearTimeout(cooldown.timer);
                    cooldowns.delete(serial);
                }
            }
            const serial = next.selectedDevice?.id;
            if (serial !== previous.selectedDevice?.id) {
                followSelection(serial, previous.selectedDevice?.id);
                reconcileOnEntry(serial);
            }
        });
        const onFocus = () => {
            const serial = selected();
            if (serial && activePage() && document.visibilityState === 'visible') reconcile(serial);
        };
        window.addEventListener('focus', onFocus);
        document.addEventListener('visibilitychange', onFocus);
        followSelection(selected());
        reconcileOnEntry();
        return () => {
            offChanges();
            offStatus();
            offDevice();
            offView();
            window.removeEventListener('focus', onFocus);
            document.removeEventListener('visibilitychange', onFocus);
            for (const cooldown of cooldowns.values()) window.clearTimeout(cooldown.timer);
            followSelection(undefined, selected());
        };
    }, []);
}
