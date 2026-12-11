package actions

import (
	"adb-tool-wails/internal/adb"
	"adb-tool-wails/internal/i18n"
	"adb-tool-wails/internal/types"
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestFormatActivityStack(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"Android 16 nested tasks", `ACTIVITY MANAGER ACTIVITIES (dumpsys activity activities)
Display #0 (activities from top to bottom):
  * Task{a33c41 #8772 type=standard A=10116:com.example.sms U=0 visible=true mode=fullscreen}
    topResumedActivity=ActivityRecord{181668034 u0 com.example.sms/.ConversationActivity t8772}
    * Hist  #1: ActivityRecord{181668034 u0 com.example.sms/com.example.sms.ConversationActivity t8772}
    * Hist  #0: ActivityRecord{135102795 u0 com.example.sms/.ConversationList t8772}
  * Task{eb4f0ff #1 type=home U=0 visible=false mode=fullscreen}
    * Task{36a4c59 #5 type=undefined I=com.example.launcher/.Launcher U=0 rootTaskId=1 visible=false}
      * Hist  #0: ActivityRecord{199779855 u0 com.example.launcher/.Launcher t5}
  * Task{b08b9be #8796 type=standard A=1000:.customAffinity visible=false mode=multi-window}
    * Hist  #0: ActivityRecord{249209152 u0 com.example.settings/.Details t8796}
Display #2 (activities from top to bottom):
  * Task{919cd9e #10 visible=true mode=pinned}
    Hist #0: ActivityRecord{123bacd u0 com.example.video/.Player t10}
  ResumedActivity: ActivityRecord{123bacd u0 com.example.video/.Player t10}`, `Display #0
  Task #8772 (foreground, visible, standard, fullscreen, com.example.sms)
    #1: com.example.sms/.ConversationActivity [RESUMED]
    #0: com.example.sms/.ConversationList
  Task #5 (not visible, home, fullscreen, com.example.launcher)
    #0: com.example.launcher/.Launcher
  Task #8796 (not visible, standard, multi-window, com.example.settings, affinity=.customAffinity)
    #0: com.example.settings/.Details
Display #2
  Task #10 (foreground, visible, pinned, com.example.video)
    #0: com.example.video/.Player [RESUMED]`},
		{"legacy stack and TaskRecord", `Display #0 (activities from top to bottom):
  Stack #1: type=standard mode=fullscreen
    * TaskRecord{51994fb #44 A=com.example.app U=0 StackId=1 sz=2}
      * Hist #1: ActivityRecord{aaaa u0 com.example.app/.MainActivity t44}
      * Hist #0: ActivityRecord{bbbb u0 com.example.app/.MainActivity t44}
    mResumedActivity: ActivityRecord{aaaa u0 com.example.app/.MainActivity t44}
  Stack #2:
    Hist #0: ActivityRecord{aaaa u0 com.example.other/.Other t45}`, `Display #0
  Task #44 (foreground, standard, fullscreen, com.example.app)
    #1: com.example.app/.MainActivity [RESUMED]
    #0: com.example.app/.MainActivity
  Task #2 (com.example.other)
    #0: com.example.other/.Other`},
		{"missing task headers", "Display #1\r\n  Hist #0: ActivityRecord{aaaa u0 com.example.app/.MainActivity t44}\r\n", "Display #1\n  #0: com.example.app/.MainActivity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatActivityStack(tc.raw); got != tc.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

func TestFormatPackageFragmentsAndroid16(t *testing.T) {
	const raw = `TASK example id=4
  ACTIVITY com.example/.Details bbbb pid=9711
    Local Activity 123 State:
      mResumed=false mStopped=true mFinished=false
      Active Fragments in 86d0eca:
        #0: ReportFragment{b2d083b #0 androidx.lifecycle.report}
        #1: ExplanationFragment{b2d083a #7f000021 framework}
          mAdded=true mRemoving=true
      Added Fragments:
        #0: ReportFragment{b2d083b #0 androidx.lifecycle.report}
    ViewRoot:
      #0: AutofillManager{1880}
      Active Fragments:
        #1: FakeFragment{aaaa}
    Local FragmentActivity 123 State:
      mCreated=true mResumed=false mStopped=true    Active Fragments:
    AppInfoDashboardFragment{7da7609} (uuid id=0x7f0a086a)
        mFragmentId=#7f0a086a mContainerId=#7f0a086a mTag=null
        mAdded=true mRemoving=false
        Child FragmentManager{da46c21 in AppInfoDashboardFragment{7da7609}}}:
          Active Fragments:
          PlanFragment{1234abc} (uuid tag=tab1)
              mHidden=true mDetached=true mAdded=false
              Child FragmentManager{f23ad in PlanFragment{1234abc}}:
                Added Fragments:
                  #0: Grandchild{456cde #0000}
                Back Stack:
                  #0: BackStackEntry{aaaa}
          Added Fragments:
            #0: PlanFragment{1234abc} (uuid tag=tab1)
    Added Fragments:
      #0: AppInfoDashboardFragment{7da7609} (uuid id=0x7f0a086a)
    Fragments Created Menus:
      #0: AppInfoDashboardFragment{7da7609} (uuid id=0x7f0a086a)
      #1: MenuOnlyFragment{aaaa}
    Back Stack Index: 0
    Back Stack:
      #0: BackStackEntry{aaaa}
TASK second id=5
  ACTIVITY com.other/.Other abcd pid=50
    Local Activity 012 State:
      mResumed=false mStopped=true
`
	const want = `Package: com.example (Task #4, 1 activity)
└─ Activity: com.example/.Details (pid=9711, stopped)
   ├─ ExplanationFragment{b2d083a}  id=0x7f000021  tag=framework  [removing]
   └─ AppInfoDashboardFragment{7da7609}  id=0x7f0a086a
      └─ PlanFragment{1234abc}  tag=tab1  [hidden]  [detached]  [not-added]
         └─ Grandchild{456cde}`
	if got := formatPackageFragments(raw, "com.example"); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFormatPackageFragmentsSingleTask(t *testing.T) {
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("zh-CN") })
	const raw = `TASK example id=5
  ACTIVITY com.example/.Root abcd pid=1
    Local Activity abcd State:
      mResumed=false mStopped=true
      Active Fragments in 86d0eca:
        #0: RootFragment{abcd}
  ACTIVITY com.example/.Dead abce pid=(not running)
  ACTIVITY com.example/.Top bcde pid=2
    Local Activity bcde State:
      mResumed=true mStopped=false
    Local FragmentActivity bcde State:
      mCreated=true mResumed=true mStopped=false    Active Fragments:
    ParentFragment{face} (uuid id=0x12)
        Child FragmentManager{123abc in ParentFragment{face}}}:
          Added Fragments:
            #0: ChildFragment{babe} (uuid tag=child)
`
	const want = `Package: com.example (Task #5, 2 activities)
├─ Activity: com.example/.Top (pid=2, resumed)
│  └─ ParentFragment{face}  id=0x12
│     └─ ChildFragment{babe}  tag=child
└─ Activity: com.example/.Root (pid=1, stopped)
   └─ RootFragment{abcd}`
	if got := formatPackageFragments(raw, "com.example"); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFormatPackageFragmentsMultiTask(t *testing.T) {
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("zh-CN") })
	const raw = `TASK 1000:com.android.settings.root id=8768 userId=0
  ACTIVITY com.android.settings/.Settings abcd pid=9711
    Local Activity abcd State:
      mResumed=false mStopped=true
    Loader:
      #0: AutofillManager{1880}
  ACTIVITY com.android.settings/.SubSettings bcde pid=9711
    Failure while dumping the activity: java.io.IOException: Timeout
  ACTIVITY com.android.settings.intelligence/.Other cdef pid=71
TASK 1000:.applications.InstalledAppDetailsTop id=8796 userId=0
  ACTIVITY com.android.settings/.Apps bcdf pid=9700
    *** SERVICE 'activity' DUMP TIMEOUT (10000ms) ***
  ACTIVITY com.android.settings/.Details cdef pid=9711
    Local Activity cdef State:
      mResumed=true mStopped=false
    Local FragmentActivity cdef State:
      mCreated=true mResumed=true mStopped=false
    Added Fragments:
      #0: DetailsFragment{abcd} (uuid tag=real)
    *** SERVICE 'activity' DUMP TIMEOUT (10000ms) ***
`
	const want = `Package: com.android.settings (4 activities)
├─ Task #8796 (2 activities)
│  ├─ Activity: com.android.settings/.Details (pid=9711, resumed)
│  │  └─ DetailsFragment{abcd}  tag=real
│  └─ Activity: com.android.settings/.Apps (pid=9700, dump-timeout)
└─ Task #8768 (2 activities)
   ├─ Activity: com.android.settings/.SubSettings (pid=9711, dump-timeout)
   └─ Activity: com.android.settings/.Settings (pid=9711, stopped)`
	if got := formatPackageFragments(raw, "com.android.settings"); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFormatPackageFragmentsNoAliveActivities(t *testing.T) {
	const raw = `TASK 1000:com.android.settings.root id=22836 userId=0
  ACTIVITY com.android.settings/.Settings eeb5016 pid=(not running)
  ACTIVITY com.android.settings/.SubSettings 175c5b0 pid=(not running)
  ACTIVITY com.android.settings.intelligence/.Search dead pid=3033`
	const want = "Package: com.android.settings\n当前应用未检测到存活的 Activity。"
	if got := formatPackageFragments(raw, "com.android.settings"); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestActivityDumpActions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake ADB uses a POSIX script")
	}
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("zh-CN") })
	for _, action := range []struct {
		kind, emptyOutput, emptyError string
		run                           func(adb.ExecuteParams) types.ExecResult
	}{
		{"activities", "No running Activity stacks found.", "", GetAllActivity},
		{"activities", "", "No foreground app found.", GetCurrentFragments},
	} {
		for _, tc := range []struct{ name, body, output, errorText string }{
			{"empty dump", "echo 'No activities'", action.emptyOutput, action.emptyError},
			{"device not found", `echo "adb: device 'missing' not found" >&2; exit 1`, "", "adb: device 'missing' not found"},
			{"stderr with zero exit", "echo 'device offline' >&2", "", "device offline"},
			{"stdout with nonzero exit", "echo 'dumpsys failed'; exit 1", "", "dumpsys failed"},
			{"service denial with zero exit", "echo 'Permission Denial: cannot dump ActivityManager'", "", "Permission Denial: cannot dump ActivityManager"},
		} {
			t.Run(action.kind+"/"+tc.name, func(t *testing.T) {
				adbPath, callsPath := packageTestADB(t, tc.body)
				param := adb.ExecuteParams{AdbPath: adbPath, DeviceId: "serial-123"}
				result := action.run(param)
				wantCmd := param.CmdLine("shell", "dumpsys", "activity", action.kind)
				if result.Cmd != wantCmd || result.Res != tc.output || result.Error != tc.errorText {
					t.Fatalf("result=%+v; want cmd=%q output=%q error=%q", result, wantCmd, tc.output, tc.errorText)
				}
				calls, err := os.ReadFile(callsPath)
				if err != nil || strings.TrimSpace(string(calls)) != "-s serial-123 shell dumpsys activity "+action.kind {
					t.Fatalf("calls=%q err=%v", calls, err)
				}
			})
		}
	}
}

func TestActivityDumpCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result := GetCurrentFragments(adb.ExecuteParams{Ctxt: ctx, AdbPath: "unused-adb"})
	if result.Error != context.Canceled.Error() || result.Res != "" {
		t.Fatalf("result=%+v; want cancellation", result)
	}
}

func TestForegroundPackage(t *testing.T) {
	const stack = `Display #0 (activities from top to bottom):
  * Task{e734009 #1 type=home U=0 visible=true mode=fullscreen}
    * Task{47b46c5 #2 type=home U=0 visible=true mode=fullscreen}
      * Hist  #0: ActivityRecord{21d21b2 u0 com.android.launcher/.Launcher} t2}
  * Task{1344bee #22836 type=standard U=0 visible=false mode=fullscreen}
    * Hist  #1: ActivityRecord{175c5b0 u0 com.android.settings/.SubSettings} t22836}
  * Task{827fc5b #22851 type=standard U=0 visible=false mode=fullscreen}
    * Hist  #0: ActivityRecord{b5c8c0c u0 com.tencent.mobileqq/.activity.LoginActivity} t22851}
`
	if got := foregroundPackage(stack); got != "com.android.launcher" {
		t.Fatalf("screen-off package = %q", got)
	}
	resumed := stack + "\nResumedActivity: ActivityRecord{175c5b0 u0 com.android.settings/.SubSettings} t22836}"
	if got := foregroundPackage(resumed); got != "com.android.settings" {
		t.Fatalf("resumed package = %q", got)
	}
}

