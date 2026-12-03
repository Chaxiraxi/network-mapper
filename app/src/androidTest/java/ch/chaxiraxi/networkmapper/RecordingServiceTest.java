package ch.chaxiraxi.networkmapper;

import android.Manifest;
import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.os.ParcelFileDescriptor;
import android.os.SystemClock;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.junit.Test;
import org.junit.runner.RunWith;

import java.io.FileInputStream;
import java.util.List;

import static org.junit.Assert.*;

/** Runs on the paired phone and leaves the test session available for inspection. */
@RunWith(AndroidJUnit4.class)
public class RecordingServiceTest {
    @Test public void recordingPersistsSamplesAndRepeatedStartRemainsIdempotent() throws Exception {
        Context context = InstrumentationRegistry.getInstrumentation().getTargetContext();
        grant(context, Manifest.permission.ACCESS_COARSE_LOCATION);
        grant(context, Manifest.permission.ACCESS_FINE_LOCATION);
        grant(context, Manifest.permission.READ_PHONE_STATE);
        grant(context, Manifest.permission.POST_NOTIFICATIONS);
        assertEquals("A user recording must be stopped before this test", 0, RecordingService.currentSessionId);
        Activity activity = InstrumentationRegistry.getInstrumentation().startActivitySync(
                new Intent().setClassName(context.getPackageName(), context.getPackageName() + ".MainActivity")
                        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        try {
            SystemClock.sleep(500);
            Intent start = new Intent(context, RecordingService.class).setAction(RecordingService.ACTION_START);
            context.startForegroundService(start);
            long deadline = SystemClock.elapsedRealtime() + 10_000;
            while (RecordingService.currentSessionId == 0 && SystemClock.elapsedRealtime() < deadline) SystemClock.sleep(50);
            long id = RecordingService.currentSessionId;
            assertTrue("Service should enter a session", id > 0);
            context.startForegroundService(start);
            SystemClock.sleep(2500);
            assertEquals("Second start should retain the session", id, RecordingService.currentSessionId);
            List<Store.Event> events = Store.get(context).events(id);
            assertTrue("The foreground service should persist periodic observations",
                    events.stream().filter(event -> "sample".equals(event.kind)).count() >= 2);
            assertTrue(events.stream().anyMatch(event -> "lifecycle".equals(event.kind)));
            // STOP can still be cancelling network calls when the next START arrives.
            context.startService(new Intent(context, RecordingService.class).setAction(RecordingService.ACTION_STOP));
            context.startForegroundService(start);
            deadline = SystemClock.elapsedRealtime() + 10_000;
            while ((RecordingService.currentSessionId == 0 || RecordingService.currentSessionId == id)
                    && SystemClock.elapsedRealtime() < deadline) SystemClock.sleep(50);
            long nextId = RecordingService.currentSessionId;
            assertTrue("A rapid restart should create and retain a new session", nextId > id);
            SystemClock.sleep(1500);
            assertEquals("The previous stop must not destroy the new recording", nextId, RecordingService.currentSessionId);
            context.startService(new Intent(context, RecordingService.class).setAction(RecordingService.ACTION_STOP));
            deadline = SystemClock.elapsedRealtime() + 10_000;
            while (RecordingService.currentSessionId != 0 && SystemClock.elapsedRealtime() < deadline) SystemClock.sleep(50);
            assertEquals(0, RecordingService.currentSessionId);
            Store.Session session = Store.get(context).sessions().stream().filter(row -> row.id == id).findFirst().get();
            assertEquals("completed", session.status);
            assertTrue(session.endedUtc >= session.startedUtc);
            assertEquals("completed", Store.get(context).sessions().stream()
                    .filter(row -> row.id == nextId).findFirst().get().status);
        } finally {
            if (RecordingService.currentSessionId != 0) {
                context.startService(new Intent(context, RecordingService.class).setAction(RecordingService.ACTION_STOP));
            }
            InstrumentationRegistry.getInstrumentation().runOnMainSync(activity::finish);
        }
    }

    private static void grant(Context context, String permission) throws Exception {
        try (ParcelFileDescriptor command = InstrumentationRegistry.getInstrumentation().getUiAutomation()
                .executeShellCommand("pm grant " + context.getPackageName() + " " + permission);
             FileInputStream output = new FileInputStream(command.getFileDescriptor())) {
            byte[] buffer = new byte[1024];
            while (output.read(buffer) != -1) { }
        }
        assertEquals(permission, PackageManager.PERMISSION_GRANTED, context.checkSelfPermission(permission));
    }
}
