package com.aitainment.neighbor

import android.app.Activity
import android.content.Intent
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.MethodChannel

/** Delivers Android App Link launches (paths /f/d/ and /f/r/) to Flutter for cold and warm starts. */
class NeighborLinks(activity: Activity, messenger: BinaryMessenger) {
    private val channel = MethodChannel(messenger, "neighbor/deep_links")
    private var initialLink: String? = null
    @Volatile private var closed = false

    init {
        initialLink = extractFoodLink(activity.intent)
        channel.setMethodCallHandler { call, result ->
            when (call.method) {
                "getInitialLink" -> {
                    val out = initialLink
                    initialLink = null
                    result.success(out)
                }
                else -> result.notImplemented()
            }
        }
    }

    fun handleIntent(intent: Intent?) {
        if (closed) return
        val link = extractFoodLink(intent) ?: return
        initialLink = link
        try {
            channel.invokeMethod("link", link)
            initialLink = null
        } catch (_: Exception) {
            // Kept in initialLink until Flutter queries getInitialLink().
        }
    }

    private fun extractFoodLink(intent: Intent?): String? {
        if (intent?.action != Intent.ACTION_VIEW) return null
        val uri = intent.data ?: return null
        if (uri.scheme?.lowercase() != "https") return null
        val path = uri.path.orEmpty()
        if (!path.startsWith("/f/d/") && !path.startsWith("/f/r/")) return null
        return uri.toString()
    }

    fun close() {
        closed = true
        channel.setMethodCallHandler(null)
    }
}
