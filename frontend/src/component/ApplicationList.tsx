import {t, useLocale, getLocale} from '../i18n';
import {memo, useCallback, useEffect, useMemo, useRef, useState} from 'react';
import {Button, Dropdown, Empty, Input, message, Pagination, Progress, Segmented, Tooltip, Typography} from 'antd';
import type {MenuProps} from 'antd';
import {AppstoreOutlined, MoreOutlined, ReloadOutlined, SearchOutlined} from '@ant-design/icons';
import {useDeviceStore} from '../store/deviceStore';
import {PackageInfo, useAppListStore} from '../store/appListStore';
import {usePackageListStore} from '../store/packageListStore';
import {usePerfMonitorStore} from '../store/perfMonitorStore';
import {useNavStore, VIEW} from '../store/navStore';
import {ActionType, quickActions} from '../data/quickActions';
import {runQuickAction} from '../actions/runQuickAction';
import PageHeader from './PageHeader';

const {Paragraph, Text} = Typography;

type FilterType = 'all' | 'user' | 'system';

const formatTime = (timestamp: number) => {
    if (!timestamp) return '-';
    return new Date(timestamp).toLocaleDateString(getLocale());
};

// 卡片操作复用快捷功能的定义：确认框、执行记录与结果提示都与快捷功能一致
const ALL_ACTIONS = () => (quickActions().flatMap(section => section.items));
const quickAction = (action: ActionType) => ALL_ACTIONS().find(item => item.action === action)!;

type CardAction = 'launch' | 'perf' | 'target' | 'export' | 'uninstall';

// 首屏数据到达前显示的骨架卡片数；分批加载中，当前页未满时在末尾补的骨架卡片数上限
const INITIAL_SKELETONS = 8;
const TRAILING_SKELETONS = 4;
const EMPTY_APPS: PackageInfo[] = [];

