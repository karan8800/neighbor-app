package com.aitainment.neighbor

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.graphics.Color
import android.graphics.Matrix
import android.graphics.SurfaceTexture
import android.media.AudioAttributes
import android.media.MediaPlayer
import android.net.Uri
import android.view.Surface
import android.view.TextureView
import android.view.View
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import io.flutter.plugin.common.StandardMessageCodec
import io.flutter.plugin.platform.PlatformView
import io.flutter.plugin.platform.PlatformViewFactory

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

/** Factory for hardware-accelerated TextureView MP4 playback inside Flutter's vertical Reels feed. */
class NeighborReelViewFactory(private val messenger: BinaryMessenger) :
    PlatformViewFactory(StandardMessageCodec.INSTANCE) {
    override fun create(context: Context, viewId: Int, args: Any?): PlatformView {
        val params = args as? Map<*, *>
        return NeighborReelVideoView(context, messenger, viewId, params)
    }
}

private class NeighborReelVideoView(
    context: Context,
    messenger: BinaryMessenger,
    viewId: Int,
    params: Map<*, *>?
) : PlatformView, TextureView.SurfaceTextureListener {

    private val channel = MethodChannel(messenger, "neighbor/reel_video_$viewId")
    private val textureView = TextureView(context).apply {
        setBackgroundColor(Color.BLACK)
        isOpaque = true
    }
    private val videoUrl: String = (params?.get("url") as? String)?.trim().orEmpty()
    private var playing: Boolean = (params?.get("playing") as? Boolean) ?: false
    private var muted: Boolean = (params?.get("muted") as? Boolean) ?: false
    private var surface: Surface? = null
    private var player: MediaPlayer? = null
    private var prepared: Boolean = false
    private var disposed: Boolean = false
    private var videoW: Int = 0
    private var videoH: Int = 0

    init {
        textureView.surfaceTextureListener = this
        channel.setMethodCallHandler(::handle)
    }

    private fun isAllowedUrl(raw: String): Boolean {
        if (raw.isEmpty() || raw.length > 2048) return false
        val uri = Uri.parse(raw)
        val scheme = uri.scheme?.lowercase()
        val host = uri.host?.lowercase().orEmpty()
        return scheme == "https" && host.isNotEmpty()
    }

    private fun handle(call: MethodCall, result: MethodChannel.Result) {
        when (call.method) {
            "setPlaying" -> {
                playing = call.argument<Boolean>("playing") ?: false
                syncPlayback()
                result.success(true)
            }
            "setMuted" -> {
                muted = call.argument<Boolean>("muted") ?: false
                applyVolume()
                result.success(true)
            }
            "retry" -> {
                releasePlayer()
                val st = textureView.surfaceTexture
                if (st != null && !disposed) {
                    surface = Surface(st)
                    startPlayer()
                }
                result.success(true)
            }
            else -> result.notImplemented()
        }
    }

    private fun applyVolume() {
        val vol = if (muted) 0f else 1f
        try {
            player?.setVolume(vol, vol)
        } catch (_: Exception) {
        }
    }

    private fun syncPlayback() {
        val p = player ?: return
        if (!prepared || disposed) return
        try {
            if (playing && !p.isPlaying) {
                p.start()
            } else if (!playing && p.isPlaying) {
                p.pause()
            }
        } catch (_: Exception) {
        }
    }

    private fun updateTransform(viewW: Int, viewH: Int) {
        if (viewW <= 0 || viewH <= 0 || videoW <= 0 || videoH <= 0) return
        val scaleX: Float
        val scaleY: Float
        val viewRatio = viewW.toFloat() / viewH.toFloat()
        val videoRatio = videoW.toFloat() / videoH.toFloat()
        if (videoRatio > viewRatio) {
            scaleX = videoRatio / viewRatio
            scaleY = 1f
        } else {
            scaleX = 1f
            scaleY = viewRatio / videoRatio
        }
        val matrix = Matrix()
        matrix.setScale(scaleX, scaleY, viewW / 2f, viewH / 2f)
        textureView.setTransform(matrix)
    }

    private fun startPlayer() {
        if (disposed || surface == null) return
        if (!isAllowedUrl(videoUrl)) {
            channel.invokeMethod("error", mapOf("message" to "Invalid video link."))
            return
        }
        prepared = false
        channel.invokeMethod("buffering", mapOf("buffering" to true))
        try {
            val mp = MediaPlayer()
            player = mp
            mp.setAudioAttributes(
                AudioAttributes.Builder()
                    .setContentType(AudioAttributes.CONTENT_TYPE_MOVIE)
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .build()
            )
            mp.isLooping = true
            mp.setSurface(surface)
            mp.setOnPreparedListener { ready ->
                if (disposed || player !== ready) return@setOnPreparedListener
                prepared = true
                videoW = ready.videoWidth
                videoH = ready.videoHeight
                updateTransform(textureView.width, textureView.height)
                applyVolume()
                channel.invokeMethod("ready", mapOf("durationMs" to ready.duration))
                channel.invokeMethod("buffering", mapOf("buffering" to false))
                if (playing) {
                    try { ready.start() } catch (_: Exception) {}
                }
            }
            mp.setOnVideoSizeChangedListener { _, w, h ->
                videoW = w
                videoH = h
                updateTransform(textureView.width, textureView.height)
            }
            mp.setOnInfoListener { _, what, _ ->
                if (disposed) return@setOnInfoListener false
                when (what) {
                    MediaPlayer.MEDIA_INFO_BUFFERING_START -> channel.invokeMethod("buffering", mapOf("buffering" to true))
                    MediaPlayer.MEDIA_INFO_BUFFERING_END, MediaPlayer.MEDIA_INFO_VIDEO_RENDERING_START ->
                        channel.invokeMethod("buffering", mapOf("buffering" to false))
                }
                false
            }
            mp.setOnErrorListener { _, _, _ ->
                if (!disposed) {
                    prepared = false
                    channel.invokeMethod("buffering", mapOf("buffering" to false))
                    channel.invokeMethod("error", mapOf("message" to "Could not play this video."))
                }
                true
            }
            mp.setDataSource(videoUrl)
            mp.prepareAsync()
        } catch (_: Exception) {
            releasePlayer()
            if (!disposed) {
                channel.invokeMethod("buffering", mapOf("buffering" to false))
                channel.invokeMethod("error", mapOf("message" to "Could not play this video."))
            }
        }
    }

    private fun releasePlayer() {
        prepared = false
        val old = player
        player = null
        if (old != null) {
            try { old.reset() } catch (_: Exception) {}
            try { old.release() } catch (_: Exception) {}
        }
        val oldSurface = surface
        surface = null
        oldSurface?.release()
    }

    override fun onSurfaceTextureAvailable(st: SurfaceTexture, width: Int, height: Int) {
        if (disposed) return
        surface?.release()
        surface = Surface(st)
        startPlayer()
    }

    override fun onSurfaceTextureSizeChanged(st: SurfaceTexture, width: Int, height: Int) {
        updateTransform(width, height)
    }

    override fun onSurfaceTextureDestroyed(st: SurfaceTexture): Boolean {
        releasePlayer()
        return true
    }

    override fun onSurfaceTextureUpdated(st: SurfaceTexture) {}

    override fun getView(): View = textureView

    override fun dispose() {
        disposed = true
        channel.setMethodCallHandler(null)
        releasePlayer()
    }
}
