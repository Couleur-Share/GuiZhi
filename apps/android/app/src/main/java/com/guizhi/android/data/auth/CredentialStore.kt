package com.guizhi.android.data.auth

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import com.guizhi.core.model.ServerConnection
import dagger.hilt.android.qualifiers.ApplicationContext
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.withContext
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import java.nio.charset.StandardCharsets
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec
import javax.inject.Inject
import javax.inject.Singleton

private val Context.credentialDataStore: DataStore<Preferences> by preferencesDataStore(
    name = "guizhi_credentials",
)

/**
 * 归知 2.0 服务端凭据加密存储：
 * - 密钥由 AndroidKeyStore 托管（AES-256-GCM，不可导出）；
 * - 凭据 JSON 经随机 12 字节 IV + 128-bit 认证标签加密后落盘 DataStore；
 * - 明文 Bearer Token 绝不写入日志或普通偏好设置。
 */
@Singleton
class CredentialStore @Inject constructor(
    @ApplicationContext private val context: Context,
) {
    private val json = Json { ignoreUnknownKeys = true }

    val connectionFlow: Flow<ServerConnection?> = context.credentialDataStore.data.map { prefs ->
        val blob = prefs[ENCRYPTED_CONNECTION_KEY] ?: return@map null
        decryptConnection(blob)
    }

    suspend fun load(): ServerConnection? = withContext(Dispatchers.IO) {
        val blob = context.credentialDataStore.data.first()[ENCRYPTED_CONNECTION_KEY] ?: return@withContext null
        decryptConnection(blob)
    }

    suspend fun save(connection: ServerConnection) = withContext(Dispatchers.IO) {
        val plaintext = json.encodeToString(connection)
        val encrypted = encrypt(plaintext)
        context.credentialDataStore.edit { prefs ->
            prefs[ENCRYPTED_CONNECTION_KEY] = encrypted
        }
    }

    suspend fun clear() = withContext(Dispatchers.IO) {
        context.credentialDataStore.edit { prefs ->
            prefs.remove(ENCRYPTED_CONNECTION_KEY)
        }
    }

    private fun encrypt(plaintext: String): String {
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.ENCRYPT_MODE, getOrCreateSecretKey())
        val iv = cipher.iv
        val ciphertext = cipher.doFinal(plaintext.toByteArray(StandardCharsets.UTF_8))
        val packed = ByteArray(1 + iv.size + ciphertext.size)
        packed[0] = iv.size.toByte()
        System.arraycopy(iv, 0, packed, 1, iv.size)
        System.arraycopy(ciphertext, 0, packed, 1 + iv.size, ciphertext.size)
        return Base64.encodeToString(packed, Base64.NO_WRAP)
    }

    private fun decryptConnection(encoded: String): ServerConnection? = runCatching {
        val packed = Base64.decode(encoded, Base64.NO_WRAP)
        if (packed.size < 2) return@runCatching null
        val ivLen = packed[0].toInt() and 0xFF
        if (ivLen < 12 || packed.size <= 1 + ivLen) return@runCatching null
        val iv = packed.copyOfRange(1, 1 + ivLen)
        val ciphertext = packed.copyOfRange(1 + ivLen, packed.size)
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.DECRYPT_MODE, getOrCreateSecretKey(), GCMParameterSpec(GCM_TAG_BITS, iv))
        val raw = cipher.doFinal(ciphertext).toString(StandardCharsets.UTF_8)
        json.decodeFromString<ServerConnection>(raw)
    }.getOrNull()

    private fun getOrCreateSecretKey(): SecretKey {
        val ks = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
        (ks.getKey(KEY_ALIAS, null) as? SecretKey)?.let { return it }

        val generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, ANDROID_KEYSTORE)
        val spec = KeyGenParameterSpec.Builder(
            KEY_ALIAS,
            KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT,
        )
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setKeySize(256)
            .build()
        generator.init(spec)
        return generator.generateKey()
    }

    companion object {
        private const val ANDROID_KEYSTORE = "AndroidKeyStore"
        private const val KEY_ALIAS = "guizhi_server_credential_v1"
        private const val TRANSFORMATION = "AES/GCM/NoPadding"
        private const val GCM_TAG_BITS = 128
        private val ENCRYPTED_CONNECTION_KEY = stringPreferencesKey("encrypted_server_connection_v1")
    }
}
