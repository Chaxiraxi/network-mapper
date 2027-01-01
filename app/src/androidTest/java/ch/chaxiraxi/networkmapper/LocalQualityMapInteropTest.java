package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.os.Bundle;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;

import java.io.File;
import java.io.FileOutputStream;
import java.util.ArrayList;
import java.util.List;
import java.util.UUID;

import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.Response;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Synthetic observations written by the mobile ZIP writer and projected by a local NUC. */
@RunWith(AndroidJUnit4.class)
public class LocalQualityMapInteropTest {
    private static final long SECOND = 1_000_000_000L;

    @Test public void mobileArchiveProjectsDistinctWindowSpeeds() throws Exception {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Opt-in isolated interop", "true".equals(args.getString("interopEnabled")));
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assertEquals("ch.chaxiraxi.networkmapper.v01test", app.getPackageName());
        String base = AccountApi.baseAddress(args.getString("interopBaseUrl"));
        assertTrue(base.startsWith("https://127.0.0.1:") || base.startsWith("https://localhost:"));
        OkHttpClient client = LocalServerInteropTest.testClient(args.getString("tlsCertificate"));
        AccountApi api = new AccountApi(client);
        String password = args.getString("alicePassword");
        AccountApi.Login login = api.login(base, "alice", password);
        Settings.Credentials credentials = new Settings.Credentials(base, login.token, login.identity, true);
        Store store = Store.get(app);
        assertTrue("Isolated package must have no pre-existing sessions", store.syncSessions().isEmpty());
        String installation = UUID.randomUUID().toString();
        Store.Session fixture = new Store.Session();
        fixture.startedUtc = 1700000000000L;
        fixture.endedUtc = fixture.startedUtc + 50000;
        fixture.status = "completed";
        fixture.profile = "{\"startedElapsedNanos\":0}";
        File archive = File.createTempFile("quality-map-fixture", ".zip", app.getCacheDir());
        boolean uploaded = false;
        try {
            List<Store.Event> events = new ArrayList<>();
            List<ThroughputLocalization.Fix> fixes = new ArrayList<>();
            for (int second = 0; second <= 50; second++) {
                double longitude = second < 16 ? 6.600 : 6.610;
                fixes.add(new ThroughputLocalization.Fix(second * SECOND, 46.8, longitude, 3));
                JSONObject sample = new JSONObject().put("status", "online").put("operator", "22801")
                        .put("latitude", 46.8).put("longitude", longitude).put("accuracy", 3);
                events.add(event(fixture, second, "sample", sample));
            }
            JSONObject down = throughput("download", 10, fixes);
            JSONObject firstUp = throughput("upload", 2, fixes);
            JSONObject up = throughput("upload", 30, fixes);
            assertTrue("Several download windows must be localized", down.getJSONArray("localizedWindows").length() >= 4);
            assertTrue("Several first-cell upload windows must be localized", firstUp.getJSONArray("localizedWindows").length() >= 4);
            assertTrue("Several upload windows must be localized", up.getJSONArray("localizedWindows").length() >= 4);
            events.add(event(fixture, 13, "throughput", firstUp));
            events.add(event(fixture, 21, "throughput", down));
            events.add(event(fixture, 41, "throughput", up));
            events.sort(java.util.Comparator.comparingLong(value -> value.elapsedNanos));
            store.importSession(fixture, events, false);
            Store.Session stored = store.sessionByUuid(fixture.uuid);
            assertNotNull(stored);
            try (FileOutputStream output = new FileOutputStream(archive)) {
                SessionArchiveWriter.write(output, List.of(stored), id -> store.events(id));
            }
            assertEquals(AccountApi.UploadResult.CREATED, api.upload(credentials, installation, fixture.uuid, archive));
            uploaded = true;
            String url = base + "/api/v1/map?quality=1&resolution=16&bbox=6.595,46.798,6.615,46.802&deviceId=" + installation;
            JSONObject map = null;
            for (int attempt = 0; attempt < 100; attempt++) {
                Request request = new Request.Builder().url(url).header("Authorization", "Bearer " + login.token).build();
                try (Response response = client.newCall(request).execute()) {
                    assertEquals(200, response.code());
                    assertNotNull(response.body());
                    map = new JSONObject(response.body().string());
                }
                if (!map.optBoolean("indexing") && map.getJSONArray("cells").length() > 0) break;
                Thread.sleep(200);
            }
            assertNotNull(map);
            assertFalse("Projection must finish", map.optBoolean("indexing"));
            JSONObject first = cellAt(map.getJSONArray("cells"), 46.8, 6.600);
            JSONObject second = cellAt(map.getJSONArray("cells"), 46.8, 6.610);
            assertNotNull("First synthetic cell absent", first);
            assertNotNull("Second synthetic cell absent", second);
            JSONObject firstQuality = first.getJSONObject("quality");
            JSONObject secondQuality = second.getJSONObject("quality");
            assertFalse("First cell has no download", firstQuality.isNull("downloadMbps"));
            assertFalse("Second cell has no download", secondQuality.isNull("downloadMbps"));
            assertTrue("Distinct per-window download rates must remain distinct",
                    secondQuality.getDouble("downloadMbps") > firstQuality.getDouble("downloadMbps") * 2);
            assertEquals("First-cell download Mbps", 4.0, firstQuality.getDouble("downloadMbps"), 0.001);
            assertEquals("Second-cell download Mbps", 20.0, secondQuality.getDouble("downloadMbps"), 0.001);
            assertFalse("Upload evidence must reach the second cell", secondQuality.isNull("uploadMbps"));
            assertFalse("Upload evidence must reach the first cell", firstQuality.isNull("uploadMbps"));
            assertTrue("Distinct per-window upload rates must remain distinct",
                    secondQuality.getDouble("uploadMbps") > firstQuality.getDouble("uploadMbps") * 1.5);
            assertEquals("First-cell upload Mbps, including the zero window", 3.5, firstQuality.getDouble("uploadMbps"), 0.001);
            assertEquals("Second-cell upload Mbps, including the zero window", 7.0, secondQuality.getDouble("uploadMbps"), 0.001);
        } finally {
            Store.Session local = store.sessionByUuid(fixture.uuid);
            if (local != null) store.deleteSessions(List.of(local.id));
            if (uploaded) LocalDeviceIdentityInteropTest.deleteSyntheticTrip(client, base, password, fixture.uuid);
            api.logout(credentials);
            assertTrue(!archive.exists() || archive.delete());
        }
    }

