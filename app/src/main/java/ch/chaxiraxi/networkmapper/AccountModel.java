package ch.chaxiraxi.networkmapper;

import android.app.Application;
import android.content.Context;
import android.content.SharedPreferences;

import androidx.lifecycle.MutableLiveData;

import java.io.IOException;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;

final class AccountModel {
    private static AccountModel instance;
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private final Application app;
    private final Settings settings;
    private final Store store;
    private final SharedPreferences receipts;
    private final AccountApi api = new AccountApi();
    private final TripSync sync;
    final MutableLiveData<State> state = new MutableLiveData<>();
    private volatile DeviceState deviceState;

    private AccountModel(Application app) {
        this.app = app;
        settings = new Settings(app);
        store = Store.get(app);
        receipts = app.getSharedPreferences("trip_upload_receipts", Context.MODE_PRIVATE);
        sync = new TripSync(app, store, settings, api);
    }

    static synchronized AccountModel get(Application app) {
        if (instance == null) instance = new AccountModel(app);
        return instance;
    }

    boolean busy() {
        State current = state.getValue();
        return current != null && current.busy;
    }

    boolean automatic() {
        AccountApi.Identity identity = settings.account();
        return identity != null && sync.automatic(identity, settings.baseUrl(), settings.installationId());
    }

    void setAutomatic(boolean enabled) {
        if (busy() || RecordingService.isRunning()) return;
        launch(null, "Enregistrement du réglage…", () -> {
            Settings.Credentials credentials = settings.credentials();
            String device = settings.installationId();
            if (enabled) {
                sync.enableAutomatic(credentials, device);
                SyncJob.configure(app, true);
            } else {
                sync.disableAutomatic(credentials, device);
                SyncJob.configure(app, false);
            }
            return enabled ? "Synchronisation automatique activée pour les nouveaux trajets." : "Synchronisation automatique désactivée.";
        });
    }

    void fullSync() {
        if (busy() || RecordingService.isRunning()) return;
        runSync(true, () -> false, ignored -> { });
    }

    boolean autoSync(BooleanSupplier stopped, Consumer<Boolean> finished) {
        if (busy() || RecordingService.isRunning()) return false;
        runSync(false, stopped, finished);
        return true;
    }

    private void runSync(boolean full, BooleanSupplier stopped, Consumer<Boolean> finished) {
        state.setValue(new State(null, true, "Préparation de la synchronisation…"));
        worker.execute(() -> {
            String message;
            boolean retry = false;
            try {
                Settings.Credentials credentials = settings.credentials();
                String device = settings.installationId();
                DeviceResolution resolved;
                if (credentials.account == null || !full && !sync.automatic(credentials.account, credentials.baseUrl, device)) {
                    message = "";
                } else if ((resolved = resolveDevice(credentials, false)).id == null) {
                    message = "Associe ce téléphone à un appareil du compte avant de synchroniser.";
                } else {
                    if (!RecordingService.isRunning()) store.recoverInterrupted();
                    TripSync.Report report = sync.run(credentials, device, resolved.id, full,
                            status -> state.postValue(new State(null, true, status)), stopped);
                    retry = report.failed > 0;
                    message = report.message();
                }
            } catch (AccountApi.Rejected error) {
                retry = error.status != 401 && error.status != 403;
                message = retry ? "Synchronisation interrompue (HTTP " + error.status + "). Réessaie."
                        : "Connexion expirée ou jeton refusé. Reconnecte-toi pour reprendre.";
            } catch (Exception error) {
                retry = true;
                message = "Synchronisation interrompue. Les opérations confirmées seront reprises sans doublon.";
            }
            String result = message;
            boolean reschedule = retry;
            new android.os.Handler(android.os.Looper.getMainLooper()).post(() -> {
                state.setValue(new State(null, false, result));
                finished.accept(reschedule);
            });
        });
    }

    void connect(String address, String username, String secret, boolean personalToken) {
        launch(null, "Connexion en cours…", () -> {
            String baseUrl = AccountApi.baseAddress(address);
            AccountApi.Login login = personalToken ? api.personalToken(baseUrl, secret) : api.login(baseUrl, username, secret);
            settings.saveAccount(baseUrl, login, !personalToken);
            deviceState = null;
            String message;
            try {
                DeviceResolution resolved = resolveDevice(settings.credentials(), true);
                message = resolved.id == null ? "Connexion réussie. Choisis comment rattacher cette installation."
                        : "Connexion réussie. Appareil reconnu.";
            } catch (Exception unavailable) {
                message = "Compte connecté. Impossible de vérifier l’appareil. Tu peux réessayer dans les réglages.";
            }
            SyncJob.configure(app, automatic(), false);
            return message;
        });
    }

    void disconnect() {
        launch(null, "Déconnexion en cours…", () -> {
            Settings.Credentials credentials = null;
            try {
                credentials = settings.credentials();
            } catch (IllegalStateException unreadable) {
                // Forget the local credential even when the Keystore can no longer decrypt it.
            }
            settings.clearAccount();
            deviceState = null;
            SyncJob.configure(app, false);
            if (credentials != null && credentials.sessionToken && !credentials.token.isEmpty()) {
                try {
                    api.logout(credentials);
                } catch (IOException unavailable) {
                    return "Déconnexion locale effectuée. La révocation de la session sur le serveur n’a pas été confirmée.";
                }
            }
            return "Déconnexion effectuée.";
        });
    }

