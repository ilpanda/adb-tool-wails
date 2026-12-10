package io.liriliri.aya

import android.annotation.SuppressLint
import android.content.Context
import android.os.Looper
import android.os.Process

internal const val SHELL_PACKAGE = "com.android.shell"

@SuppressLint("PrivateApi")
internal fun shellContext(): Context {
    Looper.prepareMainLooper()
    val type = Class.forName("android.app.ActivityThread")
    val thread = type.getMethod("systemMain").invoke(null)
    val system = type.getMethod("getSystemContext").invoke(thread) as Context
    val shell = system.createPackageContext(SHELL_PACKAGE, 0)
    check(shell.applicationInfo.uid == Process.myUid())
    if (shell.opPackageName == SHELL_PACKAGE) return shell

    // A derived package context can inherit "android" from the system context.
    // Let Android construct a fresh app context from the shell package's own LoadedApk.
    val impl = Class.forName("android.app.ContextImpl")
    val loaded = impl.getDeclaredField("mPackageInfo").apply { isAccessible = true }.get(shell)
    val create = impl.getDeclaredMethod("createAppContext", type, Class.forName("android.app.LoadedApk"))
    return create.apply { isAccessible = true }.invoke(null, thread, loaded) as Context
}
