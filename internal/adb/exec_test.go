package adb

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestExecReportsExitFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake ADB uses a POSIX script")
	}
	for _, tc := range []struct {
		name, script, output string
		failed               bool
	}{
		{"success", "printf 'Success\\n'", "Success", false},
		{"daemon startup", "printf 'daemon started successfully\\n' >&2", "daemon started successfully", false},
		{"stdout failure", "printf 'Failed\\n'; exit 1", "Failed", true},
		{"stderr failure", "printf 'device offline\\n' >&2; exit 1", "device offline", true},
		{"mixed failure", "printf 'output'; printf 'error\\n' >&2; exit 1", "output\nerror", true},
		{"silent failure", "exit 1", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "fake adb")
			if err := os.WriteFile(path, []byte("#!/bin/sh\n"+tc.script+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			cmd := Command(path, "", "")
			result := Exec(cmd)
			if (result.Error != "") != tc.failed || result.Res != tc.output || result.Cmd != cmd {
				t.Fatalf("unexpected result: %+v", result)
			}
			if tc.failed && tc.output != "" && !strings.Contains(result.Error, tc.output) {
				t.Fatalf("missing failure details: %+v", result)
			}
		})
	}
}

func TestExecAllStopsOnFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("commands use POSIX shell syntax")
	}
	result := ExecAll("printf 'Failed'; exit 1", "printf 'must not run'")
	if result.Error != "Failed" || result.Res != "Failed" || result.Cmd != "printf 'Failed'; exit 1" {
		t.Fatalf("batch did not stop on failure: %+v", result)
	}
}
