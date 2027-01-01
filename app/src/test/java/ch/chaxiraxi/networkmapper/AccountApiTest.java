package ch.chaxiraxi.networkmapper;

import org.json.JSONObject;
import org.junit.Rule;
import org.junit.Test;
import org.junit.rules.TemporaryFolder;

import java.io.File;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.List;

import okhttp3.MediaType;
import okhttp3.OkHttpClient;
import okhttp3.Protocol;
import okhttp3.Request;
import okhttp3.Response;
import okhttp3.ResponseBody;
import okio.Buffer;

import static org.junit.Assert.*;

public class AccountApiTest {
    private static final String BASE = "https://measure.test/network-mapper";
    private static final String ACCOUNT = "10c14454-d39a-4b1e-b369-b91fd4d6f91d";
    private static final String TRIP = "3df0574d-a8a6-4f98-b574-d5e473638e41";
    private static final MediaType JSON = MediaType.get("application/json");
    private final List<Request> requests = new ArrayList<>();

    @Rule public final TemporaryFolder folder = new TemporaryFolder();

    @Test public void passwordLoginUsesJsonAndReturnsAccountAndSessionToken() throws Exception {
        AccountApi.Login login = simulate(200, identity().put("token", "session_opaque").toString())
                .login(BASE + "/", " alice ", " test password ");
        assertEquals(ACCOUNT, login.identity.id);
        assertEquals("alice", login.identity.username);
        assertEquals("session_opaque", login.token);
        Request request = requests.get(0);
        assertEquals(BASE + "/api/v1/auth/login", request.url().toString());
        assertEquals("POST", request.method());
        assertNull(request.header("Authorization"));
        JSONObject body = new JSONObject(readBody(request));
        assertEquals("alice", body.getString("username"));
        assertEquals(" test password ", body.getString("password"));
    }

    @Test public void personalTokenValidatesAccountAndConnectionErrorsCarryStatusOnly() throws Exception {
        AccountApi.Login login = simulate(200, identity().toString()).personalToken(BASE, " personal_opaque ");
        assertEquals("personal_opaque", login.token);
        assertEquals(ACCOUNT, login.identity.id);
        Request request = requests.get(0);
        assertEquals(BASE + "/api/v1/auth/me", request.url().toString());
        assertEquals("GET", request.method());
        assertEquals("Bearer personal_opaque", request.header("Authorization"));
        AccountApi.Rejected unauthorized = assertThrows(AccountApi.Rejected.class,
                () -> simulate(401, "untrusted error body").personalToken(BASE, "rejected"));
        assertEquals(401, unauthorized.status);
        assertEquals("HTTP 401", unauthorized.getMessage());
    }

    @Test public void uploadUsesZipAndDistinguishesRetryFromDivergence() throws Exception {
        File payload = folder.newFile();
        Files.writeString(payload.toPath(), "zip contents");
        Settings.Credentials credentials = credentials();
        String device = "48aa2a46-bcd4-4ff4-b45a-62b3546a8318";
        assertEquals(AccountApi.UploadResult.CREATED, simulate(201, acknowledgment("created"))
                .upload(credentials, device, TRIP, payload));
        assertEquals(AccountApi.UploadResult.ALREADY_EXISTS, simulate(200, acknowledgment("already_exists"))
                .upload(credentials, device, TRIP, payload));
        assertEquals(AccountApi.UploadResult.CONFLICT, simulate(409, acknowledgment("conflict"))
                .upload(credentials, device, TRIP, payload));
        Request request = requests.get(0);
        assertEquals(BASE + "/api/v1/trips", request.url().toString());
        assertEquals("Bearer session_opaque", request.header("Authorization"));
        assertEquals(device, request.header("X-Device-Id"));
        assertEquals("application/zip", request.body().contentType().toString());
        assertEquals("zip contents", readBody(request));
        assertThrows(AccountApi.BadReply.class, () -> simulate(201, acknowledgment("already_exists"))
                .upload(credentials, device, TRIP, payload));
        assertThrows(AccountApi.BadReply.class, () -> simulate(201, "{\"uuid\":\"" + ACCOUNT + "\",\"status\":\"created\"}")
                .upload(credentials, device, TRIP, payload));
    }

