package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.net.Network;
import android.os.SystemClock;
import android.util.Log;

import androidx.annotation.NonNull;
import androidx.annotation.Nullable;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.io.InterruptedIOException;
import java.net.InetAddress;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Objects;
import java.util.Random;
import java.util.UUID;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.RejectedExecutionException;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicLong;

import okhttp3.Call;
import okhttp3.EventListener;
import okhttp3.HttpUrl;
import okhttp3.MediaType;
import okhttp3.OkHttpClient;
import okhttp3.Protocol;
import okhttp3.Request;
import okhttp3.RequestBody;
import okhttp3.Response;
import okhttp3.ResponseBody;
import okio.BufferedSink;

/** Measures only the explicitly supplied cellular Network, including DNS resolution. */
public final class NetworkMeasurementEngine implements AutoCloseable {
    private static final String TAG = "NetworkMeasurement";
    private static final long PROBE_DEADLINE_MS = 3000;
    private static final long WARMUP_NS = TimeUnit.SECONDS.toNanos(2);
    private static final long TRANSFER_NS = TimeUnit.SECONDS.toNanos(10);
    private static final int STREAM_COUNT = 4;
    private final Store store;
    private final long sessionId;
    private final String nucBaseUrl;
    private final String nucToken;
    private final String configurationError;
    private final long probeIntervalMs;
    private final long speedIntervalMs;
    private final ScheduledExecutorService clock = Executors.newSingleThreadScheduledExecutor();
    private final ExecutorService roundWorker = Executors.newSingleThreadExecutor();
    private final ExecutorService probeWorkers = Executors.newFixedThreadPool(3);
    private final ExecutorService speedWorker = Executors.newSingleThreadExecutor();
    private final ExecutorService streamWorkers = Executors.newFixedThreadPool(STREAM_COUNT);
    private final AtomicBoolean roundBusy = new AtomicBoolean();
    private final AtomicBoolean speedBusy = new AtomicBoolean();
    private final AtomicBoolean closed = new AtomicBoolean();
    private final AtomicLong generation = new AtomicLong();
    private final ConnectivityClassifier classifier = new ConnectivityClassifier();
    private final List<OkHttpClient> clients = Collections.synchronizedList(new ArrayList<>());
    private final AtomicBoolean[] probeBusy = {
            new AtomicBoolean(), new AtomicBoolean(), new AtomicBoolean()};
    private volatile Network network;
    private volatile JSONObject context = new JSONObject();
    private volatile String phase = "idle";
    private volatile String nucState = "not_configured";
    private volatile String cancellationReason = "network_changed";
    private long lastProbeTick = -1;
    private long lastSpeedTick = -1;
    private long outageStart = -1;
    private long lastObservation;
    private volatile OkHttpClient probeClient;
    private final ThroughputLocalization.History recentPositions = new ThroughputLocalization.History();

    void addPosition(long measuredElapsedNs, double latitude, double longitude, double accuracyMeters) {
        recentPositions.add(new ThroughputLocalization.Fix(measuredElapsedNs, latitude, longitude, accuracyMeters),
                SystemClock.elapsedRealtimeNanos());
    }

    NetworkMeasurementEngine(Context applicationContext, Store store, long sessionId, JSONObject profile) {
        this.store = store;
        this.sessionId = sessionId;
        Settings settings = new Settings(applicationContext);
        String address = "";
        String credential = "";
        String error = "";
        try {
            Settings.Credentials credentials = settings.credentials();
            credential = credentials.token;
            // Preserve the old NUC configuration while requiring a credential after account logout.
            if (!credential.isEmpty() || credentials.account == null && settings.legacyNuc()) {
                address = credentials.baseUrl;
            }
        }
        catch (IllegalStateException invalidCredential) {
            address = "";
            error = invalidCredential.getMessage();
        }
        nucBaseUrl = address;
        nucToken = credential;
        configurationError = error;
        probeIntervalMs = profile.optLong("probeMs", settings.probeIntervalMs());
        speedIntervalMs = profile.optLong("speedMs", settings.speedIntervalMs());
        if (probeIntervalMs <= 0 || speedIntervalMs <= 0) {
            throw new IllegalArgumentException("Les intervalles de mesure doivent être positifs.");
        }
        long startMs = SystemClock.elapsedRealtime();
        scheduleTick(this::probeTick, startMs, probeIntervalMs);
        scheduleTick(this::speedTick, startMs + speedIntervalMs, speedIntervalMs);
    }

    private void scheduleTick(Runnable tick, long deadlineMs, long intervalMs) {
        if (closed.get()) return;
        long delayMs = Math.max(0, deadlineMs - SystemClock.elapsedRealtime());
        clock.schedule(() -> {
            if (closed.get()) return;
            try {
                tick.run();
                long nextMs = nextDeadlineMs(deadlineMs, SystemClock.elapsedRealtime(), intervalMs);
                scheduleTick(tick, nextMs, intervalMs);
            } catch (RejectedExecutionException rejected) {
                // Closing the session can shut down the scheduler or a measurement worker.
                if (!closed.get()) throw rejected;
            }
        }, delayMs, TimeUnit.MILLISECONDS);
    }

