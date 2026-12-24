package dev.margbug.mydouyin.tv.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class RunningAbiTest {
    private val arm = listOf("arm64-v8a", "armeabi-v7a")
    private val intel = listOf("x86_64", "x86")

    @Test fun extractedLibrariesIdentifyTheInstalledSplitEvenOnApi22() {
        assertEquals("armeabi-v7a", resolveRunningAbi("/data/app/pkg/lib/arm", false, arm))
        assertEquals("arm64-v8a", resolveRunningAbi("/lib/arm64/", null, arm))
        assertEquals("x86", resolveRunningAbi("/lib/x86", null, intel))
        assertEquals("x86_64", resolveRunningAbi("/lib/x86_64", true, intel))
    }

    /** #1200: only a process known to be 64-bit may take a 64-bit APK; API 22 cannot tell (null). */
    @Test fun unknownDirectoryTakes64BitOnlyInA64BitProcess() {
        for (abis in listOf(arm, intel)) {
            assertEquals(abis.last(), resolveRunningAbi(null, false, abis))
            assertEquals(abis.first(), resolveRunningAbi("/lib", true, abis.reversed()))
            assertEquals(abis.last(), resolveRunningAbi(null, null, abis))
        }
        assertNull("no 32-bit ABI: the core picks the universal APK", resolveRunningAbi(null, false, listOf("arm64-v8a")))
        assertNull(resolveRunningAbi(null, false, emptyList()))
    }

    /** #1200: Xiaomi TV 4, Android 6.0.1, abilist armeabi-v7a,armeabi. */
    @Test fun a32BitOnlyTvAlwaysTakesArmeabiV7a() {
        val xiaomiTv4 = listOf("armeabi-v7a", "armeabi")
        for (dir in listOf("/data/app/dev.margbug.mydouyin.tv-1/lib/arm", "/system/lib", null)) {
            assertEquals("armeabi-v7a", resolveRunningAbi(dir, false, xiaomiTv4))
        }
    }
}
