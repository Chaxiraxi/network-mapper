package ch.chaxiraxi.networkmapper;

import android.app.Notification;
import android.app.NotificationManager;
import android.content.Context;
import android.os.Handler;
import android.os.HandlerThread;

import androidx.test.platform.app.InstrumentationRegistry;

import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;

import java.util.List;
import java.util.concurrent.Callable;
import java.util.concurrent.FutureTask;
import java.util.concurrent.TimeUnit;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Uses the service's real controller and notifications, with synthetic fixes only. */
public class StationaryControllerInstrumentedTest {
    private static final long SECOND = 1_000_000_000L;
    private final Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
    private HandlerThread thread;
    private Handler worker;
    private Store store;
    private long sessionId;
    private StationaryRecording controller;
    private boolean automatic;
    private long stoppedAt, stoppedUtc;

    @Before public void setup() {
        assumeTrue(app.getPackageName().endsWith(".v01test"));
        assertEquals(0, RecordingService.currentSessionId);
        store = Store.get(app);
        assertEquals("No test recording may be running", 0, store.activeSessionId());
        thread = new HandlerThread("stationary-integration-test");
        thread.start();
        worker = new Handler(thread.getLooper());
        sessionId = store.startSession();
    }

    @After public void cleanup() throws Exception {
        if (controller != null) onWorker(() -> { controller.close(); return null; });
        if (store != null && sessionId != 0) {
            if (store.activeSessionId() == sessionId) store.finishSession(sessionId, "completed");
            store.deleteSessions(List.of(sessionId));
        }
        if (thread != null) { thread.quitSafely(); thread.join(5000); }
    }

    @Test public void reminderContinueAndStaleStopKeepTheSession() throws Exception {
        assumeNotifications();
        long start = startNanos();
        startController(new Settings.StationaryPolicy(true, true, true, 1, 1));
        feed(start, 0, 60);
        assertFalse(check(start + 60*SECOND));
        await(() -> activeNotification() != null);
        Notification alert = activeNotification();
        assertNotNull(alert);
        assertEquals(2, alert.actions.length);
        alert.actions[1].actionIntent.send();
        await(() -> activeNotification() == null);
        alert.actions[0].actionIntent.send();
        onWorker(() -> null);
        assertEquals(sessionId, store.activeSessionId());
        feed(start, 65, 125);
        assertFalse(check(start + 125*SECOND));
        assertEquals(sessionId, store.activeSessionId());
    }

    @Test public void stopActionKeepsAllEventsWithoutApplyingAutomaticTrim() throws Exception {
        assumeNotifications();
        long start = startNanos();
        store.addRecordingEvent(sessionId, "sample", new JSONObject().put("marker", "retained"), start + 61*SECOND);
        startController(new Settings.StationaryPolicy(true, true, true, 1, 1));
        feed(start, 0, 60);
        assertFalse(check(start + 60*SECOND));
        await(() -> activeNotification() != null);
        Notification alert = activeNotification();
        assertNotNull(alert);
        alert.actions[0].actionIntent.send();
        await(() -> "completed".equals(store.session(sessionId).status));
        assertEquals("completed", store.session(sessionId).status);
        assertFalse(automatic);
        assertEquals(1, store.events(sessionId).size());
        assertFalse(new JSONObject(store.session(sessionId).profile).optBoolean("stationaryTrimmed"));
    }