    static long nextDeadlineMs(long deadlineMs, long nowMs, long intervalMs) {
        // Keep the original cadence and skip any deadlines reached while the task was delayed.
        long elapsedMs = Math.max(0, nowMs - deadlineMs);
        return deadlineMs + (elapsedMs / intervalMs + 1) * intervalMs;
    }

    public String getConnectivityState() { return classifier.state(); }

    public synchronized void setNetwork(Network selectedNetwork, JSONObject selectedContext) {
        setContext(selectedContext);
        setNetwork(selectedNetwork);
    }

    public synchronized void setNetwork(Network selectedNetwork) {
        if (closed.get() || Objects.equals(network, selectedNetwork)) {
            return;
        }
        network = selectedNetwork;
        invalidateContext("network_changed");
        if (selectedNetwork == null) {
            String previous = classifier.state();
            classifier.unavailable();
            emitConnectivity(previous, SystemClock.elapsedRealtime());
        } else {
            classifier.gap();
        }
    }

    public synchronized void setContext(JSONObject nextContext) {
        JSONObject previous = context;
        JSONObject copy = copy(nextContext);
        boolean operatorChanged = previous.has("operator") && copy.has("operator")
                && !previous.optString("operator").equals(copy.optString("operator"));
        boolean simChanged = previous.has("subscriptionId") && copy.has("subscriptionId")
                && previous.optInt("subscriptionId") != copy.optInt("subscriptionId");
        context = copy;
        if (operatorChanged || simChanged) invalidateContext(simChanged ? "subscription_changed" : "operator_changed");
    }

    public synchronized void invalidateContext(String reason) {
        cancellationReason = reason;
        generation.incrementAndGet();
        synchronized (clients) {
            for (OkHttpClient client : clients) {
                client.dispatcher().cancelAll();
                client.connectionPool().evictAll();
            }
            clients.clear();
        }
        probeClient = null;
        if (network != null && !closed.get()) probeClient = createClient(network, false);
        String previous = classifier.state();
        classifier.gap();
        emitConnectivity(previous, SystemClock.elapsedRealtime());
    }

    private OkHttpClient createClient(Network selectedNetwork, boolean throughput) {
        OkHttpClient.Builder builder = new OkHttpClient.Builder()
                .socketFactory(selectedNetwork.getSocketFactory())
                .dns(new CellularDns(selectedNetwork, throughput ? 5000 : 2500))
                .retryOnConnectionFailure(false)
                .followRedirects(false).followSslRedirects(false)
                .cache(null)
                .connectTimeout(throughput ? 5 : 3, TimeUnit.SECONDS)
                .readTimeout(throughput ? 5 : 3, TimeUnit.SECONDS)
                .writeTimeout(throughput ? 5 : 3, TimeUnit.SECONDS)
                .callTimeout(throughput ? 20 : 3, TimeUnit.SECONDS);
        if (throughput) {
            builder.protocols(Collections.singletonList(Protocol.HTTP_1_1));
            builder.connectionPool(new okhttp3.ConnectionPool(0, 1, TimeUnit.SECONDS));
        }
        OkHttpClient client = builder.build();
        clients.add(client);
        return client;
    }

    private void probeTick() {
        if (closed.get()) return;
        long now = SystemClock.elapsedRealtime();
        if (lastProbeTick >= 0 && now - lastProbeTick < Math.max(1, probeIntervalMs - 500)) return;
        if (lastProbeTick >= 0 && now - lastProbeTick > Math.max(5000, probeIntervalMs * 2 + 1000)) {
            store.addRecordingEvent(sessionId, "measurement_gap", json("fromElapsedMs", lastProbeTick,
                    "toElapsedMs", now, "kind", "probes"));
            String previous = classifier.state();
            classifier.gap();
            emitConnectivity(previous, now);
        }
        lastProbeTick = now;
        if (!roundBusy.compareAndSet(false, true)) {
            store.addRecordingEvent(sessionId, "probe_round_skipped", json("reason", "previous_round_running", "probeIntervalMs", probeIntervalMs));
            return;
        }
        roundWorker.execute(() -> {
            try { probeRound(); }
            catch (Exception error) {
                if (!closed.get() && !Thread.currentThread().isInterrupted()) {
                    store.addRecordingEvent(sessionId, "measurement_error", json("operation", "probe_round", "error", error.toString()));
                }
            } finally { roundBusy.set(false); }
        });
    }

