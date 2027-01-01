package ch.chaxiraxi.networkmapper;

import android.Manifest;
import android.app.Activity;
import android.app.Application;
import android.app.Instrumentation;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.os.SystemClock;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.junit.Test;
import org.junit.runner.RunWith;

import java.util.LinkedHashMap;
import java.util.Map;
import java.util.function.BooleanSupplier;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Opt-in service lifecycle check on the isolated package, without NUC or synchronization. */
@RunWith(AndroidJUnit4.class)
public class RecordingServiceTest {
    private static final String ISOLATED_PACKAGE = "ch.chaxiraxi.networkmapper.v01test";

    @Test public void recordingPersistsSamplesAndRepeatedStartRemainsIdempotent() throws Exception {
        Instrumentation instrumentation = InstrumentationRegistry.getInstrumentation();
        Context context = instrumentation.getTargetContext();
        requireIsolatedSettings(context);
        assumeTrue("Requires isolatedRecordingTest=true",
                "true".equals(InstrumentationRegistry.getArguments().getString("isolatedRecordingTest")));
        assumeTrue("Grant location to the isolated package before running this test",
                context.checkSelfPermission(Manifest.permission.ACCESS_COARSE_LOCATION) == PackageManager.PERMISSION_GRANTED);
        assertFalse("Disable automatic stopping for this lifecycle test", new Settings(context).stationaryPolicy().autoStop);

        Store store = Store.get(context);
        assertFalse("Keep the app idle before this test", RecordingService.isRunning());
        assertEquals("The test won't adopt an existing trip", 0, store.activeSessionId());
        Map<Long, String> existing = new LinkedHashMap<>();
        for (Store.Session session : store.sessions()) existing.put(session.id, session.uuid);
        Map<Long, String> owned = new LinkedHashMap<>();
        Activity activity = instrumentation.startActivitySync(
                new Intent(context, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        Intent start = new Intent(context, RecordingService.class).setAction(RecordingService.ACTION_START);
        int issued = 0;
        long startedAt = System.currentTimeMillis();
        try {
            instrumentation.waitForIdleSync();
            assertEquals("The test won't adopt an existing trip", 0, store.activeSessionId());
            issued++;
            context.startForegroundService(start);
            await("Service should enter a session", () -> RecordingService.currentSessionId > 0);
            long id = RecordingService.currentSessionId;
            remember(store, id, startedAt, existing, owned);

            context.startForegroundService(start);
            await("The foreground service should persist periodic observations",
                    () -> store.events(id).stream().filter(event -> "sample".equals(event.kind)).count() >= 2);
            assertEquals("Second start should retain the session", id, RecordingService.currentSessionId);
            assertTrue(store.events(id).stream().anyMatch(event -> "lifecycle".equals(event.kind)));

            stop(context);
            issued++;
            context.startForegroundService(start);
            await("A rapid restart should create a new session",
                    () -> RecordingService.currentSessionId > id);
            long nextId = RecordingService.currentSessionId;
            remember(store, nextId, startedAt, existing, owned);
            await("The restarted service should persist observations",
                    () -> store.events(nextId).stream().filter(event -> "sample".equals(event.kind)).count() >= 2);
            assertEquals("The previous stop must not destroy the new recording", nextId, RecordingService.currentSessionId);

            stop(context);
            await("Service should stop", () -> !RecordingService.isRunning());
            for (long tripId : owned.keySet()) {
                Store.Session closed = store.session(tripId);
                assertEquals("completed", closed.status);
                assertTrue(closed.endedUtc >= closed.startedUtc);
            }
            assertEquals(2, owned.size());
        } finally {
            try {
                if (issued > 0 && RecordingService.isRunning()) {
                    await("An issued start must resolve before cleanup",
                            () -> RecordingService.currentSessionId != 0 || !RecordingService.isRunning());
                    long active = RecordingService.currentSessionId;
                    if (active != 0 && !owned.containsKey(active) && owned.size() < issued) {
                        remember(store, active, startedAt, existing, owned);
                    }
                    if (owned.containsKey(active)) {
                        stop(context);
                        await("Test recording should stop before cleanup", () -> !RecordingService.isRunning());
                    }
                }
                for (Map.Entry<Long, String> entry : owned.entrySet()) {
                    Store.Session session = store.session(entry.getKey());
                    assertNotNull(session);
                    assertEquals(entry.getValue(), session.uuid);
                    assertNotEquals("Only a closed test trip may be deleted", "active", session.status);
                    Store.TripHead head = store.tripHead(entry.getKey());
                    assertTrue(store.syncDelete(entry.getValue(), entry.getKey(), head.revision));
                    assertNull(store.session(entry.getKey()));
                }
                for (Map.Entry<Long, String> entry : existing.entrySet()) {
                    Store.Session previous = store.session(entry.getKey());
                    assertNotNull("A preexisting trip must survive", previous);
                    assertEquals(entry.getValue(), previous.uuid);
                }
            } finally {
                instrumentation.runOnMainSync(activity::finish);
            }
        }
    }

    static void requireIsolatedSettings(Context context) {
        assumeTrue("Requires the isolated package", ISOLATED_PACKAGE.equals(context.getPackageName()));
        Settings settings = new Settings(context);
        assertNull("The isolated app must be signed out", settings.account());
        assertTrue("The test NUC must be unusable", !settings.legacyNuc() && settings.credentials().token.isEmpty());
        assertFalse("The isolated app must not synchronize",
                AccountModel.get((Application) context.getApplicationContext()).automatic());
    }

    private static void remember(Store store, long id, long lowerBound, Map<Long, String> existing,
                                 Map<Long, String> owned) {
        assertFalse("Never modify a preexisting trip", existing.containsKey(id));
        Store.Session session = store.session(id);
        assertNotNull(session);
        assertTrue("Only sessions created after this test started are eligible", session.startedUtc >= lowerBound);
        owned.put(id, session.uuid);
    }

    private static void stop(Context context) {
        context.startService(new Intent(context, RecordingService.class).setAction(RecordingService.ACTION_STOP));
    }

    private static void await(String message, BooleanSupplier condition) {
        long deadline = SystemClock.elapsedRealtime() + 12_000;
        while (!condition.getAsBoolean() && SystemClock.elapsedRealtime() < deadline) SystemClock.sleep(50);
        assertTrue(message, condition.getAsBoolean());
    }
}
