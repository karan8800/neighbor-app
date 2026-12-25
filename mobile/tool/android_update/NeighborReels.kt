package com.aitainment.neighbor

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.media.AudioAttributes
import android.media.MediaPlayer
import android.net.Uri
import android.os.Handler
import android.os.Looper
import android.view.Surface
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import io.flutter.view.TextureRegistry
import java.util.concurrent.Executors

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

/**
 * Plays HTTPS MP4 reels straight onto Flutter GPU Textures (TextureRegistry), the same path
 * Flutter's video_player uses. Avoids nesting TextureView inside AndroidView/TLHC which can
 * stall on black frames on Android 9+ devices.
 */
class NeighborReelPlayerManager(
    private val context: Context,
    private val textures: TextureRegistry,
    messenger: BinaryMessenger
) {
    private val channel = MethodChannel(messenger, "neighbor/reel_video")
    private val main = Handler(Looper.getMainLooper())
    private val releasePool = Executors.newSingleThreadExecutor()
    private val players = mutableMapOf<Long, Entry>()
    @Volatile private var closed = false

    private class Entry(
        val id: Long,
        val textureEntry: TextureRegistry.SurfaceTextureEntry,
        val surface: Surface,
        val player: MediaPlayer,
        var prepared: Boolean = false,
        var playing: Boolean = false,
        var muted: Boolean = false,
        var disposed: Boolean = false
    )

    init {
        channel.setMethodCallHandler(::handle)
    }

    private fun isAllowedUrl(raw: String): Boolean {
        if (raw.isEmpty() || raw.length > 2048) return false
        val uri = Uri.parse(raw)
        return uri.scheme?.lowercase() == "https" && !uri.host.isNullOrBlank()
    }

    private fun emit(method: String, args: Map<String, Any>) {
        main.post {
            if (!closed) {
                try {
                    channel.invokeMethod(method, args)
                } catch (_: Exception) {
                }
            }
        }
    }

    private fun idArg(call: MethodCall): Long? = when (val v = call.argument<Any>("id")) {
        is Int -> v.toLong()
        is Long -> v
        else -> null
    }

    private fun handle(call: MethodCall, result: MethodChannel.Result) {
        when (call.method) {
            "create" -> create(call, result)
            "setPlaying" -> {
                val id = idArg(call)
                val e = if (id != null) players[id] else null
                if (e != null && !e.disposed) {
                    e.playing = call.argument<Boolean>("playing") ?: false
                    syncPlayback(e)
                }
                result.success(true)
            }
            "setMuted" -> {
                val id = idArg(call)
                val e = if (id != null) players[id] else null
                if (e != null && !e.disposed) {
                    e.muted = call.argument<Boolean>("muted") ?: false
                    applyVolume(e)
                }
                result.success(true)
            }
            "dispose" -> {
                val id = idArg(call)
                if (id != null) disposeOne(id)
                result.success(true)
            }
            else -> result.notImplemented()
        }
    }

    private fun create(call: MethodCall, result: MethodChannel.Result) {
        val url = call.argument<String>("url")?.trim().orEmpty()
        if (!isAllowedUrl(url)) {
            result.error("invalid_url", "Invalid video link.", null)
            return
        }
        val playing = call.argument<Boolean>("playing") ?: false
        val muted = call.argument<Boolean>("muted") ?: false
        val tex = textures.createSurfaceTexture()
        val id = tex.id()
        val surface = Surface(tex.surfaceTexture())
        val mp = MediaPlayer()
        val e = Entry(id = id, textureEntry = tex, surface = surface, player = mp, playing = playing, muted = muted)
        players[id] = e
        result.success(mapOf("id" to id))

        emit("buffering", mapOf("id" to id, "buffering" to true))
        try {
            mp.setAudioAttributes(
                AudioAttributes.Builder()
                    .setContentType(AudioAttributes.CONTENT_TYPE_MOVIE)
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .build()
            )
            mp.isLooping = true
            mp.setSurface(surface)
            mp.setOnPreparedListener { ready ->
                if (closed || e.disposed) return@setOnPreparedListener
                e.prepared = true
                val w = ready.videoWidth.coerceAtLeast(1)
                val h = ready.videoHeight.coerceAtLeast(1)
                try {
                    tex.surfaceTexture().setDefaultBufferSize(w, h)
                } catch (_: Exception) {
                }
                applyVolume(e)
                emit(
                    "ready",
                    mapOf(
                        "id" to id,
                        "width" to w,
                        "height" to h,
                        "durationMs" to ready.duration
                    )
                )
                emit("buffering", mapOf("id" to id, "buffering" to false))
                if (e.playing) {
                    syncPlayback(e)
                } else {
                    try { ready.seekTo(1) } catch (_: Exception) {}
                }
            }
            mp.setOnVideoSizeChangedListener { _, w, h ->
                if (closed || e.disposed || w <= 0 || h <= 0) return@setOnVideoSizeChangedListener
                try {
                    tex.surfaceTexture().setDefaultBufferSize(w, h)
                } catch (_: Exception) {
                }
                emit("size", mapOf("id" to id, "width" to w, "height" to h))
            }
            mp.setOnInfoListener { _, what, _ ->
                if (closed || e.disposed) return@setOnInfoListener false
                when (what) {
                    MediaPlayer.MEDIA_INFO_BUFFERING_START ->
                        emit("buffering", mapOf("id" to id, "buffering" to true))
                    MediaPlayer.MEDIA_INFO_BUFFERING_END, MediaPlayer.MEDIA_INFO_VIDEO_RENDERING_START ->
                        emit("buffering", mapOf("id" to id, "buffering" to false))
                }
                false
            }
            mp.setOnErrorListener { _, what, extra ->
                if (!closed && !e.disposed) {
                    e.prepared = false
                    emit("buffering", mapOf("id" to id, "buffering" to false))
                    emit("error", mapOf("id" to id, "message" to "Could not play this video ($what/$extra)."))
                }
                true
            }
            mp.setDataSource(context, Uri.parse(url))
            mp.prepareAsync()
        } catch (ex: Exception) {
            disposeOne(id)
            emit("buffering", mapOf("id" to id, "buffering" to false))
            emit("error", mapOf("id" to id, "message" to "Could not open this video (${ex.javaClass.simpleName})."))
        }
    }

    private fun applyVolume(e: Entry) {
        val vol = if (e.muted) 0f else 1f
        try {
            e.player.setVolume(vol, vol)
        } catch (_: Exception) {
        }
    }

    private fun syncPlayback(e: Entry) {
        if (!e.prepared || e.disposed || closed) return
        try {
            if (e.playing && !e.player.isPlaying) {
                e.player.start()
            } else if (!e.playing && e.player.isPlaying) {
                e.player.pause()
            }
        } catch (_: Exception) {
        }
    }

    private fun disposeOne(id: Long) {
        val e = players.remove(id) ?: return
        if (e.disposed) return
        e.disposed = true
        e.prepared = false
        // Release MediaPlayer off the UI thread so fast swiping never triggers jank or ANRs.
        releasePool.execute {
            try { e.player.stop() } catch (_: Exception) {}
            try { e.player.reset() } catch (_: Exception) {}
            try { e.player.release() } catch (_: Exception) {}
            try { e.surface.release() } catch (_: Exception) {}
            main.post {
                try { e.textureEntry.release() } catch (_: Exception) {}
            }
        }
    }

    fun close() {
        closed = true
        channel.setMethodCallHandler(null)
        val ids = players.keys.toList()
        for (id in ids) disposeOne(id)
        releasePool.shutdown()
    }
}