    private void probeRound() throws Exception {
        Snapshot snapshot = snapshot();
        Network selectedNetwork = snapshot.network;
        OkHttpClient selectedClient = snapshot.client;
        if (selectedNetwork == null || selectedClient == null) {
            String previous = classifier.state();
            classifier.unavailable();
            emitConnectivity(previous, SystemClock.elapsedRealtime());
            return;
        }
        long selectedGeneration = snapshot.generation;
        JSONObject selectedContext = snapshot.context;
        String selectedPhase = phase;
        long started = SystemClock.elapsedRealtime();
        List<ProbeTarget> targets = new ArrayList<>();
        targets.add(new ProbeTarget("google", "https://www.google.com/generate_204", 204, "", false));
        targets.add(new ProbeTarget("mozilla", "https://detectportal.firefox.com/success.txt", 200, "success", false));
        String baseUrl = nucBaseUrl;
        if (!baseUrl.isEmpty()) {
            try {
                targets.add(new ProbeTarget("nuc", endpoint(baseUrl, "v1/ping").toString(), 204, "", true));
            } catch (IllegalArgumentException error) {
                setNucState("configuration_error", error.getMessage());
            }
        } else if (configurationError.isEmpty()) setNucState("not_configured", "Configurer l’adresse HTTPS du NUC");
        else setNucState("configuration_error", configurationError);
        List<Future<JSONObject>> requests = new ArrayList<>();
        for (int index = 0; index < targets.size(); index++) {
            ProbeTarget target = targets.get(index);
            AtomicBoolean busy = probeBusy[index];
            if (!busy.compareAndSet(false, true)) {
                requests.add(null);
                store.addRecordingEvent(sessionId, "probe_skipped", json("target", target.name, "reason", "previous_request_pending"));
                continue;
            }
            requests.add(probeWorkers.submit(() -> {
                try {
                    JSONObject result = executeProbe(selectedClient, target, selectedNetwork.getNetworkHandle(),
                            selectedContext, selectedPhase, target.nuc ? nucToken : "");
                    put(result, "phaseAtEnd", phase);
                    put(result, "underLoad", !selectedPhase.equals("idle") || !phase.equals("idle"));
                    return result;
                }
                finally { busy.set(false); }
            }));
        }
        boolean transportResponse = false;
        boolean allExpected = true;
        boolean endpointProblem = selectedContext.optBoolean("networkBlocked");
        boolean completeRound = true;
        for (int index = 0; index < requests.size(); index++) {
            Future<JSONObject> future = requests.get(index);
            if (future == null) { completeRound = false; allExpected = false; continue; }
            JSONObject result;
            try {
                long remaining = Math.max(1, started + PROBE_DEADLINE_MS + 200 - SystemClock.elapsedRealtime());
                result = future.get(remaining, TimeUnit.MILLISECONDS);
            } catch (TimeoutException timeout) {
                future.cancel(true);
                result = json("target", targets.get(index).name, "url", targets.get(index).url,
                        "success", false, "transportOk", false, "error", "deadline_exceeded",
                        "attemptStartElapsedMs", started, "attemptEndElapsedMs", SystemClock.elapsedRealtime(),
                        "durationMs", SystemClock.elapsedRealtime() - started, "networkHandle", selectedNetwork.getNetworkHandle(),
                        "phase", selectedPhase, "underLoad", !selectedPhase.equals("idle"), "context", selectedContext);
            }
            boolean obsolete = selectedGeneration != generation.get();
            put(result, "cancelled", obsolete);
            store.addRecordingEvent(sessionId, "probe", result,
                    result.optLong("attemptEndElapsedNanos", SystemClock.elapsedRealtimeNanos()));
            if (obsolete) { completeRound = false; continue; }
            transportResponse |= result.optBoolean("transportOk");
            allExpected &= result.optBoolean("success");
            endpointProblem |= result.optBoolean("endpointProblem");
            if (targets.get(index).nuc) updateNucFromProbe(result);
        }
        if (selectedGeneration != generation.get() || closed.get()) return;
        String previous = classifier.state();
        if (completeRound) {
            classifier.observe(transportResponse, allExpected, endpointProblem, started, SystemClock.elapsedRealtime());
        } else if (transportResponse || endpointProblem) {
            classifier.observe(transportResponse, false, endpointProblem, started, SystemClock.elapsedRealtime());
        } else classifier.gap();
        emitConnectivity(previous, SystemClock.elapsedRealtime());
    }

    static JSONObject executeProbe(OkHttpClient client, ProbeTarget target, long networkHandle,
            JSONObject selectedContext, String selectedPhase, String token) {
        long started = SystemClock.elapsedRealtime();
        Timing timing = new Timing();
        JSONObject result = json("target", target.name, "url", target.url,
                "networkHandle", networkHandle, "attemptStartElapsedMs", started,
                "phase", selectedPhase, "underLoad", !selectedPhase.equals("idle"),
                "context", selectedContext, "success", false, "transportOk", false);
        Request.Builder request = request(target.url);
        if (target.nuc && !token.isEmpty()) request.header("Authorization", "Bearer " + token);
        try (Response response = client.newBuilder().eventListener(timing).build().newCall(request.build()).execute()) {
            put(result, "transportOk", true);
            put(result, "status", response.code());
            String body = "";
            if (target.status == 200 && response.body() != null) {
                body = readLimited(response.body(), 128).trim();
            }
            boolean expected = response.code() == target.status && (target.body.isEmpty() || target.body.equals(body));
            put(result, "success", expected);
            put(result, "expected", expected);
            if (!expected) put(result, "error", "unexpected_response");
        } catch (Exception error) {
            put(result, "error", error.getClass().getSimpleName() + ": " + error.getMessage());
            put(result, "endpointProblem", isCertificateError(error));
        }
        long endedNanos = SystemClock.elapsedRealtimeNanos();
        long ended = TimeUnit.NANOSECONDS.toMillis(endedNanos);
        put(result, "attemptEndElapsedMs", ended);
        put(result, "attemptEndElapsedNanos", endedNanos);
        put(result, "durationMs", ended - started);
        timing.write(result);
        return result;
    }

