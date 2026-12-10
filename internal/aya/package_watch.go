package aya

import (
	"adb-tool-wails/internal/adb"
	"fmt"
)

// PackageWatchEvent conveys a change hint. The package may have changed again by
// the time the host receives it, so consumers must check the current state.
type PackageWatchEvent struct {
	Action      string
	PackageName string
	UserId      int
}

func WatchPackages(param adb.ExecuteParams, dex string, ready func(), receive func(PackageWatchEvent) error) error {
	return withShellPipe(param, dex, AyaDexVersion, shellSession{name: "package-watch", entryPoint: "PackageWatchSession"}, func(c *Client, _ map[string]interface{}) error {
		result, err := c.SendMessage("watchPackages", nil)
		if err != nil {
			return err
		}
		if result["status"] != "watching" {
			return fmt.Errorf("package watch registration: %v", result["status"])
		}
		ready()
		for {
			result, err := c.SendMessage("nextPackageChange", nil)
			if err != nil {
				return err
			}
			if result["status"] == "idle" {
				continue
			}
			if result["status"] != "ok" {
				return fmt.Errorf("package watch response: %v", result["status"])
			}
			action, _ := result["action"].(string)
			name, _ := result["packageName"].(string)
			user, ok := result["userId"].(float64)
			if !ok || user < 0 || user > 1<<31-1 || user != float64(int(user)) {
				return fmt.Errorf("invalid package watch user ID")
			}
			switch action {
			case "added", "changed", "removed":
				if !adb.ValidPackageName(name) {
					return fmt.Errorf("invalid package watch package name")
				}
			case "reconcile":
			default:
				return fmt.Errorf("invalid package watch action %q", action)
			}
			if err := receive(PackageWatchEvent{Action: action, PackageName: name, UserId: int(user)}); err != nil {
				return err
			}
		}
	})
}
