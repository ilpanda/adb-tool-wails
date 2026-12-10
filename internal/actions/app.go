// Package actions 实现快捷功能：每个函数对应前端的一个操作，结果统一返回 types.ExecResult。
package actions

import (
	"adb-tool-wails/internal/adb"
	"adb-tool-wails/internal/i18n"
	"adb-tool-wails/internal/types"
	"adb-tool-wails/internal/util"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// 应用相关操作：当前页面、启动 / 结束 / 清除数据、权限、包信息、导出与卸载

var reFragmentRow = regexp.MustCompile(`^\s*#\d+`)

func GetCurrentPackageAndActivityName(param adb.ExecuteParams) types.ExecResult {
	cmd := adb.ShellCommand(param.AdbPath, param.DeviceId, "dumpsys activity activities")
	result, err := util.Exec(cmd, true, nil)
	if err != nil {
		return types.NewExecResultFromError(cmd, "", err)
	}

	for _, line := range util.MultiLine(result) {
		if !strings.Contains(line, "mResumedActivity") && !strings.Contains(line, "ResumedActivity") {
			continue
		}
		component := extractActivityComponent(line)
		if component != "" {
			return types.NewExecResultSuccess(cmd, component)
		}
	}

	return types.NewExecResultErrorString(cmd, "not found")
}

func GetCurrentPackageName(param adb.ExecuteParams) types.ExecResult {
	res := GetCurrentPackageAndActivityName(param)
	if res.Error != "" {
		return res
	}
	packageName, _, found := strings.Cut(res.Res, "/")
	if !found {
		return types.NewExecResultErrorString(res.Cmd, "not found")
	}
	return types.NewExecResultSuccess(res.Cmd, packageName)
}

func GetAllActivity(param adb.ExecuteParams) types.ExecResult {
	cmd := adb.ShellCommand(param.AdbPath, param.DeviceId, "dumpsys activity activities")
	result, err := util.Exec(cmd, true, nil)
	if err != nil {
		return types.NewExecResultFromError(cmd, "", err)
	}

	lines := filterActivityHistoryLines(result)
	return types.NewExecResultSuccess(cmd, strings.Join(lines, "\n"))
}

func GetAllFragment(param adb.ExecuteParams) types.ExecResult {
	cmd := adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("dumpsys activity %s", param.PackageName))
	result, err := util.Exec(cmd, true, nil)
	if err != nil {
		return types.NewExecResultFromError(cmd, "", err)
	}

	lines := filterFragmentLines(result)
	return types.NewExecResultSuccess(cmd, strings.Join(lines, "\n"))
}

func extractActivityComponent(line string) string {
	for _, field := range strings.Fields(line) {
		if !strings.Contains(field, "/") {
			continue
		}
		return strings.Trim(field, "{}")
	}
	return ""
}

func filterActivityHistoryLines(content string) []string {
	lines := util.MultiLine(content)
	result := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.Contains(line, "Hist #") || strings.Contains(line, "* Hist") {
			result = append(result, line)
		}
	}
	return result
}

func filterFragmentLines(content string) []string {
	lines := util.MultiLine(content)
	result := make([]string, 0, len(lines))
	for _, line := range lines {
		if !reFragmentRow.MatchString(line) {
			continue
		}
		if strings.Contains(line, "ReportFragment") || strings.Contains(line, "plan") {
			continue
		}
		result = append(result, line)
	}
	return result
}

func KillApp(param adb.ExecuteParams) types.ExecResult {
	cmd := adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("am force-stop %s", param.PackageName))
	return execCmd(cmd)
}

func ClearApp(param adb.ExecuteParams) types.ExecResult {
	cmd := adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("pm clear %s", param.PackageName))
	result := execCmd(cmd)
	// 部分设备即使返回异常或 Failed，adb 的退出码仍为 0。
	// pm clear 必须明确返回 Success，才认为数据清除成功。
	if result.Error == "" && strings.TrimSpace(result.Res) != "Success" {
		result.Error = result.Res
		if result.Error == "" {
			result.Error = i18n.T("未收到清除数据成功的确认")
		}
	}
	return result
}

