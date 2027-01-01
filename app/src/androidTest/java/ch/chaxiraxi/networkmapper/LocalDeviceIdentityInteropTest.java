package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.os.Bundle;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;

import java.io.File;
import java.io.FileOutputStream;
import java.util.List;
import java.util.UUID;

import okhttp3.MediaType;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.RequestBody;
import okhttp3.Response;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Synthetic device-link round-trip, opt-in on the isolated package and test server. */
@RunWith(AndroidJUnit4.class)
public class LocalDeviceIdentityInteropTest {
    private static final MediaType JSON = MediaType.get("application/json");
    private static final String WEB = "X-Network-Mapper-Web";

    @Test public void explicitDeviceLinkPreservesHistory() throws Exception {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Enable only against an isolated server", "true".equals(args.getString("interopEnabled")));
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assertEquals("ch.chaxiraxi.networkmapper.v01test", app.getPackageName());
        String base = AccountApi.baseAddress(required(args, "interopBaseUrl"));
        assertTrue(base.startsWith("https://127.0.0.1:") || base.startsWith("https://localhost:"));
        OkHttpClient client = LocalServerInteropTest.testClient(required(args, "tlsCertificate"));
        AccountApi api = new AccountApi(client);
        AccountApi.Login login = api.login(base, "alice", required(args, "alicePassword"));
        AccountApi.Login otherLogin = api.login(base, "bob", required(args, "bobPassword"));
        Settings.Credentials alice = new Settings.Credentials(base, login.token, login.identity, true);
        Settings.Credentials bob = new Settings.Credentials(base, otherLogin.token, otherLogin.identity, true);
        Store store = Store.get(app);
        assertTrue("The isolated package must have no sessions", store.syncSessions().isEmpty());
        String oldInstallation = UUID.randomUUID().toString();
        String resetInstallation = UUID.randomUUID().toString();
        String sameModelInstallation = UUID.randomUUID().toString();
        String unknownModelInstallation = UUID.randomUUID().toString();
        Store.Session fixture = new Store.Session();
        fixture.startedUtc = 1700000000000L;
        fixture.endedUtc = fixture.startedUtc + 2000;
        fixture.status = "completed";
        fixture.profile = "{}";
        Store.Event event = new Store.Event();
        event.utc = fixture.startedUtc;
        event.elapsedNanos = 1000000L;
        event.kind = "sample";
        event.json = "{\"synthetic\":42}";
        File archive = File.createTempFile("device-identity", ".zip", app.getCacheDir());
        boolean uploaded = false;
        try {
            store.importSession(fixture, List.of(event), false);
            Store.Session stored = store.sessionByUuid(fixture.uuid);
            assertNotNull(stored);
            try (FileOutputStream out = new FileOutputStream(archive)) {
                SessionArchiveWriter.write(out, List.of(stored), id -> store.events(id));
            }
            // An old client uploads with its installation UUID, preserving its historical identity.
            assertEquals(AccountApi.UploadResult.CREATED,
                    api.upload(alice, oldInstallation, fixture.uuid, archive));
            uploaded = true;
            assertEquals(oldInstallation, api.resolveDevice(alice, oldInstallation).id);
            assertNull("A reset installation is not linked by model", api.resolveDevice(alice, resetInstallation).id);
            assertNull("Another account cannot resolve the device", api.resolveDevice(bob, oldInstallation).id);

            JSONObject profile = new JSONObject().put("manufacturer", "Synthetic")
                    .put("model", "Same model").put("systemVersion", "test")
                    .put("firstInstallAtMs", 1700000000000L).put("uptimeMs", 12345L)
                    .put("profileObservedAtMs", 1700000012345L);
            assertEquals(oldInstallation, api.linkDevice(alice, resetInstallation, oldInstallation, profile).id);
            assertEquals(oldInstallation, api.resolveDevice(alice, resetInstallation).id);
            DeviceResolution sameModel = api.linkDevice(alice, sameModelInstallation, null, profile);
            assertEquals(sameModelInstallation, sameModel.id);
            assertNotEquals(oldInstallation, sameModel.id);
            JSONObject unknownProfile = new JSONObject().put("manufacturer", "").put("model", "")
                    .put("systemVersion", "").put("firstInstallAtMs", JSONObject.NULL)
                    .put("uptimeMs", JSONObject.NULL).put("profileObservedAtMs", JSONObject.NULL);
            assertEquals(unknownModelInstallation,
                    api.linkDevice(alice, unknownModelInstallation, null, unknownProfile).id);
            DeviceResolution catalogue = api.resolveDevice(alice, resetInstallation);
            assertNotNull(catalogue.find(oldInstallation));
            assertNotNull(catalogue.find(sameModelInstallation));
            assertNotNull(catalogue.find(unknownModelInstallation));
            try {
                api.linkDevice(bob, UUID.randomUUID().toString(), oldInstallation, profile);
                fail("Another account must not link Alice's device");
            } catch (AccountApi.Rejected expected) {
                assertEquals(404, expected.status);
            }

            assertEquals(1, store.deleteSessions(List.of(store.sessionByUuid(fixture.uuid).id)));
            TripSync sync = new TripSync(app, store, new Settings(app), api);
            TripSync.Report restored = sync.run(alice, resetInstallation, oldInstallation,
                    true, message -> { }, () -> false);
            assertEquals(restored.message(), 0, restored.failed);
            assertEquals(restored.message(), 1, restored.downloaded);
            Store.Session result = store.sessionByUuid(fixture.uuid);
            assertNotNull(result);
            assertEquals(42, store.events(result.id).get(0).data().getInt("synthetic"));
        } finally {
            Store.Session local = store.sessionByUuid(fixture.uuid);
            if (local != null) store.deleteSessions(List.of(local.id));
            assertNull(store.sessionByUuid(fixture.uuid));
            if (uploaded) deleteSyntheticTrip(client, base, required(args, "alicePassword"), fixture.uuid);
            api.logout(alice);
            api.logout(bob);
            assertTrue(!archive.exists() || archive.delete());
        }
    }

    static void deleteSyntheticTrip(OkHttpClient client, String base, String password, String uuid)
            throws Exception {
        deleteSyntheticTrip(client, base, "alice", password, uuid);
    }

    static void deleteSyntheticTrip(OkHttpClient client, String base, String username, String password, String uuid)
            throws Exception {
        JSONObject credentials = new JSONObject().put("username", username).put("password", password);
        Request login = new Request.Builder().url(base + "/api/v1/auth/login").header(WEB, "1")
                .post(RequestBody.create(credentials.toString(), JSON)).build();
        String cookie;
        try (Response response = client.newCall(login).execute()) {
            assertEquals(200, response.code());
            String header = response.header("Set-Cookie");
            assertNotNull(header);
            cookie = header.split(";", 2)[0];
        }
        Request delete = new Request.Builder().url(base + "/api/v1/trips/" + uuid).header(WEB, "1")
                .header("Cookie", cookie).delete(RequestBody.create("{\"confirm\":true}", JSON)).build();
        try (Response response = client.newCall(delete).execute()) {
            assertEquals(204, response.code());
        }
        Request logout = new Request.Builder().url(base + "/api/v1/auth/logout").header(WEB, "1")
                .header("Cookie", cookie).post(RequestBody.create(new byte[0], null)).build();
        try (Response response = client.newCall(logout).execute()) {
            assertEquals(204, response.code());
        }
    }

    private static String required(Bundle args, String name) {
        String value = args.getString(name);
        assertNotNull("Missing argument: " + name, value);
        return value;
    }
}
