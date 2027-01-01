package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.os.Bundle;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.util.ArrayList;
import java.util.List;

import okhttp3.MediaType;
import okhttp3.MultipartBody;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.RequestBody;
import okhttp3.Response;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Opt-in synthetic archive round-trip against a disposable server and isolated package. */
@RunWith(AndroidJUnit4.class)
public class LocalPortabilityInteropTest {
    private static final MediaType JSON = MediaType.get("application/json");
    private static final MediaType ZIP = MediaType.get("application/zip");
    private static final String WEB = "X-Network-Mapper-Web";

    @Test public void androidArchiveToWebAndBack() throws Exception {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Enable only against an isolated development instance",
                "true".equals(args.getString("interopEnabled")));
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assertEquals("ch.chaxiraxi.networkmapper.v01test", app.getPackageName());
        String base = AccountApi.baseAddress(required(args, "interopBaseUrl"));
        assertTrue("Use an adb reverse loopback endpoint", base.startsWith("https://127.0.0.1:")
                || base.startsWith("https://localhost:"));
        OkHttpClient client = LocalServerInteropTest.testClient(required(args, "tlsCertificate"));
        Store store = Store.get(app);
        assertTrue("The isolated package must contain no sessions", store.syncSessions().isEmpty());
        List<String> uuids = new ArrayList<>();
        String cookie = null;
        boolean imported = false;
        try {
            for (int i = 0; i < 2; i++) {
                Store.Session session = new Store.Session();
                session.startedUtc = 1700000000000L + i * 10000L;
                session.endedUtc = session.startedUtc + 2000;
                session.status = i == 0 ? "completed" : "interrupted";
                session.profile = "{}";
                Store.Event event = new Store.Event();
                event.utc = session.startedUtc;
                event.elapsedNanos = 1000000L;
                event.kind = "sample";
                event.json = new JSONObject().put("synthetic", i).toString();
                store.importSession(session, List.of(event), false);
                uuids.add(session.uuid);
            }
            List<Store.Session> sessions = new ArrayList<>();
            for (String uuid : uuids) sessions.add(store.sessionByUuid(uuid));
            ByteArrayOutputStream output = new ByteArrayOutputStream();
            SessionArchiveWriter.write(output, sessions, store::events);
            byte[] zip = output.toByteArray();

            JSONObject credentials = new JSONObject().put("username", "alice")
                    .put("password", required(args, "alicePassword"));
            Request login = new Request.Builder().url(base + "/api/v1/auth/login")
                    .header(WEB, "1").post(RequestBody.create(credentials.toString(), JSON)).build();
            try (Response response = client.newCall(login).execute()) {
                assertEquals(200, response.code());
                String header = response.header("Set-Cookie");
                assertNotNull(header);
                cookie = header.split(";", 2)[0];
            }
            Request preview = web(base, "/api/v1/portability/preview", cookie)
                    .post(RequestBody.create(zip, ZIP)).build();
            try (Response response = client.newCall(preview).execute()) {
                assertEquals(200, response.code());
                JSONObject result = new JSONObject(response.body().string());
                assertEquals(2, result.getJSONArray("trips").length());
            }
            RequestBody multipart = new MultipartBody.Builder().setType(MultipartBody.FORM)
                    .addFormDataPart("archive", "synthetic.zip", RequestBody.create(zip, ZIP))
                    .addFormDataPart("assignments", "{}").build();
            Request upload = web(base, "/api/v1/portability/import", cookie).post(multipart).build();
            try (Response response = client.newCall(upload).execute()) {
                assertEquals(200, response.code());
                JSONObject result = new JSONObject(response.body().string());
                assertEquals(2, result.getInt("imported"));
                imported = true;
            }
            try (Response response = client.newCall(upload).execute()) {
                assertEquals(200, response.code());
                JSONObject result = new JSONObject(response.body().string());
                assertEquals(2, result.getInt("unchanged"));
            }
            JSONArray selected = new JSONArray();
            for (String uuid : uuids) selected.put(uuid);
            JSONObject selection = new JSONObject().put("uuids", selected);
            Request export = web(base, "/api/v1/portability/export", cookie)
                    .post(RequestBody.create(selection.toString(), JSON)).build();
            byte[] roundtrip;
            try (Response response = client.newCall(export).execute()) {
                assertEquals(200, response.code());
                roundtrip = response.body().bytes();
            }
            List<Long> localIds = new ArrayList<>();
            for (String uuid : uuids) localIds.add(store.sessionByUuid(uuid).id);
            assertEquals(2, store.deleteSessions(localIds));
            try (SessionArchiveReader.Result parsed = SessionArchiveReader.read(
                    new ByteArrayInputStream(roundtrip), app.getCacheDir())) {
                assertTrue(parsed.errors.toString(), parsed.errors.isEmpty());
                assertEquals(2, parsed.candidates.size());
                for (SessionArchiveReader.Candidate candidate : parsed.candidates) {
                    assertTrue(uuids.contains(candidate.session.uuid));
                    List<Store.Event> events = new ArrayList<>();
                    for (Store.Event event : candidate.events) events.add(event);
                    assertEquals(1, events.size());
                    store.importSession(candidate.session, events, false);
                }
            }
            for (int i = 0; i < uuids.size(); i++) {
                Store.Session restored = store.sessionByUuid(uuids.get(i));
                assertNotNull(restored);
                assertEquals(i, store.events(restored.id).get(0).data().getInt("synthetic"));
            }
        } finally {
            for (String uuid : uuids) {
                Store.Session item = store.sessionByUuid(uuid);
                if (item != null) store.deleteSessions(List.of(item.id));
                assertNull(store.sessionByUuid(uuid));
            }
            if (cookie != null) {
                if (imported) {
                    for (String uuid : uuids) {
                        Request delete = web(base, "/api/v1/trips/" + uuid, cookie)
                                .delete(RequestBody.create("{\"confirm\":true}", JSON)).build();
                        try (Response response = client.newCall(delete).execute()) {
                            assertEquals("Synthetic server fixture cleanup", 204, response.code());
                        }
                    }
                }
                Request logout = web(base, "/api/v1/auth/logout", cookie)
                        .post(RequestBody.create(new byte[0], null)).build();
                try (Response response = client.newCall(logout).execute()) {
                    assertEquals(204, response.code());
                }
            }
        }
    }

    private static Request.Builder web(String base, String path, String cookie) {
        return new Request.Builder().url(base + path).header(WEB, "1").header("Cookie", cookie);
    }

    private static String required(Bundle args, String name) {
        String value = args.getString(name);
        assertNotNull("Missing argument: " + name, value);
        return value;
    }
}
