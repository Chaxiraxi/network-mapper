package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.content.ContextWrapper;
import android.content.SharedPreferences;
import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;
import org.junit.Test;
import org.junit.runner.RunWith;
import java.io.File;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;
import okhttp3.MediaType;
import okhttp3.OkHttpClient;
import okhttp3.Protocol;
import okhttp3.Request;
import okhttp3.Response;
import okhttp3.ResponseBody;
import okio.Buffer;
import okio.BufferedSource;
import okio.ForwardingSource;
import okio.Okio;
import static org.junit.Assert.*;

@RunWith(AndroidJUnit4.class)
public class MapTransferTest {
    @Test public void cancellationResumesWithValidatorAndInvalidFilePreservesInstalledMap() throws Exception {
        Context base = InstrumentationRegistry.getInstrumentation().getTargetContext();
        File directory = Files.createTempDirectory(base.getCacheDir().toPath(), "map-transfer-").toFile();
        String preferencesName = directory.getName();
        Context isolated = new ContextWrapper(base) {
            @Override public Context getApplicationContext() { return this; }
            @Override public File getFilesDir() { return directory; }
            @Override public SharedPreferences getSharedPreferences(String name, int mode) {
                return base.getSharedPreferences(preferencesName + name, mode);
            }
        };
        File installed = new File(directory, "switzerland.map");
        byte[] original = "installed-map-must-survive".getBytes(StandardCharsets.UTF_8);
        Files.write(installed.toPath(), original);
        CountDownLatch stalled = new CountDownLatch(1);
        CountDownLatch close = new CountDownLatch(1);
        AtomicInteger requests = new AtomicInteger();
        List<Request> seen = java.util.Collections.synchronizedList(new ArrayList<>());
        OkHttpClient client = new OkHttpClient.Builder().addInterceptor(chain -> {
            Request request = chain.request();
            seen.add(request);
            Response.Builder response = new Response.Builder().request(request).protocol(Protocol.HTTP_1_1).message("fixture")
                    .header("ETag", "\"revision-1\"");
            if (requests.getAndIncrement() == 0) {
                BufferedSource body = Okio.buffer(new ForwardingSource(new Buffer().write(new byte[8192])) {
                    boolean readOnce;
                    @Override public long read(Buffer sink, long byteCount) throws IOException {
                        if (!readOnce) { readOnce = true; return super.read(sink, byteCount); }
                        stalled.countDown();
                        try { if (!close.await(10, TimeUnit.SECONDS)) throw new IOException("Fixture read deadline exceeded"); }
                        catch (InterruptedException interrupted) { Thread.currentThread().interrupt(); }
                        throw new IOException("cancelled fixture");
                    }
                    @Override public void close() throws IOException { close.countDown(); super.close(); }
                });
                return response.code(200).body(new ResponseBody() {
                    @Override public MediaType contentType() { return MediaType.get("application/octet-stream"); }
                    @Override public long contentLength() { return 16384; }
                    @Override public BufferedSource source() { return body; }
                }).build();
            }
            return response.code(206).header("Content-Range", "bytes 8192-16383/16384")
                    .body(ResponseBody.create(new byte[8192], MediaType.get("application/octet-stream"))).build();
        }).build();
        MapTransfer transfer = new MapTransfer(isolated, "https://map-fixture.invalid/switzerland.map", client);
        try {
            assertTrue(transfer.start(null));
            assertTrue(stalled.await(5, TimeUnit.SECONDS));
            transfer.cancel();
            awaitStopped(transfer);
            assertEquals(8192, new File(directory, "switzerland.map.part").length());
            assertArrayEquals(original, Files.readAllBytes(installed.toPath()));
            assertTrue(transfer.start(null));
            awaitStopped(transfer);
            assertEquals(2, seen.size());
            assertEquals("bytes=8192-", seen.get(1).header("Range"));
            assertEquals("\"revision-1\"", seen.get(1).header("If-Range"));
            assertArrayEquals(original, Files.readAllBytes(installed.toPath()));
            assertFalse(new File(directory, "switzerland.map.part").exists());
        } finally {
            transfer.cancel();
            close.countDown();
            client.dispatcher().executorService().shutdownNow();
            client.connectionPool().evictAll();
            for (File file : directory.listFiles()) Files.deleteIfExists(file.toPath());
            Files.deleteIfExists(directory.toPath());
            base.getSharedPreferences(preferencesName + "map-transfer", Context.MODE_PRIVATE).edit().clear().commit();
        }
    }
    private void awaitStopped(MapTransfer transfer) throws Exception {
        long end = android.os.SystemClock.elapsedRealtime() + 5000;
        while (transfer.isBusy() && android.os.SystemClock.elapsedRealtime() < end) Thread.sleep(20);
        assertFalse("Le transfert doit libérer son état actif", transfer.isBusy());
    }
}