    private synchronized void emitConnectivity(String previous, long observedAt) {
        String state = classifier.state();
        JSONObject event = json("state", state, "previousState", previous,
                "probeIntervalMs", probeIntervalMs, "speedIntervalMs", speedIntervalMs,
                "validForMs", Math.max(5000, probeIntervalMs * 2 + 1000),
                "firstFailureElapsedMs", classifier.firstFailure(), "lastSuccessElapsedMs", classifier.lastSuccess(),
                "observationElapsedMs", observedAt, "context", copy(context));
        if (state.equals("outage") && outageStart < 0) {
            outageStart = classifier.firstFailure();
            put(event, "outageStartElapsedMs", outageStart);
        }
        if (!state.equals("outage") && outageStart >= 0) {
            put(event, "outageStartElapsedMs", outageStart);
            put(event, "outageEndElapsedMs", state.equals("unknown") ? lastObservation : observedAt);
            put(event, "endReason", state.equals("unknown") ? "measurement_gap" : "state_changed");
            outageStart = -1;
        }
        lastObservation = observedAt;
        store.addRecordingEvent(sessionId, "connectivity", event);
    }

    private void updateNucFromProbe(JSONObject probe) {
        int status = probe.optInt("status", 0);
        if (probe.optBoolean("success")) setNucState("reachable", "Le NUC répond");
        else if (status == 401 || status == 403) setNucState("authentication_error", "Jeton refusé");
        else if (status == 429 || status == 503) setNucState("temporarily_unavailable", "Réponse HTTP " + status);
        else if (probe.optBoolean("endpointProblem")) setNucState("tls_error", probe.optString("error"));
        else setNucState("unreachable", probe.optString("error"));
    }

    private void setNucState(String state, String detail) {
        if (!nucState.equals(state)) {
            nucState = state;
            store.addRecordingEvent(sessionId, "nuc_state", json("state", state, "detail", detail));
        }
    }

    private void speedTick() {
        if (closed.get()) return;
        long now = SystemClock.elapsedRealtime();
        if (lastSpeedTick >= 0 && now - lastSpeedTick < Math.max(1, speedIntervalMs - 500)) return;
        if (lastSpeedTick >= 0 && now - lastSpeedTick > speedIntervalMs + 5000) {
            store.addRecordingEvent(sessionId, "speed_skipped", json("reason", "scheduler_gap", "fromElapsedMs", lastSpeedTick, "toElapsedMs", now));
        }
        lastSpeedTick = now;
        if (!speedBusy.compareAndSet(false, true)) {
            store.addRecordingEvent(sessionId, "speed_skipped", json("reason", "previous_test_running"));
            return;
        }
        speedWorker.execute(() -> {
            try { speedCycle(); }
            catch (Exception error) {
                if (!closed.get() && !Thread.currentThread().isInterrupted()) {
                    store.addRecordingEvent(sessionId, "speed_skipped", json("reason", "test_error", "error", error.toString()));
                }
            } finally { phase = "idle"; speedBusy.set(false); }
        });
    }

    private void speedCycle() throws Exception {
        Snapshot snapshot = snapshot();
        Network selectedNetwork = snapshot.network;
        String baseUrl = nucBaseUrl;
        if (selectedNetwork == null || baseUrl.isEmpty()) {
            store.addRecordingEvent(sessionId, "speed_skipped", json("reason", selectedNetwork == null ? "no_cellular" : "nuc_not_configured"));
            return;
        }
        long selectedGeneration = snapshot.generation;
        OkHttpClient capabilityClient = createClient(selectedNetwork, false);
        try {
            Request.Builder request = request(endpoint(baseUrl, "v1/capabilities").toString());
            authorize(request);
            try (Response response = capabilityClient.newCall(request.build()).execute()) {
                if (!response.isSuccessful()) {
                    String state = response.code() == 401 || response.code() == 403 ? "authentication_error" : "temporarily_unavailable";
                    setNucState(state, "Capacités HTTP " + response.code());
                    store.addRecordingEvent(sessionId, "speed_skipped", json("reason", state, "status", response.code()));
                    return;
                }
                if (response.body() == null) throw new IOException("Corps capabilities absent");
                String body = readLimited(response.body(), 65536);
                JSONObject capabilities = new JSONObject(body);
                if (capabilities.optInt("apiVersion") != 1 || capabilities.optInt("maxParallelStreams") < STREAM_COUNT
                        || capabilities.optInt("maxDurationMs") < 10000 || !capabilities.optBoolean("streamingUpload")) {
                    setNucState("incompatible", "Le profil exige API v1, quatre flux, dix secondes et un upload progressif");
                    store.addRecordingEvent(sessionId, "speed_skipped", json("reason", "incompatible_capabilities", "capabilities", capabilities));
                    return;
                }
                setNucState("ready", capabilities.optString("serverId"));
                String testId = UUID.randomUUID().toString();
                checkContext(selectedGeneration);
                runPhase(selectedNetwork, selectedGeneration, baseUrl, testId, "download", capabilities, snapshot.context);
                if (selectedGeneration == generation.get() && !closed.get()) {
                    runPhase(selectedNetwork, selectedGeneration, baseUrl, testId, "upload", capabilities, snapshot.context);
                }
            }
        } catch (Exception error) {
            setNucState(error instanceof javax.net.ssl.SSLException ? "tls_error" : "unreachable", error.toString());
            store.addRecordingEvent(sessionId, "speed_skipped", json("reason", "capabilities_failed", "error", error.toString()));
        } finally { removeClient(capabilityClient); }
    }

