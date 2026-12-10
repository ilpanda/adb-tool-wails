import {create} from 'zustand';
import {CancelApplicationListLoading, GetApplicationListWithProgress, GetPackageInfos} from '../../wailsjs/go/main/App';
import {EventsOn} from '../../wailsjs/runtime/runtime';
import {usePackageListStore} from './packageListStore';

export interface PackageInfo {
    packageName: string;
    label: string;
    icon: string;
    versionName: string;
    versionCode: number;
    firstInstallTime: number;
    lastUpdateTime: number;
    apkPath: string;
    apkSize: number;
    appSize: number;
    dataSize: number;
    cacheSize: number;
    enabled: boolean;
    system: boolean;
    minSdkVersion: number;
    targetSdkVersion: number;
    signatureSha256s?: string[];
}

export interface ProgressInfo {
    total: number;
    current: number;
    completed: boolean;
}

interface ListEvent {
    deviceId: string;
    requestId: string;
}

export type LoadResult =
    | {status: 'cached' | 'loaded'; count: number}
    | {status: 'canceled'}
    | {status: 'error'; error: string};

interface AppListStore {
    appListCache: Map<string, PackageInfo[]>;
    fullLoadedDevices: Set<string>;
    apps: PackageInfo[];
    isLoading: boolean;
    partial: boolean;
    progress: ProgressInfo | null;
    loadedDeviceId: string;
    load: (deviceId: string, options?: {force?: boolean}) => Promise<LoadResult>;
    upsertApp: (deviceId: string, app: PackageInfo) => void;
    removeApp: (deviceId: string, packageName: string) => void;
    refreshPackage: (deviceId: string, packageName: string) => Promise<void>;
    reconcile: (deviceId: string) => Promise<void>;
    clearCache: (deviceId: string) => void;
    deviceRevision: (deviceId: string) => number;
}

interface FullLoad extends ListEvent {
    promise: Promise<LoadResult>;
    apps: Map<string, PackageInfo>;
    changes: Map<string, PackageInfo | null>;
    streamed: boolean;
    progress: ProgressInfo | null;
}

interface Reconciliation {
    promise: Promise<void>;
    trailing: boolean;
}

let inflight: FullLoad | undefined;
let pendingCancel: Promise<void> | undefined;
let eventsSubscribed = false;
let requestSequence = 0;
const requestPrefix = `${Date.now()}-${Math.random().toString(36).slice(2)}`;
const reconciliations = new Map<string, Reconciliation>();
const detailRequests = new Map<string, Map<string, object>>();
const deviceRevisions = new Map<string, number>();

function matches(event: ListEvent, current: FullLoad | undefined): current is FullLoad {
    return current?.deviceId === event.deviceId && current.requestId === event.requestId;
}

function mergeApps(apps: ReadonlyMap<string, PackageInfo>, changes: FullLoad['changes']): PackageInfo[] {
    const merged = new Map(apps);
    for (const [name, app] of changes) {
        if (app) merged.set(name, app);
        else merged.delete(name);
    }
    return [...merged.values()];
}

function patchApps(apps: PackageInfo[], packageName: string, app: PackageInfo | null): PackageInfo[] {
    const index = apps.findIndex(item => item.packageName === packageName);
    if (index === -1) return app ? [...apps, app] : apps;
    return app ? apps.map((item, i) => i === index ? app : item) : apps.filter((_, i) => i !== index);
}

