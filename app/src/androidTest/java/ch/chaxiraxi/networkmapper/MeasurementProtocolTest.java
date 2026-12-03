package ch.chaxiraxi.networkmapper;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import java.util.concurrent.TimeUnit;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.RequestBody;
import okhttp3.MediaType;
import okhttp3.Response;
import okhttp3.mockwebserver.MockResponse;
import okhttp3.mockwebserver.MockWebServer;
import okhttp3.mockwebserver.RecordedRequest;
import okhttp3.tls.HandshakeCertificates;
import okhttp3.tls.HeldCertificate;
import static org.junit.Assert.*;

@RunWith(AndroidJUnit4.class)
public class MeasurementProtocolTest {
    private MockWebServer server;
    private OkHttpClient client;

    @Before public void prepareHttpsEndpoint() throws Exception {
        HeldCertificate certificate = new HeldCertificate.Builder().commonName("localhost")
                .addSubjectAlternativeName("localhost").build();
        HandshakeCertificates serverTls = new HandshakeCertificates.Builder().heldCertificate(certificate).build();
        HandshakeCertificates clientTls = new HandshakeCertificates.Builder().addTrustedCertificate(certificate.certificate()).build();
        server = new MockWebServer();
        server.setProtocols(java.util.Collections.singletonList(okhttp3.Protocol.HTTP_1_1));
        server.useHttps(serverTls.sslSocketFactory(), false);
        server.start();
        client = new OkHttpClient.Builder().sslSocketFactory(clientTls.sslSocketFactory(), clientTls.trustManager())
                .protocols(java.util.Collections.singletonList(okhttp3.Protocol.HTTP_1_1))
                .retryOnConnectionFailure(false).followRedirects(false).followSslRedirects(false)
                .callTimeout(2, TimeUnit.SECONDS).build();
    }

    @After public void closeEndpoint() throws Exception {
        client.connectionPool().evictAll();
        client.dispatcher().executorService().shutdown();
        server.shutdown();
    }

    private JSONObject probe(String name, int expected, String body, boolean nuc) {
        NetworkMeasurementEngine.ProbeTarget target = new NetworkMeasurementEngine.ProbeTarget(
                name, server.url("/v1/ping").toString(), expected, body, nuc);
        return NetworkMeasurementEngine.executeProbe(client, target, 123, new JSONObject(), "idle", "test-secret");
    }

    @Test public void acceptsChunkedExpectedBodyAndTracksActualHttpsTiming() throws Exception {
        server.enqueue(new MockResponse().setChunkedBody("success\n", 2));
        JSONObject result = probe("mozilla", 200, "success", false);
        assertTrue(result.toString(), result.getBoolean("success"));
        assertTrue(result.getBoolean("transportOk"));
        assertEquals(123, result.getLong("networkHandle"));
        assertFalse(result.getBoolean("reusedConnection"));
        assertTrue(result.getDouble("tlsMs") >= 0);
        assertTrue(result.getLong("attemptEndElapsedMs") >= result.getLong("attemptStartElapsedMs"));
        assertEquals(1, server.getRequestCount());
    }

    @Test public void errorStatusIsReachableAndCarriesBearerOnlyForNuc() throws Exception {
        server.enqueue(new MockResponse().setResponseCode(401));
        JSONObject result = probe("nuc", 204, "", true);
        assertFalse(result.getBoolean("success"));
        assertTrue(result.getBoolean("transportOk"));
        assertEquals(401, result.getInt("status"));
        RecordedRequest request = server.takeRequest(1, TimeUnit.SECONDS);
        assertNotNull(request);
        assertEquals("Bearer test-secret", request.getHeader("Authorization"));
        server.enqueue(new MockResponse().setResponseCode(204));
        assertTrue(probe("google", 204, "", false).getBoolean("success"));
        assertNull(server.takeRequest(1, TimeUnit.SECONDS).getHeader("Authorization"));
    }

    @Test public void wrongBodyAndRedirectRemainFailuresWithoutAutomaticFollowup() throws Exception {
        server.enqueue(new MockResponse().setBody("different"));
        assertFalse(probe("mozilla", 200, "success", false).getBoolean("success"));
        server.enqueue(new MockResponse().setResponseCode(302).addHeader("Location", server.url("/other")));
        JSONObject redirected = probe("google", 204, "", false);
        assertEquals(302, redirected.getInt("status"));
        assertTrue(redirected.getBoolean("transportOk"));
        assertFalse(redirected.getBoolean("success"));
        assertEquals(2, server.getRequestCount());
    }

    @Test public void hungResponseReturnsBoundedFailureAndNoRetry() throws Exception {
        client = client.newBuilder().callTimeout(200, TimeUnit.MILLISECONDS).build();
        server.enqueue(new MockResponse().setHeadersDelay(1, TimeUnit.SECONDS).setResponseCode(204));
        long started = android.os.SystemClock.elapsedRealtime();
        JSONObject result = probe("google", 204, "", false);
        assertFalse(result.getBoolean("success"));
        assertFalse(result.getBoolean("transportOk"));
        assertTrue(result.has("error"));
        assertTrue(android.os.SystemClock.elapsedRealtime() - started < 1500);
        assertEquals(1, server.getRequestCount());
    }

    @Test public void uploadUsesConfirmedCountersFromActualJsonResponse() throws Exception {
        String responseJson = "{\"testId\":\"test\",\"streamId\":2,\"receivedBytes\":100000,"
                + "\"measuredBytes\":80000,\"receiveDurationNs\":10000000000,"
                + "\"measuredDurationNs\":8000000000,\"complete\":true}";
        server.enqueue(new MockResponse().setChunkedBody(responseJson, 17));
        byte[] payload = new byte[100000];
        try (Response response = client.newCall(new Request.Builder().url(server.url("/v1/upload"))
                .post(RequestBody.create(payload, MediaType.get("application/octet-stream"))).build()).execute()) {
            JSONObject decoded = NetworkMeasurementEngine.decodeUploadAck(response.body().string(), "test", 2, payload.length);
            assertTrue(decoded.getBoolean("complete"));
            assertEquals(0.08, decoded.getDouble("mbps"), 0.000001);
            assertEquals(80000, decoded.getLong("measuredBytes"));
        }
        assertEquals(payload.length, server.takeRequest(1, TimeUnit.SECONDS).getBodySize());
    }

    @Test public void rejectsMismatchedOrInflatedUploadAcknowledgement() throws Exception {
        String ack = "{\"testId\":\"test\",\"streamId\":2,\"receivedBytes\":101,"
                + "\"measuredBytes\":80,\"receiveDurationNs\":10000000000,"
                + "\"measuredDurationNs\":8000000000,\"complete\":true}";
        try {
            NetworkMeasurementEngine.decodeUploadAck(ack, "test", 2, 100);
            fail("An impossible delivered byte count must be rejected");
        } catch (java.io.IOException expected) { assertNotNull(expected.getMessage()); }
        try {
            NetworkMeasurementEngine.decodeUploadAck(ack, "other-test", 2, 101);
            fail("An acknowledgement from another test must be rejected");
        } catch (java.io.IOException expected) { assertNotNull(expected.getMessage()); }
    }
}
