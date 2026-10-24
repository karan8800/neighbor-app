package com.aitainment.neighbor

import java.io.File
import java.security.MessageDigest

/** Pure validation shared with JVM tests; installation never precedes these checks. */
internal object UpdatePolicy {
    const val MAX_BYTES = 250L * 1024 * 1024
    const val PACKAGE = "com.aitainment.neighbor"
    private val digestPattern = Regex("[0-9a-f]{64}")

    data class Expected(val version: Long, val size: Long, val sha256: String, val certificate: String)
    data class Identity(val packageName: String, val version: Long, val certificates: Set<String>, val minSdk: Int = 24)

    fun checkIdentity(installed: Identity, candidate: Identity, expected: Expected, sdk: Int) {
        require(expected.version > 0 && expected.size in 1..MAX_BYTES) { "Invalid update details." }
        require(digestPattern.matches(expected.sha256) && digestPattern.matches(expected.certificate)) { "Invalid update signature details." }
        require(installed.packageName == PACKAGE && candidate.packageName == PACKAGE) { "This update belongs to another app." }
        require(candidate.version == expected.version && candidate.version > installed.version) { "This update is no longer newer than your app." }
        require(candidate.minSdk <= sdk) { "This update needs a newer Android version." }
        // Keep the established signing identity. Changing keys requires a separately reviewed migration.
        require(installed.certificates == setOf(expected.certificate) && candidate.certificates == installed.certificates) {
            "This update has a different signing identity. Please contact NeighborDoor support."
        }
    }

    fun verifyFile(directory: File, path: String, expected: Expected): File {
        require(expected.size in 1..MAX_BYTES && digestPattern.matches(expected.sha256)) { "Invalid update details." }
        val root = directory.canonicalFile
        val file = File(path).canonicalFile
        val parent = file.parentFile
        val safeAttempt = parent != null && parent.parentFile == root && parent.name.startsWith("download-")
        require((parent == root || safeAttempt) && file.name.endsWith(".apk") && file.isFile) { "Please download the update again." }
        require(file.length() == expected.size) { "The download is incomplete. Please try again." }
        val digest = MessageDigest.getInstance("SHA-256")
        var read = 0L
        file.inputStream().use { input ->
            val buffer = ByteArray(64 * 1024)
            while (true) {
                val count = input.read(buffer)
                if (count < 0) break
                read += count
                require(read <= expected.size) { "The update file changed. Please download it again." }
                digest.update(buffer, 0, count)
            }
        }
        require(read == expected.size && hex(digest.digest()) == expected.sha256) { "The update could not be verified. Please download it again." }
        return file
    }

    fun hex(bytes: ByteArray): String = bytes.joinToString("") { "%02x".format(it.toInt() and 255) }
}
