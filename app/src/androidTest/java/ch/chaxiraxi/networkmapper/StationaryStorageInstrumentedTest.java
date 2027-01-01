package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.content.ContextWrapper;
import android.content.SharedPreferences;
import android.os.Bundle;

import androidx.test.platform.app.InstrumentationRegistry;

import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.UUID;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.zip.ZipEntry;
import java.util.zip.ZipInputStream;

import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.Response;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Isolated database and synthetic events only; never uses system location or the main package. */
public class StationaryStorageInstrumentedTest {
    private final Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
    private final String prefsName = "stationary-test-" + UUID.randomUUID();
    private Context context;
    private File root;
    private Store store;
    private Store.Database database;

    @Before public void open() throws Exception {
        assumeTrue(app.getPackageName().endsWith(".v01test"));
        root = new File(app.getCacheDir(), "stationary-test-" + UUID.randomUUID());
        assertTrue(root.mkdirs());
        context = new ContextWrapper(app) {
            @Override public Context getApplicationContext() { return this; }
            @Override public File getDatabasePath(String name) { return new File(root, name); }
            @Override public File getCacheDir() { return root; }
            @Override public SharedPreferences getSharedPreferences(String name, int mode) {
                return app.getSharedPreferences(prefsName, mode);
            }
        };
        Constructor<Store> constructor = Store.class.getDeclaredConstructor(Context.class);
        constructor.setAccessible(true);
        store = constructor.newInstance(context);
        Field field = Store.class.getDeclaredField("database");
        field.setAccessible(true);
        database = (Store.Database) field.get(store);
    }

    @After public void close() {
        if (database != null) database.close();
        if (context != null) app.deleteSharedPreferences(prefsName);
        if (root != null) deleteTree(root);
    }

    private static void deleteTree(File file) {
        File[] children = file.listFiles();
        if (children != null) for (File child : children) deleteTree(child);
        assertTrue(!file.exists() || file.delete());
    }

    @Test public void defaultsAndInvalidPoliciesStayIsolated() {
        Settings settings = new Settings(context);
        Settings.StationaryPolicy defaults = settings.stationaryPolicy();
        assertFalse(defaults.reminder);
        assertFalse(defaults.autoStop);
        assertFalse(defaults.trim);
        assertEquals(15, defaults.firstMinutes);
        assertEquals(30, defaults.secondMinutes);
        assertThrows(IllegalArgumentException.class, () -> settings.saveStationaryPolicy(
                new Settings.StationaryPolicy(true, true, true, 0, 30)));
        assertThrows(IllegalArgumentException.class, () -> settings.saveStationaryPolicy(
                new Settings.StationaryPolicy(true, true, true, 15, Long.MAX_VALUE)));
        Settings.StationaryPolicy after = settings.stationaryPolicy();
        assertFalse(after.reminder);
        assertEquals(15, after.firstMinutes);
        settings.saveStationaryPolicy(new Settings.StationaryPolicy(true, true, true, 20, 40));
        Settings.StationaryPolicy saved = settings.stationaryPolicy();
        assertTrue(saved.reminder && saved.autoStop && saved.trim);
        assertEquals(20, saved.firstMinutes);
        assertEquals(40, saved.secondMinutes);
    }

