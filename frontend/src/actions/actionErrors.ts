import {t} from '../i18n';
import type {ActionTask} from '../store/actionTaskStore';

// 只解释明确的清除数据权限错误；其他错误保留原始信息，避免误导。
export function getActionErrorGuidance(task: Pick<ActionTask, 'action' | 'status' | 'error'>) {
    if (task.status !== 'error' || !['clear-data', 'clear-restart-app'].includes(task.action)) return;
    if (!task.error.includes('SecurityException') ||
        !task.error.includes('android.permission.CLEAR_APP_USER_DATA') ||
        !task.error.includes('does not have permission')) return;

    return {
        title: t("清除数据失败"),
        summary: t("手机系统未允许通过 ADB 清除该应用的数据。"),
        description: task.action === 'clear-restart-app'
            ? t("未继续重启应用。你可以前往手机「设置 → 应用管理」，找到该应用，尝试手动清除数据。")
            : t("你可以前往手机「设置 → 应用管理」，找到该应用，尝试手动清除数据。"),
    };
}
