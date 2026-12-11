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
	"regexp"
	"slices"
	"sort"
	"strings"
)

func GetAllActivity(param adb.ExecuteParams) types.ExecResult {
	result := dumpActivity(param, "activities")
	if result.Error == "" {
		result.Res = formatActivityStack(result.Res)
	}
	return result
}

func GetCurrentFragments(param adb.ExecuteParams) types.ExecResult {
	stack := dumpActivity(param, "activities")
	if stack.Error != "" {
		return stack
	}
	pkg := foregroundPackage(stack.Res)
	if !adb.ValidPackageName(pkg) {
		return types.NewExecResultErrorString(stack.Cmd, i18n.T("未检测到前台应用。"))
	}
	result := dumpActivity(param, pkg)
	if result.Error == "Bad activity command, or no activities match: "+pkg {
		// A task can disappear between the stack and package dumps.
		result.Error = ""
	}
	if result.Error == "" {
		result.Res = formatPackageFragments(result.Res, pkg)
	}
	return result
}

func foregroundPackage(raw string) string {
	displays, resumed := parseActivityStack(raw)
	var first string
	for _, display := range displays {
		for _, task := range display.tasks {
			for _, item := range task.history {
				pkg, _, _ := strings.Cut(item.component, "/")
				if resumed[item.activityRecord] {
					return pkg
				}
				if first == "" {
					first = pkg
				}
			}
		}
	}
	return first
}

func dumpActivity(param adb.ExecuteParams, kind string) types.ExecResult {
	args := []string{"shell", "dumpsys", "activity", kind}
	command := param.CmdLine(args...)
	ctx := param.Ctxt
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, param.AdbPath, param.Args(args...)...)
	util.ConfigureCommand(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	output := stdout.String()
	if diagnostic := strings.TrimSpace(stderr.String()); diagnostic != "" {
		return types.NewExecResultErrorString(command, diagnostic)
	}
	if err != nil {
		if diagnostic := strings.TrimSpace(output); diagnostic != "" {
			return types.NewExecResultErrorString(command, diagnostic)
		}
		return types.NewExecResultError(command, err)
	}
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "Permission Denial:") || strings.HasPrefix(line, "Can't find service:") ||
			strings.HasPrefix(line, "Error:") || strings.HasPrefix(line, "Exception occurred while executing") {
			return types.NewExecResultErrorString(command, strings.TrimSpace(output))
		}
	}
	return types.NewExecResultSuccess(command, output)
}

var (
	displayHeader = regexp.MustCompile(`^Display\s+#(\d+)\b`)
	taskHeader    = regexp.MustCompile(`^(?:\*\s*)?(?:Task(?:Record)?\{[^\s}]+\s+#(\d+)\b|(?:RootTask|Stack)\s+#(\d+)\b)`)
	historyRow    = regexp.MustCompile(`^(?:\*\s*)?Hist\s+#(\d+):\s*ActivityRecord\{`)
	resumedRow    = regexp.MustCompile(`^(?:topResumedActivity|mResumedActivity|ResumedActivity|Resumed)\s*[:=]\s*ActivityRecord\{`)
	activityRow   = regexp.MustCompile(`ActivityRecord\{([^\s}]+)\s+(?:u\d+\s+)?([^\s}/]+/[^\s}]+)`)
)

type activityRecord struct{ hash, component string }

type activityHistory struct {
	activityRecord
	index string
}

type activityTask struct {
	id, mode, kind, visibility, affinity, component string
	indent                                          int
	history                                         []activityHistory
}

type activityDisplay struct {
	id    string
	tasks []*activityTask
}