    void upload(Store.Session selected) {
        if (!SessionArchiveWriter.isExportable(selected) || busy() || RecordingService.isRunning()) return;
        String receipt = receiptKey(selected.uuid);
        if (receipt == null) return;
        launch(receipt, "Envoi en cours…", () -> upload(selected, receipt));
    }

    String uploadStatus(String uuid) {
        String receipt = receiptKey(uuid);
        State current = state.getValue();
        if (receipt != null && current != null && receipt.equals(current.receipt)) return current.message;
        return receipt == null ? "" : receipts.getString(receipt, "");
    }

    private String upload(Store.Session selected, String receipt) throws Exception {
        Settings.Credentials credentials = settings.credentials();
        if (credentials.account == null || credentials.token.isEmpty()) throw new AccountApi.Rejected(401);
        if (resolveDevice(credentials, false).id == null) return "Associe ce téléphone à un appareil du compte avant d’envoyer un trajet.";
        TripSync.Report report = sync.uploadOne(credentials, settings.installationId(), selected);
        String message = report.replaced > 0
                ? "Divergence signalée. La version serveur a été restaurée."
                : report.alreadyDeleted > 0 || report.prevented > 0
                ? "Ce trajet a été supprimé sur le serveur. Aucun nouvel envoi."
                : report.otherDevice > 0 ? "Ce trajet est déjà rattaché à un autre appareil de ce compte."
                : "Trajet disponible dans ton espace Web privé.";
        receipts.edit().putString(receipt, message).apply();
        return message;
    }

    private String receiptKey(String uuid) {
        AccountApi.Identity account = settings.account();
        return account == null ? null : settings.baseUrl() + "|" + account.id + "|" + uuid;
    }

    DeviceResolution device() {
        DeviceState current = deviceState;
        AccountApi.Identity identity = settings.account();
        return current != null && identity != null && current.account.equals(identity.id)
                && current.server.equals(settings.baseUrl()) ? current.resolution : null;
    }

    void refreshDevice() {
        if (settings.account() == null) return;
        launch(null, "Vérification de l’appareil…", () -> resolveDevice(settings.credentials(), true).id == null
                ? "Choisis comment rattacher cette installation." : "Appareil reconnu.");
    }

    void linkDevice(String chosen) {
        DeviceResolution expected = device();
        if (expected == null || expected.id != null || (chosen != null && expected.find(chosen) == null)) return;
        launch(null, "Rattachement de l’appareil…", () -> {
            Settings.Credentials credentials = settings.credentials();
            DeviceResolution linked = api.linkDevice(credentials, settings.installationId(), chosen, DeviceProfile.read(app));
            rememberDevice(credentials, linked);
            return "Appareil rattaché. Aucun envoi de trajet n’a été lancé.";
        });
    }

    private DeviceResolution resolveDevice(Settings.Credentials credentials, boolean updateProfile) throws Exception {
        String installation = settings.installationId();
        DeviceResolution resolved = api.resolveDevice(credentials, installation);
        rememberDevice(credentials, resolved);
        if (updateProfile && resolved.id != null) {
            resolved = api.linkDevice(credentials, installation, resolved.id, DeviceProfile.read(app));
            rememberDevice(credentials, resolved);
        }
        return resolved;
    }

    private void rememberDevice(Settings.Credentials credentials, DeviceResolution resolved) {
        deviceState = new DeviceState(credentials.account.id, credentials.baseUrl, resolved);
    }

    private static final class DeviceState {
        final String account, server;
        final DeviceResolution resolution;

        DeviceState(String account, String server, DeviceResolution resolution) {
            this.account = account;
            this.server = server;
            this.resolution = resolution;
        }
    }

    private void launch(String receipt, String pendingMessage, Operation operation) {
        if (busy()) return;
        state.setValue(new State(receipt, true, pendingMessage));
        worker.execute(() -> {
            String message;
            try {
                message = operation.run();
            } catch (AccountApi.Rejected error) {
                switch (error.status) {
                    case 401: message = receipt == null ? "Identifiant, mot de passe ou jeton refusé."
                            : "Connexion expirée ou jeton refusé. Reconnecte-toi dans les réglages, puis relance l’envoi."; break;
                    case 403: message = "Le serveur refuse l’accès à ce service."; break;
                    case 413: message = "L’archive dépasse la taille acceptée par le serveur."; break;
                    case 400:
                    case 422: message = receipt == null ? "Le serveur refuse les données de connexion."
                            : "Le serveur refuse le format ou le contenu de ce trajet."; break;
                    case 429: message = "Trop de demandes. Réessaie plus tard."; break;
                    default: message = "Le serveur a répondu HTTP " + error.status + ". Réessaie."; break;
                }
            } catch (AccountApi.BadReply | IllegalArgumentException error) {
                message = error.getMessage();
            } catch (IOException error) {
                message = receipt == null ? "Impossible de joindre le serveur. Vérifie le réseau et l’adresse HTTPS."
                        : "Envoi non confirmé. Vérifie le réseau et relance l’envoi du même trajet.";
            } catch (Exception error) {
                message = receipt == null ? "Impossible de terminer l’opération de compte."
                        : "Impossible de préparer ou de confirmer l’envoi.";
            }
            state.postValue(new State(receipt, false, message));
        });
    }

    private interface Operation {
        String run() throws Exception;
    }

    static final class State {
        final String receipt;
        final boolean busy;
        final String message;

        State(String receipt, boolean busy, String message) {
            this.receipt = receipt;
            this.busy = busy;
            this.message = message;
        }
    }
}
