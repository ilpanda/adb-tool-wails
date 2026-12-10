// Store regression checks with a simulated Wails bridge and deferred replies.
const assert = require('node:assert/strict');
const path = require('node:path');
const vm = require('node:vm');
const {buildSync} = require('esbuild');

const bundle = buildSync({
    stdin: {
        contents: `export {useAppListStore} from './src/store/appListStore';
                   export {usePackageListStore} from './src/store/packageListStore';`,
        resolveDir: path.resolve(__dirname, '..'),
        loader: 'ts',
    },
    bundle: true, write: false, platform: 'node', format: 'cjs',
    define: {'process.env.NODE_ENV': '"production"'},
}).outputFiles[0].text;
const handlers = new Map();
const storage = new Map();
const full = [];
const scans = [];
const details = [];
const cancellations = [];
function rpc(queue, ...args) {
    return new Promise((resolve, reject) => queue.push({args, resolve, reject}));
}
const window = {
    addEventListener() {},
    runtime: {EventsOnMultiple(name, fn) { handlers.set(name, fn); }},
    go: {main: {App: {
        GetApplicationListWithProgress: (...args) => rpc(full, ...args),
        ReconcileInstalledPackages: (...args) => rpc(scans, ...args),
        GetPackageInfos: (...args) => rpc(details, ...args),
        CancelApplicationListLoading: () => rpc(cancellations),
    }}},
};
const context = {
    module: {exports: {}}, exports: {}, window, console, setTimeout, clearTimeout,
    navigator: {language: 'zh-CN'}, document: {documentElement: {}},
    localStorage: {getItem: key => storage.get(key), setItem: (key, value) => storage.set(key, value), removeItem: key => storage.delete(key)},
};
vm.runInNewContext(bundle, context);
const {useAppListStore, usePackageListStore} = context.module.exports;
const apps = () => useAppListStore.getState();
const packages = () => usePackageListStore.getState();
const flush = () => new Promise(resolve => setImmediate(resolve));
const app = (packageName, versionCode = 1) => ({packageName, versionCode});
const equal = (actual, expected) => assert.equal(JSON.stringify(actual), JSON.stringify(expected));
const stored = () => JSON.parse(storage.get('selectedPackage') ?? 'null');

(async () => {
    apps().upsertApp('A', app('updated', 1));
    packages().addPackage('A', 'updated');
    packages().removePackage('A', 'unknown');
    assert.equal(packages().packagesByDevice.A, undefined);
    assert.equal(apps().fullLoadedDevices.has('A'), false);
    const load = apps().load('A');
    await flush();
    assert.equal(full.length, 1);
    const [deviceId, requestId] = full[0].args;
    const current = {deviceId, requestId};
    handlers.get('app-list-progress')({...current, deviceId: 'B', current: 99});
    assert.equal(apps().progress, null);
    handlers.get('app-list-progress')({...current, current: 1});
    assert.equal(apps().progress.current, 1);
    handlers.get('app-list-batch')({...current, requestId: 'stale', apps: [app('wrong')]});
    equal(apps().apps, [app('updated')]);
    apps().upsertApp('A', app('updated', 2));
    apps().removeApp('A', 'gone');
    handlers.get('app-list-batch')({...current, apps: [app('gone'), app('updated')]});
    equal(apps().apps, [app('updated', 2)]);
    full.shift().resolve([app('gone'), app('updated')]);
    assert.equal((await load).status, 'loaded');
    equal(apps().apps, [app('updated', 2)]);

    // Full reload reconciles names independently of incomplete Aya results.
    await flush();
    assert.equal(scans.length, 1);
    const entering = packages().fetchPackages('A');
    packages().setTarget('A', 'missing-detail');
    packages().addPackage('A', 'new');
    packages().removePackage('A', 'gone');
    scans.shift().resolve(['updated', 'gone', 'missing-detail']);
    equal(await entering, ['missing-detail', 'new', 'updated']);
    await flush();
    assert.equal(packages().targetByDevice.A, 'missing-detail');
    equal(details[0].args, ['A', ['missing-detail', 'new']]);
    apps().upsertApp('A', app('new', 4));
    details.shift().resolve([app('new', 3)]);
    await flush();
    equal(apps().apps, [app('updated', 2), app('new', 4)]);

    const scan = apps().reconcile('A');
    await flush();
    for (let i = 0; i < 4; i++) assert.equal(apps().reconcile('A'), scan);
    scans.shift().resolve(['new']);
    await flush();
    assert.equal(scans.length, 1);
    scans.shift().resolve(['new']);
    await scan;
    assert.equal(scans.length, 0);
    assert.equal(stored(), null);
    equal(apps().apps, [app('new', 4)]);
    assert.equal(apps().isLoading, false);

    const stale = apps().refreshPackage('A', 'new');
    apps().clearCache('A');
    packages().clearDevice('A');
    details.shift().resolve([app('new')]);
    await stale;
    assert.equal(apps().appListCache.has('A'), false);
    assert.equal(packages().packagesByDevice.A, undefined);

    const detachedScan = packages().fetchPackages('A');
    await flush();
    packages().clearDevice('A');
    scans.shift().resolve(['new']);
    await detachedScan;
    assert.equal(packages().packagesByDevice.A, undefined);

    packages().setTarget('B', 'new');
    packages().removePackage('A', 'new');
    equal(stored(), {selectedDevice: 'B', selectedPackage: 'new'});

    const empty = apps().load('E');
    await flush();
    full.shift().resolve([]);
    await empty;
    await flush();
    scans.shift().resolve([]);
    await flush();
    equal(packages().packagesByDevice.E, []);
    assert.equal((await apps().load('E')).status, 'cached');
    assert.equal(full.length, 0);

    const old = apps().load('A');
    await flush();
    apps().clearCache('A');
    const next = apps().load('B');
    await flush();
    assert.equal(full.length, 1);
    cancellations.shift().resolve();
    await flush();
    assert.equal(full.length, 2);
    full.shift().resolve([app('stale')]);
    assert.equal((await old).status, 'canceled');
    full.shift().resolve([]);
    assert.equal((await next).status, 'loaded');
    assert.equal(apps().appListCache.has('A'), false);
    assert.equal(apps().loadedDeviceId, 'B');
    await flush();
    scans.shift().reject(new Error('offline'));
    await flush();
    equal(apps().apps, []);
    console.log('Package sync store regression checks passed');
})().catch(error => {console.error(error); process.exitCode = 1;});
