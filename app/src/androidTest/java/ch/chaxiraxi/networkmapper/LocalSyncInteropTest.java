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

import okhttp3.MediaType;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.RequestBody;
import okhttp3.Response;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Opt-in integration test for a disposable server and the isolated Android package only. */
@RunWith(AndroidJUnit4.class)
public class LocalSyncInteropTest {
    private static final MediaType JSON = MediaType.get("application/json");
    private static final String WEB = "X-Network-Mapper-Web";

    @Test public void fullAutomaticRestorationAndAccountWideTombstones() throws Exception {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Enable only against an isolated development instance", "true".equals(args.getString("interopEnabled")));
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assertEquals("ch.chaxiraxi.networkmapper.v01test", app.getPackageName());
        String base = AccountApi.baseAddress(required(args, "interopBaseUrl"));
        assertTrue("Use an adb reverse loopback endpoint", base.startsWith("https://127.0.0.1:") || base.startsWith("https://localhost:"));
        OkHttpClient client = LocalServerInteropTest.testClient(required(args, "tlsCertificate"));
        AccountApi api = new AccountApi(client);
        AccountApi.Login alice = api.login(base, "alice", required(args, "alicePassword"));
        AccountApi.Login bob = api.login(base, "bob", required(args, "bobPassword"));
        Settings.Credentials a = new Settings.Credentials(base, alice.token, alice.identity, true);
        Settings.Credentials b = new Settings.Credentials(base, bob.token, bob.identity, true);
        String firstDevice = UUID.randomUUID().toString(), secondDevice = UUID.randomUUID().toString();
        Store store = Store.get(app);
        assertTrue("The isolated test app must contain no existing sessions", store.syncSessions().isEmpty());
        TripSync sync = new TripSync(app, store, new Settings(app), api);
        List<String> uuids = new ArrayList<>();
        try {
            assertFalse(sync.automatic(alice.identity, base, firstDevice));
            for (int i = 0; i < 25; i++) uuids.add(fixture(store, i));
            Settings.Credentials unreachable = new Settings.Credentials("https://127.0.0.1:1", alice.token, alice.identity, true);
            try {
                sync.run(unreachable, firstDevice, true, message -> { });
                fail("A failed connection must not be reported as success");
            } catch (java.io.IOException expected) {
                assertEquals("An interrupted sync must preserve the local fixtures", 25, store.syncSessions().size());
            }
            TripSync.Report first = sync.run(a, firstDevice, true, message -> { });
            assertEquals(first.message(), 0, first.failed);
            assertEquals(first.message(), 25, first.uploaded);
            TripSync.Report repeat = sync.run(a, firstDevice, true, message -> { });
            assertEquals(repeat.message(), 0, repeat.failed);
            assertEquals(repeat.message(), 0, repeat.uploaded);
            assertEquals(25, countActive(api, a, firstDevice, uuids));
            assertEquals(0, countActive(api, b, firstDevice, uuids));
            assertEquals(0, countActive(api, a, secondDevice, uuids));

            sync.enableAutomatic(a, firstDevice);
            assertEquals(0, sync.run(a, firstDevice, false, message -> { }).failed);
            String locallyDeleted = uuids.get(0);
            List<Long> localIds = new ArrayList<>();
            for (String uuid : uuids) localIds.add(store.sessionByUuid(uuid).id);
            assertEquals(25, store.deleteSessions(localIds));
            assertEquals(0, sync.run(a, firstDevice, false, message -> { }).failed);
            for (String uuid : uuids) assertNull("Incremental sync respects local deletion", store.sessionByUuid(uuid));
            TripSync.Report restored = sync.run(a, firstDevice, true, message -> { });
            assertEquals(restored.message(), 0, restored.failed);
            assertEquals(restored.message(), 25, restored.downloaded);
            for (int i = 0; i < uuids.size(); i++) {
                Store.Session restoredItem = store.sessionByUuid(uuids.get(i));
                assertNotNull("Full sync restores local deletion", restoredItem);
                List<Store.Event> rows = store.events(restoredItem.id);
                assertEquals("All observations restored", 3, rows.size());
                assertEquals(i, rows.get(0).data().getInt("fixture"));
                assertEquals("connectivity", rows.get(1).kind);
                assertEquals("outage", rows.get(1).data().getString("state"));
                assertEquals("probe", rows.get(2).kind);
                assertEquals(42, rows.get(2).data().getInt("durationMs"));
            }
            Store.Session restoredSession = store.sessionByUuid(locallyDeleted);
            assertEquals(1700000000000L, restoredSession.startedUtc);
            assertEquals(1700000002000L, restoredSession.endedUtc);
            assertEquals("completed", restoredSession.status);
            assertEquals("{}", restoredSession.profile);
            List<Store.Event> restoredEvents = store.events(restoredSession.id);
            assertEquals(3, restoredEvents.size());
            assertEquals(1700000000000L, restoredEvents.get(0).utc);
            assertEquals(1000000L, restoredEvents.get(0).elapsedNanos);
            assertEquals("sample", restoredEvents.get(0).kind);
            assertEquals(0, restoredEvents.get(0).data().getInt("fixture"));

            String fresh = fixture(store, 25); uuids.add(fresh);
            TripSync.Report auto = sync.run(a, firstDevice, false, message -> { });
            assertEquals(auto.message(), 0, auto.failed);
            assertEquals(auto.message(), 1, auto.uploaded);

            String conflict = uuids.get(1);
            store.add(store.sessionByUuid(conflict).id, "sample", new JSONObject().put("fixture", "local divergence"));
            TripSync.Report reconciled = sync.run(a, firstDevice, true, message -> { });
            assertEquals(reconciled.message(), 0, reconciled.failed);
            assertTrue("Server version must replace changed local copy", reconciled.replaced > 0);
            assertEquals(3, store.events(store.sessionByUuid(conflict).id).size());

            String deleted = uuids.get(2);
            deleteOnWeb(client, base, required(args, "alicePassword"), deleted);
            sync.enableAutomatic(a, secondDevice);
            TripSync.Report removed = sync.run(a, secondDevice, false, message -> { });
            assertEquals(removed.message(), 0, removed.failed);
            assertNull("An identical imported copy without a second-device receipt must be removed", store.sessionByUuid(deleted));
            assertEquals(0, sync.run(a, firstDevice, true, message -> { }).failed);
            assertNull("Deleted trip must not resurrect", store.sessionByUuid(deleted));
            assertTrue("Deletion is visible to the account on the second device", containsDeleted(api.syncPage(a, secondDevice, 0), deleted));
            assertFalse("Deletion must not leak to another account", containsDeleted(api.syncPage(b, secondDevice, 0), deleted));

            String associated = uuids.get(3);
            store.add(store.sessionByUuid(associated).id, "sample", new JSONObject().put("fixture", "changed after receipt"));
            deleteOnWeb(client, base, required(args, "alicePassword"), associated);
            TripSync.Report removedChanged = sync.run(a, firstDevice, false, message -> { });
            assertEquals(removedChanged.message(), 0, removedChanged.failed);
            assertNull("An associated copy is deleted even after a local change", store.sessionByUuid(associated));

            Store.Session collision = new Store.Session();
            collision.uuid = deleted; collision.startedUtc = 1700001000000L;
            collision.endedUtc = collision.startedUtc + 2000; collision.status = "completed"; collision.profile = "{}";
            Store.Event distinct = new Store.Event();
            distinct.utc = collision.startedUtc; distinct.elapsedNanos = 1000000L;
            distinct.kind = "sample"; distinct.json = new JSONObject().put("fixture", "unrelated collision").toString();
            store.importSession(collision, List.of(distinct), false);
            String thirdDevice = UUID.randomUUID().toString();
            sync.enableAutomatic(a, thirdDevice);
            try {
                TripSync.Report collisionReport = sync.run(a, thirdDevice, false, message -> { });
                assertEquals(collisionReport.message(), 0, collisionReport.failed);
                assertTrue("Unassociated divergent UUID is blocked and reported", collisionReport.prevented > 0);
                assertNotNull("Unassociated divergent UUID must be preserved", store.sessionByUuid(deleted));
            } finally {
                sync.disableAutomatic(a, thirdDevice);
            }
        } finally {
            for (String uuid : uuids) {
                Store.Session session = store.sessionByUuid(uuid);
                if (session != null) store.deleteSessions(List.of(session.id));
            }
            sync.disableAutomatic(a, firstDevice);
            sync.disableAutomatic(a, secondDevice);
            api.logout(a);
            api.logout(b);
        }
    }