    private void runPhase(Network selectedNetwork, long selectedGeneration, String baseUrl,
            String testId, String direction, JSONObject capabilities, JSONObject selectedContext) throws Exception {
        phase = direction;
        long started = SystemClock.elapsedRealtime();
        store.addRecordingEvent(sessionId, "speed_phase", json("testId", testId, "direction", direction,
                "state", "started", "startElapsedMs", started, "context", selectedContext));
        List<Future<JSONObject>> flows = new ArrayList<>();
        for (int index = 0; index < STREAM_COUNT; index++) {
            int streamId = index;
            flows.add(streamWorkers.submit(() -> transfer(selectedNetwork, selectedGeneration,
                    baseUrl, testId, streamId, direction)));
        }
        JSONArray results = new JSONArray();
        long bytes = 0;
        long measuredBytes = 0;
        double speed = 0;
        double averageSpeed = 0;
        boolean complete = true;
        String reason = "";
        for (int streamId = 0; streamId < flows.size(); streamId++) {
            Future<JSONObject> flow = flows.get(streamId);
            JSONObject result;
            try {
                long remaining = Math.max(1, started + 21000 - SystemClock.elapsedRealtime());
                result = flow.get(remaining, TimeUnit.MILLISECONDS);
            } catch (Exception error) {
                flow.cancel(true);
                result = json("streamId", streamId, "direction", direction, "complete", false, "reason", "flow_deadline", "error", error.toString());
            }
            results.put(result);
            bytes += result.optLong("bytes");
            measuredBytes += result.optLong("measuredBytes");
            speed += result.optDouble("mbps", 0);
            averageSpeed += result.optDouble("averageMbps", 0);
            if (!result.optBoolean("complete")) {
                complete = false;
                reason = result.optString("reason", "partial_flow");
            }
        }
        if (selectedGeneration != generation.get()) { complete = false; reason = cancellationReason; }
        if (closed.get()) { complete = false; reason = "session_stopped"; }
        JSONArray localized = complete ? ThroughputLocalization.localize(direction, results, recentPositions.snapshot()) : new JSONArray();
        if (selectedGeneration != generation.get() || closed.get()) {
            complete = false;
            reason = closed.get() ? "session_stopped" : cancellationReason;
            localized = new JSONArray();
        }
        store.addRecordingEvent(sessionId, "throughput", json("testId", testId, "direction", direction,
                "complete", complete, "reason", reason, "mbps", speed, "averageMbps", averageSpeed,
                "bytes", bytes, "measuredBytes", measuredBytes, "flows", results, "localizedWindows", localized,
                "startElapsedMs", started, "endElapsedMs", SystemClock.elapsedRealtime(),
                "durationMs", SystemClock.elapsedRealtime() - started, "context", selectedContext,
                "capabilities", capabilities, "parallelStreams", STREAM_COUNT, "warmupMs", 2000, "targetDurationMs", 10000));
        phase = "idle";
        store.addRecordingEvent(sessionId, "speed_phase", json("testId", testId, "direction", direction,
                "state", "finished", "endElapsedMs", SystemClock.elapsedRealtime()));
    }