function ApplicationList() {
    const locale = useLocale();
    const {selectedDevice} = useDeviceStore();
    const list = useAppListStore();
    const {load} = list;
    const matchesDevice = selectedDevice?.id === list.loadedDeviceId;
    const apps = matchesDevice ? list.apps : EMPTY_APPS;
    const isLoading = matchesDevice && list.isLoading;
    const partial = matchesDevice && list.partial;
    const progress = matchesDevice ? list.progress : null;
    const targetPackage = usePackageListStore(state =>
        selectedDevice ? state.targetByDevice[selectedDevice.id] ?? '' : '');

    const [searchText, setSearchText] = useState('');
    const [filterType, setFilterType] = useState<FilterType>('all');
    const [currentPage, setCurrentPage] = useState(1);
    const [pageSize, setPageSize] = useState(20);

    const mountedRef = useRef(true);

    // 离开页面不取消加载：加载由 store 持有，会在后台继续完成并写入缓存
    useEffect(() => {
        mountedRef.current = true;
        return () => {
            mountedRef.current = false;
        };
    }, []);

    // 优先使用缓存（含后台预加载的结果）；预加载仍在进行时复用同一次加载
    const loadApps = async (force = false) => {
        if (!selectedDevice) {
            return;
        }
        if (force) {
            setCurrentPage(1);
        }
        const result = await load(selectedDevice.id, {force});
        if (!mountedRef.current || useDeviceStore.getState().selectedDevice?.id !== selectedDevice.id) {
            return;
        }
        if (result.status === 'loaded') {
            if (result.count > 0) {
                message.success(t("成功加载 {0} 个应用", [result.count]));
            } else {
                message.info(t("未找到应用"));
            }
        } else if (result.status === 'error') {
            message.error(t("加载失败: {0}", [result.error]));
        }
    };

    // 设备变化时加载（设备断开时的清理由 useAppListPreload 负责）
    useEffect(() => {
        if (selectedDevice) {
            loadApps(false);
        }
    }, [selectedDevice?.id]);

    // 手动刷新（强制重新加载）
    const handleRefresh = () => {
        if (!selectedDevice) {
            message.warning(t("请先连接设备"));
            return;
        }
        void loadApps(true);
        void usePackageListStore.getState().fetchPackages(selectedDevice.id);
    };

    const handleAction = useCallback(async (action: CardAction, app: PackageInfo) => {
        if (!selectedDevice) {
            message.warning(t("请先连接设备"));
            return;
        }
        const deviceId = selectedDevice.id;
        const ctx = {packageName: app.packageName, deviceId, deviceName: selectedDevice.name};
        switch (action) {
            case 'launch':
                await runQuickAction(quickAction('launch-app'), ctx);
                return;
            case 'export':
                await runQuickAction(quickAction('export-app'), ctx);
                return;
            case 'uninstall':
                await runQuickAction(quickAction('uninstall-app'), ctx);
                return;
            case 'target':
                usePackageListStore.getState().setTarget(deviceId, app.packageName);
                message.success(t("已将 {0} 设为快捷功能的目标应用", [app.label]));
                return;
            case 'perf': {
                const perf = usePerfMonitorStore.getState();
                if (perf.running && perf.packageName !== app.packageName) {
                    message.warning(t("性能监控正在监控 {0}，请先停止后再切换", [perf.packageName]));
                } else if (!perf.running) {
                    perf.setPackageName(app.packageName);
                }
                useNavStore.getState().setView(VIEW.perfMonitor);
                return;
            }
        }
    }, [selectedDevice]);

    // 过滤应用列表
    const filteredApps = useMemo(() => {
        let result = apps;

        switch (filterType) {
            case 'user':
                result = result.filter(app => !app.system);
                break;
            case 'system':
                result = result.filter(app => app.system);
                break;
        }

        if (searchText.trim()) {
            const searchLower = searchText.toLowerCase();
            result = result.filter(app =>
                app.packageName.toLowerCase().includes(searchLower) ||
                app.label.toLowerCase().includes(searchLower)
            );
        }

        return result;
    }, [apps, searchText, filterType, locale]);

    // 筛选条件变化时重置页码
    useEffect(() => {
        setCurrentPage(1);
    }, [searchText, filterType]);

    const lastPage = Math.max(1, Math.ceil(filteredApps.length / pageSize));
    const visiblePage = Math.min(currentPage, lastPage);
    useEffect(() => {
        if (!partial && currentPage > lastPage) setCurrentPage(lastPage);
    }, [currentPage, lastPage, partial]);

    // 分页
    const paginatedApps = useMemo(() => {
        const startIndex = (visiblePage - 1) * pageSize;
        return filteredApps.slice(startIndex, startIndex + pageSize);
    }, [filteredApps, visiblePage, pageSize, locale]);

    // 统计
    const stats = useMemo(() => ({
        total: apps.length,
        user: apps.filter(app => !app.system).length,
        system: apps.filter(app => app.system).length,
    }), [apps, locale]);

    const handlePageChange = (page: number, size: number) => {
        setCurrentPage(page);
        setPageSize(size);
    };

    // 判断是否显示空状态
    const showEmpty = !isLoading && apps.length === 0;
    const showLoading = isLoading && apps.length === 0;
    // 分批加载中：列表仍在增长，筛选结果可能不完整
    const streaming = isLoading && partial;
    const trailingSkeletons = streaming ? Math.min(TRAILING_SKELETONS, pageSize - paginatedApps.length) : 0;
    const filtering = filteredApps.length !== apps.length;

    let summary: string;
    if (streaming) {
        const loaded = progress?.total ? `${apps.length} / ${progress.total}` : `${apps.length}`;
        summary = filtering ? t("筛选出 {0} 个 · 仍在加载 {1}", [filteredApps.length, loaded]) : t("已加载 {0} 个应用", [loaded]);
    } else {
        summary = filtering ? t("筛选出 {0} / {1} 个应用", [filteredApps.length, apps.length]) : t("共 {0} 个应用", [apps.length]);
    }

    return (
        <div className="flex h-full min-w-0 flex-1 flex-col gap-5 overflow-hidden bg-canvas px-8 py-7 text-left text-ink">
            <PageHeader
                eyebrow="Apps · aya"
                title={t("应用列表")}
                description={selectedDevice ? t("{0} 上已安装的应用，可直接启动、导出或卸载", [selectedDevice.name]) : t("连接设备后查看已安装的应用")}
                actions={
                    <Button icon={<ReloadOutlined/>} onClick={handleRefresh} loading={isLoading} disabled={!selectedDevice}>
                        {t("刷新")}</Button>
                }
            />

            {/* 搜索与筛选 */}
            <div className="rounded-xl border border-hairline bg-elevated px-4 py-3 shadow-whisper">
                <div className="flex flex-wrap items-center gap-3">
                    <Input
                        placeholder={t("搜索应用名称或包名")}
                        prefix={<SearchOutlined className="text-faint"/>}
                        value={searchText}
                        onChange={(e) => setSearchText(e.target.value)}
                        allowClear
                        className="max-w-sm flex-1"
                    />
                    <Segmented
                        value={filterType}
                        onChange={(value) => setFilterType(value as FilterType)}
                        options={[
                            {label: t("全部 {0}", [stats.total]), value: 'all'},
                            {label: t("用户 {0}", [stats.user]), value: 'user'},
                            {label: t("系统 {0}", [stats.system]), value: 'system'},
                        ]}
                    />
                    <span className="ml-auto text-[12px] text-mute">{summary}</span>
                </div>
                {progress && !progress.completed && isLoading && (
                    <Progress
                        className="!mb-0 !mt-2"
                        size="small"
                        percent={progress.total > 0 ? Math.round((progress.current / progress.total) * 100) : 0}
                        status="active"
                        format={() => `${progress.current} / ${progress.total}`}
                    />
                )}
            </div>

            {/* 内容区域 */}
            <div className="min-h-0 flex-1 overflow-auto">
                {showLoading || (streaming && filteredApps.length === 0) ? (
                    <div className={CARD_GRID} aria-busy="true" aria-label={t("正在加载应用列表")}>
                        {Array.from({length: INITIAL_SKELETONS}, (_, i) => <SkeletonCard key={i}/>)}
                    </div>
                ) : showEmpty ? (
                    <div className="flex h-full items-center justify-center">
                        <Empty description={selectedDevice ? t("暂无应用数据，点击刷新加载") : t("请先连接设备")}/>
                    </div>
                ) : filteredApps.length === 0 ? (
                    <div className="flex h-full items-center justify-center">
                        <Empty description={t("未找到匹配的应用")}/>
                    </div>
                ) : (
                    <div className={CARD_GRID} aria-busy={streaming}>
                        {paginatedApps.map((app) => (
                            <AppCard key={app.packageName} app={app} isTarget={app.packageName === targetPackage} onAction={handleAction}/>
                        ))}
                        {Array.from({length: trailingSkeletons}, (_, i) => <SkeletonCard key={`skeleton-${i}`}/>)}
                    </div>
                )}
            </div>

            {/* 分页器 */}
            {filteredApps.length > 0 && (
                <div className="flex justify-end">
                    <Pagination
                        current={visiblePage}
                        pageSize={pageSize}
                        total={filteredApps.length}
                        onChange={handlePageChange}
                        showSizeChanger
                        showQuickJumper
                        showTotal={(total, range) => t("第 {0}-{1} 项，共 {2} 项", [range[0], range[1], total])}
                        pageSizeOptions={['12', '20', '40', '60', '100']}
                    />
                </div>
            )}
        </div>
    );
}

