package com.aitainment.neighbor

import android.app.Activity
import android.content.ClipData
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.net.Uri
import android.os.BatteryManager
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import java.io.File
import java.security.MessageDigest
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

/** Only a user-initiated, verified update may reach Android's confirmation screen. */
class NeighborUpdater(private val activity: Activity, messenger: BinaryMessenger) {
    private val channel = MethodChannel(messenger, "neighbor/app_updates")
    private val worker = Executors.newSingleThreadExecutor()
    private val busy = AtomicBoolean(false)
    @Volatile private var closed = false

    init { channel.setMethodCallHandler(::handle) }

    fun close() {
        closed = true
        channel.setMethodCallHandler(null)
        worker.shutdownNow()
    }

    @Suppress("DEPRECATION")
    // API 28's archive parser still gates certificate collection on GET_SIGNATURES.
    private fun packageFlags(): Int = PackageManager.GET_SIGNATURES or
        (if (Build.VERSION.SDK_INT >= 28) PackageManager.GET_SIGNING_CERTIFICATES else 0)

    @Suppress("DEPRECATION")
    private fun identity(info: PackageInfo): UpdatePolicy.Identity {
        val signatures = if (Build.VERSION.SDK_INT >= 28) info.signingInfo?.apkContentsSigners else info.signatures
        val certs = signatures?.map { UpdatePolicy.hex(MessageDigest.getInstance("SHA-256").digest(it.toByteArray())) }?.toSet() ?: emptySet()
        val version = if (Build.VERSION.SDK_INT >= 28) info.longVersionCode else info.versionCode.toLong()
        return UpdatePolicy.Identity(info.packageName, version, certs, info.applicationInfo?.minSdkVersion ?: 24)
    }

    @Suppress("DEPRECATION")
    private fun installed(): PackageInfo = activity.packageManager.getPackageInfo(activity.packageName, packageFlags())

    private fun number(call: MethodCall, name: String): Long = when (val value = call.argument<Any>(name)) {
        is Int -> value.toLong()
        is Long -> value
        else -> throw IllegalArgumentException("Invalid update details.")
    }

    private fun handle(call: MethodCall, result: MethodChannel.Result) {
        try {
            when (call.method) {
                "getInstalledInfo" -> {
                    val info = installed()
                    val id = identity(info)
                    result.success(mapOf("package_name" to id.packageName, "version_code" to id.version,
                        "version_name" to (info.versionName ?: ""), "certificate_sha256" to id.certificates.singleOrNull(),
                        "sdk_int" to Build.VERSION.SDK_INT))
                }
                "openInstallSettings" -> {
                    if (Build.VERSION.SDK_INT >= 26) {
                        activity.startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${activity.packageName}")))
                    } else {
                        activity.startActivity(Intent(Settings.ACTION_SECURITY_SETTINGS))
                    }
                    result.success(true)
                }
                "verifyAndInstall" -> verifyAndInstall(call, result)
                "getBatteryLevel" -> {
                    val manager = activity.getSystemService(BatteryManager::class.java)
                    var level = manager?.getIntProperty(BatteryManager.BATTERY_PROPERTY_CAPACITY) ?: -1
                    if (level !in 0..100) {
                        val status = activity.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
                        val raw = status?.getIntExtra(BatteryManager.EXTRA_LEVEL, -1) ?: -1
                        val scale = status?.getIntExtra(BatteryManager.EXTRA_SCALE, -1) ?: -1
                        level = if (raw >= 0 && scale > 0) (raw * 100) / scale else -1
                    }
                    result.success(if (level in 0..100) level else null)
                }
                else -> result.notImplemented()
            }
        } catch (_: Exception) {
            result.error("update_unavailable", "Could not open the update. Please try again.", null)
        }
    }

    private fun verifyAndInstall(call: MethodCall, result: MethodChannel.Result) {
        if (!busy.compareAndSet(false, true)) {
            result.error("update_busy", "An update is already being checked.", null)
            return
        }
        val expected: UpdatePolicy.Expected
        val path: String
        try {
            expected = UpdatePolicy.Expected(number(call, "version_code"), number(call, "apk_size"),
                call.argument<String>("apk_sha256") ?: "", call.argument<String>("certificate_sha256") ?: "")
            path = call.argument<String>("path") ?: ""
        } catch (_: Exception) {
            busy.set(false)
            result.error("update_invalid", "Please download the update again.", null)
            return
        }
        worker.execute {
            try {
                val file = UpdatePolicy.verifyFile(File(activity.cacheDir, "updates"), path, expected)
                @Suppress("DEPRECATION")
                val archive = activity.packageManager.getPackageArchiveInfo(file.path, packageFlags())
                    ?: throw IllegalArgumentException("The APK is not valid. Please download it again.")
                UpdatePolicy.checkIdentity(identity(installed()), identity(archive), expected, Build.VERSION.SDK_INT)
                activity.runOnUiThread {
                    try {
                        if (closed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
                        if (Build.VERSION.SDK_INT >= 26 && !activity.packageManager.canRequestPackageInstalls()) {
                            result.success("permission_required")
                        } else {
                            val uri = FileProvider.getUriForFile(activity, "${activity.packageName}.updates", file)
                            val intent = Intent(Intent.ACTION_VIEW).apply {
                                setDataAndType(uri, "application/vnd.android.package-archive")
                                addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                                clipData = ClipData.newRawUri("NeighborDoor update", uri)
                            }
                            activity.startActivity(intent)
                            result.success("installer_opened")
                        }
                    } catch (_: Exception) {
                        result.error("installer_unavailable", "Android could not open the installer. Please try again or contact support.", null)
                    } finally { busy.set(false) }
                }
            } catch (error: Exception) {
                activity.runOnUiThread {
                    busy.set(false)
                    if (!closed) result.error("update_invalid", if (error is IllegalArgumentException) error.message else "Could not verify the update. Please download it again.", null)
                }
            }
        }
    }
}
