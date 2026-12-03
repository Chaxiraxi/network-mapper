package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.os.Handler;
import android.os.Looper;
import org.mapsforge.map.reader.MapFile;
import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.net.ProtocolException;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import okhttp3.Call;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.Response;

/** Application-scoped map transfer survives activity recreation and retains resumable bytes. */
final class MapTransfer {
    static final String SWISS_URL = "https://ftp-stud.hs-esslingen.de/pub/Mirrors/download.mapsforge.org/maps/v5/europe/switzerland.map";
    interface Listener { void changed(State state); }
    static final class State {
        final boolean busy;
        final long bytes;
        final long total;
        final String message;
        State(boolean busy, long bytes, long total, String message) {
            this.busy = busy; this.bytes = bytes; this.total = total; this.message = message;
        }
    }
    private static MapTransfer instance;
    static synchronized MapTransfer get(Context context) {
        if (instance == null) instance = new MapTransfer(context.getApplicationContext());
        return instance;
    }
    private final Context context;
    private final String downloadUrl;
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private final Handler main = new Handler(Looper.getMainLooper());
    private final OkHttpClient client;
    private final android.content.SharedPreferences resume;
    private volatile State state = new State(false, 0, -1, "");
    private volatile boolean cancelled;
    private volatile Call call;
    private volatile InputStream stream;
    private Listener listener;

