package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.os.Bundle;
import android.os.SystemClock;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;

import java.io.InputStream;
import java.io.IOException;
import java.util.UUID;

import okhttp3.MediaType;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.RequestBody;
import okhttp3.Response;
import okio.BufferedSink;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Tiny bounded HTTPS transfers over ADB reverse, without GPS or mobile-network binding. */
@RunWith(AndroidJUnit4.class)
public class LocalThroughputWindowsInteropTest {
    @Test public void actualLoopbackDownloadAndUploadCounters() throws Exception {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Opt-in isolated interop", "true".equals(args.getString("interopEnabled")));
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assertEquals("ch.chaxiraxi.networkmapper.v01test", app.getPackageName());
        String base = AccountApi.baseAddress(args.getString("interopBaseUrl"));
        assertTrue(base.startsWith("https://127.0.0.1:") || base.startsWith("https://localhost:"));
        OkHttpClient client = LocalServerInteropTest.testClient(args.getString("tlsCertificate"));
        AccountApi api = new AccountApi(client);
        AccountApi.Login login = api.login(base, "alice", args.getString("alicePassword"));
        Settings.Credentials credentials = new Settings.Credentials(base, login.token, login.identity, true);
        String testId = UUID.randomUUID().toString();
        try {
            Request download = new Request.Builder().url(base + "/v1/download?testId=" + testId
                    + "&streamId=0&durationMs=1").header("Authorization", "Bearer " + login.token).build();
            ThroughputWindows received = new ThroughputWindows(2_000_000_000L, 10_000_000_000L);
            long count = 0;
            long measuredDownload = 0;
            try (Response response = client.newCall(download).execute()) {
                assertEquals(200, response.code());
                assertNotNull(response.body());
                try (InputStream input = response.body().byteStream()) {
                    byte[] chunk = new byte[4096];
                    int first = input.read(chunk);
                    assertTrue(first > 0);
                    long start = SystemClock.elapsedRealtimeNanos();
                    count += first;
                    received.record(0, first);
                    // Pace the test reader; no claim is made about actual sustained throughput.
                    Thread.sleep(2200);
                    int second = input.read(chunk);
                    assertTrue("The bounded response must retain bytes after warmup", second > 0);
                    count += second;
                    measuredDownload += second;
                    received.record(SystemClock.elapsedRealtimeNanos() - start, second);
                }
            }
            assertTrue("The local download must receive bytes", count > 0 && count <= 65536);
            JSONArray downWindows = received.rows();
            long downSum = 0;
            for (int i = 0; i < downWindows.length(); i++) downSum += downWindows.getJSONObject(i).getLong("receivedBytes");
            assertEquals(measuredDownload, downSum);

            RequestBody body = new RequestBody() {
                @Override public MediaType contentType() { return MediaType.get("application/octet-stream"); }
                @Override public boolean isOneShot() { return true; }
                @Override public void writeTo(BufferedSink sink) throws IOException {
                    byte[] block = new byte[1024];
                    sink.write(block); sink.flush();
                    try {
                        Thread.sleep(2200);
                        sink.write(block); sink.flush();
                        Thread.sleep(1200);
                        sink.write(block); sink.flush();
                    } catch (InterruptedException interrupted) {
                        Thread.currentThread().interrupt();
                        throw new IOException(interrupted);
                    }
                }
            };
            Request upload = new Request.Builder().url(base + "/v1/upload?testId=" + testId
                    + "&streamId=1&warmupMs=2000").header("Authorization", "Bearer " + login.token)
                    .post(body).build();
            try (Response response = client.newCall(upload).execute()) {
                assertEquals(200, response.code());
                assertNotNull(response.body());
                JSONObject flow = NetworkMeasurementEngine.decodeUploadAck(response.body().string(), testId, 1, 3072);
                assertEquals(3072, flow.getLong("bytes"));
                assertEquals(2048, flow.getLong("measuredBytes"));
                assertEquals("nuc", flow.getString("receiveWindowSource"));
                JSONArray windows = flow.getJSONArray("receiveWindows");
                long sumBytes = 0, sumDuration = 0;
                for (int i = 0; i < windows.length(); i++) {
                    JSONObject window = windows.getJSONObject(i);
                    sumBytes += window.getLong("receivedBytes");
                    sumDuration += window.getLong("durationNs");
                }
                assertEquals(flow.getLong("measuredBytes"), sumBytes);
                assertEquals(flow.getLong("measuredDurationNs"), sumDuration);
                assertFalse("A deliberately short transfer is not a complete speed test", flow.getBoolean("complete"));
            }
        } finally {
            api.logout(credentials);
        }
    }
}
