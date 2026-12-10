package aya

import (
	"adb-tool-wails/internal/adb"
	"context"
	"fmt"
)

// FetchPackageInfos has its own connection and does not affect Loader cancellation.
func FetchPackageInfos(ctx context.Context, param adb.ExecuteParams, dexPath string, packages []string) ([]PackageInfo, error) {
	apps := make([]PackageInfo, 0, len(packages))
	if len(packages) == 0 {
		return apps, nil
	}
	for _, name := range packages {
		if !adb.ValidPackageName(name) {
			return nil, fmt.Errorf("invalid package name: %q", name)
		}
	}
	param.Ctxt = ctx
	client := NewClient(param)
	if err := client.Connect(dexPath); err != nil {
		return nil, err
	}
	defer client.Close()
	for start := 0; start < len(packages); start += loadBatchSize {
		batch, err := client.GetPackageInfos(packages[start:min(start+loadBatchSize, len(packages))])
		if err != nil {
			return nil, err
		}
		apps = append(apps, batch...)
	}
	return apps, nil
}