export const useAppListStore = create<AppListStore>((set, get) => {
    function mutate(deviceId: string, packageName: string, app: PackageInfo | null) {
        detailRequests.get(deviceId)?.delete(packageName);
        if (inflight?.deviceId === deviceId) inflight.changes.set(packageName, app);
        const state = get();
        const cached = state.appListCache.get(deviceId);
        const updated = patchApps(cached ?? [], packageName, app);
        const showing = state.loadedDeviceId === deviceId;
        set({
            ...(updated !== cached && (app || cached)
                ? {appListCache: new Map(state.appListCache).set(deviceId, updated)} : {}),
            ...(showing ? {apps: patchApps(state.apps, packageName, app)} : {}),
        });
    }

    // A watch event, a newer detail query or a disconnect can invalidate a response
    // while it is in flight. Return only names for which this query is still current.
    async function fetchDetails(deviceId: string, names: string[]) {
        const requests = detailRequests.get(deviceId) ?? new Map<string, object>();
        detailRequests.set(deviceId, requests);
        const token = {};
        for (const name of names) requests.set(name, token);
        let apps: PackageInfo[] = [];
        try {
            apps = (await GetPackageInfos(deviceId, names)) ?? [];
        } catch {
            // Package membership can still be verified without Aya.
        }
        if (detailRequests.get(deviceId) !== requests) return [];
        const current = names.filter(name => requests.get(name) === token);
        const details = new Map(apps.map(app => [app.packageName, app]));
        for (const name of current) {
            const app = details.get(name);
            if (app) {
                get().upsertApp(deviceId, app);
                usePackageListStore.getState().addPackage(deviceId, name);
            } else {
                requests.delete(name);
            }
        }
        if (!requests.size) detailRequests.delete(deviceId);
        return current.filter(name => !details.has(name));
    }

    async function reconcileOnce(deviceId: string, request: Reconciliation) {
        const packageStore = usePackageListStore.getState();
        await packageStore.fetchPackages(deviceId, {strict: true});
        const packages = usePackageListStore.getState().packagesByDevice[deviceId];
        if (reconciliations.get(deviceId) !== request || !packages) return;
        const installed = new Set(packages);
        const state = get();
        const cached = state.appListCache.get(deviceId) ?? [];
        const current = inflight?.deviceId === deviceId ? inflight : undefined;
        const known = new Set([
            ...cached.map(app => app.packageName),
            ...(current?.apps.keys() ?? []),
            ...(current?.changes.keys() ?? []),
            ...(detailRequests.get(deviceId)?.keys() ?? []),
        ]);
        for (const name of known) {
            if (!installed.has(name)) state.removeApp(deviceId, name);
        }
        if (state.fullLoadedDevices.has(deviceId)) {
            const cachedNames = new Set(cached.map(app => app.packageName));
            const missing = packages.filter(name => !cachedNames.has(name) && !detailRequests.get(deviceId)?.has(name));
            if (missing.length) await fetchDetails(deviceId, missing);
        }
    }

    return {
        appListCache: new Map(),
        fullLoadedDevices: new Set(),
        apps: [],
        isLoading: false,
        partial: false,
        progress: null,
        loadedDeviceId: '',

        load: (deviceId, options = {}) => {
            if (!eventsSubscribed) {
                EventsOn('app-list-progress', (event: ListEvent & ProgressInfo) => {
                    if (!matches(event, inflight)) return;
                    inflight.progress = event;
                    if (get().loadedDeviceId === event.deviceId) set({progress: event});
                });
                EventsOn('app-list-batch', (event: ListEvent & {apps: PackageInfo[]}) => {
                    if (!matches(event, inflight)) return;
                    for (const app of event.apps ?? []) inflight.apps.set(app.packageName, app);
                    if (inflight.streamed && get().loadedDeviceId === event.deviceId) {
                        set({apps: mergeApps(inflight.apps, inflight.changes)});
                    }
                });
                eventsSubscribed = true;
            }

            const state = get();
            const cached = state.appListCache.get(deviceId) ?? [];
            const full = state.fullLoadedDevices.has(deviceId);
            if (inflight?.deviceId === deviceId) {
                const {streamed, apps, changes, progress} = inflight;
                if (state.loadedDeviceId !== deviceId) {
                    set({loadedDeviceId: deviceId, apps: streamed ? mergeApps(apps, changes) : cached,
                        partial: streamed, isLoading: true, progress});
                }
                return inflight.promise;
            }
            if (!options.force && full) {
                if (state.loadedDeviceId !== deviceId) {
                    set({apps: cached, loadedDeviceId: deviceId, partial: false, isLoading: false, progress: null});
                }
                return Promise.resolve({status: 'cached', count: cached.length});
            }

            const requestId = `${requestPrefix}-${++requestSequence}`;
            const streamed = !full;
            const promise = Promise.resolve().then(async (): Promise<LoadResult> => {
                // The legacy cancel binding targets the current backend load. Let
                // a disconnect's cancellation finish before submitting a new load.
                if (pendingCancel) await pendingCancel;
                if (inflight !== current) return {status: 'canceled'};
                try {
                    const result = (await GetApplicationListWithProgress(deviceId, requestId)) ?? [];
                    if (inflight !== current) return {status: 'canceled'};
                    const apps = mergeApps(new Map(result.map(app => [app.packageName, app])), current.changes);
                    inflight = undefined;
                    const state = get();
                    set({appListCache: new Map(state.appListCache).set(deviceId, apps),
                        fullLoadedDevices: new Set(state.fullLoadedDevices).add(deviceId),
                        ...(state.loadedDeviceId === deviceId ? {apps, isLoading: false, partial: false, progress: null} : {}),
                    });
                    // Use the authoritative package enumeration so an Aya detail failure
                    // cannot remove a valid target. Also check changes during the load.
                    void get().reconcile(deviceId);
                    return {status: 'loaded', count: apps.length};
                } catch (error) {
                    if (inflight !== current) return {status: 'canceled'};
                    inflight = undefined;
                    const state = get();
                    if (state.loadedDeviceId === deviceId) {
                        set({isLoading: false, partial: false, progress: null, apps: state.appListCache.get(deviceId) ?? []});
                    }
                    const text = String(error);
                    return /cancel|context/i.test(text) ? {status: 'canceled'} : {status: 'error', error: text};
                }
            });
            const current: FullLoad = {deviceId, requestId, promise, apps: new Map(cached.map(app => [app.packageName, app])),
                changes: new Map(), streamed, progress: null};
            inflight = current;
            set({apps: cached, loadedDeviceId: deviceId, isLoading: true, partial: streamed, progress: null});
            return promise;
        },

        upsertApp: (deviceId, app) => mutate(deviceId, app.packageName, app),
        removeApp: (deviceId, name) => mutate(deviceId, name, null),

        refreshPackage: async (deviceId, name) => {
            if ((await fetchDetails(deviceId, [name])).length) await get().reconcile(deviceId);
        },

        reconcile: (deviceId) => {
            const running = reconciliations.get(deviceId);
            if (running) {
                running.trailing = true;
                return running.promise;
            }
            const promise = Promise.resolve().then(async () => {
                do {
                    request.trailing = false;
                    if (reconciliations.get(deviceId) !== request) return;
                    try {
                        await reconcileOnce(deviceId, request);
                    } catch {
                        // Keep the last successful snapshot on transport errors.
                    }
                } while (request.trailing);
            }).finally(() => {
                if (reconciliations.get(deviceId) === request) reconciliations.delete(deviceId);
            });
            const request = {promise, trailing: false};
            reconciliations.set(deviceId, request);
            return promise;
        },

        deviceRevision: deviceId => deviceRevisions.get(deviceId) ?? 0,

        clearCache: (deviceId) => {
            deviceRevisions.set(deviceId, get().deviceRevision(deviceId) + 1);
            reconciliations.delete(deviceId);
            detailRequests.delete(deviceId);
            if (inflight?.deviceId === deviceId) {
                inflight = undefined;
                const cancellation = (pendingCancel ?? Promise.resolve())
                    .then(() => CancelApplicationListLoading()).catch(() => {});
                pendingCancel = cancellation;
                void cancellation.then(() => {
                    if (pendingCancel === cancellation) pendingCancel = undefined;
                });
            }
            const state = get();
            const appListCache = new Map(state.appListCache);
            const fullLoadedDevices = new Set(state.fullLoadedDevices);
            appListCache.delete(deviceId);
            fullLoadedDevices.delete(deviceId);
            set({appListCache, fullLoadedDevices, ...(state.loadedDeviceId === deviceId
                ? {apps: [], loadedDeviceId: '', progress: null, isLoading: false, partial: false} : {})});
        },
    };
});