    private static String fixture(Store store, int index) throws Exception {
        Store.Session session = new Store.Session();
        session.startedUtc = 1700000000000L + index * 10000L;
        session.endedUtc = session.startedUtc + 2000;
        session.status = index % 2 == 0 ? "completed" : "interrupted";
        session.profile = "{}";
        Store.Event event = new Store.Event();
        event.utc = session.startedUtc; event.elapsedNanos = 1000000L;
        event.kind = "sample";
        event.json = index == 2 ? "{\"fixture\":2,\"decimal\":1.0,\"exponent\":1e2,\"negativeZero\":-0.0,\"text\":\"😀<>&\\u2028\"}"
                : new JSONObject().put("fixture", index).toString();
        Store.Event connectivity = new Store.Event();
        connectivity.utc = session.startedUtc + 1000; connectivity.elapsedNanos = 1001000000L;
        connectivity.kind = "connectivity"; connectivity.json = new JSONObject().put("state", "outage").toString();
        Store.Event probe = new Store.Event();
        probe.utc = session.startedUtc + 2000; probe.elapsedNanos = 2001000000L;
        probe.kind = "probe"; probe.json = new JSONObject().put("durationMs", 42).toString();
        store.importSession(session, List.of(event, connectivity, probe), false);
        return session.uuid;
    }

