package ch.chaxiraxi.networkmapper;

import android.Manifest;
import android.app.Notification;
import android.app.NotificationManager;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.ContextWrapper;
import android.content.Intent;
import android.content.pm.PackageManager;

import androidx.test.platform.app.InstrumentationRegistry;

import org.junit.Test;

import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Exercises a real notification and immutable actions in the test package only. */
public class StationaryReminderInstrumentedTest {
    private final Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();

    @Test public void deniedPermissionIsReportedWithoutPosting() {
        assumeTrue(app.getPackageName().endsWith(".v01test"));
        Context denied = new ContextWrapper(app) {
            @Override public int checkSelfPermission(String permission) {
                return Manifest.permission.POST_NOTIFICATIONS.equals(permission)
                        ? PackageManager.PERMISSION_DENIED : super.checkSelfPermission(permission);
            }
        };
        assertFalse(StationaryReminder.isAvailable(denied));
    }

    @Test public void systemDeniedPermissionIsRespected() {
        assumeTrue(app.getPackageName().endsWith(".v01test"));
        assumeTrue("Opt-in real denial", "true".equals(InstrumentationRegistry.getArguments().getString("realNotificationDenial")));
        assertEquals(PackageManager.PERMISSION_DENIED, app.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS));
        assertFalse(StationaryReminder.isAvailable(app));
        StationaryReminder reminder = new StationaryReminder(app);
        try {
            assertFalse(reminder.show(123456, 99, new Settings.StationaryPolicy(true, true, true, 15, 30)));
        } finally { reminder.cancel(); }
    }
    @Test public void notificationHasSeparateImmutableActionsAndEpisodeIdentity() throws Exception {
        assumeTrue(app.getPackageName().endsWith(".v01test"));
        assertEquals(0, RecordingService.currentSessionId);
        StationaryReminder reminder = new StationaryReminder(app);
        assumeTrue("Notification permission or channel unavailable on test package", StationaryReminder.isAvailable(app));
        List<Intent> received = new ArrayList<>();
        CountDownLatch latch = new CountDownLatch(2);
        BroadcastReceiver receiver = new BroadcastReceiver() {
            @Override public void onReceive(Context context, Intent intent) {
                synchronized (received) { received.add(intent); }
                latch.countDown();
            }
        };
        app.registerReceiver(receiver, StationaryReminder.actionFilter(), Context.RECEIVER_NOT_EXPORTED);
        try {
            Settings.StationaryPolicy policy = new Settings.StationaryPolicy(true, true, true, 15, 30);
            Notification notification = reminder.notification(123456, 7, policy);
            assertEquals(2, notification.actions.length);
            assertTrue(notification.actions[0].actionIntent.isImmutable());
            assertTrue(notification.actions[1].actionIntent.isImmutable());
            Notification next = reminder.notification(123456, 8, policy);
            assertNotEquals(notification.actions[0].actionIntent, next.actions[0].actionIntent);
            assertTrue(reminder.show(123456, 7, policy));
            NotificationManager manager = app.getSystemService(NotificationManager.class);
            long deadline=System.nanoTime()+TimeUnit.SECONDS.toNanos(5);
            while (java.util.Arrays.stream(manager.getActiveNotifications())
                    .noneMatch(item -> item.getId() == StationaryReminder.NOTIFICATION_ID)
                    && System.nanoTime()<deadline) Thread.sleep(20);
            assertTrue(java.util.Arrays.stream(manager.getActiveNotifications())
                    .anyMatch(item -> item.getId() == StationaryReminder.NOTIFICATION_ID));
            notification.actions[0].actionIntent.send();
            notification.actions[1].actionIntent.send();
            assertTrue("Both actions must reach only the test package", latch.await(5, TimeUnit.SECONDS));
            synchronized (received) {
                assertEquals(2, received.size());
                assertEquals(StationaryReminder.ACTION_STOP, received.get(0).getAction());
                assertEquals(StationaryReminder.ACTION_CONTINUE, received.get(1).getAction());
                for (Intent intent : received) {
                    assertEquals(123456, intent.getLongExtra(StationaryReminder.SESSION_ID, 0));
                    assertEquals(7, intent.getLongExtra(StationaryReminder.EPISODE, 0));
                    assertEquals(app.getPackageName(), intent.getPackage());
                }
            }
        } finally {
            reminder.cancel();
            app.unregisterReceiver(receiver);
        }
    }
}
