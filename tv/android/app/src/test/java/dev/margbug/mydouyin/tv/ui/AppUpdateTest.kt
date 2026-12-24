package dev.margbug.mydouyin.tv.ui

import android.content.pm.PackageInstaller
import dev.margbug.mydouyin.tv.core.TvDownload
import dev.margbug.mydouyin.tv.core.TvUpdate
import java.io.File
import java.nio.file.Files
import java.nio.file.attribute.PosixFilePermission
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** #304 & #410: what 版本与更新 shows for check, download, archive pre-validation, and PackageInstaller events. */
class AppUpdateTest {
    private val found = TvUpdate(current = "0.2.90", latest = "0.2.91", newer = true, notes = "- **画质** 修复", asset = "mydouyin-tv-0.2.91-armeabi-v7a.apk")

    @Test
    fun aCheckFindsTheReleaseOrSaysTheBoxIsCurrent() {
        assertEquals(UpdateUi.Found(found), checked(found))
        assertEquals(UpdateUi.Latest("0.2.91"), checked(TvUpdate(current = "0.2.91", latest = "0.2.91")))
        val noApk = checked(found.copy(asset = ""))
        assertEquals(UpdateUi.Failed("新版本 0.2.91 没有适合这台设备的安装包"), noApk)
        assertNull("no APK: retrying checks again", noApk.release)
    }

    @Test
    fun theDownloadMovesThroughProgressToTheCheckedApk() {
        assertEquals(UpdateUi.Downloading(found, 512, 2048), downloadStep(found, TvDownload("downloading", found.asset, 512, 2048)))
        assertEquals(UpdateUi.Ready(found, "/cache/core/update/1/a.apk"), downloadStep(found, TvDownload("ready", found.asset, 2048, 2048, "/cache/core/update/1/a.apk")))
        val failed = downloadStep(found, TvDownload("failed", found.asset, error = "安装包校验失败（SHA-256 不符），请重试"))
        assertEquals(UpdateUi.Failed("安装包校验失败（SHA-256 不符），请重试", found), failed)
        assertEquals("a failed download retries the same release", found, failed.release)
        assertEquals("cancelled", UpdateUi.Found(found), downloadStep(found, TvDownload()))
    }

    @Test
    fun releaseNotesLoseTheirMarkdownMarks() {
        assertEquals("- 画质 修复", plainNotes(found.notes))
        assertEquals("修复 a.b", plainNotes("  修复 `a.b`\n"))
    }

    @Test
    fun apkArchiveValidationRejectsMissingUnparseableAndMismatchedPackages() {
        val pkg = "dev.margbug.mydouyin.tv"
        assertNotNull(validateApkArchive(false, 0L, pkg, null))
        assertNotNull(validateApkArchive(true, 0L, pkg, pkg))
        assertNotNull(validateApkArchive(true, 1024L, pkg, null))
        val mismatch = validateApkArchive(true, 1024L, pkg, "dev.margbug.mydouyin.tv.legacy")
        assertNotNull(mismatch)
        assertTrue("mismatch error names actual package: $mismatch", mismatch!!.contains(".legacy"))
        assertNull(validateApkArchive(true, 1024L, pkg, pkg))
    }

    @Test
    fun installStatusMapsToUserFacingEventsAndUiTransitions() {
        assertEquals(ApkInstallEvent.PendingUserAction, installEventFromStatus(PackageInstaller.STATUS_PENDING_USER_ACTION, null))
        assertEquals(ApkInstallEvent.Succeeded, installEventFromStatus(PackageInstaller.STATUS_SUCCESS, null))
        assertEquals(ApkInstallEvent.Aborted, installEventFromStatus(PackageInstaller.STATUS_FAILURE_ABORTED, "cancelled"))

        val storage = installEventFromStatus(PackageInstaller.STATUS_FAILURE_STORAGE, null) as ApkInstallEvent.Failed
        assertTrue(storage.message.contains("存储空间"))
        val conflict = installEventFromStatus(PackageInstaller.STATUS_FAILURE_CONFLICT, null) as ApkInstallEvent.Failed
        assertTrue(conflict.message.contains("签名冲突"))
        val invalid = installEventFromStatus(PackageInstaller.STATUS_FAILURE_INVALID, "bad abi") as ApkInstallEvent.Failed
        assertTrue(invalid.message.contains("bad abi"))

        val ready = UpdateUi.Ready(found, "/cache/core/update/1/a.apk", installing = true)
        assertEquals(ready.copy(installing = false) to null, applyInstallEvent(ready, ApkInstallEvent.PendingUserAction))
        assertEquals(ready.copy(installing = false) to "已取消安装", applyInstallEvent(ready, ApkInstallEvent.Aborted))
        assertEquals(UpdateUi.Failed("${found.asset}：${storage.message}", found) to null, applyInstallEvent(ready, storage))
        assertEquals(UpdateUi.Idle to null, applyInstallEvent(UpdateUi.Idle, ApkInstallEvent.Aborted))
    }

    @Test
    fun readableByOthersOpensDataDirAndCacheChainForLegacyInstaller() {
        val root = Files.createTempDirectory("apk-install-test").toFile()
        try {
            val dataDir = File(root, "dataDir").apply { mkdirs() }
            val cacheDir = File(dataDir, "cache").apply { mkdirs() }
            val genDir = File(cacheDir, "core/update/1").apply { mkdirs() }
            val apk = File(genDir, "mydouyin.apk").apply { writeBytes(byteArrayOf(1, 2, 3)) }

            val ownerOnlyDir = setOf(
                PosixFilePermission.OWNER_READ,
                PosixFilePermission.OWNER_WRITE,
                PosixFilePermission.OWNER_EXECUTE,
            )
            val ownerOnlyFile = setOf(PosixFilePermission.OWNER_READ, PosixFilePermission.OWNER_WRITE)
            listOf(dataDir, cacheDir, File(cacheDir, "core"), File(cacheDir, "core/update"), genDir).forEach {
                Files.setPosixFilePermissions(it.toPath(), ownerOnlyDir)
            }
            Files.setPosixFilePermissions(apk.toPath(), ownerOnlyFile)

            readableByOthers(cacheDir, apk)

            assertTrue(
                "APK must be world-readable",
                PosixFilePermission.OTHERS_READ in Files.getPosixFilePermissions(apk.toPath()),
            )
            listOf(dataDir, cacheDir, File(cacheDir, "core"), File(cacheDir, "core/update"), genDir).forEach { dir ->
                assertTrue(
                    "Directory ${dir.name} must be world-executable for API < 24 installer",
                    PosixFilePermission.OTHERS_EXECUTE in Files.getPosixFilePermissions(dir.toPath()),
                )
            }
        } finally {
            root.deleteRecursively()
        }
    }
}