    private static int countActive(AccountApi api, Settings.Credentials credentials, String device, List<String> uuids) throws Exception {
        JSONObject page = api.syncPage(credentials, device, 0);
        JSONArray changes = page.getJSONArray("changes"); int count = 0;
        for (int i = 0; i < changes.length(); i++) {
            JSONObject change = changes.getJSONObject(i);
            if (!change.getBoolean("deleted") && uuids.contains(change.getString("uuid"))) count++;
        }
        assertFalse("Fixture fits in one page", page.getBoolean("hasMore"));
        return count;
    }

    private static boolean containsDeleted(JSONObject page, String uuid) throws Exception {
        JSONArray changes = page.getJSONArray("changes");
        for (int i = 0; i < changes.length(); i++) {
            JSONObject change = changes.getJSONObject(i);
            if (uuid.equals(change.getString("uuid")) && change.getBoolean("deleted")) return true;
        }
        return false;
    }

    private static void deleteOnWeb(OkHttpClient client, String base, String password, String uuid) throws Exception {
        Request login = new Request.Builder().url(base + "/api/v1/auth/login").header(WEB, "1")
                .post(RequestBody.create(new JSONObject().put("username", "alice").put("password", password).toString(), JSON)).build();
        String cookie;
        try (Response response = client.newCall(login).execute()) {
            assertEquals(200, response.code());
            String header = response.header("Set-Cookie"); assertNotNull(header);
            cookie = header.split(";", 2)[0];
        }
        Request delete = new Request.Builder().url(base + "/api/v1/trips/" + uuid).header(WEB, "1")
                .header("Cookie", cookie).delete(RequestBody.create("{\"confirm\":true}", JSON)).build();
        try (Response response = client.newCall(delete).execute()) { assertEquals(204, response.code()); }
        Request logout = new Request.Builder().url(base + "/api/v1/auth/logout").header(WEB, "1")
                .header("Cookie", cookie).post(RequestBody.create(new byte[0], null)).build();
        try (Response response = client.newCall(logout).execute()) { assertEquals(204, response.code()); }
    }

    private static String required(Bundle args, String name) {
        String value = args.getString(name); assertNotNull("Missing argument: " + name, value); return value;
    }
}
