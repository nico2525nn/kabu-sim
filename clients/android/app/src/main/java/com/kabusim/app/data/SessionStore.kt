package com.kabusim.app.data

import android.content.Context
import android.content.SharedPreferences
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import com.kabusim.app.BuildConfig
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * Opaque server token is encrypted with an Android Keystore AES/GCM key before
 * being written to SharedPreferences. Email and server URL are non-secret.
 */
class SessionStore(context: Context) {
    private val prefs = context.getSharedPreferences("kabu-session", Context.MODE_PRIVATE)
    private val alias = "kabu-session-key"
    data class Snapshot(val baseUrl: String, val token: String?, val email: String)

    fun baseUrl(): String = prefs.getString("baseUrl", null) ?: DEFAULT_BASE
    fun setBaseUrl(value: String) = synchronized(lock) {
        val normalized = value.trim().trimEnd('/')
        if (normalized != baseUrl()) {
            prefs.edit().putString("baseUrl", normalized).remove("token").remove("email").apply()
        }
    }
    fun email(): String = prefs.getString("email", "") ?: ""

    /**
     * Screen view context (tab, range, query, scroll anchor) scoped to the
     * signed-in user and the actual API server. Never stores estimates,
     * confirmations or order commands.
     */
    fun viewValue(area: String, vararg parts: String): String? = views().read(area, *parts)

    fun writeViewValue(value: String?, area: String, vararg parts: String) {
        views().write(value, area, *parts)
    }

    fun views(): ViewPreferences = synchronized(lock) {
        val owner = email()
        ViewPreferences(prefs, if (owner.isBlank()) null else "view|v1|${baseUrl()}|$owner|")
    }

    class ViewPreferences internal constructor(private val prefs: SharedPreferences, private val prefix: String?) {
        fun read(area: String, vararg parts: String): String? =
            key(area, parts)?.let { prefs.getString(it, null) }

        fun write(value: String?, area: String, vararg parts: String) {
            val key = key(area, parts) ?: return
            prefs.edit().apply { if (value.isNullOrEmpty()) remove(key) else putString(key, value) }.apply()
        }

        private fun key(area: String, parts: Array<out String>): String? {
            val encoded = parts.joinToString("/") { java.net.URLEncoder.encode(it, "UTF-8") }
            return prefix?.let { "$it$area|$encoded" }
        }
    }

    fun token(): String? = synchronized(lock) { tokenLocked() }
    fun snapshot(): Snapshot = synchronized(lock) { Snapshot(baseUrl(), tokenLocked(), email()) }

    fun ifCurrent(expected: Snapshot, action: () -> Unit) = synchronized(lock) {
        if (expected == snapshot()) action()
    }

    private fun tokenLocked(): String? {
        val encoded = prefs.getString("token", null) ?: return null
        return try {
            val raw = Base64.decode(encoded, Base64.NO_WRAP)
            val iv = raw.copyOfRange(0, 12)
            val body = raw.copyOfRange(12, raw.size)
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, iv))
            String(cipher.doFinal(body), Charsets.UTF_8)
        } catch (_: Exception) {
            clear()
            null
        }
    }

    fun save(token: String, email: String) = synchronized(lock) {
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, key())
        val encrypted = cipher.iv + cipher.doFinal(token.toByteArray(Charsets.UTF_8))
        prefs.edit().putString("token", Base64.encodeToString(encrypted, Base64.NO_WRAP)).putString("email", email).apply()
    }

    fun clear() = synchronized(lock) { prefs.edit().remove("token").remove("email").apply() }

    /** Atomic compare-and-clear so late 401 from session A cannot erase B. */
    fun clearIfCurrent(token: String, baseUrl: String, onCleared: () -> Unit = {}): Boolean = synchronized(lock) {
        if (tokenLocked() == token && baseUrl() == baseUrl) {
            prefs.edit().remove("token").remove("email").apply()
            onCleared()
            true
        } else false
    }

    private fun key(): SecretKey {
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (ks.getEntry(alias, null) as? KeyStore.SecretKeyEntry)?.let { return it.secretKey }
        val generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        generator.init(
            KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build(),
        )
        return generator.generateKey()
    }

    companion object {
        private val lock = Any()
        const val DEFAULT_BASE = BuildConfig.DEFAULT_API_URL

        fun normalizeBaseUrl(value: String, allowHttp: Boolean = BuildConfig.DEBUG): String? {
            val url = value.trim().toHttpUrlOrNull() ?: return null
            if ((!url.isHttps && !allowHttp) || url.username.isNotEmpty() || url.password.isNotEmpty() ||
                url.query != null || url.fragment != null) return null
            return when (url.encodedPath.trimEnd('/')) {
                "" -> url.newBuilder().encodedPath("/api/v1").build().toString()
                "/api/v1" -> url.toString().trimEnd('/')
                else -> null
            }
        }
    }
}