func TestGetCurrentFragmentsPackageDump(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake ADB uses a POSIX script")
	}
	const foregroundDump = `if [ "$6" = activities ]; then
  echo 'Display #0'
  echo '  * Task{abc #2}'
  echo '    * Hist #0: ActivityRecord{abc u0 com.example/.Main t2}'
  exit 0
fi
`
	for _, tc := range []struct{ name, body, wantOutput, wantError string }{
		{"package query", `echo 'TASK example id=2'; echo '  ACTIVITY com.example/.Main abc pid=123'`,
			"Package: com.example (Task #2, 1 activity)\n└─ Activity: com.example/.Main (pid=123)", ""},
		{"no matches", `echo 'Bad activity command, or no activities match: com.example'; exit 1`,
			"Package: com.example\n当前应用未检测到存活的 Activity。", ""},
		{"offline", `echo 'adb: device offline' >&2; exit 1`, "", "adb: device offline"},
		{"permission", `echo 'Permission Denial: cannot dump ActivityManager'`, "", "Permission Denial: cannot dump ActivityManager"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adbPath, callsPath := packageTestADB(t, foregroundDump+tc.body)
			param := adb.ExecuteParams{AdbPath: adbPath, DeviceId: "serial-123", PackageName: "com.other"}
			got := GetCurrentFragments(param)
			if got.Cmd != param.CmdLine("shell", "dumpsys", "activity", "com.example") || got.Res != tc.wantOutput || got.Error != tc.wantError {
				t.Fatalf("result = %+v", got)
			}
			calls, err := os.ReadFile(callsPath)
			const wantCalls = "-s serial-123 shell dumpsys activity activities\n-s serial-123 shell dumpsys activity com.example\n"
			if err != nil || string(calls) != wantCalls {
				t.Fatalf("calls=%q err=%v", calls, err)
			}
		})
	}
}

func TestFormatPackageFragmentsTechnicalTreeInChineseLocale(t *testing.T) {
	i18n.SetLanguage("zh-CN")
	const raw = `ACTIVITY com.example/.Root abcd pid=1
  Local Activity abcd State:
    mResumed=false mStopped=true
    Active Fragments in 123:
      #0: t0{489e49c #0 androidx.lifecycle.LifecycleDispatcher.report_fragment_tag}
        mFragmentId=#0 mTag=androidx.lifecycle.LifecycleDispatcher.report_fragment_tag
ACTIVITY com.example/.Top abce pid=2
  Failure while dumping the activity: java.io.IOException: Timeout`
	const want = `Package: com.example (Task, 2 activities)
├─ Activity: com.example/.Top (pid=2, dump-timeout)
└─ Activity: com.example/.Root (pid=1, stopped)`
	if got := formatPackageFragments(raw, "com.example"); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