func parseActivityStack(raw string) ([]*activityDisplay, map[activityRecord]bool) {
	var displays []*activityDisplay
	var display *activityDisplay
	var path []*activityTask
	var ungrouped *activityTask
	resumed := make(map[activityRecord]bool)
	for _, rawLine := range strings.Split(raw, "\n") {
		line := strings.TrimSpace(rawLine)
		switch {
		case displayHeader.MatchString(line):
			display = &activityDisplay{id: displayHeader.FindStringSubmatch(line)[1]}
			displays = append(displays, display)
			path, ungrouped = nil, nil
		case resumedRow.MatchString(line):
			if record := activityRow.FindStringSubmatch(line); record != nil {
				resumed[activityRecord{record[1], conciseComponent(record[2])}] = true
			}
		case taskHeader.MatchString(line):
			if display == nil {
				display = &activityDisplay{}
				displays = append(displays, display)
			}
			indent := lineIndent(rawLine)
			for len(path) > 0 && path[len(path)-1].indent >= indent {
				path = path[:len(path)-1]
			}
			task := parseActivityTask(line, indent, path)
			display.tasks = append(display.tasks, task)
			path = append(path, task)
		case historyRow.MatchString(line):
			record := activityRow.FindStringSubmatch(line)
			if record == nil {
				continue
			}
			if display == nil {
				display = &activityDisplay{}
				displays = append(displays, display)
			}
			var task *activityTask
			if len(path) > 0 {
				task = path[len(path)-1]
				// A parent can print its own history after a nested task.
				for len(path) > 1 && task.indent >= lineIndent(rawLine) {
					path = path[:len(path)-1]
					task = path[len(path)-1]
				}
			} else {
				if ungrouped == nil {
					ungrouped = &activityTask{}
					display.tasks = append(display.tasks, ungrouped)
				}
				task = ungrouped
			}
			task.history = append(task.history, activityHistory{
				activityRecord: activityRecord{record[1], conciseComponent(record[2])},
				index:          historyRow.FindStringSubmatch(line)[1],
			})
		}
	}

	return displays, resumed
}

func formatActivityStack(raw string) string {
	displays, resumed := parseActivityStack(raw)
	var output strings.Builder
	for _, display := range displays {
		showDisplay := display.id != ""
		for _, task := range display.tasks {
			if len(task.history) == 0 {
				continue
			}
			if showDisplay {
				fmt.Fprintf(&output, "Display #%s\n", display.id)
				showDisplay = false
			}
			writeActivityTask(&output, task, resumed)
		}
	}
	if output.Len() == 0 {
		return i18n.T("未检测到运行中的 Activity 任务栈。")
	}
	return strings.TrimRight(output.String(), "\n")
}

func parseActivityTask(line string, indent int, parents []*activityTask) *activityTask {
	match := taskHeader.FindStringSubmatch(line)
	task := &activityTask{id: match[1] + match[2], indent: indent}
	if len(parents) > 0 {
		parent := parents[len(parents)-1]
		task.mode, task.kind, task.visibility = parent.mode, parent.kind, parent.visibility
	}
	for _, field := range strings.Fields(line) {
		key, value, _ := strings.Cut(strings.TrimRight(field, "}:"), "=")
		switch key {
		case "mode", "windowingMode":
			if value != "undefined" {
				task.mode = value
			}
		case "type":
			if value != "undefined" {
				task.kind = value
			}
		case "visible", "isVisible":
			if value == "true" || value == "false" {
				task.visibility = value
			}
		case "A", "affinity":
			if _, affinity, ok := strings.Cut(value, ":"); ok {
				value = affinity
			}
			if value != "null" {
				task.affinity = value
			}
		case "I", "realActivity":
			task.component = value
		}
	}
	return task
}

func writeActivityTask(out *strings.Builder, task *activityTask, resumed map[activityRecord]bool) {
	indent := ""
	if task.id != "" {
		labels := make([]string, 0, 5)
		for _, item := range task.history {
			if resumed[item.activityRecord] {
				labels = append(labels, "foreground")
				break
			}
		}
		switch task.visibility {
		case "true":
			labels = append(labels, "visible")
		case "false":
			labels = append(labels, "not visible")
		}
		for _, value := range []string{task.kind, task.mode} {
			if value != "" {
				labels = append(labels, value)
			}
		}
		component := task.component
		if !strings.Contains(component, "/") {
			component = task.history[len(task.history)-1].component
		}
		pkg, _, _ := strings.Cut(component, "/")
		labels = append(labels, pkg)
		if task.affinity != "" && task.affinity != pkg {
			labels = append(labels, "affinity="+task.affinity)
		}
		fmt.Fprintf(out, "  Task #%s (%s)\n", task.id, strings.Join(labels, ", "))
		indent = "  "
	}
	for _, item := range task.history {
		fmt.Fprintf(out, "%s  #%s: %s", indent, item.index, item.component)
		if resumed[item.activityRecord] {
			out.WriteString(" [RESUMED]")
		}
		out.WriteByte('\n')
	}
}

func conciseComponent(component string) string {
	pkg, class, _ := strings.Cut(component, "/")
	if strings.HasPrefix(class, pkg+".") {
		return pkg + "/" + strings.TrimPrefix(class, pkg)
	}
	return component
}

