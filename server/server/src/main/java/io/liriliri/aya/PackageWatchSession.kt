package io.liriliri.aya

import android.annotation.SuppressLint
import android.content.pm.LauncherApps
import android.os.Handler
import android.os.Looper
import android.os.Process
import android.os.UserHandle
import org.json.JSONObject
import java.io.FileDescriptor
import java.io.FileInputStream
import java.io.FileOutputStream
import java.util.ArrayDeque
import java.util.Timer
import kotlin.concurrent.schedule
import kotlin.concurrent.thread
import kotlin.system.exitProcess

// One adb shell owns the subscription over stdin/stdout.
object PackageWatchSession {
    private const val QUEUE_CAPACITY = 200
    private const val IDLE_MS = 12_000L
    private const val WATCHDOG_MS = 30_000L

    private fun status(value: String) = JSONObject().put("status", value)

    private fun change(action: String, packageName: String) = status("ok")
        .put("action", action).put("packageName", packageName).put("userId", 0)

    @JvmStatic
    fun main(args: Array<String>) {
        val timer = Timer(true)
        val startupDeadline = timer.schedule(WATCHDOG_MS) { exitProcess(124) }
        val input = FileInputStream(FileDescriptor.`in`)
        val output = FileOutputStream(FileDescriptor.out)
        fun reply(request: Wire.Request, result: JSONObject) {
            Wire.Response.newBuilder().setId(request.id).setResult(result.toString())
                .build().writeDelimitedTo(output)
            output.flush()
        }

        try {
            val hello = Wire.Request.parseDelimitedFrom(input) ?: return
            if (hello.method != "getVersion") return
            val uid = Process.myUid()
            val info = status("identity_mismatch").put("version", BuildConfig.VERSION_NAME)
                .put("uid", uid).put("pid", Process.myPid())
            if (uid != 2000) {
                reply(hello, info)
                return
            }
            val context = try {
                shellContext()
            } catch (e: Exception) {
                reply(hello, info.put("status", "context_unavailable").put("cause", e.javaClass.simpleName))
                return
            }
            info.put("package", context.packageName).put("opPackage", context.opPackageName)
            if (context.packageName != SHELL_PACKAGE || context.opPackageName != SHELL_PACKAGE ||
                context.applicationInfo.uid != uid
            ) {
                reply(hello, info)
                return
            }
            val manager = try {
                context.getSystemService(LauncherApps::class.java)
            } catch (e: Exception) {
                val kind = if (e is SecurityException) "permission_denied" else "manager_unavailable"
                reply(hello, info.put("status", kind).put("cause", e.javaClass.simpleName))
                return
            }
            if (manager == null) {
                reply(hello, info.put("status", "manager_unavailable"))
                return
            }
            reply(hello, info.put("status", "ok"))

            val start = Wire.Request.parseDelimitedFrom(input) ?: return
            if (start.method != "watchPackages") {
                reply(start, status("unknown_method"))
                return
            }
            watch(manager, input, start, ::reply, timer) { startupDeadline.cancel() }
        } finally {
            exitProcess(0)
        }
    }

    @SuppressLint("PrivateApi")
    private fun watch(
        manager: LauncherApps,
        input: FileInputStream,
        start: Wire.Request,
        reply: (Wire.Request, JSONObject) -> Unit,
        timer: Timer,
        ready: () -> Unit
    ) {
        val handler = Handler(Looper.getMainLooper())
        val changes = ArrayDeque<JSONObject>()
        val reconcile = change("reconcile", "")
        var pending: Wire.Request? = null
        val idleReply = Runnable {
            pending?.let { reply(it, status("idle")) }
            pending = null
        }
        val shellUser = Process.myUserHandle() // UID 2000 belongs to user 0.
        val getUserIdentifier = runCatching { UserHandle::class.java.getMethod("getIdentifier") }.getOrNull()

        fun enqueue(action: String, packageName: String, user: UserHandle) {
            val userId = runCatching { getUserIdentifier?.invoke(user) as? Int }.getOrNull()
                ?: if (user == shellUser) 0 else return
            if (userId != 0 || changes.peekFirst() === reconcile) return

            val waiting = pending
            if (waiting != null) {
                handler.removeCallbacks(idleReply)
                pending = null
                reply(waiting, change(action, packageName))
            } else if (changes.size >= QUEUE_CAPACITY) {
                // The next snapshot covers the discarded events and anything before this marker is read.
                changes.clear()
                changes.addLast(reconcile)
            } else {
                changes.addLast(change(action, packageName))
            }
        }

        val callback = object : LauncherApps.Callback() {
            override fun onPackageAdded(packageName: String, user: UserHandle) =
                enqueue("added", packageName, user)

            override fun onPackageChanged(packageName: String, user: UserHandle) =
                enqueue("changed", packageName, user)

            override fun onPackageRemoved(packageName: String, user: UserHandle) =
                enqueue("removed", packageName, user)

            override fun onPackagesAvailable(packageNames: Array<String>, user: UserHandle, replacing: Boolean) {
                packageNames.forEach { enqueue("changed", it, user) }
            }

            override fun onPackagesUnavailable(packageNames: Array<String>, user: UserHandle, replacing: Boolean) {
                val action = if (replacing) "changed" else "removed"
                packageNames.forEach { enqueue(action, it, user) }
            }
        }
        try {
            manager.registerCallback(callback, handler)
        } catch (e: Exception) {
            val kind = if (e is SecurityException) "permission_denied" else "watch_error"
            reply(start, status(kind).put("cause", e.javaClass.simpleName))
            return
        }

        fun stop(code: Int): Nothing {
            try {
                manager.unregisterCallback(callback)
            } finally {
                exitProcess(code)
            }
        }

        try {
            reply(start, status("watching"))
            ready()
            thread(name = "package-watch-requests", isDaemon = true) {
                try {
                    while (true) {
                        val deadline = timer.schedule(WATCHDOG_MS) { exitProcess(124) }
                        val next = Wire.Request.parseDelimitedFrom(input)
                        if (next == null || next.method != "nextPackageChange") break
                        deadline.cancel()
                        timer.purge()
                        handler.post {
                            if (pending != null) stop(1)
                            if (changes.isEmpty()) {
                                pending = next
                                handler.postDelayed(idleReply, IDLE_MS)
                            } else {
                                reply(next, changes.removeFirst())
                            }
                        }
                    }
                } finally {
                    handler.post { stop(0) }
                }
            }
            Looper.loop()
        } finally {
            stop(0)
        }
    }
}