    private JSONObject transfer(Network selectedNetwork, long selectedGeneration, String baseUrl,
            String testId, int streamId, String direction) {
        if (closed.get() || selectedGeneration != generation.get()) {
            return json("streamId", streamId, "complete", false, "reason", cancellationReason);
        }
        OkHttpClient client = createClient(selectedNetwork, true);
        TransferCounter counter = new TransferCounter(testId, direction, streamId);
        JSONObject result = json("streamId", streamId, "complete", false, "direction", direction);
        boolean upload = direction.equals("upload");
        Request request = transferRequest(baseUrl, nucToken, testId, streamId,
                upload ? new UploadBody(counter, selectedGeneration) : null);
        long callStarted = SystemClock.elapsedRealtime();
        try { checkContext(selectedGeneration); }
        catch (InterruptedIOException cancelled) {
            removeClient(client);
            return json("streamId", streamId, "complete", false, "reason", cancellationReason);
        }
        try (Response response = client.newCall(request).execute()) {
            if (response.code() != 200) throw new IOException("HTTP " + response.code());
            if (response.body() == null) throw new IOException("Corps de réponse absent");
            if (upload) {
                JSONObject decoded = decodeUploadAck(readLimited(response.body(), 65536), testId, streamId, counter.bytes);
                put(result, "uploadAckElapsedNs", SystemClock.elapsedRealtimeNanos());
                java.util.Iterator<String> keys = decoded.keys();
                while (keys.hasNext()) { String key = keys.next(); put(result, key, decoded.get(key)); }
            } else {
                byte[] buffer = new byte[65536];
                long received;
                while ((received = response.body().byteStream().read(buffer)) != -1) {
                    checkContext(selectedGeneration);
                    counter.add(received);
                    if (counter.elapsedNs() >= TRANSFER_NS) break;
                }
                counter.write(result);
                boolean complete = counter.elapsedNs() >= TimeUnit.MILLISECONDS.toNanos(9750);
                put(result, "complete", complete);
                if (!complete) put(result, "reason", "early_eof");
            }
        } catch (Exception error) {
            counter.write(result);
            put(result, "reason", closed.get() ? "session_stopped" : selectedGeneration != generation.get() ? cancellationReason : "transfer_error");
            put(result, "error", error.getClass().getSimpleName() + ": " + error.getMessage());
        } finally {
            counter.writeBounds(result);
            put(result, "sentBytes", upload ? counter.bytes : 0);
            put(result, "callStartElapsedMs", callStarted);
            put(result, "callEndElapsedMs", SystemClock.elapsedRealtime());
            removeClient(client);
        }
        return result;
    }

    private final class UploadBody extends RequestBody {
        private final TransferCounter counter;
        private final long selectedGeneration;
        UploadBody(TransferCounter counter, long selectedGeneration) {
            this.counter = counter;
            this.selectedGeneration = selectedGeneration;
        }
        @Override public MediaType contentType() { return MediaType.get("application/octet-stream"); }
        @Override public boolean isOneShot() { return true; }
        @Override public void writeTo(@NonNull BufferedSink sink) throws IOException {
            byte[] buffer = uploadPayload();
            counter.start();
            while (counter.elapsedNs() < TRANSFER_NS) {
                checkContext(selectedGeneration);
                long writeStarted = SystemClock.elapsedRealtimeNanos();
                sink.write(buffer);
                sink.emitCompleteSegments();
                if (counter.firstSendNs == 0) counter.firstSendNs = writeStarted;
                counter.add(buffer.length);
            }
            sink.flush();
        }
    }

    private final class TransferCounter {
        final String testId;
        final String direction;
        final int streamId;
        long startNs;
        long bytes;
        long measuredBytes;
        long lastTickNs;
        long lastDataNs;
        long firstSendNs;
        final ThroughputWindows receiveWindows;
        TransferCounter(String testId, String direction, int streamId) {
            this.testId = testId; this.direction = direction; this.streamId = streamId;
            receiveWindows = direction.equals("download") ? new ThroughputWindows(WARMUP_NS, TRANSFER_NS) : null;
        }
        void start() { if (startNs == 0) { startNs = SystemClock.elapsedRealtimeNanos(); lastTickNs = startNs; } }
        void add(long count) {
            start();
            long now = SystemClock.elapsedRealtimeNanos();
            bytes += count;
            if (count > 0) {
                lastDataNs = now;
                if (receiveWindows != null) receiveWindows.record(now - startNs, count);
            }
            if (now - startNs >= WARMUP_NS && now - startNs <= TRANSFER_NS) measuredBytes += count;
            if (now - lastTickNs >= TimeUnit.SECONDS.toNanos(1)) {
                store.addRecordingEvent(sessionId, "throughput_tick", json("testId", testId, "direction", direction,
                        "streamId", streamId, "bytes", bytes, "elapsedMs", TimeUnit.NANOSECONDS.toMillis(now - startNs),
                        "counterType", direction.equals("upload") ? "client_sent" : "client_received"), now);
                lastTickNs = now;
            }
        }
        long elapsedNs() { return startNs == 0 ? 0 : SystemClock.elapsedRealtimeNanos() - startNs; }
        void writeBounds(JSONObject result) {
            if (receiveWindows != null && lastDataNs != 0) {
                put(result, "receiveStartElapsedNs", startNs);
                put(result, "lastReceiveElapsedNs", lastDataNs);
                put(result, "receiveObservedUntilElapsedNs", Math.min(lastDataNs, startNs + TRANSFER_NS));
                try {
                    put(result, "receiveWindows", receiveWindows.rows());
                    put(result, "receiveWindowSource", "android");
                } catch (JSONException invalid) {
                    put(result, "receiveWindowsStatus", "invalid");
                }
            }
            if (firstSendNs != 0) {
                put(result, "firstSendElapsedNs", firstSendNs);
                put(result, "lastSendElapsedNs", lastDataNs);
            }
        }
        void write(JSONObject result) {
            long duration = startNs == 0 ? 0 : Math.max(0, SystemClock.elapsedRealtimeNanos() - startNs);
            long measuredDuration = Math.max(0, Math.min(duration, TRANSFER_NS) - WARMUP_NS);
            put(result, "bytes", bytes);
            put(result, "measuredBytes", measuredBytes);
            put(result, "durationNs", duration);
            put(result, "measuredDurationNs", measuredDuration);
            put(result, "mbps", MeasurementMath.megabitsPerSecond(measuredBytes, measuredDuration));
            put(result, "averageMbps", MeasurementMath.megabitsPerSecond(bytes, duration));
            if (direction.equals("upload")) {
                // A missing server acknowledgement cannot establish delivered upload throughput.
                put(result, "mbps", 0);
                put(result, "averageMbps", 0);
                put(result, "bytes", 0);
                put(result, "measuredBytes", 0);
            }
        }
    }