func lineIndent(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

var (
	topTaskHeader      = regexp.MustCompile(`^TASK\s+.*?\bid=(\d+)\b`)
	topActivityHeader  = regexp.MustCompile(`^ACTIVITY\s+([^\s/]+/[^\s]+)\s+\S+\s+pid=(\d+|\(not running\))(?:\s|$)`)
	localActivityState = regexp.MustCompile(`^Local (Activity|FragmentActivity)\s+\S+\s+State:$`)
	activeFragments    = regexp.MustCompile(`^Active Fragments(?: in [^:]+)?:$`)
	fragmentRow        = regexp.MustCompile(`^(?:#\d+:\s+)?([\w.$]+)\{([[:xdigit:]]+)([^}]*)\}(?:\s+\((.*)\))?$`)
	fragmentID         = regexp.MustCompile(`^(?:0x|#)([[:xdigit:]]+)$`)
)

type topActivity struct {
	component, pid, taskID string
	resumed                bool
	stopped                bool
	timedOut               bool
	body                   []string
}

type dumpFragment struct {
	name, hash, id, tag        string
	hidden, detached, removing bool
	notAdded                   bool
	children                   []dumpFragment
}

func parseTopActivities(raw string) []topActivity {
	lines := strings.Split(raw, "\n")
	var blocks []topActivity
	start := 0
	taskID := ""
	for i, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(line, "TASK ") && !strings.HasPrefix(line, "ACTIVITY ") {
			continue
		}
		if start > 0 {
			blocks[len(blocks)-1].body = lines[start:i]
			start = 0
		}
		if strings.HasPrefix(line, "TASK ") {
			taskID = ""
			if match := topTaskHeader.FindStringSubmatch(line); match != nil {
				taskID = match[1]
			}
		}
		if match := topActivityHeader.FindStringSubmatch(line); match != nil {
			blocks = append(blocks, topActivity{component: conciseComponent(match[1]), pid: match[2], taskID: taskID})
			start = i + 1
		}
	}
	if start > 0 {
		blocks[len(blocks)-1].body = lines[start:]
	}
	return blocks
}

type fragmentTask struct {
	id         string
	resumed    bool
	activities []topActivity
}

func formatPackageFragments(raw, pkg string) string {
	var tasks []*fragmentTask
	byID := make(map[string]*fragmentTask)
	count := 0
	for _, block := range parseTopActivities(raw) {
		name, _, _ := strings.Cut(block.component, "/")
		if name != pkg || block.pid == "(not running)" {
			continue
		}
		block.readState()
		task := byID[block.taskID]
		if task == nil {
			task = &fragmentTask{id: block.taskID}
			byID[block.taskID] = task
			tasks = append(tasks, task)
		}
		task.activities = append(task.activities, block)
		task.resumed = task.resumed || block.resumed
		count++
	}
	if count == 0 {
		return "Package: " + pkg + "\n" + i18n.T("当前应用未检测到存活的 Activity。")
	}

	// Keep the dump's task order within the resumed and background groups.
	sort.SliceStable(tasks, func(i, j int) bool { return tasks[i].resumed && !tasks[j].resumed })
	var output strings.Builder
	if len(tasks) == 1 {
		fmt.Fprintf(&output, "Package: %s (%s, %s)\n", pkg, fragmentTaskLabel(tasks[0].id), aliveActivityCount(count))
		writeActivityFragments(&output, tasks[0].activities, "")
	} else {
		fmt.Fprintf(&output, "Package: %s (%s)\n", pkg, aliveActivityCount(count))
		for i, task := range tasks {
			branch, childPrefix := treeBranch(i == len(tasks)-1)
			fmt.Fprintf(&output, "%s%s (%s)\n", branch, fragmentTaskLabel(task.id), aliveActivityCount(len(task.activities)))
			writeActivityFragments(&output, task.activities, childPrefix)
		}
	}
	return strings.TrimRight(output.String(), "\n")
}

func fragmentTaskLabel(id string) string {
	if id == "" {
		return "Task"
	}
	return "Task #" + id
}

func aliveActivityCount(count int) string {
	if count == 1 {
		return "1 activity"
	}
	return fmt.Sprintf("%d activities", count)
}

