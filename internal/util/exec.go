package util

import (
	"bytes"
	"fmt"
	"log"
	"regexp"
	"runtime"
	"strings"
)

// Exec executes a shell command
func Exec(command string, ignoreError bool, exitWhen func(string) bool) (string, error) {
	cmd := shellCommand(command)
	ConfigureCommand(cmd)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()

	stdoutStr := normalizeCommandOutput(stdout.Bytes())
	stderrStr := normalizeCommandOutput(stderr.Bytes())

	output := stdoutStr
	if stdoutStr != "" && stderrStr != "" {
		if !strings.HasSuffix(output, "\n") {
			output += "\n"
		}
		output += stderrStr
	} else if stderrStr != "" {
		output = stderrStr
	}

	// 输出不代表成功；保留失败退出码和完整输出供调用方展示。
	if err != nil && !ignoreError {
		return output, err
	}

	// stderr 也可能只是 adb daemon 的启动信息，不能单凭输出通道判失败。
	if stderrStr != "" && exitWhen != nil && exitWhen(stderrStr) {
		return output, fmt.Errorf("%s", strings.TrimSpace(stderrStr))
	}

	return output, nil
}

func ExecBackground(command string) error {
	cmd := shellCommand(command)
	ConfigureCommand(cmd)

	// 不捕获输出，让它在后台运行
	cmd.Stdout = nil
	cmd.Stderr = nil

	// Start 只启动进程，不等待结束
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start command failed: %w", err)
	}

	// 可选：在 goroutine 中等待进程，防止僵尸进程
	go func() {
		_ = cmd.Wait()
	}()

	return nil
}

var reSafeHostArg = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

// QuoteHostArg 给拼进本机命令行的参数（adb 路径、设备序列号、本地文件路径）加引号，
// 路径含空格时（如 C:\Program Files、~/Library/Application Support）不会被拆开。
// macOS / Linux 由 /bin/sh 解析，用单引号；Windows 由 cmd.exe 解析，用双引号（Windows 路径不能包含双引号）
func QuoteHostArg(value string) string {
	if reSafeHostArg.MatchString(value) {
		return value
	}
	if runtime.GOOS == "windows" {
		return `"` + value + `"`
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func Log(msg string) {
	log.Println(msg)
}

func LogE(msg string) {
	log.Printf("[Error] : %s", msg)
}
