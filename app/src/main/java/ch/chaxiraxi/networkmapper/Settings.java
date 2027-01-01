package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.content.SharedPreferences;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import android.util.Base64;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.util.Map;
import java.util.UUID;
import java.util.concurrent.TimeUnit;
import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;

/** NUC settings with an Android Keystore protected bearer credential. */
public final class Settings {
    private static final String KEY_ALIAS = "network-mapper-nuc";
    private static final Object CREDENTIAL_LOCK = new Object();
    private final SharedPreferences preferences;
    private final Context context;
    public Settings(Context context) {
        this.context = context.getApplicationContext();
        preferences = this.context.getSharedPreferences("settings", Context.MODE_PRIVATE);
    }
    public String baseUrl() { return preferences.getString("nuc_url", ""); }
    boolean legacyNuc() {
        synchronized (CREDENTIAL_LOCK) {
            return account() == null && preferences.contains("nuc_token") && !baseUrl().isEmpty();
        }
    }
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
    public String token() { return credentials().token; }
    private static String decrypt(String encoded) {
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
    public void saveNuc(String baseUrl, String token) {
        long[] intervals = intervals();
        saveConfiguration(baseUrl, token, intervals[0], intervals[1]);
    }
    public void saveConfiguration(String baseUrl, String token, long probeMs, long speedMs) {
        validateIntervals(probeMs, speedMs);
        String address = baseUrl.isBlank() ? "" : AccountApi.baseAddress(baseUrl);
        synchronized (CREDENTIAL_LOCK) {
            commit(credentialsEditor(address, token).remove("account_id").remove("account_username")
                    .remove("account_session").putLong("probe_interval_ms", probeMs).putLong("speed_interval_ms", speedMs));
        }
    }

    void saveIntervals(long probeMs, long speedMs) {
        validateIntervals(probeMs, speedMs);
        commit(preferences.edit().putLong("probe_interval_ms", probeMs).putLong("speed_interval_ms", speedMs));
    }

    static final class StationaryPolicy {
        static final long MAX_DELAY_MINUTES = TimeUnit.NANOSECONDS.toMinutes(Long.MAX_VALUE) / 2;
        final boolean reminder, autoStop, trim;
        final long firstMinutes, secondMinutes;

        StationaryPolicy(boolean reminder, boolean autoStop, boolean trim, long firstMinutes, long secondMinutes) {
            this.reminder = reminder;
            this.autoStop = autoStop;
            this.trim = trim;
            this.firstMinutes = firstMinutes;
            this.secondMinutes = secondMinutes;
        }

        static boolean validDelay(long minutes) { return minutes > 0 && minutes <= MAX_DELAY_MINUTES; }

        private static long storedDelay(Object value, long fallback) {
            if (value instanceof Number && validDelay(((Number) value).longValue())) return ((Number) value).longValue();
            return fallback;
        }
    }

    StationaryPolicy stationaryPolicy() {
        Map<String, ?> values = preferences.getAll();
        return new StationaryPolicy(Boolean.TRUE.equals(values.get("stationary_reminder")),
                Boolean.TRUE.equals(values.get("stationary_auto_stop")), Boolean.TRUE.equals(values.get("stationary_trim")),
                StationaryPolicy.storedDelay(values.get("stationary_first_minutes"), 15),
                StationaryPolicy.storedDelay(values.get("stationary_second_minutes"), 30));
    }

    void saveStationaryPolicy(StationaryPolicy policy) {
        if (!StationaryPolicy.validDelay(policy.firstMinutes) || !StationaryPolicy.validDelay(policy.secondMinutes)) {
            throw new IllegalArgumentException("Saisis deux délais en minutes entières positives.");
        }
        commit(preferences.edit().putBoolean("stationary_reminder", policy.reminder)
                .putBoolean("stationary_auto_stop", policy.autoStop).putBoolean("stationary_trim", policy.trim)
                .putLong("stationary_first_minutes", policy.firstMinutes).putLong("stationary_second_minutes", policy.secondMinutes));
    }

    AccountApi.Identity account() {
        Map<String, ?> snapshot = preferences.getAll();
        String id = (String) snapshot.get("account_id");
        return id == null ? null : new AccountApi.Identity(id, (String) snapshot.get("account_username"));
    }

    Credentials credentials() {
        synchronized (CREDENTIAL_LOCK) {
            return new Credentials(baseUrl(), decrypt(preferences.getString("nuc_token", "")), account(),
                    preferences.getBoolean("account_session", false));
        }
    }

    void saveAccount(String baseUrl, AccountApi.Login login, boolean sessionToken) {
        synchronized (CREDENTIAL_LOCK) {
            commit(credentialsEditor(baseUrl, login.token).putString("account_id", login.identity.id)
                    .putString("account_username", login.identity.username).putBoolean("account_session", sessionToken));
        }
    }

    void clearAccount() {
        synchronized (CREDENTIAL_LOCK) {
            SharedPreferences.Editor edit = preferences.edit().remove("nuc_token").remove("account_id")
                    .remove("account_username").remove("account_session");
            if (account() == null) edit.remove("nuc_url");
            commit(edit);
        }
    }

    String installationId() {
        synchronized (CREDENTIAL_LOCK) {
            String id = preferences.getString("installation_id", "");
            if (id.isEmpty()) {
                id = UUID.randomUUID().toString();
                commit(preferences.edit().putString("installation_id", id));
            }
            return id;
        }
    }

    private SharedPreferences.Editor credentialsEditor(String address, String token) {
        String encoded = "";
        try {
            if (!token.isEmpty()) {
                Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
                cipher.init(Cipher.ENCRYPT_MODE, key());
                encoded = Base64.encodeToString(cipher.getIV(), Base64.NO_WRAP) + ":"
                        + Base64.encodeToString(cipher.doFinal(token.getBytes(StandardCharsets.UTF_8)), Base64.NO_WRAP);
            }
        } catch (Exception error) { throw new IllegalStateException("Impossible de protéger le jeton.", error); }
        return preferences.edit().putString("nuc_url", address).putString("nuc_token", encoded);
    }

    private static void commit(SharedPreferences.Editor edit) {
        if (!edit.commit()) throw new IllegalStateException("Impossible d’enregistrer les réglages.");
    }

    static final class Credentials {
        final String baseUrl;
        final String token;
        final AccountApi.Identity account;
        final boolean sessionToken;

        Credentials(String baseUrl, String token, AccountApi.Identity account, boolean sessionToken) {
            this.baseUrl = baseUrl;
            this.token = token;
            this.account = account;
            this.sessionToken = sessionToken;
        }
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