    private void checkContext(long selectedGeneration) throws InterruptedIOException {
        if (closed.get() || generation.get() != selectedGeneration || Thread.currentThread().isInterrupted()) {
            throw new InterruptedIOException("Contexte de mesure terminé");
        }
    }

    private static Request.Builder request(String url) {
        return new Request.Builder().url(url).header("Cache-Control", "no-cache, no-store")
                .header("User-Agent", "NetworkMapper-Android/" + BuildConfig.VERSION_NAME);
    }

    static Request transferRequest(String baseUrl, String token, String testId, int streamId, RequestBody uploadBody) {
        boolean upload = uploadBody != null;
        HttpUrl url = endpoint(baseUrl, upload ? "v1/upload" : "v1/download").newBuilder()
                .addQueryParameter("testId", testId).addQueryParameter("streamId", Integer.toString(streamId))
                .addQueryParameter(upload ? "warmupMs" : "durationMs", upload ? "2000" : "10000").build();
        Request.Builder request = request(url.toString()).header("Accept-Encoding", "identity");
        if (!token.isEmpty()) request.header("Authorization", "Bearer " + token);
        if (upload) request.post(uploadBody);
        return request.build();
    }

    static byte[] uploadPayload() {
        byte[] block = new byte[65536];
        new Random().nextBytes(block);
        return block;
    }

    private void authorize(Request.Builder request) {
        String token = nucToken;
        if (!token.isEmpty()) request.header("Authorization", "Bearer " + token);
    }

    private static HttpUrl endpoint(String base, String route) {
        HttpUrl url = HttpUrl.parse(base.endsWith("/") ? base : base + "/");
        if (url == null || !url.isHttps() || !url.username().isEmpty() || !url.password().isEmpty()
                || url.query() != null || url.fragment() != null) {
            throw new IllegalArgumentException("Adresse HTTPS du NUC invalide");
        }
        return url.newBuilder().addPathSegments(route).build();
    }

    private static String readLimited(ResponseBody body, int maximum) throws IOException {
        okio.Buffer buffer = new okio.Buffer();
        while (body.source().read(buffer, Math.min(8192, maximum + 1L - buffer.size())) != -1) {
            if (buffer.size() > maximum) throw new IOException("Réponse JSON trop volumineuse");
        }
        return buffer.readUtf8();
    }

    private static boolean isCertificateError(Throwable error) {
        Throwable current = error;
        while (current != null) {
            if (current instanceof java.security.cert.CertificateException
                    || current instanceof javax.net.ssl.SSLPeerUnverifiedException) return true;
            current = current.getCause();
        }
        return false;
    }

    private void removeClient(OkHttpClient client) {
        client.dispatcher().cancelAll();
        client.connectionPool().evictAll();
        clients.remove(client);
    }

    @Override public void close() {
        if (!closed.compareAndSet(false, true)) return;
        invalidateContext("session_stopped");
        clock.shutdownNow();
        roundWorker.shutdownNow();
        probeWorkers.shutdownNow();
        speedWorker.shutdownNow();
        streamWorkers.shutdownNow();
        try {
            if (!speedWorker.awaitTermination(2, TimeUnit.SECONDS)) {
                Log.w(TAG, "Le worker de débit ne s’arrête pas dans le délai imparti.");
            }
            if (!roundWorker.awaitTermination(1, TimeUnit.SECONDS)) {
                Log.w(TAG, "Le worker de sondes ne s’arrête pas dans le délai imparti.");
            }
        } catch (InterruptedException interrupted) { Thread.currentThread().interrupt(); }
        synchronized (clients) { clients.clear(); }
    }

    private synchronized Snapshot snapshot() {
        return new Snapshot(network, probeClient, generation.get(), copy(context));
    }

    private static final class Snapshot {
        final Network network;
        final OkHttpClient client;
        final long generation;
        final JSONObject context;
        Snapshot(Network network, OkHttpClient client, long generation, JSONObject context) {
            this.network = network; this.client = client; this.generation = generation; this.context = context;
        }
    }