    private static Store.Event event(Store.Session fixture, int second, String kind, JSONObject value) {
        Store.Event event = new Store.Event();
        event.utc = fixture.startedUtc + 1000L * second;
        event.elapsedNanos = second * SECOND;
        event.kind = kind;
        event.json = value.toString();
        return event;
    }

    private static JSONObject throughput(String direction, int start, List<ThroughputLocalization.Fix> fixes) throws Exception {
        String test = UUID.randomUUID().toString();
        JSONArray flows = new JSONArray();
        for (int stream = 0; stream < 4; stream++) {
            JSONArray windows = new JSONArray();
            long measuredBytes = 0;
            for (int index = 0; index < 8; index++) {
                long bytes = direction.equals("download") ? (index < 3 ? 125000 : 625000)
                        : (index == 0 ? 0 : (start == 2 ? 125000 : 250000));
                measuredBytes += bytes;
                windows.put(new JSONObject().put("offsetNs", (index + 2) * SECOND)
                        .put("durationNs", SECOND).put("receivedBytes", bytes));
            }
            JSONObject flow = new JSONObject().put("streamId", stream).put("complete", true)
                    .put("bytes", measuredBytes + 1000).put("measuredBytes", measuredBytes).put("measuredDurationNs", 8 * SECOND)
                    .put("receiveWindows", windows);
            if (direction.equals("download")) {
                flow.put("receiveWindowSource", "android").put("receiveStartElapsedNs", start * SECOND)
                        .put("lastReceiveElapsedNs", (start + 10) * SECOND)
                        .put("receiveObservedUntilElapsedNs", (start + 10) * SECOND);
            } else {
                long sent = measuredBytes + 1000;
                flow.put("receiveWindowSource", "nuc").put("firstSendElapsedNs", start * SECOND)
                        .put("lastSendElapsedNs", (start + 10) * SECOND)
                        .put("uploadAckElapsedNs", (start + 10) * SECOND + 100_000_000L).put("sentBytes", sent)
                        .put("receiveDurationNs", 10 * SECOND)
                        .put("server", new JSONObject().put("testId", test).put("streamId", stream)
                                .put("complete", true).put("receivedBytes", sent).put("measuredBytes", measuredBytes)
                                .put("receiveDurationNs", 10 * SECOND).put("measuredDurationNs", 8 * SECOND));
            }
            flows.put(flow);
        }
        return new JSONObject().put("testId", test).put("direction", direction).put("complete", true)
                .put("parallelStreams", 4).put("warmupMs", 2000).put("targetDurationMs", 10000)
                .put("startElapsedMs", start * 1000L).put("endElapsedMs", (start + 11) * 1000L)
                .put("flows", flows).put("localizedWindows", ThroughputLocalization.localize(direction, flows, fixes));
    }

    private static JSONObject cellAt(JSONArray cells, double lat, double lon) throws Exception {
        for (int i = 0; i < cells.length(); i++) {
            JSONObject cell = cells.getJSONObject(i);
            JSONArray bounds = cell.getJSONArray("bounds");
            if (bounds.getDouble(0) <= lon && lon < bounds.getDouble(2)
                    && bounds.getDouble(1) <= lat && lat < bounds.getDouble(3)) return cell;
        }
        return null;
    }
}
