package com.aitainment.neighbor

import android.app.Activity
import android.content.Intent
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.MethodChannel

/** Native Android share sheet without an extra Flutter plugin dependency. */
class NeighborShare(private val activity: Activity, messenger: BinaryMessenger) {
    private val channel = MethodChannel(messenger, "neighbor/share")

    init {
        channel.setMethodCallHandler { call, result ->
            if (call.method == "shareText") {
                val text = call.argument<String>("text")?.trim().orEmpty()
                val subject = call.argument<String>("subject")?.trim().orEmpty()
                if (text.isEmpty()) {
                    result.error("invalid_text", "Nothing to share.", null)
                    return@setMethodCallHandler
                }
                try {
                    val send = Intent(Intent.ACTION_SEND).apply {
                        type = "text/plain"
                        putExtra(Intent.EXTRA_TEXT, text)
                        if (subject.isNotEmpty()) putExtra(Intent.EXTRA_SUBJECT, subject)
                    }
                    activity.startActivity(Intent.createChooser(send, "Share via"))
                    result.success(true)
                } catch (_: Exception) {
                    result.error("share_unavailable", "Could not open share sheet.", null)
                }
            } else {
                result.notImplemented()
            }
        }
    }

    fun close() {
        channel.setMethodCallHandler(null)
    }
}
