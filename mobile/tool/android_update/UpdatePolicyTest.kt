package com.aitainment.neighbor

import org.junit.Assert.*
import org.junit.Test
import java.io.File
import java.nio.file.Files
import java.security.MessageDigest

class UpdatePolicyTest {
    private val cert = "a".repeat(64)
    private val installed = UpdatePolicy.Identity(UpdatePolicy.PACKAGE, 8, setOf(cert))
    private val next = installed.copy(version = 9)
    private val expected = UpdatePolicy.Expected(9, 3, "b".repeat(64), cert)
    private fun rejected(action: () -> Unit) {
        try { action(); fail("Unsafe update accepted") } catch (_: IllegalArgumentException) { }
    }
    @Test fun onlyNewerSameIdentityIsAccepted() {
        UpdatePolicy.checkIdentity(installed, next, expected, 35)
        rejected { UpdatePolicy.checkIdentity(installed, next.copy(packageName = "wrong.app"), expected, 35) }
        rejected { UpdatePolicy.checkIdentity(installed, next.copy(version = 8), expected, 35) }
        rejected { UpdatePolicy.checkIdentity(installed, next.copy(version = 10), expected, 35) }
        rejected { UpdatePolicy.checkIdentity(installed, next.copy(certificates = setOf("c".repeat(64))), expected, 35) }
        rejected { UpdatePolicy.checkIdentity(installed, next, expected.copy(certificate = "c".repeat(64)), 35) }
        rejected { UpdatePolicy.checkIdentity(installed, next.copy(minSdk = 36), expected, 35) }
        rejected { UpdatePolicy.checkIdentity(installed, next.copy(certificates = emptySet()), expected, 35) }
        rejected { UpdatePolicy.checkIdentity(installed.copy(certificates = setOf(cert, "c".repeat(64))), next, expected, 35) }
    }
    @Test fun hashSizeAndPrivateDirectoryAreEnforced() {
        val temporary = Files.createTempDirectory("neighbor-update-test").toFile()
        try {
            val directory = File(temporary, "updates").apply { mkdir() }
            val file = File(directory, "update.apk").apply { writeBytes(byteArrayOf(1, 2, 3)) }
            val details = expected.copy(sha256 = UpdatePolicy.hex(MessageDigest.getInstance("SHA-256").digest(file.readBytes())))
            assertEquals(file.canonicalFile, UpdatePolicy.verifyFile(directory, file.path, details))
            val attempt = File(directory, "download-random").apply { mkdir() }
            val attemptedFile = File(attempt, "update-9.apk").apply { writeBytes(file.readBytes()) }
            assertEquals(attemptedFile.canonicalFile, UpdatePolicy.verifyFile(directory, attemptedFile.path, details))
            val unrelated = File(directory, "other").apply { mkdir() }
            val unrelatedFile = File(unrelated, "update.apk").apply { writeBytes(file.readBytes()) }
            rejected { UpdatePolicy.verifyFile(directory, unrelatedFile.path, details) }
            rejected { UpdatePolicy.verifyFile(directory, file.path, details.copy(size = 2)) }
            rejected { UpdatePolicy.verifyFile(directory, file.path, details.copy(sha256 = "f".repeat(64))) }
            rejected { UpdatePolicy.verifyFile(directory, file.path, details.copy(size = UpdatePolicy.MAX_BYTES + 1)) }
            val outside = File(temporary, "other.apk").apply { writeBytes(file.readBytes()) }
            rejected { UpdatePolicy.verifyFile(directory, outside.path, details) }
            rejected { UpdatePolicy.verifyFile(directory, File(directory, "../other.apk").path, details) }
            val link = File(directory, "link.apk")
            Files.createSymbolicLink(link.toPath(), outside.toPath())
            rejected { UpdatePolicy.verifyFile(directory, link.path, details) }
            file.writeBytes(byteArrayOf(1, 2, 4))
            rejected { UpdatePolicy.verifyFile(directory, file.path, details) }
        } finally { temporary.deleteRecursively() }
    }
}
