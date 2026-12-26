package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.content.SharedPreferences;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import android.util.Base64;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;

/** NUC settings with an Android Keystore protected bearer credential. */
public final class Settings {
    private static final String KEY_ALIAS = "network-mapper-nuc";
    private final SharedPreferences preferences;
    private final Context context;
    public Settings(Context context) {
        this.context = context.getApplicationContext();
        preferences = this.context.getSharedPreferences("settings", Context.MODE_PRIVATE);
    }
    public String baseUrl() { return preferences.getString("nuc_url", ""); }
    boolean applyToAllDuplicates() { return preferences.getBoolean("import_apply_to_all", false); }
    void saveApplyToAllDuplicates(boolean checked) {
        preferences.edit().putBoolean("import_apply_to_all", checked).apply();
    }
    public File mapFile() { return new File(context.getFilesDir(), "switzerland.map"); }
    public String themeMode() {
        String mode = preferences.getString("theme_mode", "system");
        return "light".equals(mode) || "dark".equals(mode) ? mode : "system";
    }
    public void saveThemeMode(String mode) {
        if (!"system".equals(mode) && !"light".equals(mode) && !"dark".equals(mode)) {
            throw new IllegalArgumentException("Thème inconnu");
        }
        preferences.edit().putString("theme_mode", mode).apply();
    }
    public long probeIntervalMs() { return intervals()[0]; }
    public long speedIntervalMs() { return intervals()[1]; }
    public long[] intervals() {
        java.util.Map<String, ?> values = preferences.getAll();
        return new long[]{storedInterval(values.get("probe_interval_ms"), 2000),
                storedInterval(values.get("speed_interval_ms"), 60000)};
    }
    private static long storedInterval(Object value, long fallback) {
        if (!(value instanceof Number)) return fallback;
        long interval = ((Number) value).longValue();
        return interval >= 1000 && interval <= Integer.MAX_VALUE ? interval : fallback;
    }
    public static void validateIntervals(long probeMs, long speedMs) {
        if (probeMs < 1000 || speedMs < 1000 || probeMs > Integer.MAX_VALUE || speedMs > Integer.MAX_VALUE) {
            throw new IllegalArgumentException("Les intervalles doivent être des secondes entières positives, jusqu’à 2 147 483 secondes.");
        }
    }
    public synchronized String token() {
        String encoded = preferences.getString("nuc_token", "");
        if (encoded.isEmpty()) return "";
        try {
            String[] parts = encoded.split(":", 2);
            Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
            cipher.init(Cipher.DECRYPT_MODE, key(), new GCMParameterSpec(128, Base64.decode(parts[0], Base64.NO_WRAP)));
            return new String(cipher.doFinal(Base64.decode(parts[1], Base64.NO_WRAP)), StandardCharsets.UTF_8);
        } catch (Exception error) {
            throw new IllegalStateException("Le jeton ne peut plus être déchiffré. Enregistre à nouveau les réglages NUC.", error);
        }
    }
    public synchronized void saveNuc(String baseUrl, String token) {
        long[] intervals = intervals();
        saveConfiguration(baseUrl, token, intervals[0], intervals[1]);
    }
    public synchronized void saveConfiguration(String baseUrl, String token, long probeMs, long speedMs) {
        validateIntervals(probeMs, speedMs);
        String address = baseUrl.trim().replaceAll("/+$", "");
        if (!address.isEmpty()) {
            okhttp3.HttpUrl parsed = okhttp3.HttpUrl.parse(address);
            if (parsed == null || !parsed.isHttps() || !parsed.username().isEmpty() || !parsed.password().isEmpty()
                    || parsed.query() != null || parsed.fragment() != null) {
                throw new IllegalArgumentException("Saisis une adresse HTTPS sans identifiants, paramètres ou fragment.");
            }
        }
        try {
            String encoded = "";
            if (!token.isEmpty()) {
                Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
                cipher.init(Cipher.ENCRYPT_MODE, key());
                encoded = Base64.encodeToString(cipher.getIV(), Base64.NO_WRAP) + ":"
                        + Base64.encodeToString(cipher.doFinal(token.getBytes(StandardCharsets.UTF_8)), Base64.NO_WRAP);
            }
            if (!preferences.edit().putString("nuc_url", address).putString("nuc_token", encoded)
                    .putLong("probe_interval_ms", probeMs).putLong("speed_interval_ms", speedMs).commit()) {
                throw new IllegalStateException("Impossible d’enregistrer les réglages.");
            }
        } catch (IllegalStateException error) { throw error; }
        catch (Exception error) { throw new IllegalStateException("Impossible de protéger le jeton.", error); }
    }
    private static synchronized SecretKey key() throws Exception {
        KeyStore keyStore = KeyStore.getInstance("AndroidKeyStore");
        keyStore.load(null);
        if (keyStore.containsAlias(KEY_ALIAS)) return (SecretKey) keyStore.getKey(KEY_ALIAS, null);
        KeyGenerator generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore");
        generator.init(new KeyGenParameterSpec.Builder(KEY_ALIAS, KeyProperties.PURPOSE_ENCRYPT | KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).build());
        return generator.generateKey();
    }
}