// 定义危险权限列表（Android 常见的运行时权限）
var dangerousPermissions = map[string]bool{
	"android.permission.READ_CALENDAR":              true,
	"android.permission.WRITE_CALENDAR":             true,
	"android.permission.CAMERA":                     true,
	"android.permission.READ_CONTACTS":              true,
	"android.permission.WRITE_CONTACTS":             true,
	"android.permission.GET_ACCOUNTS":               true,
	"android.permission.ACCESS_FINE_LOCATION":       true,
	"android.permission.ACCESS_COARSE_LOCATION":     true,
	"android.permission.ACCESS_BACKGROUND_LOCATION": true,
	"android.permission.RECORD_AUDIO":               true,
	"android.permission.READ_PHONE_STATE":           true,
	"android.permission.READ_PHONE_NUMBERS":         true,
	"android.permission.CALL_PHONE":                 true,
	"android.permission.ANSWER_PHONE_CALLS":         true,
	"android.permission.READ_CALL_LOG":              true,
	"android.permission.WRITE_CALL_LOG":             true,
	"android.permission.ADD_VOICEMAIL":              true,
	"android.permission.USE_SIP":                    true,
	"android.permission.PROCESS_OUTGOING_CALLS":     true,
	"android.permission.BODY_SENSORS":               true,
	"android.permission.SEND_SMS":                   true,
	"android.permission.RECEIVE_SMS":                true,
	"android.permission.READ_SMS":                   true,
	"android.permission.RECEIVE_WAP_PUSH":           true,
	"android.permission.RECEIVE_MMS":                true,
	"android.permission.READ_EXTERNAL_STORAGE":      true,
	"android.permission.WRITE_EXTERNAL_STORAGE":     true,
	"android.permission.ACCESS_MEDIA_LOCATION":      true,
	"android.permission.ACTIVITY_RECOGNITION":       true,
	"android.permission.READ_MEDIA_IMAGES":          true,
	"android.permission.READ_MEDIA_VIDEO":           true,
	"android.permission.READ_MEDIA_AUDIO":           true,
	"android.permission.NEARBY_WIFI_DEVICES":        true,
	"android.permission.BLUETOOTH_SCAN":             true,
	"android.permission.BLUETOOTH_CONNECT":          true,
	"android.permission.BLUETOOTH_ADVERTISE":        true,
	"android.permission.POST_NOTIFICATIONS":         true,
}

func GrantAllPermission(param adb.ExecuteParams) types.ExecResult {
	dumpCmd := adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("dumpsys package %s", param.PackageName))
	dumpPackage := execCmd(dumpCmd)
	if dumpPackage.Error != "" {
		return types.NewExecResultErrorString(dumpCmd, dumpPackage.Error)
	}

	allPermissions := getRequestedPermissions(util.MultiLine(dumpPackage.Res))

	var grantablePermissions []string
	for _, perm := range allPermissions {
		if dangerousPermissions[perm] {
			grantablePermissions = append(grantablePermissions, perm)
		}
	}

	if len(grantablePermissions) == 0 {
		return types.NewExecResultSuccess(dumpCmd, i18n.T("未找到需要授权的危险权限"))
	}

	var grantCmdsForExec []string
	var grantCmdsForDisplay []string

	for _, perm := range grantablePermissions {
		grantCmdsForExec = append(grantCmdsForExec, fmt.Sprintf("pm grant %s %s 2>&1", param.PackageName, perm))
		displayCmd := adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("pm grant %s %s", param.PackageName, perm))
		grantCmdsForDisplay = append(grantCmdsForDisplay, displayCmd)
	}

	batchCmd := adb.ShellCommand(param.AdbPath, param.DeviceId, strings.Join(grantCmdsForExec, " ; "))
	result := execCmd(batchCmd)

	successCount := len(grantablePermissions)
	if result.Res != "" {
		errorLines := strings.Split(result.Res, "\n")
		for _, line := range errorLines {
			if strings.Contains(line, "Exception") {
				successCount--
			}
		}
	}

	resMsg := fmt.Sprintf(i18n.T("授权完成: 成功 %d/%d 个危险权限"), successCount, len(grantablePermissions))
	if result.Res != "" && strings.Contains(result.Res, "Exception") {
		resMsg += i18n.T("\n部分权限授权失败（可能需要特殊处理）")
	}

	displayCmd := strings.Join(grantCmdsForDisplay, "\n")

	return types.ExecResult{
		Cmd:   displayCmd,
		Res:   resMsg,
		Error: "",
	}
}

func RevokePermission(param adb.ExecuteParams) types.ExecResult {
	cmd := adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("dumpsys package %s", param.PackageName))
	resCmd := cmd
	dumpPackage := execCmd(cmd)
	if dumpPackage.Error != "" {
		return types.NewExecResultErrorString(cmd, dumpPackage.Error)
	}

	lines := util.MultiLine(dumpPackage.Res)
	for _, line := range lines {
		if strings.Contains(line, "permission") && strings.Contains(line, "granted=true") {
			parts := strings.Split(line, ":")
			if len(parts) > 0 {
				permission := strings.TrimSpace(parts[0])
				revokeCmd := adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("pm revoke %s %s", param.PackageName, permission))
				resCmd = resCmd + "\n" + revokeCmd
				execCmd(revokeCmd)
			}
		}
	}
	return types.NewExecResultSuccess(resCmd, "")
}