    @Test public void timedAutoStopTrimsOnlyAfterTheReminderBoundary() throws Exception {
        assumeNotifications();
        long start = startNanos();
        store.addRecordingEvent(sessionId, "sample", new JSONObject().put("marker", "before"), start + 59*SECOND);
        store.addRecordingEvent(sessionId, "probe", new JSONObject().put("marker", "boundary"), start + 60*SECOND);
        store.addRecordingEvent(sessionId, "throughput", new JSONObject().put("marker", "after"), start + 110*SECOND);
        startController(new Settings.StationaryPolicy(true, true, true, 1, 1));
        feed(start, 0, 60);
        assertFalse(check(start + 60*SECOND));
        await(() -> activeNotification() != null);
        assertNotNull(activeNotification());
        feed(start, 65, 120);
        assertFalse(check(start + 120*SECOND));
        feed(start, 121, 121);
        assertTrue(check(start + 121*SECOND));
        assertTrue(automatic);
        assertEquals(start + 60*SECOND, stoppedAt);
        assertTrue(stoppedUtc > 0);
        assertEquals("completed", store.session(sessionId).status);
        assertEquals(1, store.events(sessionId).size());
        assertEquals("before", store.events(sessionId).get(0).data().getString("marker"));
        store.addRecordingEvent(sessionId, "throughput_tick", null, start + 1);
        assertEquals(1, store.events(sessionId).size());
    }

    @Test public void automaticStopWithoutTrimKeepsEventsAndDoesNotPostReminder() throws Exception {
        long start = startNanos();
        store.addRecordingEvent(sessionId, "throughput", new JSONObject().put("marker", "retained"), start+110*SECOND);
        startController(new Settings.StationaryPolicy(false, true, false, 1, 1));
        feed(start,0,60);
        assertFalse(check(start+60*SECOND));
        assertNull(activeNotification());
        feed(start,65,120);
        assertFalse(check(start+120*SECOND));
        feed(start,121,121);
        assertTrue(check(start+121*SECOND));
        assertTrue(automatic);
        assertEquals(0,stoppedAt);
        assertEquals(1,store.events(sessionId).size());
        assertFalse(new JSONObject(store.session(sessionId).profile).optBoolean("stationaryTrimmed"));
    }

    private void assumeNotifications() throws Exception {
        StationaryReminder reminder = new StationaryReminder(app);
        assumeTrue("Notification access unavailable", StationaryReminder.isAvailable(app));
        reminder.cancel();
        await(() -> activeNotification() == null);
    }

    private void startController(Settings.StationaryPolicy policy) throws Exception {
        controller = onWorker(() -> new StationaryRecording(app, sessionId, policy, worker, (auto, cutoff, utc) -> {
            automatic = auto;
            stoppedAt = cutoff;
            stoppedUtc = utc;
            if (auto) store.finishStationarySession(sessionId, cutoff, utc);
            else store.finishSession(sessionId, "completed");
        }));
    }

    private long startNanos() throws Exception {
        return new JSONObject(store.session(sessionId).profile).getLong("startedElapsedNanos");
    }

    private void feed(long start, int from, int to) throws Exception {
        onWorker(() -> {
            for (int at=from; at<=to; at+=5) controller.fix(start+at*SECOND,46.8,6.6,5,false,Float.NaN);
            return null;
        });
    }

    private boolean check(long now) throws Exception {
        return onWorker(() -> controller.check(now, store.session(sessionId).startedUtc + (now-startNanos())/1_000_000, true));
    }

    private Notification activeNotification() {
        NotificationManager manager=app.getSystemService(NotificationManager.class);
        return java.util.Arrays.stream(manager.getActiveNotifications())
                .filter(item -> item.getId()==StationaryReminder.NOTIFICATION_ID)
                .map(android.service.notification.StatusBarNotification::getNotification)
                .findFirst().orElse(null);
    }

    private <T> T onWorker(Callable<T> action) throws Exception {
        FutureTask<T> task=new FutureTask<>(action);
        assertTrue(worker.post(task));
        return task.get(10,TimeUnit.SECONDS);
    }

    private static void await(java.util.function.BooleanSupplier condition) throws Exception {
        long deadline=System.nanoTime()+TimeUnit.SECONDS.toNanos(5);
        while (!condition.getAsBoolean() && System.nanoTime()<deadline) Thread.sleep(20);
        assertTrue("Timed out waiting for notification action",condition.getAsBoolean());
    }
}
