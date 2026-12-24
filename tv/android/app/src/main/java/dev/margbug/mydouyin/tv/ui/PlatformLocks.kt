package dev.margbug.mydouyin.tv.ui

import android.content.SharedPreferences
import android.util.Base64
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import dev.margbug.mydouyin.tv.core.Mode
import java.security.MessageDigest
import java.security.SecureRandom
import javax.crypto.SecretKeyFactory
import javax.crypto.spec.PBEKeySpec
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

internal const val PASSCODE_MIN_LENGTH = 4

/** How long the app may be away before the platforms unlocked in it lock again. */
internal const val RELOCK_AFTER_MS = 5 * 60_000L

/**
 * 平台密码锁 (#1402): a passcode of its own for each platform the user locks, kept on this device as a salted PBKDF2
 * hash. A platform unlocked once stays open until the app is closed or away for [RELOCK_AFTER_MS].
 */
internal class PlatformLocks(private val prefs: SharedPreferences) {
    private var hashes by mutableStateOf(prefs.all.mapNotNull { (id, hash) -> (hash as? String)?.let { id to it } }.toMap())
    private var opened by mutableStateOf(emptySet<String>())

    val count: Int get() = hashes.size

    fun hasPasscode(mode: Mode): Boolean = mode.id in hashes

    fun isLocked(mode: Mode): Boolean = mode.id in hashes && mode.id !in opened

    suspend fun matches(mode: Mode, passcode: String): Boolean {
        val stored = hashes[mode.id] ?: return false
        return withContext(Dispatchers.Default) { passcodeMatches(passcode, stored) }
    }

    suspend fun unlock(mode: Mode, passcode: String): Boolean {
        if (!matches(mode, passcode)) return false
        opened = opened + mode.id
        return true
    }

    /** Locks [mode] with [passcode] from now on; the next visit asks for it. */
    suspend fun setPasscode(mode: Mode, passcode: String) {
        val hash = withContext(Dispatchers.Default) { hashPasscode(passcode) }
        prefs.edit().putString(mode.id, hash).apply()
        hashes = hashes + (mode.id to hash)
        opened = opened - mode.id
    }

    fun removePasscode(mode: Mode) {
        prefs.edit().remove(mode.id).apply()
        hashes = hashes - mode.id
        opened = opened - mode.id
    }

    fun lockAll() {
        opened = emptySet()
    }
}

private const val HASH_ROUNDS = 100_000
private const val HASH_BITS = 160

/** `rounds:salt:hash`, both in Base64. SHA-1 is the PBKDF2 every supported Android has (SHA-256 came with 8.0). */
internal fun hashPasscode(passcode: String): String {
    val salt = ByteArray(16).also(SecureRandom()::nextBytes)
    return listOf(HASH_ROUNDS.toString(), base64(salt), base64(pbkdf2(passcode, salt, HASH_ROUNDS))).joinToString(":")
}

internal fun passcodeMatches(passcode: String, stored: String): Boolean = runCatching {
    val (rounds, salt, hash) = stored.split(':')
    MessageDigest.isEqual(Base64.decode(hash, Base64.NO_WRAP), pbkdf2(passcode, Base64.decode(salt, Base64.NO_WRAP), rounds.toInt()))
}.getOrDefault(false)

private fun base64(bytes: ByteArray) = Base64.encodeToString(bytes, Base64.NO_WRAP)

private fun pbkdf2(passcode: String, salt: ByteArray, rounds: Int): ByteArray =
    SecretKeyFactory.getInstance("PBKDF2WithHmacSHA1").generateSecret(PBEKeySpec(passcode.toCharArray(), salt, rounds, HASH_BITS)).encoded
