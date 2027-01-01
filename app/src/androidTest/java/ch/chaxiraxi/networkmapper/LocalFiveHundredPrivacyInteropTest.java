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
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.UUID;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Explicitly staged synthetic test: never runs against the principal package. */
@RunWith(AndroidJUnit4.class)
public class LocalFiveHundredPrivacyInteropTest {
    @Test public void stagedShareAndPrivateRemainder() throws Exception {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Explicitly enable isolated 500/200 fixture", "true".equals(args.getString("fiveHundredEnabled")));
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assertEquals("ch.chaxiraxi.networkmapper.v01test", app.getPackageName());
        String phase = args.getString("fiveHundredPhase", "");
        assertTrue("Phase must be prepare or verify", phase.equals("prepare") || phase.equals("verify"));
        String base = AccountApi.baseAddress(args.getString("interopBaseUrl"));
        assertTrue("Only adb reverse loopback is allowed", base.startsWith("https://127.0.0.1:") || base.startsWith("https://localhost:"));
        AccountApi api = new AccountApi(LocalServerInteropTest.testClient(args.getString("tlsCertificate")));
        AccountApi.Login login = api.login(base, required(args, "fixtureUsername"), required(args, "fixturePassword"));
        Settings.Credentials credentials = new Settings.Credentials(base, login.token, login.identity, true);
        Settings settings = new Settings(app);
        Store store = Store.get(app);
        File marker = new File(app.getCacheDir(), "five-hundred-synthetic.json");
        assertNull("Test package must not be connected to an account", settings.account());
        try {
            if (phase.equals("prepare")) {
                assertFalse("An earlier staged fixture must be cleaned explicitly", marker.exists());
                assertTrue("No existing local sessions may be touched", store.syncSessions().isEmpty());
                String device = UUID.randomUUID().toString();
                TripSync sync = new TripSync(app, store, settings, api);
                assertFalse("Automatic sync must remain off", sync.automatic(login.identity, base, device));
                List<String> ids = new ArrayList<>();
                boolean ready = false;
                try {
                    long first = System.currentTimeMillis() - 24 * 60 * 60 * 1000L;
                    for (int i = 0; i < 200; i++) ids.add(fixture(store, first, i));
                    TripSync.Report result = sync.run(credentials, device, true, ignored -> { });
                    assertEquals(result.message(), 0, result.failed);
                    assertEquals(result.message(), 200, result.uploaded);
                    for (int i = 200; i < 500; i++) ids.add(fixture(store, first, i));
                    assertEquals(500, store.syncSessions().size());
                    verifyRemote(api, credentials, device, store, ids);
                    JSONObject state = new JSONObject().put("device", device).put("uuids", new JSONArray(ids));
                    Files.writeString(marker.toPath(), state.toString(), StandardCharsets.UTF_8);
                    ready = true;
                } finally {
                    if (!ready) removeOwnSessions(store, ids);
                }
            } else {
                assertTrue("Prepare fixture before checking publication", marker.isFile());
                JSONObject state = new JSONObject(Files.readString(marker.toPath(), StandardCharsets.UTF_8));
                JSONArray rows = state.getJSONArray("uuids");
                List<String> ids = new ArrayList<>();
                for (int i = 0; i < rows.length(); i++) ids.add(rows.getString(i));
                try {
                    assertEquals(500, ids.size());
                    for (String id : ids) assertNotNull(store.sessionByUuid(id));
                    assertFalse(new TripSync(app, store, settings, api).automatic(login.identity, base, state.getString("device")));
                    verifyRemote(api, credentials, state.getString("device"), store, ids);
                } finally {
                    removeOwnSessions(store, ids);
                    assertTrue("Remove only the synthetic marker", marker.delete());
                }
            }
        } finally {
            api.logout(credentials);
        }
    }

    private static String fixture(Store store, long first, int index) throws Exception {
        Store.Session session = new Store.Session();
        session.startedUtc = first + index * 120_000L;
        session.endedUtc = session.startedUtc + 60_000L;
        session.status = "completed";
        session.profile = "{\"startedElapsedNanos\":0}";
        boolean shared = index < 200;
        List<Store.Event> events = new ArrayList<>();
        for (int second = 0; second <= 60; second++) {
            Store.Event event = new Store.Event();
            event.utc = session.startedUtc + second * 1000L;
            event.elapsedNanos = second * 1_000_000_000L;
            event.kind = "sample";
            event.json = new JSONObject().put("status", "online").put("operator", "50501")
                    .put("latitude", shared ? -34.900 : -34.850)
                    .put("longitude", shared ? 138.600 : 138.650).put("accuracy", 3).toString();
            events.add(event);
        }
        store.importSession(session, events, false);
        return session.uuid;
    }

    private static void verifyRemote(AccountApi api, Settings.Credentials credentials, String device,
                                     Store store, List<String> ids) throws Exception {
        Map<String, String> remote = new HashMap<>();
        long cursor = 0;
        boolean more;
        do {
            JSONObject page = api.syncPage(credentials, device, cursor);
            JSONArray changes = page.getJSONArray("changes");
            for (int i = 0; i < changes.length(); i++) {
                JSONObject row = changes.getJSONObject(i);
                if (!row.getBoolean("deleted")) remote.put(row.getString("uuid"), AccountApi.readProof(row).digest);
            }
            long next = page.getLong("cursor");
            more = page.getBoolean("hasMore");
            assertTrue("Cursor must advance", !more || next > cursor);
            cursor = next;
        } while (more);
        assertEquals("Server contains exactly the 200 explicit uploads", 200, remote.size());
        for (int i = 0; i < ids.size(); i++) {
            Store.Session local = store.sessionByUuid(ids.get(i));
            assertNotNull(local);
            if (i < 200) {
                assertEquals("Archive content fingerprint differs", TripDigest.digest(local, store.exportEvents(local.id)), remote.get(ids.get(i)));
            } else {
                assertFalse("A private trip was uploaded", remote.containsKey(ids.get(i)));
            }
        }
        List<String> expected = new ArrayList<>(ids.subList(0, 200));
        assertEquals("200 UUID set fingerprints differ", fingerprint(expected), fingerprint(new ArrayList<>(remote.keySet())));
        Bundle result = new Bundle();
        result.putString("syntheticEvidence", "local=500 remote=200 private=300 digest=" + fingerprint(expected));
        InstrumentationRegistry.getInstrumentation().sendStatus(0, result);
    }

    private static String fingerprint(List<String> ids) throws Exception {
        Collections.sort(ids);
        MessageDigest digest = MessageDigest.getInstance("SHA-256");
        for (String id : ids) digest.update((id.toLowerCase(java.util.Locale.ROOT) + "\n").getBytes(StandardCharsets.UTF_8));
        StringBuilder out = new StringBuilder();
        for (byte value : digest.digest()) out.append(String.format(java.util.Locale.ROOT, "%02x", value & 255));
        return out.toString();
    }

    private static void removeOwnSessions(Store store, List<String> ids) {
        List<Long> local = new ArrayList<>();
        for (String id : ids) {
            Store.Session session = store.sessionByUuid(id);
            if (session != null) local.add(session.id);
        }
        if (!local.isEmpty()) assertEquals(local.size(), store.deleteSessions(local));
    }

    private static String required(Bundle args, String key) {
        String value = args.getString(key);
        assertNotNull("Missing argument: " + key, value);
        return value;
    }
}
