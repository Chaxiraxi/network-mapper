package ch.chaxiraxi.networkmapper;

import androidx.test.ext.junit.runners.AndroidJUnit4;

import org.junit.Test;
import org.junit.runner.RunWith;

import java.util.Arrays;
import java.util.HashSet;
import java.util.Set;
import java.util.concurrent.TimeUnit;

import okhttp3.MediaType;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.RequestBody;
import okhttp3.Response;
import okhttp3.mockwebserver.MockResponse;
import okhttp3.mockwebserver.MockWebServer;
import okhttp3.mockwebserver.RecordedRequest;
import okhttp3.tls.HandshakeCertificates;
import okhttp3.tls.HeldCertificate;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Exercises the exact request builder and payload generator used by the engine. */
@RunWith(AndroidJUnit4.class)
public class TransferRequestPrivacyTest {
    @Test public void transferRequestsContainOnlyProtocolFieldsAndGeneratedBytes() throws Exception {
        assumeTrue("Only the isolated package may run this test", "ch.chaxiraxi.networkmapper.v01test".equals(
                androidx.test.platform.app.InstrumentationRegistry.getInstrumentation().getTargetContext().getPackageName()));
        HeldCertificate cert = new HeldCertificate.Builder().commonName("localhost")
                .addSubjectAlternativeName("localhost").build();
        HandshakeCertificates serverTls = new HandshakeCertificates.Builder().heldCertificate(cert).build();
        HandshakeCertificates clientTls = new HandshakeCertificates.Builder().addTrustedCertificate(cert.certificate()).build();
        MockWebServer server = new MockWebServer();
        server.setProtocols(java.util.Collections.singletonList(okhttp3.Protocol.HTTP_1_1));
        server.useHttps(serverTls.sslSocketFactory(), false);
        server.start();
        OkHttpClient client = new OkHttpClient.Builder().sslSocketFactory(clientTls.sslSocketFactory(), clientTls.trustManager())
                .protocols(java.util.Collections.singletonList(okhttp3.Protocol.HTTP_1_1))
                .callTimeout(3, TimeUnit.SECONDS).build();
        try {
            String base = server.url("/").toString();
            String test = "a1010000-0000-4000-8000-000000000001";
            byte[] payload = NetworkMeasurementEngine.uploadPayload();
            assertEquals(65536, payload.length);
            assertFalse("Each payload must be generated afresh", Arrays.equals(payload, NetworkMeasurementEngine.uploadPayload()));
            Request download = NetworkMeasurementEngine.transferRequest(base, "synthetic-token", test, 2, null);
            Request upload = NetworkMeasurementEngine.transferRequest(base, "synthetic-token", test, 3,
                    RequestBody.create(payload, MediaType.get("application/octet-stream")));
            server.enqueue(new MockResponse().setBody("synthetic"));
            server.enqueue(new MockResponse().setBody("{}"));
            try (Response response = client.newCall(download).execute()) { assertEquals(200, response.code()); }
            try (Response response = client.newCall(upload).execute()) { assertEquals(200, response.code()); }
            RecordedRequest read = server.takeRequest(1, TimeUnit.SECONDS);
            RecordedRequest write = server.takeRequest(1, TimeUnit.SECONDS);
            assertNotNull(read);
            assertNotNull(write);
            assertEquals("GET", read.getMethod());
            assertEquals("/v1/download?testId=" + test + "&streamId=2&durationMs=10000", read.getPath());
            assertEquals(0, read.getBodySize());
            assertEquals("POST", write.getMethod());
            assertEquals("/v1/upload?testId=" + test + "&streamId=3&warmupMs=2000", write.getPath());
            assertArrayEquals(payload, write.getBody().readByteArray());
            Set<String> allowed = new HashSet<>(Arrays.asList("host", "connection", "accept-encoding", "user-agent",
                    "authorization", "cache-control", "content-type", "content-length"));
            for (RecordedRequest request : new RecordedRequest[]{read, write}) {
                assertEquals("Bearer synthetic-token", request.getHeader("Authorization"));
                assertEquals("identity", request.getHeader("Accept-Encoding"));
                assertEquals("no-cache, no-store", request.getHeader("Cache-Control"));
                assertEquals("NetworkMapper-Android/" + BuildConfig.VERSION_NAME, request.getHeader("User-Agent"));
                for (String name : request.getHeaders().names()) {
                    assertTrue("Unexpected transfer header: " + name, allowed.contains(name.toLowerCase(java.util.Locale.ROOT)));
                }
            }
            assertEquals("application/octet-stream", write.getHeader("Content-Type"));
            assertEquals(2, server.getRequestCount());
        } finally {
            client.connectionPool().evictAll();
            client.dispatcher().executorService().shutdown();
            server.shutdown();
        }
    }
}
