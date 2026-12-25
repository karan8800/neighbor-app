package com.aitainment.neighbor

import android.content.Context
import android.net.Uri
import android.os.Handler
import android.os.Looper
import android.view.Surface
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.VideoSize
import androidx.media3.common.util.UnstableApi
import androidx.media3.database.StandaloneDatabaseProvider
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.datasource.cache.CacheDataSource
import androidx.media3.datasource.cache.CacheWriter
import androidx.media3.datasource.cache.LeastRecentlyUsedCacheEvictor
import androidx.media3.datasource.cache.SimpleCache
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.ProgressiveMediaSource
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import io.flutter.view.TextureRegistry
import java.io.File
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.Executors

/**
 * Plays HTTPS MP4 reels onto Flutter GPU Textures using AndroidX Media3 (ExoPlayer) with:
 * - A 50 MiB LRU temp disk cache in cacheDir/reels (keyed by reel id, surviving presigned URL refreshes).
 * - Fast playback start (500 ms buffer) and background first-1.5 MB byte prefetch for upcoming reels.
 * - Safe session cache wipe via clearCache (without corrupting SimpleCache's SQLite index).
 */
@OptIn(UnstableApi::class)
class NeighborReelPlayerManager(
    context: Context,
    private val textures: TextureRegistry,
    messenger: BinaryMessenger
) {
    private val appContext = context.applicationContext
    private val channel = MethodChannel(messenger, "neighbor/reel_video")
    private val main = Handler(Looper.getMainLooper())
    private val ioPool = Executors.newFixedThreadPool(2)
    private val players = mutableMapOf<Long, Entry>()
    private val prefetching = ConcurrentHashMap.newKeySet<String>()
    private val cache: SimpleCache = sharedCache(appContext)
    private val httpFactory = DefaultHttpDataSource.Factory()
        .setConnectTimeoutMs(8_000)
        .setReadTimeoutMs(12_000)
        .setAllowCrossProtocolRedirects(false)
    private val cacheFactory = CacheDataSource.Factory()
        .setCache(cache)
        .setUpstreamDataSourceFactory(httpFactory)
        .setFlags(CacheDataSource.FLAG_IGNORE_CACHE_ON_ERROR)
    private val mediaSourceFactory = ProgressiveMediaSource.Factory(cacheFactory)
    @Volatile private var closed = false

    companion object {
        private const val MAX_CACHE_BYTES = 50L * 1024L * 1024L
        private const val DEFAULT_PREFETCH_BYTES = 1_500_000L
        private const val MAX_PREFETCH_BYTES = 2_000_000L
        @Volatile private var singletonCache: SimpleCache? = null

        private fun sharedCache(appContext: Context): SimpleCache {
            val existing = singletonCache
            if (existing != null) return existing
            return synchronized(this) {
                singletonCache ?: run {
                    val dir = File(appContext.cacheDir, "reels")
                    val created = SimpleCache(
                        dir,
                        LeastRecentlyUsedCacheEvictor(MAX_CACHE_BYTES),
                        StandaloneDatabaseProvider(appContext)
                    )
                    singletonCache = created
                    created
                }
            }
        }
    }

    private class Entry(
        val id: Long,
        val textureEntry: TextureRegistry.SurfaceTextureEntry,
        val surface: Surface,
        val player: ExoPlayer,
        var listener: Player.Listener? = null,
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
                    e.player.playWhenReady = e.playing
                }
                result.success(true)
            }
            "setMuted" -> {
                val id = idArg(call)
                val e = if (id != null) players[id] else null
                if (e != null && !e.disposed) {
                    e.muted = call.argument<Boolean>("muted") ?: false
                    e.player.volume = if (e.muted) 0f else 1f
                }
                result.success(true)
            }
            "prefetch" -> {
                prefetch(call)
                result.success(true)
            }
            "clearCache" -> {
                clearCache()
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

    private fun prefetch(call: MethodCall) {
        val url = call.argument<String>("url")?.trim().orEmpty()
        val cacheKey = call.argument<String>("cacheKey")?.trim().orEmpty()
        if (!isAllowedUrl(url) || cacheKey.isEmpty() || closed) return
        val rawBytes = when (val v = call.argument<Any>("bytes")) {
            is Int -> v.toLong()
            is Long -> v
            else -> DEFAULT_PREFETCH_BYTES
        }
        val bytes = rawBytes.coerceIn(256_000L, MAX_PREFETCH_BYTES)
        if (!prefetching.add(cacheKey)) return
        ioPool.execute {
            try {
                if (closed) return@execute
                val already = cache.getCachedBytes(cacheKey, 0L, bytes)
                if (already >= bytes) return@execute
                val ds = cacheFactory.createDataSource()
                val spec = DataSpec.Builder()
                    .setUri(Uri.parse(url))
                    .setKey(cacheKey)
                    .setPosition(0L)
                    .setLength(bytes)
                    .build()
                CacheWriter(ds, spec, null, null).cache()
            } catch (_: Exception) {
                // Best-effort prefetch; playback still streams normally on demand.
            } finally {
                prefetching.remove(cacheKey)
            }
        }
    }

    private fun clearCache() {
        ioPool.execute {
            try {
                val keys = cache.keys.toList()
                for (k in keys) {
                    try {
                        cache.removeResource(k)
                    } catch (_: Exception) {
                    }
                }
            } catch (_: Exception) {
            }
        }
    }

    private fun create(call: MethodCall, result: MethodChannel.Result) {
        val url = call.argument<String>("url")?.trim().orEmpty()
        val cacheKey = call.argument<String>("cacheKey")?.trim().orEmpty().ifEmpty { url }
        if (!isAllowedUrl(url)) {
            result.error("invalid_url", "Invalid video link.", null)
            return
        }
        val playing = call.argument<Boolean>("playing") ?: false
        val muted = call.argument<Boolean>("muted") ?: false
        val tex = textures.createSurfaceTexture()
        val id = tex.id()
        val surface = Surface(tex.surfaceTexture())
        val loadControl = DefaultLoadControl.Builder()
            .setBufferDurationsMs(
                1_500, // minBufferMs
                15_000, // maxBufferMs
                500, // bufferForPlaybackMs — start fast!
                1_000 // bufferForPlaybackAfterRebufferMs
            )
            .build()
        val exo = ExoPlayer.Builder(appContext)
            .setLoadControl(loadControl)
            .build()
        val e = Entry(id = id, textureEntry = tex, surface = surface, player = exo, playing = playing, muted = muted)
        players[id] = e
        result.success(mapOf("id" to id))

        emit("buffering", mapOf("id" to id, "buffering" to true))
        try {
            exo.setAudioAttributes(
                AudioAttributes.Builder()
                    .setContentType(C.AUDIO_CONTENT_TYPE_MOVIE)
                    .setUsage(C.USAGE_MEDIA)
                    .build(),
                false
            )
            exo.repeatMode = Player.REPEAT_MODE_ONE
            exo.volume = if (muted) 0f else 1f
            exo.setVideoSurface(surface)

            val listener = object : Player.Listener {
                override fun onVideoSizeChanged(videoSize: VideoSize) {
                    if (closed || e.disposed || videoSize.width <= 0 || videoSize.height <= 0) return
                    try {
                        tex.surfaceTexture().setDefaultBufferSize(videoSize.width, videoSize.height)
                    } catch (_: Exception) {
                    }
                    emit("size", mapOf("id" to id, "width" to videoSize.width, "height" to videoSize.height))
                }

                override fun onRenderedFirstFrame() {
                    if (closed || e.disposed) return
                    val vs = exo.videoSize
                    val w = if (vs.width > 0) vs.width else 9
                    val h = if (vs.height > 0) vs.height else 16
                    emit(
                        "ready",
                        mapOf(
                            "id" to id,
                            "width" to w,
                            "height" to h,
                            "durationMs" to exo.duration.coerceAtLeast(0L),
                            "firstFrame" to true
                        )
                    )
                    emit("buffering", mapOf("id" to id, "buffering" to false))
                }

                override fun onPlaybackStateChanged(playbackState: Int) {
                    if (closed || e.disposed) return
                    when (playbackState) {
                        Player.STATE_BUFFERING -> emit("buffering", mapOf("id" to id, "buffering" to true))
                        Player.STATE_READY -> {
                            val vs = exo.videoSize
                            val w = if (vs.width > 0) vs.width else 9
                            val h = if (vs.height > 0) vs.height else 16
                            emit(
                                "ready",
                                mapOf(
                                    "id" to id,
                                    "width" to w,
                                    "height" to h,
                                    "durationMs" to exo.duration.coerceAtLeast(0L),
                                    "firstFrame" to false
                                )
                            )
                            emit("buffering", mapOf("id" to id, "buffering" to false))
                        }
                        else -> Unit
                    }
                }

                override fun onPlayerError(error: PlaybackException) {
                    if (closed || e.disposed) return
                    emit("buffering", mapOf("id" to id, "buffering" to false))
                    emit("error", mapOf("id" to id, "message" to "Could not play this video (${error.errorCodeName})."))
                }
            }
            e.listener = listener
            exo.addListener(listener)

            val item = MediaItem.Builder()
                .setUri(Uri.parse(url))
                .setCustomCacheKey(cacheKey)
                .build()
            exo.setMediaSource(mediaSourceFactory.createMediaSource(item))
            exo.playWhenReady = playing
            exo.prepare()
        } catch (ex: Exception) {
            disposeOne(id)
            emit("buffering", mapOf("id" to id, "buffering" to false))
            emit("error", mapOf("id" to id, "message" to "Could not open this video (${ex.javaClass.simpleName})."))
        }
    }

    private fun disposeOne(id: Long) {
        val e = players.remove(id) ?: return
        if (e.disposed) return
        e.disposed = true
        e.listener?.let {
            try { e.player.removeListener(it) } catch (_: Exception) {}
        }
        e.listener = null
        // ExoPlayer requires release on its main looper thread; internally teardown is non-blocking.
        try { e.player.clearVideoSurface() } catch (_: Exception) {}
        try { e.player.release() } catch (_: Exception) {}
        try { e.surface.release() } catch (_: Exception) {}
        try { e.textureEntry.release() } catch (_: Exception) {}
    }

    fun close() {
        closed = true
        channel.setMethodCallHandler(null)
        val ids = players.keys.toList()
        for (id in ids) disposeOne(id)
        ioPool.shutdown()
    }
}
