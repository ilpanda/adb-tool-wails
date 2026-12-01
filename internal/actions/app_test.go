package actions

import (
	"adb-tool-wails/internal/adb"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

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
