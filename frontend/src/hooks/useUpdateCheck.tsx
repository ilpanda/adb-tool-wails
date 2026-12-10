import {t} from '../i18n';
import {useEffect} from 'react';
import {message} from 'antd';
import {EventsOn} from '../../wailsjs/runtime/runtime';
import {GetUpdateStatus, InstallUpdate} from '../../wailsjs/go/main/App';
import {useUpdateStore} from '../store/updateStore';

// 启动后稍等再检查，避免与设备连接等首批请求争抢。
const CHECK_DELAY_MS = 5000;

export async function installUpdate() {
    try {
        await InstallUpdate();
    } catch (error) {
        message.error(`${t("更新失败")} — ${String(error)}`);
    }
}

export function useUpdateCheck() {
    useEffect(() => {
        const {setStatus} = useUpdateStore.getState();
        GetUpdateStatus().then(setStatus);
        return EventsOn('update-status', setStatus);
    }, []);

    useEffect(() => {
        const timer = window.setTimeout(async () => {
            const store = useUpdateStore.getState();
            const info = await store.check();
            if (info?.hasUpdate && info.canInstall) await store.download();
        }, CHECK_DELAY_MS);
        return () => window.clearTimeout(timer);
    }, []);
}
