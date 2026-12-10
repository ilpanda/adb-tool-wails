package main

import (
	"adb-tool-wails/internal/actions"
	"adb-tool-wails/internal/adb"
	"adb-tool-wails/internal/apps"
	"adb-tool-wails/internal/aya"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// GetApplicationListWithProgress starts a full load, replacing the previous load.
func (a *App) GetApplicationListWithProgress(deviceId, requestId string) ([]aya.PackageInfo, error) {
	if a.adbPath == "" {
		return nil, errors.New("ADB path not configured")
	}
	if requestId == "" {
		requestId = uuid.NewString()
	}
	return a.appLoader.Load(a.ctx, a.buildParam(deviceId), a.ayaDexPath, actions.ListInstalledPackages, func(p aya.Progress) {
		runtime.EventsEmit(a.ctx, "app-list-progress", AppListProgress{DeviceId: deviceId, RequestId: requestId, Progress: p})
	}, func(apps []aya.PackageInfo) {
		runtime.EventsEmit(a.ctx, "app-list-batch", AppListBatch{DeviceId: deviceId, RequestId: requestId, Apps: apps})
	})
}

type AppListProgress struct {
	DeviceId  string `json:"deviceId"`
	RequestId string `json:"requestId"`
	aya.Progress
}

type AppListBatch struct {
	DeviceId  string            `json:"deviceId"`
	RequestId string            `json:"requestId"`
	Apps      []aya.PackageInfo `json:"apps"`
}

func (a *App) CancelApplicationListLoading() {
	a.appLoader.Cancel()
}

func (a *App) StartPackageWatch(deviceId string) error {
	param, err := a.packageParam(deviceId)
	if err != nil {
		return err
	}
	if a.packageWatcher == nil || a.ayaDexPath == "" {
		return errors.New("Aya package watch unavailable")
	}
	return a.packageWatcher.Start(param)
}

func (a *App) StopPackageWatch(deviceId string) {
	if a.packageWatcher != nil && strings.TrimSpace(deviceId) != "" {
		a.packageWatcher.Stop(deviceId)
	}
}

func (a *App) GetPackageWatchStatus() apps.WatchStatus {
	if a.packageWatcher == nil {
		return apps.WatchStatus{State: "off"}
	}
	return a.packageWatcher.Status()
}

func (a *App) ReconcileInstalledPackages(deviceId string) ([]string, error) {
	param, err := a.packageParam(deviceId)
	if err != nil {
		return nil, err
	}
	return actions.ListInstalledPackages(param)
}

func (a *App) GetPackageInfos(deviceId string, packageNames []string) ([]aya.PackageInfo, error) {
	param, err := a.packageParam(deviceId)
	if err != nil {
		return nil, err
	}
	return aya.FetchPackageInfos(param.Ctxt, param, a.ayaDexPath, packageNames)
}

func (a *App) packageParam(deviceId string) (adb.ExecuteParams, error) {
	if strings.TrimSpace(deviceId) == "" {
		return adb.ExecuteParams{}, errors.New("device serial required")
	}
	if a.adbPath == "" {
		return adb.ExecuteParams{}, errors.New("ADB path not configured")
	}
	return a.buildParam(deviceId), nil
}