    private MapTransfer(Context context) {
        this(context, SWISS_URL, new OkHttpClient.Builder().connectTimeout(15, java.util.concurrent.TimeUnit.SECONDS)
                .readTimeout(30, java.util.concurrent.TimeUnit.SECONDS).retryOnConnectionFailure(false).build());
    }
    MapTransfer(Context context, String downloadUrl, OkHttpClient client) {
        this.context = context;
        this.downloadUrl = downloadUrl;
        this.client = client;
        resume = context.getSharedPreferences("map-transfer", Context.MODE_PRIVATE);
    }
    State state() { return state; }
    boolean isBusy() { return state.busy; }
    synchronized void listen(Listener next) { listener = next; if (next != null) next.changed(state); }
    synchronized void detach(Listener prior) { if (listener == prior) listener = null; }
    private void publish(State next) {
        state = next;
        main.post(() -> { Listener current; synchronized (MapTransfer.this) { current = listener; } if (current != null) current.changed(state); });
    }
    synchronized boolean start(android.net.Uri source) {
        if (state.busy || RecordingService.isRunning()) return false;
        cancelled = false;
        publish(new State(true, 0, -1, source == null ? "Connexion au serveur de cartes…" : "Ouverture de la carte choisie…"));
        worker.execute(() -> transfer(source));
        return true;
    }
    void cancel() {
        cancelled = true;
        Call current = call;
        if (current != null) current.cancel();
        InputStream active = stream;
        if (active != null) { try { active.close(); } catch (Exception ignored) { } }
    }
    private void transfer(android.net.Uri source) {
        File stage = new File(context.getFilesDir(), source == null ? "switzerland.map.part" : "switzerland.import.part");
        Response response = null;
        long count = 0;
        long expected = -1;
        boolean validating = false;
        try {
            long offset = 0;
            if (source == null) {
                String validator = resume.getString("validator", "");
                if (resume.getString("url", "").equals(downloadUrl) && !validator.isEmpty() && stage.isFile()) offset = stage.length();
                Request.Builder request = new Request.Builder().url(downloadUrl).header("Accept-Encoding", "identity");
                if (offset > 0) request.header("Range", "bytes=" + offset + "-").header("If-Range", validator);
                android.net.Network network = ((android.net.ConnectivityManager) context.getSystemService(Context.CONNECTIVITY_SERVICE)).getActiveNetwork();
                if (network == null) throw new java.io.IOException("Active une connexion Internet pour télécharger la carte.");
                OkHttpClient transferClient = client.newBuilder().socketFactory(network.getSocketFactory()).dns(new CellularDns(network, 5000)).build();
                call = transferClient.newCall(request.build());
                response = call.execute();
                if (cancelled) throw new java.io.InterruptedIOException("Transfert suspendu");
                if (response.code() == 416 && offset > 0 && response.header("Content-Range", "").equals("bytes */" + offset)) {
                    validating = true;
                    install(stage);
                    resume.edit().clear().commit();
                    publish(new State(false, offset, offset, "Carte installée et disponible hors ligne."));
                    return;
                }
                if (!response.isSuccessful() || response.body() == null) throw new java.io.IOException("Le serveur de cartes répond HTTP " + response.code());
                String encoding = response.header("Content-Encoding", "identity");
                if (!encoding.equalsIgnoreCase("identity")) throw new ProtocolException("Le serveur a envoyé une carte compressée incompatible avec la reprise.");
                if (response.code() == 206) {
                    Matcher range = Pattern.compile("bytes (\\d+)-(\\d+)/(\\d+)").matcher(response.header("Content-Range", ""));
                    if (!range.matches() || Long.parseLong(range.group(1)) != offset) throw new ProtocolException("La position de reprise reçue est invalide.");
                    expected = Long.parseLong(range.group(3));
                    if (Long.parseLong(range.group(2)) + 1 != expected) throw new ProtocolException("Le serveur a fourni une plage de carte incomplète.");
                } else {
                    offset = 0;
                    expected = response.body().contentLength();
                }
                String nextValidator = response.header("ETag", "");
                if (nextValidator.startsWith("W/")) nextValidator = "";
                if (nextValidator.isEmpty()) nextValidator = response.header("Last-Modified", "");
                if (response.code() == 206 && !nextValidator.isEmpty() && !validator.equals(nextValidator)) throw new ProtocolException("La carte a changé pendant la reprise. Relance le téléchargement.");
                if (!resume.edit().putString("url", downloadUrl).putString("validator", nextValidator).commit()) throw new java.io.IOException("Impossible de conserver les informations de reprise.");
                stream = response.body().byteStream();
            } else {
                stream = context.getContentResolver().openInputStream(source);
                if (stream == null) throw new java.io.IOException("Impossible d’ouvrir le fichier choisi.");
            }
            count = offset;
            long lastPublish = android.os.SystemClock.elapsedRealtime();
            try (InputStream input = stream; FileOutputStream output = new FileOutputStream(stage, offset > 0)) {
                byte[] buffer = new byte[65536];
                int bytes;
                while ((bytes = input.read(buffer)) != -1) {
                    if (cancelled) throw new java.io.InterruptedIOException("Transfert suspendu");
                    output.write(buffer, 0, bytes);
                    count += bytes;
                    long now = android.os.SystemClock.elapsedRealtime();
                    if (now - lastPublish >= 250) {
                        publish(new State(true, count, expected, "Copie de la carte…"));
                        lastPublish = now;
                    }
                }
                output.getFD().sync();
            }
            if (cancelled) throw new java.io.InterruptedIOException("Transfert suspendu");
            if (expected >= 0 && count != expected) throw new java.io.IOException("La carte reçue est incomplète. Le transfert pourra être repris.");
            publish(new State(true, count, expected, "Vérification de la carte…"));
            validating = true;
            install(stage);
            if (source == null) resume.edit().clear().commit();
            publish(new State(false, count, expected, "Carte installée et disponible hors ligne."));
        } catch (Exception error) {
            String message = cancelled ? (source == null ? "Transfert suspendu. Tu peux le reprendre depuis les réglages."
                    : "Import interrompu. Sélectionne le fichier pour recommencer.") : "Transfert interrompu · " + error.getMessage();
            if (!cancelled && source == null && (validating || error instanceof ProtocolException || error instanceof IllegalArgumentException)) {
                resume.edit().clear().commit();
                try { Files.deleteIfExists(stage.toPath()); } catch (Exception ignored) { }
            }
            if (source != null) { try { Files.deleteIfExists(stage.toPath()); } catch (Exception ignored) { } }
            publish(new State(false, count, expected, message));
        } finally {
            if (response != null) response.close();
            call = null;
            stream = null;
        }
    }
    private void install(File stage) throws Exception {
        if (cancelled) throw new java.io.InterruptedIOException("Transfert suspendu");
        MapFile validation = new MapFile(stage);
        try {
            if (validation.getMapFileInfo().fileSize != stage.length()) throw new java.io.IOException("La taille de la carte ne correspond pas à son en-tête.");
        } finally { validation.close(); }
        Files.move(stage.toPath(), new ch.chaxiraxi.networkmapper.Settings(context).mapFile().toPath(),
                StandardCopyOption.ATOMIC_MOVE, StandardCopyOption.REPLACE_EXISTING);
    }
}