const CARD_GRID = 'grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4';

// 与 AppCard 布局一致的占位卡片
function SkeletonCard() {
    useLocale();
    const bar = 'animate-pulse rounded bg-hairline-soft';
    return (
        <div className="flex h-full flex-col rounded-xl border border-hairline bg-elevated shadow-whisper" aria-hidden="true">
            <div className="flex items-start gap-3 px-4 pt-4">
                <div className="h-11 w-11 shrink-0 animate-pulse rounded-xl bg-hairline-soft"/>
                <div className="min-w-0 flex-1 space-y-2 pt-0.5">
                    <div className={`h-3.5 w-2/5 ${bar}`}/>
                    <div className={`h-3 w-4/5 ${bar}`}/>
                </div>
                <div className="h-5 w-9 shrink-0 animate-pulse rounded-full bg-hairline-soft"/>
            </div>
            <div className="mt-3 space-y-2.5 border-t border-hairline-soft px-4 py-3">
                {['w-1/3', 'w-1/2', 'w-1/4', 'w-1/4'].map((w, i) => (
                    <div key={i} className="flex items-center justify-between gap-3">
                        <div className={`h-3 w-12 ${bar}`}/>
                        <div className={`h-3 ${w} ${bar}`}/>
                    </div>
                ))}
            </div>
            <div className="space-y-2 border-t border-hairline-soft px-4 py-3">
                <div className={`h-3 w-16 ${bar}`}/>
                <div className={`h-7 w-full ${bar}`}/>
                <div className={`h-3 w-20 ${bar}`}/>
                <div className={`h-7 w-full ${bar}`}/>
            </div>
            <div className="mt-auto flex items-center gap-2 border-t border-hairline-soft px-3 py-2.5">
                <div className={`h-6 w-14 ${bar}`}/>
                <div className={`h-6 w-20 ${bar}`}/>
            </div>
        </div>
    );
}

function InfoRow({label, children}: { label: string; children: React.ReactNode }) {
    useLocale();
    return (
        <div className="flex items-baseline justify-between gap-3 text-[12px]">
            <span className="shrink-0 text-mute">{label}</span>
            <span className="min-w-0 truncate text-right text-body">{children}</span>
        </div>
    );
}

function CopyBlock({label, value}: { label: string; value: string }) {
    useLocale();
    return (
        <div>
            <div className="mb-1 text-[12px] text-mute">{label}</div>
            <Paragraph
                className="!mb-0 break-all rounded-md bg-canvas px-2 py-1.5 !font-mono !text-[11px] !text-body"
                copyable={{tooltips: [t("复制"), t("已复制")]}}
            >
                {value}
            </Paragraph>
        </div>
    );
}