func writeActivityFragments(out *strings.Builder, activities []topActivity, prefix string) {
	// Android prints the task root first. Show the topmost activity first.
	slices.Reverse(activities)
	for i, block := range activities {
		branch, childPrefix := treeBranch(i == len(activities)-1)
		fmt.Fprintf(out, "%s%sActivity: %s (pid=%s", prefix, branch, block.component, block.pid)
		if block.resumed {
			out.WriteString(", resumed")
		} else if block.stopped {
			out.WriteString(", stopped")
		}
		if block.timedOut {
			out.WriteString(", dump-timeout)\n")
			continue
		}
		out.WriteString(")\n")
		writeFragmentTree(out, block.fragments(), prefix+childPrefix)
	}
}

func (block *topActivity) readState() {
	// The framework section is authoritative. Some ROMs only print AndroidX state.
	var frameworkState, hasLocalState, dumpFailed bool
	for i, line := range block.body {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Failure while dumping the activity:") ||
			(strings.HasPrefix(line, "*** SERVICE 'activity' ") && strings.Contains(line, "DUMP TIMEOUT")) {
			dumpFailed = true
		}
		match := localActivityState.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		hasLocalState = true
		if match[1] == "FragmentActivity" && frameworkState {
			continue
		}
		for _, state := range block.body[i+1:] {
			state = strings.TrimSpace(state)
			if !strings.HasPrefix(state, "mResumed=") && !strings.HasPrefix(state, "mCreated=") && !strings.HasPrefix(state, "mStopped=") {
				break
			}
			for _, field := range strings.Fields(state) {
				switch field {
				case "mResumed=true", "mResumed=false":
					block.resumed = field == "mResumed=true"
					frameworkState = match[1] == "Activity"
				case "mStopped=true", "mStopped=false":
					block.stopped = field == "mStopped=true"
				}
			}
		}
	}
	block.timedOut = dumpFailed && !hasLocalState
}

func (block topActivity) fragments() []dumpFragment {
	var fragments []dumpFragment
	for i := 0; i < len(block.body); i++ {
		line := block.body[i]
		match := localActivityState.FindStringSubmatch(strings.TrimSpace(line))
		if match == nil {
			continue
		}
		indent := lineIndent(line)
		// Framework manager output is inside Local Activity. AndroidX may print
		// its manager at the same indent as the Local FragmentActivity header.
		androidX := match[1] == "FragmentActivity"
		j := i + 1
		for ; j < len(block.body); j++ {
			next := strings.TrimSpace(block.body[j])
			if next == "" {
				continue
			}
			nextIndent := lineIndent(block.body[j])
			if androidX && strings.HasPrefix(next, "mCreated=") && strings.HasSuffix(next, " Active Fragments:") {
				fragments = append(fragments, parseFragmentManager(block.body[j:], indent, true)...)
				break
			}
			if (activeFragments.MatchString(next) || next == "Added Fragments:") &&
				(nextIndent > indent || (androidX && nextIndent == indent)) {
				fragments = append(fragments, parseFragmentManager(block.body[j:], nextIndent, false)...)
				break
			}
			// Only the state fields precede the root manager. Other sections
			// (ViewRoot, loaders, autofill, etc.) may contain their own # rows.
			if nextIndent <= indent || !strings.HasPrefix(next, "m") || !strings.Contains(next, "=") {
				break
			}
		}
		i = j - 1
	}
	return visibleFragments(fragments)
}

// A manager's section headings share an indent. AndroidX can also print its
// active entries at that indent. Added entries are a fallback for that manager.
func parseFragmentManager(lines []string, indent int, inlineActive bool) []dumpFragment {
	var active, added []dumpFragment
	for i := 0; i < len(lines); {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			i++
			continue
		}
		isInline := i == 0 && inlineActive
		depth := lineIndent(lines[i])
		if depth < indent {
			break
		}
		if depth > indent && !isInline {
			i++
			continue
		}
		if !isInline && !activeFragments.MatchString(line) && line != "Added Fragments:" {
			// Anything after these lists belongs to other dump sections.
			break
		}
		entries, consumed := parseFragmentEntries(lines[i+1:], indent)
		if line == "Added Fragments:" {
			added = entries
		} else {
			active = entries
		}
		i += consumed + 1
	}
	if len(active) != 0 {
		return active
	}
	return added
}

