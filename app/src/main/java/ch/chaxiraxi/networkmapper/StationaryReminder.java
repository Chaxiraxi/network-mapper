package ch.chaxiraxi.networkmapper;

import android.Manifest;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.PackageManager;
import android.net.Uri;

/** A separate alert from the ongoing recording notification. */
final class StationaryReminder {
    static final String CHANNEL_ID = "stationary_trip";
    static final int NOTIFICATION_ID = 2;
    static final String ACTION_STOP = "ch.chaxiraxi.networkmapper.STATIONARY_STOP";
    static final String ACTION_CONTINUE = "ch.chaxiraxi.networkmapper.STATIONARY_CONTINUE";
    static final String SESSION_ID = "stationarySessionId";
    static final String EPISODE = "stationaryEpisode";

    private final Context context;
    private final NotificationManager notifications;

    StationaryReminder(Context context) {
        this.context = context;
        notifications = context.getSystemService(NotificationManager.class);
        notifications.createNotificationChannel(new NotificationChannel(CHANNEL_ID,
                "Rappels de trajet à l’arrêt", NotificationManager.IMPORTANCE_DEFAULT));
    }

    static boolean isAvailable(Context context) {
        NotificationManager manager = context.getSystemService(NotificationManager.class);
        NotificationChannel channel = manager.getNotificationChannel(CHANNEL_ID);
        return context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED
                && manager.areNotificationsEnabled()
                && (channel == null || channel.getImportance() != NotificationManager.IMPORTANCE_NONE);
    }

    static IntentFilter actionFilter() {
        IntentFilter filter = new IntentFilter(ACTION_STOP);
        filter.addAction(ACTION_CONTINUE);
        filter.addDataScheme("networkmapper");
        return filter;
    }

    boolean show(long sessionId, long episode, Settings.StationaryPolicy policy) {
        if (!isAvailable(context)) return false;
        try {
            notifications.notify(NOTIFICATION_ID, notification(sessionId, episode, policy));
            return true;
        } catch (SecurityException denied) {
            return false;
        }
    }

    Notification notification(long sessionId, long episode, Settings.StationaryPolicy policy) {
        String detail = policy.autoStop ? "Sans réponse, le trajet s’arrêtera après " + policy.secondMinutes + " min d’immobilité supplémentaires."
                : "Veux-tu arrêter l’enregistrement ou continuer ce trajet ?";
        if (policy.autoStop && policy.trim) detail += " Les mesures de ce délai seront supprimées en cas d’arrêt automatique.";
        Intent launch = context.getPackageManager().getLaunchIntentForPackage(context.getPackageName());
        PendingIntent open = launch == null ? null : PendingIntent.getActivity(context, NOTIFICATION_ID, launch,
                PendingIntent.FLAG_IMMUTABLE);
        return new Notification.Builder(context, CHANNEL_ID)
                .setContentTitle("Arrêter l’enregistrement ?")
                .setContentText(detail).setStyle(new Notification.BigTextStyle().bigText(detail))
                .setSmallIcon(android.R.drawable.ic_menu_mylocation)
                .setOnlyAlertOnce(true)
                .setContentIntent(open)
                .addAction(new Notification.Action.Builder(null, "Arrêter", action(ACTION_STOP, sessionId, episode)).build())
                .addAction(new Notification.Action.Builder(null, "Continuer", action(ACTION_CONTINUE, sessionId, episode)).build())
                .build();
    }

    private PendingIntent action(String name, long sessionId, long episode) {
        // A different data URI gives each episode its own immutable PendingIntent identity.
        Uri identity = new Uri.Builder().scheme("networkmapper").authority("stationary-action")
                .appendPath(Long.toString(sessionId)).appendPath(Long.toString(episode)).build();
        Intent intent = new Intent(name).setPackage(context.getPackageName()).setData(identity)
                .putExtra(SESSION_ID, sessionId).putExtra(EPISODE, episode);
        return PendingIntent.getBroadcast(context, 0, intent, PendingIntent.FLAG_IMMUTABLE);
    }

    void cancel() { notifications.cancel(NOTIFICATION_ID); }

    static void clear(Context context) {
        context.getSystemService(NotificationManager.class).cancel(NOTIFICATION_ID);
    }
}
