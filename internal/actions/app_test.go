package actions

import (
	"adb-tool-wails/internal/adb"
	"adb-tool-wails/internal/types"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestUninstallApp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake ADB uses a POSIX script")
	}
	const pkg = "com.example.app"
	for _, tc := range []struct {
		name, packageName, body, wantError string
	}{
		{"success", pkg, "echo Success", ""},
		{"invalid package", "com.example.app;echo bad", "echo Success", "包名不合法"},
		{"failure output", pkg, "echo 'Failure [blocked]'", "Failure [blocked]"},
		{"delete failure output", pkg, "echo DELETE_FAILED_INTERNAL_ERROR >&2", "DELETE_FAILED_INTERNAL_ERROR"},
		{"nonzero exit", pkg, "echo 'device offline' >&2\nexit 1", "device offline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adbPath, callsPath := packageTestADB(t, tc.body)
			result := UninstallApp(adb.ExecuteParams{AdbPath: adbPath, DeviceId: "serial-123", PackageName: tc.packageName})
			if tc.wantError == "" {
				want := &types.PackageChange{DeviceId: "serial-123", PackageName: pkg, Action: "removed"}
				if result.Error != "" || !reflect.DeepEqual(result.PackageChange, want) {
					t.Fatalf("result=%+v change=%+v; want %+v", result, result.PackageChange, want)
				}
			} else if !strings.Contains(result.Error, tc.wantError) || result.PackageChange != nil {
				t.Fatalf("result=%+v; want error containing %q without a package change", result, tc.wantError)
			}
			calls, err := os.ReadFile(callsPath)
			if tc.packageName != pkg {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("invalid package reached ADB: calls=%q err=%v", calls, err)
				}
				return
			}
			if err != nil || string(calls) != "-s serial-123 uninstall "+pkg+"\n" {
				t.Fatalf("calls=%q err=%v", calls, err)
			}
		})
	}
}

func TestListInstalledPackages(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake ADB uses a POSIX script")
	}
	const user0 = "-s serial-123 shell pm list packages --user 0\n"
	const fallback = "-s serial-123 shell pm list packages\n"
	for _, tc := range []struct {
		name, body, wantCalls, wantError string
		wantPackages                     []string
	}{
		{"strict parsing", `printf 'Warning: test\npackage:com.example.z\r\ncom.example.invalid\npackage:com.example.a\npackage:com.example.z\npackage:\npackage:invalid row\n'
echo 'package:stderr.noise' >&2`, user0, "", []string{"com.example.a", "com.example.z"}},
		{"empty", "echo 'Warning: test' >&2", user0, "", []string{}},
		{"legacy fallback", `if [ "$7" = --user ]; then echo 'Error: Unknown option: --user' >&2; exit 1; fi
echo 'package:com.example.legacy'`, user0 + fallback, "", []string{"com.example.legacy"}},
		{"legacy fallback exit zero", `if [ "$7" = --user ]; then echo 'Error: Unknown option: --user'; exit 0; fi
echo 'package:com.example.legacy'`, user0 + fallback, "", []string{"com.example.legacy"}},
		{"failed fallback", `if [ "$7" = --user ]; then echo 'Error: Unknown option: --user'; exit 1; fi
echo 'device offline' >&2; exit 1`, user0 + fallback, "device offline", nil},
		{"offline", "echo 'device offline' >&2; exit 1", user0, "device offline", nil},
		{"permission error exit zero", "echo 'Exception occurred while executing list: permission denied' >&2", user0, "permission denied", nil},
		{"unknown unrelated option", "echo 'Error: Unknown option: --user-other' >&2; exit 1", user0, "--user-other", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adbPath, callsPath := packageTestADB(t, tc.body)
			param := adb.ExecuteParams{AdbPath: adbPath, DeviceId: "serial-123"}
			packages, err := ListInstalledPackages(param)
			if tc.wantError == "" && err != nil || tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("err=%v; want %q", err, tc.wantError)
			}
			if !reflect.DeepEqual(packages, tc.wantPackages) {
				t.Fatalf("packages=%v; want %v", packages, tc.wantPackages)
			}
			result := GetAllPackages(param)
			if result.Res != strings.Join(tc.wantPackages, "\n") || (result.Error != "") != (tc.wantError != "") {
				t.Fatalf("unexpected legacy result: %+v", result)
			}
			calls, err := os.ReadFile(callsPath)
			if err != nil || string(calls) != tc.wantCalls+tc.wantCalls {
				t.Fatalf("calls=%q err=%v; want %q twice", calls, err, tc.wantCalls)
			}
		})
	}
}

func TestListInstalledPackagesCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	packages, err := ListInstalledPackages(adb.ExecuteParams{Ctxt: ctx, AdbPath: "unused-adb"})
	if packages != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("packages=%v err=%v; want cancellation", packages, err)
	}
}

func packageTestADB(t *testing.T, body string) (adbPath, callsPath string) {
	t.Helper()
	dir := t.TempDir()
	adbPath, callsPath = filepath.Join(dir, "fake adb"), filepath.Join(dir, "calls")
	t.Setenv("PACKAGE_TEST_CALLS", callsPath)
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$PACKAGE_TEST_CALLS\"\n" + body + "\n"
	if err := os.WriteFile(adbPath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return adbPath, callsPath
}

func TestClearApp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake ADB uses a POSIX script")
	}
	const exception = "Exception occurred while executing 'clear':\njava.lang.SecurityException: Permission denied"
	for _, tc := range []struct {
		name, output string
		exitCode     string
		stderr       bool
		failed       bool
	}{
		{"success", "Success\n", "0", false, false},
		{"CRLF success", "Success\r\n", "0", false, false},
		{"exception stdout exit zero", exception, "0", false, true},
		{"exception stderr exit zero", exception, "0", true, true},
		{"exception exit nonzero", exception, "1", true, true},
		{"failed exit zero", "Failed\n", "0", false, true},
		{"empty output", "", "0", false, true},
		{"success output but nonzero exit", "Success\n", "1", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "fake adb")
			outputPath := filepath.Join(dir, "output")
			callsPath := filepath.Join(dir, "calls")
			if err := os.WriteFile(outputPath, []byte(tc.output), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CLEAR_TEST_OUTPUT", outputPath)
			t.Setenv("CLEAR_TEST_CALLS", callsPath)
			redirect := ""
			if tc.stderr {
				redirect = " >&2"
			}
			script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$CLEAR_TEST_CALLS\"\ncat \"$CLEAR_TEST_OUTPUT\"" + redirect + "\nexit " + tc.exitCode + "\n"
			if err := os.WriteFile(path, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			param := adb.ExecuteParams{AdbPath: path, DeviceId: "3B6F5PE7KFB5M797", PackageName: "com.baidu.input_oppo"}
			result := ClearApp(param)
			if (result.Error != "") != tc.failed || result.Res != strings.TrimSpace(tc.output) {
				t.Fatalf("unexpected clear result: %+v", result)
			}
			if tc.failed && tc.output != "" && !strings.Contains(result.Error, strings.TrimSpace(tc.output)) {
				t.Fatalf("missing failure details: %+v", result)
			}
			if tc.failed {
				if err := os.Remove(callsPath); err != nil {
					t.Fatal(err)
				}
				result = ClearAndRestartApp(param)
				if result.Error == "" {
					t.Fatal("clear and restart must fail when clearing fails")
				}
			}
			calls, err := os.ReadFile(callsPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(calls) != "-s 3B6F5PE7KFB5M797 shell pm clear com.baidu.input_oppo\n" {
				t.Fatalf("unexpected commands (must not restart after failure): %s", calls)
			}
		})
	}
}