interface AppCardProps {
    app: PackageInfo;
    isTarget: boolean;
    onAction: (action: CardAction, app: PackageInfo) => void;
}

// 使用 memo 优化 AppCard，避免不必要的重渲染
const AppCard = memo(function AppCard({app, isTarget, onAction}: AppCardProps) {
    useLocale();
    const moreItems: MenuProps['items'] = [
        {key: 'target', icon: <i className="fa-solid fa-location-crosshairs w-4 text-[12px]"/>, label: t("设为目标应用"), disabled: isTarget},
        {key: 'export', icon: <i className="fa-solid fa-download w-4 text-[12px]"/>, label: t("导出 APK")},
        {type: 'divider'},
        {key: 'uninstall', icon: <i className="fa-solid fa-circle-minus w-4 text-[12px]"/>, label: t("卸载"), danger: true},
    ];

    return (
        <div className="flex h-full flex-col rounded-xl border border-hairline bg-elevated shadow-whisper transition-shadow hover:shadow-floating">
            <div className="flex items-start gap-3 px-4 pt-4">
                <div className="flex h-11 w-11 shrink-0 items-center justify-center overflow-hidden rounded-xl border border-hairline bg-canvas">
                    {app.icon ? (
                        <img src={app.icon} alt={app.label} className="h-full w-full object-cover" loading="lazy"/>
                    ) : (
                        <AppstoreOutlined className="text-[20px] text-faint"/>
                    )}
                </div>
                <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5">
                        <h3 className="truncate text-[14px] font-semibold text-ink" title={app.label}>{app.label}</h3>
                        {isTarget && (
                            <Tooltip title={t("快捷功能当前的目标应用")}>
                                <i className="fa-solid fa-location-crosshairs shrink-0 text-[11px] text-link"/>
                            </Tooltip>
                        )}
                    </div>
                    {/* 用 CSS 省略：antd 的 ellipsis 与 copyable 同用时要先渲染全文、再用 JS 测量截断，进入页面时会抖动 */}
                    <div className="flex min-w-0 items-center gap-1 text-[11.5px] leading-[18px]">
                        <span className="min-w-0 truncate font-mono text-mute" title={app.packageName}>{app.packageName}</span>
                        <Text className="shrink-0 !text-[11.5px]" copyable={{text: app.packageName, tooltips: [t("复制包名"), t("已复制")]}}/>
                    </div>
                </div>
                <span className={`shrink-0 rounded-full px-2 py-0.5 text-[11px] font-medium ${
                    app.system ? 'bg-hairline-soft text-mute' : 'bg-link-soft text-link-deep'
                }`}>
                    {app.system ? t("系统") : t("用户")}
                </span>
            </div>

            <div className="mt-3 space-y-1.5 border-t border-hairline-soft px-4 py-3">
                <InfoRow label={t("版本")}>
                    <span className="font-mono">{app.versionName || '-'}</span>
                    <span className="text-faint"> · {app.versionCode || '-'}</span>
                </InfoRow>
                <InfoRow label="SDK">
                    <span className="font-mono">min {app.minSdkVersion || '-'} · target {app.targetSdkVersion || '-'}</span>
                </InfoRow>
                <InfoRow label={t("首次安装")}>{formatTime(app.firstInstallTime)}</InfoRow>
                <InfoRow label={t("最后更新")}>{formatTime(app.lastUpdateTime)}</InfoRow>
            </div>

            <div className="space-y-2.5 border-t border-hairline-soft px-4 py-3">
                <CopyBlock label={t("APK 路径")} value={app.apkPath || '-'}/>
                {app.signatureSha256s?.map((sha256, index) => (
                    <CopyBlock key={index} label={index === 0 ? t("签名 SHA256") : t("签名 SHA256 #{0}", [index + 1])} value={sha256}/>
                ))}
            </div>

            <div className="mt-auto flex items-center gap-2 border-t border-hairline-soft px-3 py-2.5">
                <Button size="small" icon={<i className="fa-solid fa-play text-[11px]"/>} onClick={() => onAction('launch', app)}>
                    {t("启动")}</Button>
                <Button size="small" icon={<i className="fa-solid fa-chart-line text-[11px]"/>} onClick={() => onAction('perf', app)}>
                    {t("性能监控")}</Button>
                <Dropdown
                    trigger={['click']}
                    placement="bottomRight"
                    menu={{items: moreItems, onClick: ({key}) => onAction(key as CardAction, app)}}
                >
                    <Button size="small" type="text" icon={<MoreOutlined/>} className="ml-auto" aria-label={t("更多操作")}/>
                </Dropdown>
            </div>
        </div>
    );
});

export default ApplicationList;