func RestartApp(param adb.ExecuteParams) types.ExecResult {
	killAppRes := KillApp(param)
	resCmd := killAppRes.Cmd
	if killAppRes.Error != "" {
		return killAppRes
	}
	startAppRes := StartActivity(param)
	resCmd = resCmd + "\n" + startAppRes.Cmd
	if startAppRes.Error != "" {
		return types.NewExecResultErrorString(resCmd, startAppRes.Error)
	}
	return types.NewExecResultSuccess(resCmd, "")
}

func ClearAndRestartApp(param adb.ExecuteParams) types.ExecResult {
	clearAppRes := ClearApp(param)
	resCmd := clearAppRes.Cmd
	if clearAppRes.Error != "" {
		return clearAppRes
	}

	inputMethodCmd := IsInputMethod(param)

	if inputMethodCmd.Res != "" {
		resCmd = resCmd + "\n" + inputMethodCmd.Cmd
		changeInputMethodCmd := execCmd(adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("settings put secure default_input_method %s", inputMethodCmd.Res)))
		resCmd = resCmd + "\n" + changeInputMethodCmd.Cmd
		if changeInputMethodCmd.Error != "" {
			return types.NewExecResultErrorString(resCmd, changeInputMethodCmd.Error)
		}
		return types.NewExecResultSuccess(resCmd, "")
	}

	startAppRes := StartActivity(param)
	resCmd = resCmd + "\n" + startAppRes.Cmd
	if startAppRes.Error != "" {
		return types.NewExecResultErrorString(resCmd, startAppRes.Error)
	}
	return types.NewExecResultSuccess(resCmd, "")
}

func IsInputMethod(param adb.ExecuteParams) types.ExecResult {
	inputMethodRes := listInputMethodService(param)
	if inputMethodRes.Error != "" {
		return inputMethodRes
	}
	array := util.MultiLine(inputMethodRes.Res)
	for _, s := range array {
		if strings.Contains(s, param.PackageName) {
			return types.NewExecResultSuccess(inputMethodRes.Cmd, strings.TrimSpace(s))
		}
	}
	return types.NewExecResultErrorString(inputMethodRes.Cmd, "")
}

func listInputMethodService(param adb.ExecuteParams) types.ExecResult {
	cmd := adb.ShellCommand(param.AdbPath, param.DeviceId, "ime list -s")
	result := execCmd(cmd)
	if result.Res != "" {
		result.Res = strings.TrimSpace(result.Res)
	}
	return result
}

// StartActivity 打开应用的启动页；monkey 的原始输出很长，这里只返回结论
func StartActivity(param adb.ExecuteParams) types.ExecResult {
	cmd := adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("monkey -p %s -c android.intent.category.LAUNCHER 1", param.PackageName))
	result := execCmd(cmd)
	switch {
	case result.Error != "":
		return result
	case strings.Contains(result.Res, "No activities found"):
		result.Error = i18n.T("该应用没有可启动的页面（没有声明 LAUNCHER Activity）")
	case strings.Contains(result.Res, "Events injected"):
		result.Res = i18n.T("已启动")
	}
	return result
}

func GetAppInstallPath(param adb.ExecuteParams) types.ExecResult {
	cmd := adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("pm path %s", param.PackageName))
	return execCmd(cmd)
}

func ExportAppPackagePath(param adb.ExecuteParams) types.ExecResult {
	pathCmd := adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("pm path %s", param.PackageName))
	pathResult := execCmd(pathCmd)
	if pathResult.Error != "" {
		return pathResult
	}
	param.Stage(adb.StageDialog)
	dir, err := runtime.OpenDirectoryDialog(param.Ctxt, runtime.OpenDialogOptions{
		Title: i18n.T("选择导出目录"),
	})
	param.Stage(adb.StageRunning)

	if err != nil {
		return types.NewExecResultErrorString(pathCmd, err.Error())
	}

	if dir == "" {
		return types.NewExecResultCanceled(pathCmd, i18n.T("用户取消选择导出目录"))
	}
	// 分包应用会返回多行 package:，基础包在第一行
	path := strings.TrimPrefix(strings.TrimSpace(strings.Split(strings.TrimSpace(pathResult.Res), "\n")[0]), "package:")

	targetApkName := filepath.Join(strings.TrimSpace(dir), param.PackageName+".apk")
	param.Stage(adb.StagePulling)
	// 以参数列表执行，导出目录含空格时也能正确拉取
	result := runAPKCommand(param, "pull", path, targetApkName)
	if result.Error == "" {
		result.LocalPath = targetApkName
		result.Res = fmt.Sprintf(i18n.T("APK 已导出到: %s"), targetApkName)
	}
	return result
}