func parseFragmentEntries(lines []string, indent int) ([]dumpFragment, int) {
	var entries []dumpFragment
	entryIndent := -1
	i := 0
	for i < len(lines) {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			i++
			continue
		}
		depth := lineIndent(lines[i])
		if depth < indent || (entryIndent >= 0 && depth != entryIndent) {
			break
		}
		match := fragmentRow.FindStringSubmatch(line)
		if match == nil {
			if depth > indent && (line == "null" || strings.HasSuffix(line, ": null")) {
				i++
				continue
			}
			break
		}
		entryIndent = depth
		end := i + 1
		for end < len(lines) && (lineIndent(lines[end]) > depth || strings.TrimSpace(lines[end]) == "") {
			end++
		}
		fragment := dumpFragment{name: match[1], hash: match[2]}
		fragment.readFields(strings.Fields(match[3] + " " + match[4]))
		fragment.readBody(lines[i+1 : end])
		entries = append(entries, fragment)
		i = end
	}
	return entries, i
}

func (fragment *dumpFragment) readBody(lines []string) {
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "Child FragmentManager{") && strings.HasSuffix(line, ":") {
			// Skip the child manager's entire body when reading parent metadata.
			depth := lineIndent(lines[i])
			end := i + 1
			for end < len(lines) && (lineIndent(lines[end]) > depth || strings.TrimSpace(lines[end]) == "") {
				end++
			}
			for j := i + 1; j < end; j++ {
				section := strings.TrimSpace(lines[j])
				if section == "" {
					continue
				}
				fragment.children = parseFragmentManager(lines[j:end], lineIndent(lines[j]), false)
				break
			}
			i = end - 1
			continue
		}
		if strings.HasPrefix(line, "mFragmentId=") || strings.HasPrefix(line, "mTag=") ||
			strings.HasPrefix(line, "mAdded=") || strings.HasPrefix(line, "mHidden=") ||
			strings.HasPrefix(line, "mDetached=") || strings.HasPrefix(line, "mRemoving=") {
			fragment.readFields(strings.Fields(line))
		}
	}
}

func (fragment *dumpFragment) readFields(fields []string) {
	for i, field := range fields {
		key, value, _ := strings.Cut(field, "=")
		switch key {
		case "id", "mFragmentId":
			fragment.setID(value)
		case "tag", "mTag":
			if value != "null" && value != "" {
				fragment.tag = value
			}
		case "mAdded":
			fragment.notAdded = value == "false"
		case "mHidden":
			fragment.hidden = value == "true"
		case "mDetached":
			fragment.detached = value == "true"
		case "mRemoving":
			fragment.removing = value == "true"
		default:
			if strings.HasPrefix(field, "#") {
				fragment.setID(field)
			} else if i > 0 && strings.HasPrefix(fields[i-1], "#") && value == "" && key != "null" {
				fragment.tag = key
			}
		}
	}
}

func (fragment *dumpFragment) setID(value string) {
	if match := fragmentID.FindStringSubmatch(value); match != nil && strings.TrimLeft(match[1], "0") != "" {
		fragment.id = "0x" + match[1]
	}
}

// Filter after the Active/Added fallback so a filtered helper cannot make
// an otherwise populated manager appear to have no active entries.
func visibleFragments(fragments []dumpFragment) []dumpFragment {
	var result []dumpFragment
	for _, fragment := range fragments {
		fragment.children = visibleFragments(fragment.children)
		name := fragment.name[strings.LastIndex(fragment.name, ".")+1:]
		if name == "ReportFragment" || fragment.tag == "androidx.lifecycle.LifecycleDispatcher.report_fragment_tag" {
			result = append(result, fragment.children...)
			continue
		}
		result = append(result, fragment)
	}
	return result
}

func writeFragmentTree(out *strings.Builder, fragments []dumpFragment, prefix string) {
	for i, fragment := range fragments {
		branch, childPrefix := treeBranch(i == len(fragments)-1)
		fmt.Fprintf(out, "%s%s%s{%s}", prefix, branch, fragment.name, fragment.hash)
		if fragment.id != "" {
			fmt.Fprintf(out, "  id=%s", fragment.id)
		}
		if fragment.tag != "" {
			fmt.Fprintf(out, "  tag=%s", fragment.tag)
		}
		for _, flag := range []struct {
			present bool
			label   string
		}{{fragment.hidden, "hidden"}, {fragment.detached, "detached"}, {fragment.removing, "removing"}, {fragment.notAdded, "not-added"}} {
			if flag.present {
				fmt.Fprintf(out, "  [%s]", flag.label)
			}
		}
		out.WriteByte('\n')
		writeFragmentTree(out, fragment.children, prefix+childPrefix)
	}
}

func treeBranch(last bool) (branch, childPrefix string) {
	if last {
		return "└─ ", "   "
	}
	return "├─ ", "│  "
}
