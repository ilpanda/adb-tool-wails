import {t} from '../i18n';
import {create} from 'zustand';
import {ExecuteAction, ReconcileInstalledPackages} from '../../wailsjs/go/main/App';

export const EMPTY_PACKAGES: string[] = [];

interface PackageListStore {
    packagesByDevice: Record<string, string[]>;
    targetByDevice: Record<string, string>;
    setTarget: (deviceId: string, packageName: string) => void;
    restoreTarget: (deviceId: string) => void;
    syncPackages: (deviceId: string, packages: string[]) => void;
    addPackage: (deviceId: string, packageName: string) => void;
    removePackage: (deviceId: string, packageName: string) => void;
    fetchPackages: (deviceId: string, options?: {strict?: boolean}) => Promise<string[]>;
    clearDevice: (deviceId: string) => void;
}

interface PackageRequest {
    promise: Promise<string[]>;
    changes: Map<string, boolean>;
}
const inflight = new Map<string, PackageRequest>();

export const usePackageListStore = create<PackageListStore>((set, get) => ({
    packagesByDevice: {},
    targetByDevice: {},

    setTarget: (deviceId, packageName) => {
        set(state => ({targetByDevice: {...state.targetByDevice, [deviceId]: packageName}}));
        if (packageName) writeStoredPackage(deviceId, packageName);
    },

    restoreTarget: (deviceId) => {
        if (get().targetByDevice[deviceId] !== undefined) return;
        const target = readStoredPackage(deviceId);
        const packages = get().packagesByDevice[deviceId];
        if (target && packages && !packages.includes(target)) clearStoredPackage(deviceId, target);
        set(state => ({targetByDevice: {
            ...state.targetByDevice, [deviceId]: target && (!packages || packages.includes(target)) ? target : '',
        }}));
    },

    syncPackages: (deviceId, packages) => {
        const target = get().targetByDevice[deviceId];
        const next = [...new Set(packages)].sort();
        const missingTarget = target && !next.includes(target);
        if (missingTarget) clearStoredPackage(deviceId, target);
        set(state => ({
            packagesByDevice: {...state.packagesByDevice, [deviceId]: next},
            targetByDevice: missingTarget
                ? {...state.targetByDevice, [deviceId]: ''}
                : state.targetByDevice,
        }));
    },

    addPackage: (deviceId, packageName) => {
        inflight.get(deviceId)?.changes.set(packageName, true);
        const packages = get().packagesByDevice[deviceId];
        if (packages && !packages.includes(packageName)) {
            set(state => ({packagesByDevice: {
                ...state.packagesByDevice, [deviceId]: [...packages, packageName].sort(),
            }}));
        }
    },

    removePackage: (deviceId, packageName) => {
        inflight.get(deviceId)?.changes.set(packageName, false);
        clearStoredPackage(deviceId, packageName);
        set(state => {
            const packages = state.packagesByDevice[deviceId];
            return {
                packagesByDevice: packages?.includes(packageName) ? {
                    ...state.packagesByDevice, [deviceId]: packages.filter(pkg => pkg !== packageName),
                } : state.packagesByDevice,
                targetByDevice: state.targetByDevice[deviceId] === packageName
                    ? {...state.targetByDevice, [deviceId]: ''}
                    : state.targetByDevice,
            };
        });
    },

    fetchPackages: (deviceId, {strict = false} = {}) => {
        const onFailure = (error: unknown) => {
            if (strict) throw error;
            return get().packagesByDevice[deviceId] ?? EMPTY_PACKAGES;
        };
        const running = inflight.get(deviceId);
        if (running) return running.promise.catch(onFailure);
        const changes = new Map<string, boolean>();
        const promise = Promise.resolve().then(async () => {
            const packages = new Set((await ReconcileInstalledPackages(deviceId)) ?? []);
            if (inflight.get(deviceId) !== request) return EMPTY_PACKAGES;
            for (const [name, present] of changes) {
                if (present) packages.add(name);
                else packages.delete(name);
            }
            get().syncPackages(deviceId, [...packages]);
            return get().packagesByDevice[deviceId];
        }).finally(() => {
            if (inflight.get(deviceId) === request) inflight.delete(deviceId);
        });
        const request = {promise, changes};
        inflight.set(deviceId, request);
        return promise.catch(onFailure);
    },

    clearDevice: (deviceId) => {
        inflight.delete(deviceId);
        const packagesByDevice = {...get().packagesByDevice};
        delete packagesByDevice[deviceId];
        set({packagesByDevice});
    },
}));

// 快捷功能「目标应用」按设备记住的包名
const PACKAGE_STORAGE_KEY = 'selectedPackage';

export function readStoredPackage(deviceId: string): string | null {
    try {
        const data = JSON.parse(localStorage.getItem(PACKAGE_STORAGE_KEY) || 'null');
        return data && data.selectedDevice === deviceId ? data.selectedPackage : null;
    } catch {
        return null;
    }
}

export function writeStoredPackage(deviceId: string, packageName: string) {
    try {
        localStorage.setItem(PACKAGE_STORAGE_KEY, JSON.stringify({selectedDevice: deviceId, selectedPackage: packageName}));
    } catch {
        // 存储不可用时只保留在内存中
    }
}

function clearStoredPackage(deviceId: string, packageName: string) {
    try {
        if (readStoredPackage(deviceId) === packageName) localStorage.removeItem(PACKAGE_STORAGE_KEY);
    } catch {
        // 存储不可用时只更新内存。
    }
}

// 读取手机前台应用的包名，失败时抛出带原因的错误
export async function getForegroundPackage(deviceId: string): Promise<string> {
    const result = await ExecuteAction({action: 'view-package', targetPackageName: '', deviceId});
    const pkg = (result.res || '').trim();
    if (result.error || !pkg) {
        throw new Error(result.error || t("没有输出"));
    }
    return pkg;
}