func getRequestedPermissions(lines []string) []string {
	var permissions []string
	inPermissionSection := false

	for _, line := range lines {
		if !strings.Contains(line, ".permission.") {
			inPermissionSection = false
		}
		if strings.Contains(line, "requested permissions:") {
			inPermissionSection = true
			continue
		}
		if inPermissionSection {
			permissionName := strings.TrimSpace(strings.ReplaceAll(line, ":", ""))
			permissions = append(permissions, permissionName)
		}
	}
	return permissions
}

func GetAllPackages(param adb.ExecuteParams) types.ExecResult {
	packages, cmd, err := listInstalledPackages(param)
	if err != nil {
		return types.NewExecResultError(cmd, err)
	}
	return types.NewExecResultSuccess(cmd, strings.Join(packages, "\n"))
}

// ListInstalledPackages returns the sorted, unique installed package names for user 0.
// Legacy versions of pm that reject --user are queried with their default behavior.
func ListInstalledPackages(param adb.ExecuteParams) ([]string, error) {
	packages, _, err := listInstalledPackages(param)
	return packages, err
}

var unsupportedPackageListUser = regexp.MustCompile(`(?im)^[ \t]*(?:error:[ \t]*)?(?:unknown|unsupported|unrecognized|invalid)[ \t]+(?:option|argument)[ \t]*:?[ \t]*["']?--user(?:[\s"']|$)`)

func listInstalledPackages(param adb.ExecuteParams) ([]string, string, error) {
	ctx := param.Ctxt
	if ctx == nil {
		ctx = context.Background()
	}
	run := func(args ...string) (stdout, stderr string, err error) {
		cmd := exec.CommandContext(ctx, param.AdbPath, param.Args(args...)...)
		util.ConfigureCommand(cmd)
		var errors bytes.Buffer
		cmd.Stderr = &errors
		out, err := cmd.Output()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return string(out), errors.String(), err
	}
	args := []string{"shell", "pm", "list", "packages", "--user", "0"}
	stdout, stderr, err := run(args...)
	if ctx.Err() == nil && (unsupportedPackageListUser.MatchString(stdout) || unsupportedPackageListUser.MatchString(stderr)) {
		args = args[:4]
		stdout, stderr, err = run(args...)
	}
	command := param.CmdLine(args...)
	diagnostics := strings.TrimSpace(stdout + "\n" + stderr)
	if err != nil {
		if diagnostics != "" {
			err = fmt.Errorf("%w: %s", err, diagnostics)
		}
		return nil, command, err
	}
	for _, line := range strings.Split(diagnostics, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Error:") || strings.HasPrefix(line, "Exception occurred while executing") || unsupportedPackageListUser.MatchString(line) {
			return nil, command, fmt.Errorf("%s", diagnostics)
		}
	}
	packages := make([]string, 0)
	seen := make(map[string]bool)
	for _, line := range strings.Split(stdout, "\n") {
		packageName, ok := strings.CutPrefix(strings.TrimSpace(line), "package:")
		if ok && adb.ValidPackageName(packageName) && !seen[packageName] {
			seen[packageName] = true
			packages = append(packages, packageName)
		}
	}
	sort.Strings(packages)
	return packages, command, nil
}

func UninstallApp(param adb.ExecuteParams) types.ExecResult {
	if !adb.ValidPackageName(param.PackageName) {
		return types.NewExecResultErrorString("uninstall", i18n.T("包名不合法: ")+param.PackageName)
	}
	result := runAPKCommand(param, "uninstall", param.PackageName)
	if result.Error == "" {
		result.PackageChange = &types.PackageChange{DeviceId: param.DeviceId, PackageName: param.PackageName, Action: "removed"}
	}
	return result
}

func PackagePid(param adb.ExecuteParams) types.ExecResult {
	cmd := adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("pidof %s", param.PackageName))
	result := execCmd(cmd)
	if result.Error == "" && result.Res == "" {
		result.Error = i18n.T("pid is null，请检测应用是否运行。")
	}
	result.Res = strings.TrimSpace(result.Res)
	return result
}

// 跳转到 App 详情页
func JumpToAppDetailSettings(param adb.ExecuteParams) types.ExecResult {
	cmd := adb.ShellCommand(param.AdbPath, param.DeviceId, fmt.Sprintf("am start -a android.settings.APPLICATION_DETAILS_SETTINGS -d package:%s", param.PackageName))
	return execCmd(cmd)
}
