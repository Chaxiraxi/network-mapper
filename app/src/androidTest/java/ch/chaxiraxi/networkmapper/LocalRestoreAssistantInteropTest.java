package ch.chaxiraxi.networkmapper;

import android.app.job.JobScheduler;
import android.content.Context;
import android.os.Bundle;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.util.ArrayList;
import java.util.List;
import java.util.UUID;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.zip.ZipEntry;
import java.util.zip.ZipInputStream;

import okhttp3.OkHttpClient;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Opt-in round trip using synthetic data, the isolated package and a loopback test server. */
@RunWith(AndroidJUnit4.class)
public class LocalRestoreAssistantInteropTest {
    @Test public void previewCancellationAndResumeUseReadsOnly() throws Exception {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Opt-in isolated interop", "true".equals(args.getString("interopEnabled")));
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assertEquals("ch.chaxiraxi.networkmapper.v01test", app.getPackageName());
        String base = AccountApi.baseAddress(required(args, "interopBaseUrl"));
        assertTrue(base.startsWith("https://127.0.0.1:") || base.startsWith("https://localhost:"));
        AtomicInteger writes = new AtomicInteger();
        OkHttpClient client = LocalServerInteropTest.testClient(required(args, "tlsCertificate"))
                .newBuilder().addInterceptor(chain -> {
                    if (!chain.request().method().equals("GET")
                            && chain.request().url().encodedPath().startsWith("/api/v1/trips")) {
                        writes.incrementAndGet();
                    }
                    return chain.proceed(chain.request());
                }).build();
        AccountApi api = new AccountApi(client);
        String password = required(args, "alicePassword");
        AccountApi.Login login = api.login(base, "alice", password);
        Settings.Credentials credentials = new Settings.Credentials(base, login.token, login.identity, true);
        Store store = Store.get(app);
        assertTrue("Isolated package must contain no pre-existing sessions", store.syncSessions().isEmpty());
        String oldDevice = UUID.randomUUID().toString();
        String newInstallation = UUID.randomUUID().toString();
        ArrayList<String> uploaded = new ArrayList<>();
        ArrayList<String> created = new ArrayList<>();
        ArrayList<File> archives = new ArrayList<>();
        long zipBytes = 0;
        long unpackedBytes = 0;
        try {
            for (int i = 0; i < 2; i++) {
                Store.Session fixture = new Store.Session();
                fixture.startedUtc = 1700000000000L + 10000L * i;
                fixture.endedUtc = fixture.startedUtc + 2000;
                fixture.status = "completed";
                fixture.profile = "{}";
                Store.Event event = new Store.Event();
                event.utc = fixture.startedUtc;
                event.elapsedNanos = 1000000L;
                event.kind = "sample";
                event.json = "{\"synthetic\":" + i + "}";
                store.importSession(fixture, List.of(event), false);
                created.add(fixture.uuid);
                Store.Session stored = store.sessionByUuid(fixture.uuid);
                assertNotNull(stored);
                File archive = File.createTempFile("restore-assistant", ".zip", app.getCacheDir());
                archives.add(archive);
                try (FileOutputStream out = new FileOutputStream(archive)) {
                    SessionArchiveWriter.write(out, List.of(stored), id -> store.events(id));
                }
                zipBytes += archive.length();
                try (ZipInputStream zip = new ZipInputStream(new FileInputStream(archive))) {
                    ZipEntry entry;
                    byte[] buffer = new byte[4096];
                    while ((entry = zip.getNextEntry()) != null) {
                        int count;
                        while ((count = zip.read(buffer)) != -1) unpackedBytes += count;
                    }
                }
                assertEquals(AccountApi.UploadResult.CREATED,
                        api.upload(credentials, oldDevice, fixture.uuid, archive));
                uploaded.add(fixture.uuid);
            }
            assertEquals(oldDevice, api.linkDevice(credentials, newInstallation, oldDevice, new JSONObject()).id);
            TripSync sync = new TripSync(app, store, new Settings(app), api);
            TripSync.RestoreEstimate zero = sync.estimateMissing(credentials, newInstallation, oldDevice,
                    new RestoreCancellation());
            assertEquals(0, zero.missing);
            for (String uuid : uploaded) {
                assertEquals(1, store.deleteSessions(List.of(store.sessionByUuid(uuid).id)));
            }
            int writesBefore = writes.get();
            TripSync.RestoreEstimate estimate = sync.estimateMissing(credentials, newInstallation, oldDevice,
                    new RestoreCancellation());
            assertEquals(2, estimate.missing);
            assertEquals(zipBytes, estimate.bytes);
            assertEquals(unpackedBytes, estimate.unpackedBytes);
            assertEquals(0, estimate.unknown);
            assertEquals(0, estimate.unknownUnpacked);

            Settings.Credentials offline = new Settings.Credentials("https://127.0.0.1:1", login.token, login.identity, true);
            try {
                sync.estimateMissing(offline, newInstallation, oldDevice, new RestoreCancellation());
                fail("An unreachable server must not look like an empty preview");
            } catch (java.io.IOException expected) {
                for (String uuid : uploaded) assertNull(store.sessionByUuid(uuid));
            }

            RestoreCancellation cancel = new RestoreCancellation();
            TripSync.RestoreReport interrupted = sync.restoreMissing(credentials, newInstallation, oldDevice,
                    estimate, cancel, message -> cancel.cancel());
            assertTrue(interrupted.interrupted);
            TripSync.RestoreEstimate remaining = sync.estimateMissing(credentials, newInstallation, oldDevice,
                    new RestoreCancellation());
            assertEquals(2, remaining.missing);
            RestoreCancellation afterFirst = new RestoreCancellation();
            AtomicInteger started = new AtomicInteger();
            TripSync.RestoreReport partiallyRestored = sync.restoreMissing(credentials, newInstallation, oldDevice,
                    remaining, afterFirst, message -> {
                        if (started.incrementAndGet() == 2) afterFirst.cancel();
                    });
            assertTrue(partiallyRestored.interrupted);
            assertEquals(1, partiallyRestored.counts.downloaded);
            remaining = sync.estimateMissing(credentials, newInstallation, oldDevice, new RestoreCancellation());
            assertEquals(1, remaining.missing);
            AtomicInteger progress = new AtomicInteger();
            TripSync.RestoreReport restored = sync.restoreMissing(credentials, newInstallation, oldDevice,
                    remaining, new RestoreCancellation(), message -> progress.incrementAndGet());
            assertEquals(restored.message(), 0, restored.counts.failed);
            assertEquals(1, restored.counts.downloaded);
            assertEquals(1, progress.get());
            assertEquals(0, sync.estimateMissing(credentials, newInstallation, oldDevice,
                    new RestoreCancellation()).missing);
            assertEquals("Preview and restoration must not upload trips", writesBefore, writes.get());
            for (String uuid : uploaded) {
                assertEquals(1, store.events(store.sessionByUuid(uuid).id).size());
            }
        } finally {
            for (String uuid : created) {
                Store.Session local = store.sessionByUuid(uuid);
                if (local != null) store.deleteSessions(List.of(local.id));
            }
            for (String uuid : uploaded) {
                LocalDeviceIdentityInteropTest.deleteSyntheticTrip(client, base, password, uuid);
            }
            api.logout(credentials);
            for (File archive : archives) assertTrue(!archive.exists() || archive.delete());
        }
    }

    @Test public void schedulerActivationAndDeactivationAffectOnlyIsolatedPackage() {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Opt-in isolated interop", "true".equals(args.getString("interopEnabled")));
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assertEquals("ch.chaxiraxi.networkmapper.v01test", app.getPackageName());
        JobScheduler jobs = app.getSystemService(JobScheduler.class);
        assertNull("Do not replace an existing periodic job", jobs.getPendingJob(300));
        assertNull("Do not replace an existing immediate job", jobs.getPendingJob(301));
        try {
            SyncJob.configure(app, true);
            assertNotNull(jobs.getPendingJob(300));
            assertNotNull(jobs.getPendingJob(301));
        } finally {
            SyncJob.configure(app, false);
        }
        assertNull(jobs.getPendingJob(300));
        assertNull(jobs.getPendingJob(301));
    }

    private static String required(Bundle args, String name) {
        String value = args.getString(name);
        assertNotNull("Missing argument: " + name, value);
        return value;
    }
}