    @Test public void trimmingIsAtomicAndArchiveContainsOnlyTheRetainedPart() throws Exception {
        long previous = store.startSession();
        store.addRecordingEvent(previous, "sample", new JSONObject().put("marker", "other-trip"));
        store.finishSession(previous, "completed");
        long id = store.startSession();
        Store.Session initial = store.session(id);
        long start = new JSONObject(initial.profile).getLong("startedElapsedNanos");
        long cutoff = start + 2_000_000_000L;
        store.addRecordingEvent(id, "sample", new JSONObject().put("marker", "before").put("latitude", 46.8).put("longitude", 6.6).put("locationAgeMs", 0).put("accuracy", 5), start + 1_000_000_000L);
        store.addRecordingEvent(id, "probe", new JSONObject().put("marker", "at-cutoff"), cutoff);
        store.addRecordingEvent(id, "throughput", new JSONObject().put("marker", "after"), cutoff + 1);
        store.finishStationarySession(id, cutoff, initial.startedUtc + 2000);
        store.addRecordingEvent(id, "throughput_tick", new JSONObject().put("marker", "late"), start + 100);
        Store.Session finished = store.session(id);
        assertEquals("completed", finished.status);
        assertEquals(initial.startedUtc + 2000, finished.endedUtc);
        JSONObject profile = new JSONObject(finished.profile);
        assertTrue(profile.getBoolean("stationaryTrimmed"));
        assertEquals("stationary_timeout", profile.getString("stopReason"));
        assertEquals(cutoff, profile.getLong("endedElapsedNanos"));
        assertEquals(1, store.events(id).size());
        assertEquals("before", store.events(id).get(0).data().getString("marker"));
        assertEquals("other-trip", store.events(previous).get(0).data().getString("marker"));
        SessionAnalytics.Input retained = new SessionAnalytics.Input(store.events(id));
        SessionAnalytics analytics = new SessionAnalytics(retained, finished.endedUtc - finished.startedUtc, null, null);
        TripPresentation.Summary summary = new TripPresentation.Summary(analytics, retained.ordered, null);
        TripPresentation presentation = new TripPresentation(id, finished.startedUtc, summary, retained, analytics, retained.spanMs(), null, null);
        assertEquals(2000, summary.durationMs);
        assertEquals(1, presentation.observationCount);
        assertEquals(1, presentation.positions.size());
        assertEquals(46.8, presentation.latestPosition.latitude, 0.000001);

        ByteArrayOutputStream output = new ByteArrayOutputStream();
        SessionArchiveWriter.write(output, List.of(finished), store::exportEvents);
        String archive = archiveText(output.toByteArray());
        assertTrue(archive.contains("before"));
        assertTrue(archive.contains("stationary_timeout"));
        assertFalse(archive.contains("at-cutoff"));
        assertFalse(archive.contains("after"));
        assertFalse(archive.contains("late"));
    }

    @Test public void noCutAndManualStopRetainAllEvents() throws Exception {
        long id = store.startSession();
        store.addRecordingEvent(id, "probe", new JSONObject().put("marker", "before"));
        store.addRecordingEvent(id, "throughput", new JSONObject().put("marker", "after"));
        store.finishStationarySession(id, 0, 0);
        assertEquals(2, store.events(id).size());
        assertFalse(new JSONObject(store.session(id).profile).optBoolean("stationaryTrimmed"));
        long manual = store.startSession();
        store.addRecordingEvent(manual, "sample", new JSONObject().put("marker", "manual"));
        store.finishSession(manual, "completed");
        store.finishStationarySession(manual, 1, 1);
        assertEquals(1, store.events(manual).size());
        assertFalse(new JSONObject(store.session(manual).profile).has("stopReason"));
    }

    @Test public void racingLateWritesCannotRecreateTrimmedTail() throws Exception {
        ExecutorService pool = Executors.newFixedThreadPool(2);
        try {
            for (int i=0; i<15; i++) {
                long id = store.startSession();
                Store.Session session = store.session(id);
                long start = new JSONObject(session.profile).getLong("startedElapsedNanos");
                long cutoff = start + 1_000_000;
                CountDownLatch ready = new CountDownLatch(2), go = new CountDownLatch(1);
                Future<?> write = pool.submit(() -> {
                    ready.countDown(); go.await();
                    store.addRecordingEvent(id, "throughput", null, cutoff + 1);
                    return null;
                });
                Future<?> finish = pool.submit(() -> {
                    ready.countDown(); go.await();
                    store.finishStationarySession(id, cutoff, session.startedUtc + 1);
                    return null;
                });
                ready.await(); go.countDown(); write.get(); finish.get();
                assertEquals("completed", store.session(id).status);
                assertTrue(store.events(id).isEmpty());
            }
        } finally { pool.shutdownNow(); }
    }

