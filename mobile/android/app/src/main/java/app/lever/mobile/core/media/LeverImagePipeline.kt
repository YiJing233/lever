package app.lever.mobile.core.media

import android.content.Context
import app.lever.mobile.core.LeverBridge
import coil3.ImageLoader
import coil3.decode.DataSource
import coil3.decode.ImageSource
import coil3.disk.DiskCache
import coil3.fetch.FetchResult
import coil3.fetch.Fetcher
import coil3.fetch.SourceFetchResult
import coil3.memory.MemoryCache
import coil3.request.Options
import okio.Buffer
import okio.Path.Companion.toOkioPath
import java.io.File

/**
 * Typed authenticated media reference matching iOS LeverImagePipeline.swift.
 * Only paths built from validated identifiers reach the Go Core binary transport;
 * arbitrary external http(s) URLs are NEVER fetched automatically.
 */
data class LeverMedia(val path: String) {
    enum class Kind { ATTACHMENT, AVATAR, RAW_FILE, RUN_PREVIEW, NOTE_ASSET }

    companion object {
        private val allowedId = Regex("^[a-zA-Z0-9_-]+$")

        fun attachment(spaceId: String?, deviceId: String, attachmentId: String): LeverMedia? {
            if (spaceId.isNullOrEmpty() || !allowedId.matches(spaceId) ||
                !allowedId.matches(deviceId) || !allowedId.matches(attachmentId)
            ) return null
            return LeverMedia("/api/spaces/$spaceId/nodes/$deviceId/attachments/$attachmentId")
        }

        fun avatar(spaceId: String?, deviceId: String, imageId: String): LeverMedia? {
            if (deviceId.isEmpty() || imageId.isEmpty() ||
                !allowedId.matches(deviceId) || !allowedId.matches(imageId)
            ) return null
            return if (!spaceId.isNullOrEmpty() && allowedId.matches(spaceId)) {
                LeverMedia("/api/spaces/$spaceId/avatars/$deviceId/$imageId")
            } else {
                LeverMedia("/api/nodes/$deviceId/avatars/$imageId")
            }
        }

        fun rawPath(path: String): LeverMedia? {
            if (!path.startsWith("/api/")) return null
            return LeverMedia(path)
        }
    }
}

private class LeverMediaFetcher(
    private val media: LeverMedia,
    private val options: Options,
) : Fetcher {
    override suspend fun fetch(): FetchResult {
        val payload = LeverBridge.fetchBinary(media.path)
        val buffer = Buffer().write(payload.data)
        return SourceFetchResult(
            source = ImageSource(source = buffer, fileSystem = options.fileSystem),
            mimeType = payload.contentType,
            dataSource = DataSource.NETWORK,
        )
    }

    class Factory : Fetcher.Factory<LeverMedia> {
        override fun create(data: LeverMedia, options: Options, imageLoader: ImageLoader): Fetcher =
            LeverMediaFetcher(data, options)
    }
}

class LeverImagePipeline(context: Context) {
    private val cacheDir = File(context.applicationContext.cacheDir, "LeverMediaCache")

    val imageLoader: ImageLoader = ImageLoader.Builder(context.applicationContext)
        .components {
            add(LeverMediaFetcher.Factory())
        }
        .memoryCache {
            MemoryCache.Builder()
                .maxSizeBytes(60L * 1024L * 1024L)
                .build()
        }
        .diskCache {
            DiskCache.Builder()
                .directory(cacheDir.toOkioPath())
                .maxSizeBytes(200L * 1024L * 1024L)
                .build()
        }
        .build()

    fun clear() {
        runCatching {
            imageLoader.memoryCache?.clear()
            imageLoader.diskCache?.clear()
            cacheDir.deleteRecursively()
        }
    }
}