    @Test public void rejectsUnsafeBaseUrlsAndReportsMalformedResponses() {
        for (String input : List.of("http://measure.test", "https://user@measure.test",
                "https://measure.test?token=x", "https://measure.test/#fragment")) {
            assertThrows(IllegalArgumentException.class, () -> AccountApi.baseAddress(input));
        }
        assertThrows(IllegalArgumentException.class, () -> simulate(200, "{}").personalToken(BASE, "abc\nxyz"));
        assertThrows(AccountApi.BadReply.class, () -> simulate(200, "{}").personalToken(BASE, "abc"));
        assertThrows(AccountApi.BadReply.class, () -> simulate(200, " ".repeat(16385)).personalToken(BASE, "abc"));
    }

    @Test public void sessionLogoutUsesBearerAndRequiresConfirmation() throws Exception {
        simulate(204, "").logout(credentials());
        Request request = requests.get(0);
        assertEquals(BASE + "/api/v1/auth/logout", request.url().toString());
        assertEquals("POST", request.method());
        assertEquals("Bearer session_opaque", request.header("Authorization"));
        assertEquals("", readBody(request));
        assertThrows(AccountApi.Rejected.class, () -> simulate(302, "").logout(credentials()));
    }

    @Test public void syncUsesTheDeviceScopeAndKeepsTheCursor() throws Exception {
        String device = "48aa2a46-bcd4-4ff4-b45a-62b3546a8318";
        JSONObject page = simulate(200, "{\"version\":1,\"cursor\":210,\"changes\":[],\"hasMore\":false}")
                .syncPage(credentials(), device, 204);
        assertEquals(210, page.getLong("cursor"));
        Request request = requests.get(0);
        assertEquals(BASE + "/api/v1/sync?since=204", request.url().toString());
        assertEquals(device, request.header("X-Device-Id"));
        assertEquals("Bearer session_opaque", request.header("Authorization"));
    }

    @Test public void onlyExplicitDeletedStatusReturnsATombstoneProof() throws Exception {
        String device = "48aa2a46-bcd4-4ff4-b45a-62b3546a8318";
        String digest = "ab".repeat(32);
        File payload = folder.newFile();
        String body = new JSONObject().put("uuid", TRIP).put("status", "deleted")
                .put("revision", 221).put("digest", digest).toString();
        AccountApi.SyncAck deleted = simulate(410, body).syncUpload(credentials(), device, TRIP, payload);
        assertNull(deleted.result);
        assertEquals(221, deleted.proof.revision);
        assertEquals(digest, deleted.proof.digest);
        assertThrows(AccountApi.Rejected.class, () -> simulate(404, body).syncUpload(credentials(), device, TRIP, payload));
        assertThrows(AccountApi.BadReply.class, () -> simulate(410, body.replace(digest, "bad"))
                .syncUpload(credentials(), device, TRIP, payload));
    }

    private AccountApi simulate(int status, String body) {
        return new AccountApi(new OkHttpClient.Builder().addInterceptor(chain -> {
            requests.add(chain.request());
            return new Response.Builder().request(chain.request()).protocol(Protocol.HTTP_1_1)
                    .message("test response").code(status).body(ResponseBody.create(body, JSON)).build();
        }).build());
    }

    private static Settings.Credentials credentials() {
        return new Settings.Credentials(BASE, "session_opaque", new AccountApi.Identity(ACCOUNT, "alice"), true);
    }

    private static JSONObject identity() throws Exception {
        return new JSONObject().put("accountId", ACCOUNT).put("username", "alice");
    }

    private static String acknowledgment(String status) throws Exception {
        return new JSONObject().put("uuid", TRIP).put("status", status).toString();
    }

    private static String readBody(Request request) throws Exception {
        Buffer buffer = new Buffer();
        request.body().writeTo(buffer);
        return buffer.readUtf8();
    }
}
