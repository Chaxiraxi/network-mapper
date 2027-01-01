package ch.chaxiraxi.networkmapper;

import android.os.Bundle;
import android.util.Base64;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.security.KeyStore;
import java.security.cert.Certificate;
import java.security.cert.CertificateFactory;
import java.util.List;
import java.util.UUID;
import java.util.concurrent.TimeUnit;

import javax.net.ssl.SSLContext;
import javax.net.ssl.TrustManagerFactory;
import javax.net.ssl.X509TrustManager;

import okhttp3.HttpUrl;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.Response;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

@RunWith(AndroidJUnit4.class)
public class LocalServerInteropTest {
    @Test public void closedTripIsIdempotentAndAccountsAreSeparate() throws Exception {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Enable only against an isolated local development instance",
                "true".equals(args.getString("interopEnabled")));
        android.content.Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assertEquals("ch.chaxiraxi.networkmapper.v01test", app.getPackageName());
        String base = AccountApi.baseAddress(required(args, "interopBaseUrl"));
        String host = HttpUrl.get(base).host();
        assertTrue("Use an adb reverse loopback endpoint", host.equals("localhost") || host.equals("127.0.0.1"));
        OkHttpClient client = testClient(required(args, "tlsCertificate"));
        AccountApi api = new AccountApi(client);
        AccountApi.Login alice = api.login(base, "alice", required(args, "alicePassword"));
        Settings.Credentials a = credentials(base, alice);
        try {
            AccountApi.Login bob = api.login(base, "bob", required(args, "bobPassword"));
            Settings.Credentials b = credentials(base, bob);
            try {
                assertNotEquals(alice.identity.id, bob.identity.id);
                checkCapabilities(client, base, a.token);
                String personalToken = args.getString("alicePersonalToken");
                if (personalToken != null) {
                    AccountApi.Login owner = api.personalToken(base, personalToken);
                    assertEquals(alice.identity.id, owner.identity.id);
                    checkCapabilities(client, base, owner.token);
                }
                verifyTrip(client, api, a, b, app.getCacheDir(), "completed");
                verifyTrip(client, api, a, b, app.getCacheDir(), "interrupted");
            } finally {
                api.logout(b);
            }
        } finally {
            api.logout(a);
        }
        try (Response response = client.newCall(request(base + "/api/v1/auth/me", a.token)).execute()) {
            assertEquals(401, response.code());
        }
    }

    private static void verifyTrip(OkHttpClient client, AccountApi api, Settings.Credentials a,
                                   Settings.Credentials b, File cache, String status) throws Exception {
        Store.Session session = new Store.Session();
        session.id = 42;
        session.status = status;
        session.startedUtc = 1700000000000L;
        session.endedUtc = session.startedUtc + 2000;
        session.profile = "{}";
        List<Store.Event> observations = List.of(sample(session, 0, "no_cellular"),
                sample(session, 1, "online"), sample(session, 2, "online"));
        String device = UUID.randomUUID().toString();
        File zip = File.createTempFile("interop-trip-", ".zip", cache);
        try {
            try (FileOutputStream out = new FileOutputStream(zip)) {
                SessionArchiveWriter.write(out, List.of(session), id -> observations);
            }
            assertEquals(AccountApi.UploadResult.CREATED, api.upload(a, device, session.uuid, zip));
            assertEquals(AccountApi.UploadResult.ALREADY_EXISTS, api.upload(a, device, session.uuid, zip));
            session.status = status.equals("completed") ? "interrupted" : "completed";
            try (FileOutputStream out = new FileOutputStream(zip)) {
                SessionArchiveWriter.write(out, List.of(session), id -> observations);
            }
            assertEquals(AccountApi.UploadResult.CONFLICT, api.upload(a, device, session.uuid, zip));
            String detail = a.baseUrl + "/api/v1/trips/" + session.uuid;
            try (Response response = client.newCall(request(detail, a.token)).execute()) {
                assertEquals(200, response.code());
                JSONObject trip = new JSONObject(response.body().string());
                assertEquals(session.uuid, trip.getString("uuid"));
                assertEquals(status, trip.getString("status"));
                assertEquals(2000, trip.getLong("observedMs"));
                assertEquals(1000, trip.getLong("outageMs"));
                assertEquals(1, trip.getInt("outageCount"));
                assertEquals(3, trip.getJSONArray("points").length());
            }
            try (Response response = client.newCall(request(detail, b.token)).execute()) {
                assertEquals(404, response.code());
            }
            try (Response response = client.newCall(request(a.baseUrl + "/api/v1/trips", b.token)).execute()) {
                assertEquals(200, response.code());
                assertFalse(response.body().string().contains(session.uuid));
            }
            try (Response response = client.newCall(new Request.Builder().url(detail).build()).execute()) {
                assertEquals(401, response.code());
            }
        } finally {
            assertTrue("Delete the temporary ZIP", zip.delete());
        }
    }

    private static Store.Event sample(Store.Session session, long second, String state) throws Exception {
        Store.Event event = new Store.Event();
        event.id = second + 1;
        event.sessionId = session.id;
        event.utc = session.startedUtc + second * 1000;
        event.elapsedNanos = second * 1_000_000_000;
        event.kind = "sample";
        event.json = new JSONObject().put("latitude", 46.8 + second * 0.001)
                .put("longitude", 6.6).put("accuracy", 5).put("status", state).toString();
        return event;
    }

    private static void checkCapabilities(OkHttpClient client, String base, String token) throws Exception {
        try (Response response = client.newCall(request(base + "/v1/capabilities", token)).execute()) {
            assertEquals(200, response.code());
            JSONObject capabilities = new JSONObject(response.body().string());
            assertEquals(1, capabilities.getInt("apiVersion"));
            assertTrue(capabilities.getInt("maxParallelStreams") >= 4);
            assertTrue(capabilities.getInt("maxDurationMs") >= 10000);
            assertTrue(capabilities.getBoolean("streamingUpload"));
        }
    }

    private static Settings.Credentials credentials(String base, AccountApi.Login login) {
        return new Settings.Credentials(base, login.token, login.identity, true);
    }

    private static Request request(String url, String token) {
        return new Request.Builder().url(url).header("Authorization", "Bearer " + token).build();
    }

    private static String required(Bundle args, String name) {
        String value = args.getString(name);
        assertNotNull("Missing instrumentation argument: " + name, value);
        return value;
    }

    static OkHttpClient testClient(String publicCertificate) throws Exception {
        CertificateFactory factory = CertificateFactory.getInstance("X.509");
        Certificate certificate = factory.generateCertificate(new ByteArrayInputStream(
                Base64.decode(publicCertificate, Base64.DEFAULT)));
        KeyStore anchors = KeyStore.getInstance(KeyStore.getDefaultType());
        anchors.load(null, null);
        anchors.setCertificateEntry("network-mapper-local-server", certificate);
        TrustManagerFactory validation = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());
        validation.init(anchors);
        X509TrustManager trust = (X509TrustManager) validation.getTrustManagers()[0];
        SSLContext tls = SSLContext.getInstance("TLS");
        tls.init(null, new X509TrustManager[]{trust}, null);
        return new OkHttpClient.Builder().sslSocketFactory(tls.getSocketFactory(), trust)
                .callTimeout(30, TimeUnit.SECONDS).retryOnConnectionFailure(false)
                .followRedirects(false).followSslRedirects(false).build();
    }
}