    @Test public void trimmedArchiveRoundTripsThroughIsolatedServer() throws Exception {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Opt-in synthetic server only", "true".equals(args.getString("interopEnabled")));
        String base = AccountApi.baseAddress(required(args, "interopBaseUrl"));
        assertTrue(base.startsWith("https://127.0.0.1:") || base.startsWith("https://localhost:"));
        OkHttpClient client = LocalServerInteropTest.testClient(required(args, "tlsCertificate"));
        AccountApi api = new AccountApi(client);
        AccountApi.Login login = api.login(base, "alice", required(args, "alicePassword"));
        Settings.Credentials credentials = new Settings.Credentials(base, login.token, login.identity, true);
        File zipFile = new File(root, "stationary-roundtrip.zip");
        String uploadedUuid = null;
        try {
            long id = store.startSession();
            Store.Session session = store.session(id);
            long start = new JSONObject(session.profile).getLong("startedElapsedNanos");
            long cutoff = start + 2_000_000_000L;
            JSONObject observation = new JSONObject().put("status", "online").put("latitude", 46.8)
                    .put("longitude", 6.6).put("accuracy", 5).put("marker", "synthetic-before");
            store.addRecordingEvent(id, "sample", observation, start + 1_000_000_000L);
            store.addRecordingEvent(id, "probe", new JSONObject().put("marker", "synthetic-tail"), cutoff);
            store.finishStationarySession(id, cutoff, session.startedUtc + 2000);
            Store.Session closed = store.session(id);
            try (FileOutputStream stream = new FileOutputStream(zipFile)) {
                SessionArchiveWriter.write(stream, List.of(closed), store::exportEvents);
            }
            String device = UUID.randomUUID().toString();
            assertEquals(AccountApi.UploadResult.CREATED, api.upload(credentials, device, closed.uuid, zipFile));
            uploadedUuid = closed.uuid;
            assertEquals(AccountApi.UploadResult.ALREADY_EXISTS, api.upload(credentials, device, closed.uuid, zipFile));
            JSONObject manifest = api.syncPage(credentials, device, 0);
            assertTrue(manifest.getJSONArray("changes").toString().contains(closed.uuid));
            Request download = new Request.Builder().url(base + "/api/v1/trips/" + closed.uuid + "/archive")
                    .header("Authorization", "Bearer " + credentials.token).header("X-Device-Id", device).build();
            try (Response response = client.newCall(download).execute()) {
                assertEquals(200, response.code());
                String content = archiveText(response.body().bytes());
                assertTrue(content.contains("stationary_timeout"));
                assertTrue(content.contains("stationaryTrimmed"));
                assertTrue(content.contains("synthetic-before"));
                assertFalse(content.contains("synthetic-tail"));
            }
        } finally {
            if (uploadedUuid != null) LocalDeviceIdentityInteropTest.deleteSyntheticTrip(client, base, "alice", required(args, "alicePassword"), uploadedUuid);
            api.logout(credentials);
            if (zipFile.exists()) assertTrue(zipFile.delete());
        }
    }

    private static String required(Bundle args, String key) {
        String value = args.getString(key);
        assertNotNull("Missing instrumentation argument " + key, value);
        return value;
    }

    private static String archiveText(byte[] value) throws Exception {
        StringBuilder text = new StringBuilder();
        try (ZipInputStream zip = new ZipInputStream(new ByteArrayInputStream(value))) {
            ZipEntry entry;
            while ((entry = zip.getNextEntry()) != null) {
                ByteArrayOutputStream bytes = new ByteArrayOutputStream();
                byte[] buffer = new byte[1024];
                for (int count; (count = zip.read(buffer)) != -1;) bytes.write(buffer, 0, count);
                text.append(bytes.toString(StandardCharsets.UTF_8.name()));
            }
        }
        return text.toString();
    }
}
