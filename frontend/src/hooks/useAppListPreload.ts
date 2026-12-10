import {useEffect} from 'react';
import {useDeviceStore} from '../store/deviceStore';
import {useAppListStore} from '../store/appListStore';
import {usePackageListStore} from '../store/packageListStore';

const PRELOAD_DELAY_MS = 3000;

export function useAppListPreload() {
    const deviceId = useDeviceStore(state => state.selectedDevice?.id);

    useEffect(() => useDeviceStore.subscribe((next, previous) => {
        if (next.devices === previous.devices) return;
        const connected = new Set(next.devices.map(device => device.id));
        for (const device of previous.devices) {
            if (connected.has(device.id)) continue;
            useAppListStore.getState().clearCache(device.id);
            usePackageListStore.getState().clearDevice(device.id);
        }
    }), []);

    useEffect(() => {
        if (!deviceId) return;
        const timer = window.setTimeout(() => {
            if (useDeviceStore.getState().devices.some(device => device.id === deviceId)) {
                void useAppListStore.getState().load(deviceId).catch(() => {});
            }
        }, PRELOAD_DELAY_MS);
        return () => window.clearTimeout(timer);
    }, [deviceId]);
}
