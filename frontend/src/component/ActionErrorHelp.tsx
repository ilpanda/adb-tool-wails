import {useState} from 'react';
import {Button, message} from 'antd';
import {ExecuteAction} from '../../wailsjs/go/main/App';
import {getActionErrorGuidance} from '../actions/actionErrors';
import type {ActionTask} from '../store/actionTaskStore';
import {t, useLocale} from '../i18n';

// 通知、执行记录和详情共享同一说明。原始异常仍保存在任务中。
export function ActionErrorHelp({task, onDetails, showTitle = true}: {
    task: ActionTask;
    onDetails?: () => void;
    showTitle?: boolean;
}) {
    useLocale();
    const [opening, setOpening] = useState(false);
    const guidance = getActionErrorGuidance(task);
    if (!guidance) return null;

    async function openSettings() {
        if (!task.deviceId || !task.packageName || opening) return;
        setOpening(true);
        try {
            // 使用失败时保存的目标，不能随当前设备或目标应用的切换而变化。
            const result = await ExecuteAction({
                action: 'jump-application-detail',
                targetPackageName: task.packageName,
                deviceId: task.deviceId,
            });
            if (result.error) message.error(t("无法打开: {0}", [result.error]));
            else message.success(t("已在手机上打开应用设置"));
        } catch (error) {
            message.error(t("无法打开: {0}", [error instanceof Error ? error.message : String(error)]));
        } finally {
            setOpening(false);
        }
    }

    return (
        <div className="min-w-0 font-sans text-[14px] leading-5">
            {showTitle && <div className="mb-2 font-medium text-error">{guidance.title}</div>}
            <p className="m-0 text-ink">{guidance.summary}</p>
            <p className="mb-0 mt-2 text-body">{guidance.description}</p>
            <div className="mt-3 flex flex-wrap gap-2">
                <Button size="small" className="!rounded-md" loading={opening}
                        disabled={!task.deviceId || !task.packageName} onClick={() => void openSettings()}>
                    {t("打开应用设置")}
                </Button>
                {onDetails && <Button size="small" className="!rounded-md" onClick={onDetails}>
                    {t("查看错误详情")}
                </Button>}
            </div>
        </div>
    );
}