    static JSONObject decodeUploadAck(String body, String testId, int streamId, long sentBytes) throws Exception {
        JSONObject ack = new JSONObject(body);
        long received = ack.getLong("receivedBytes");
        long measured = ack.getLong("measuredBytes");
        long duration = ack.getLong("receiveDurationNs");
        long measuredDuration = ack.getLong("measuredDurationNs");
        boolean hasWindows = ack.has("receiveWindows");
        Object availability = ack.opt("receiveWindowsAvailable");
        boolean available = !ack.has("receiveWindowsAvailable") || Boolean.TRUE.equals(availability);
        JSONArray windows = hasWindows && available && measured >= 0 && measuredDuration >= 0 && duration >= 0
                ? ThroughputWindows.validateAck(ack, measured, measuredDuration, duration, WARMUP_NS) : null;
        boolean earlyObservation = windows != null && measuredDuration == 0 && duration <= WARMUP_NS
                && measured <= received && received <= sentBytes;
        if (!testId.equals(ack.optString("testId")) || ack.optInt("streamId", -1) != streamId
                || (!earlyObservation && !MeasurementMath.validUploadCounters(received, measured, duration, measuredDuration, sentBytes))) {
            throw new IOException("Accusé de réception incohérent");
        }
        boolean complete = ack.optBoolean("complete") && measuredDuration >= TimeUnit.MILLISECONDS.toNanos(7500)
                && received == sentBytes;
        // Keep the canonical series only once, separately from the historical aggregate ACK.
        ack.remove("receiveWindows");
        JSONObject result = json("server", ack, "bytes", received, "measuredBytes", measured,
                "receiveDurationNs", duration, "measuredDurationNs", measuredDuration,
                "mbps", MeasurementMath.megabitsPerSecond(measured, measuredDuration),
                "averageMbps", MeasurementMath.megabitsPerSecond(received, duration),
                "complete", complete, "reason", complete ? "" : "incomplete_upload_ack");
        if (windows != null) {
            put(result, "receiveWindows", windows);
            put(result, "receiveWindowSource", "nuc");
        } else if (hasWindows) {
            put(result, "receiveWindowsStatus", available ? "invalid" : "unavailable");
        }
        return result;
    }

    static final class ProbeTarget {
        final String name, url, body;
        final int status;
        final boolean nuc;
        ProbeTarget(String name, String url, int status, String body, boolean nuc) {
            this.name = name; this.url = url; this.status = status; this.body = body; this.nuc = nuc;
        }
    }

    private static final class Timing extends EventListener {
        long callStart, dnsStart, tcpStart, tlsStart;
        long dns = -1, tcp = -1, tls = -1, firstByte = -1;
        boolean reused = true;
        @Override public void callStart(@NonNull Call call) { callStart = SystemClock.elapsedRealtimeNanos(); }
        @Override public void dnsStart(@NonNull Call call, @NonNull String domainName) { dnsStart = SystemClock.elapsedRealtimeNanos(); }
        @Override public void dnsEnd(@NonNull Call call, @NonNull String domainName, @NonNull List<InetAddress> addresses) { dns = SystemClock.elapsedRealtimeNanos() - dnsStart; }
        @Override public void connectStart(@NonNull Call call, @NonNull java.net.InetSocketAddress address, @NonNull java.net.Proxy proxy) {
            reused = false; tcpStart = SystemClock.elapsedRealtimeNanos();
        }
        @Override public void secureConnectStart(@NonNull Call call) { tlsStart = SystemClock.elapsedRealtimeNanos(); tcp = tlsStart - tcpStart; }
        @Override public void secureConnectEnd(@NonNull Call call, @Nullable okhttp3.Handshake handshake) { tls = SystemClock.elapsedRealtimeNanos() - tlsStart; }
        @Override public void responseHeadersStart(@NonNull Call call) { firstByte = SystemClock.elapsedRealtimeNanos() - callStart; }
        void write(JSONObject result) {
            put(result, "dnsMs", milliseconds(dns)); put(result, "tcpMs", milliseconds(tcp));
            put(result, "tlsMs", milliseconds(tls)); put(result, "ttfbMs", milliseconds(firstByte));
            put(result, "reusedConnection", reused);
        }
        private Object milliseconds(long nanos) { return nanos < 0 ? JSONObject.NULL : nanos / 1000000.0; }
    }

    static JSONObject json(Object... values) {
        JSONObject object = new JSONObject();
        for (int index = 0; index < values.length; index += 2) put(object, values[index].toString(), values[index + 1]);
        return object;
    }
    private static void put(JSONObject object, String key, Object value) {
        try { object.put(key, value == null ? JSONObject.NULL : value); }
        catch (JSONException error) { throw new IllegalArgumentException("Valeur JSON invalide pour " + key, error); }
    }
    private static JSONObject copy(JSONObject object) {
        try { return new JSONObject(object.toString()); }
        catch (JSONException error) { throw new IllegalArgumentException(error); }
    }
}

