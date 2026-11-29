package local.quietdesk.mobile.storage;

import android.content.Context;
import android.content.SharedPreferences;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import android.util.Base64;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;
import local.quietdesk.mobile.core.NativeBridge;

/**
 * Hardware-backed AndroidKeyStore AES-GCM 256-bit credential store for TLS-PSK pairing codes.
 * Never persists plaintext pairing keys on disk or includes them in error messages.
 */
public final class SecureCredentialStore {
    private static final String KEYSTORE_PROVIDER = "AndroidKeyStore";
    private static final String KEY_ALIAS = "quietdesk_pairing_aes_v1";
    private static final String PREFS_NAME = "quietdesk_encrypted_secrets";
    private static final int GCM_IV_BYTES = 12;
    private static final int GCM_TAG_BITS = 128;

    private final SharedPreferences prefs;

    public SecureCredentialStore(Context context) {
        this.prefs = context.getApplicationContext().getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE);
    }

    public void savePairingCode(String recordId, String rawCode) throws Exception {
        String normalized = NativeBridge.normalizePairingCode(rawCode == null ? "" : rawCode);
        if (normalized.isEmpty()) {
            throw new IllegalArgumentException("配对码应为完整的 64 位十六进制字符");
        }
        SecretKey key = getOrCreateSecretKey();
        Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
        cipher.init(Cipher.ENCRYPT_MODE, key);
        byte[] iv = cipher.getIV();
        if (iv == null || iv.length != GCM_IV_BYTES) {
            throw new IllegalStateException("系统安全存储初始化向量长度异常");
        }
        byte[] encrypted = cipher.doFinal(normalized.getBytes(StandardCharsets.UTF_8));
        byte[] combined = new byte[GCM_IV_BYTES + encrypted.length];
        System.arraycopy(iv, 0, combined, 0, GCM_IV_BYTES);
        System.arraycopy(encrypted, 0, combined, GCM_IV_BYTES, encrypted.length);

        String encoded = Base64.encodeToString(combined, Base64.NO_WRAP);
        prefs.edit().putString("code_" + recordId, encoded).apply();
    }

    public String loadPairingCode(String recordId) {
        String encoded = prefs.getString("code_" + recordId, null);
        if (encoded == null || encoded.isEmpty()) {
            return null;
        }
        try {
            byte[] combined = Base64.decode(encoded, Base64.NO_WRAP);
            if (combined.length <= GCM_IV_BYTES + 16) {
                return null;
            }
            byte[] iv = new byte[GCM_IV_BYTES];
            byte[] ciphertext = new byte[combined.length - GCM_IV_BYTES];
            System.arraycopy(combined, 0, iv, 0, GCM_IV_BYTES);
            System.arraycopy(combined, GCM_IV_BYTES, ciphertext, 0, ciphertext.length);

            SecretKey key = getOrCreateSecretKey();
            Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
            cipher.init(Cipher.DECRYPT_MODE, key, new GCMParameterSpec(GCM_TAG_BITS, iv));
            byte[] plain = cipher.doFinal(ciphertext);
            String candidate = new String(plain, StandardCharsets.UTF_8);
            String normalized = NativeBridge.normalizePairingCode(candidate);
            return normalized.isEmpty() ? null : normalized;
        } catch (Exception ignored) {
            return null;
        }
    }

    public void deletePairingCode(String recordId) {
        prefs.edit().remove("code_" + recordId).apply();
    }

    public void saveRelayAccessKey(String endpointKey, String rawHex) throws Exception {
        String normalized = NativeBridge.normalizePairingCode(rawHex == null ? "" : rawHex);
        if (normalized.isEmpty()) {
            throw new IllegalArgumentException("中继接入密钥必须为 64 位十六进制字符（256-bit）");
        }
        SecretKey key = getOrCreateSecretKey();
        Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
        cipher.init(Cipher.ENCRYPT_MODE, key);
        byte[] iv = cipher.getIV();
        if (iv == null || iv.length != GCM_IV_BYTES) {
            throw new IllegalStateException("系统安全存储初始化向量长度异常");
        }
        byte[] encrypted = cipher.doFinal(normalized.getBytes(StandardCharsets.UTF_8));
        byte[] combined = new byte[GCM_IV_BYTES + encrypted.length];
        System.arraycopy(iv, 0, combined, 0, GCM_IV_BYTES);
        System.arraycopy(encrypted, 0, combined, GCM_IV_BYTES, encrypted.length);

        String encoded = Base64.encodeToString(combined, Base64.NO_WRAP);
        prefs.edit().putString("relay_" + endpointKey, encoded).apply();
    }

    public String loadRelayAccessKey(String endpointKey) {
        String encoded = prefs.getString("relay_" + endpointKey, null);
        if (encoded == null || encoded.isEmpty()) {
            return null;
        }
        try {
            byte[] combined = Base64.decode(encoded, Base64.NO_WRAP);
            if (combined.length <= GCM_IV_BYTES + 16) {
                return null;
            }
            byte[] iv = new byte[GCM_IV_BYTES];
            byte[] ciphertext = new byte[combined.length - GCM_IV_BYTES];
            System.arraycopy(combined, 0, iv, 0, GCM_IV_BYTES);
            System.arraycopy(combined, GCM_IV_BYTES, ciphertext, 0, ciphertext.length);

            SecretKey key = getOrCreateSecretKey();
            Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
            cipher.init(Cipher.DECRYPT_MODE, key, new GCMParameterSpec(GCM_TAG_BITS, iv));
            byte[] plain = cipher.doFinal(ciphertext);
            String candidate = new String(plain, StandardCharsets.UTF_8);
            String normalized = NativeBridge.normalizePairingCode(candidate);
            return normalized.isEmpty() ? null : normalized;
        } catch (Exception ignored) {
            return null;
        }
    }

    public void deleteRelayAccessKey(String endpointKey) {
        prefs.edit().remove("relay_" + endpointKey).apply();
    }

    public void saveHostOwnerKeyBase64(String rawBase64) {
        if (rawBase64 == null || rawBase64.trim().isEmpty()) {
            return;
        }
        try {
            byte[] raw = Base64.decode(rawBase64.trim(), Base64.DEFAULT);
            if (raw.length != 32) {
                return;
            }
            SecretKey key = getOrCreateSecretKey();
            Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
            cipher.init(Cipher.ENCRYPT_MODE, key);
            byte[] iv = cipher.getIV();
            if (iv == null || iv.length != GCM_IV_BYTES) {
                return;
            }
            byte[] encrypted = cipher.doFinal(rawBase64.trim().getBytes(StandardCharsets.UTF_8));
            byte[] combined = new byte[GCM_IV_BYTES + encrypted.length];
            System.arraycopy(iv, 0, combined, 0, GCM_IV_BYTES);
            System.arraycopy(encrypted, 0, combined, GCM_IV_BYTES, encrypted.length);
            prefs.edit().putString("host_owner_key_v1", Base64.encodeToString(combined, Base64.NO_WRAP)).apply();
        } catch (Exception ignored) {
        }
    }

    public String loadHostOwnerKeyBase64() {
        String encoded = prefs.getString("host_owner_key_v1", null);
        if (encoded == null || encoded.isEmpty()) {
            return null;
        }
        try {
            byte[] combined = Base64.decode(encoded, Base64.NO_WRAP);
            if (combined.length <= GCM_IV_BYTES + 16) {
                return null;
            }
            byte[] iv = new byte[GCM_IV_BYTES];
            byte[] ciphertext = new byte[combined.length - GCM_IV_BYTES];
            System.arraycopy(combined, 0, iv, 0, GCM_IV_BYTES);
            System.arraycopy(combined, GCM_IV_BYTES, ciphertext, 0, ciphertext.length);

            SecretKey key = getOrCreateSecretKey();
            Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
            cipher.init(Cipher.DECRYPT_MODE, key, new GCMParameterSpec(GCM_TAG_BITS, iv));
            String candidate = new String(cipher.doFinal(ciphertext), StandardCharsets.UTF_8).trim();
            byte[] decoded = Base64.decode(candidate, Base64.DEFAULT);
            return decoded.length == 32 ? candidate : null;
        } catch (Exception ignored) {
            return null;
        }
    }

    private static synchronized SecretKey getOrCreateSecretKey() throws Exception {
        KeyStore ks = KeyStore.getInstance(KEYSTORE_PROVIDER);
        ks.load(null);
        KeyStore.Entry existing = ks.getEntry(KEY_ALIAS, null);
        if (existing instanceof KeyStore.SecretKeyEntry) {
            return ((KeyStore.SecretKeyEntry) existing).getSecretKey();
        }
        KeyGenerator generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, KEYSTORE_PROVIDER);
        KeyGenParameterSpec spec = new KeyGenParameterSpec.Builder(
                        KEY_ALIAS,
                        KeyProperties.PURPOSE_ENCRYPT | KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build();
        generator.init(spec);
        return generator.generateKey();
    }
}
