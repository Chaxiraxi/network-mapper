package ch.chaxiraxi.networkmapper;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.os.Handler;

import java.util.concurrent.TimeUnit;
import java.util.concurrent.ThreadLocalRandom;

/** Connects one trip's detector and reminder on the recording worker. */
final class StationaryRecording implements AutoCloseable {
    interface Stop {
        void stop(boolean automatic, long cutoffNanos, long cutoffUtcMs);
    }

    private final Context context;
    private final long sessionId;
    private final Settings.StationaryPolicy policy;
    private final StationaryTrip detector;
    private final StationaryReminder reminder;
    private final Stop stop;
    private final long actionTokenBase = ThreadLocalRandom.current().nextLong();
    private long responseUtcMs;
    private boolean reminderUnavailable, closed;

    private final BroadcastReceiver actions = new BroadcastReceiver() {
        @Override public void onReceive(Context context, Intent intent) {
            if (closed || intent.getLongExtra(StationaryReminder.SESSION_ID, 0) != sessionId
                    || !intent.hasExtra(StationaryReminder.EPISODE)
                    || intent.getLongExtra(StationaryReminder.EPISODE, 0) != actionToken()) return;
            long episode = detector.episode();
            if (StationaryReminder.ACTION_CONTINUE.equals(intent.getAction())) {
                if (detector.continueRecording(episode)) reminder.cancel();
            } else if (StationaryReminder.ACTION_STOP.equals(intent.getAction()) && detector.continueRecording(episode)) {
                reminder.cancel();
                stop.stop(false, 0, 0);
            }
        }
    };

    StationaryRecording(Context context, long sessionId, Settings.StationaryPolicy policy, Handler worker, Stop stop) {
        this.context = context;
        this.sessionId = sessionId;
        this.policy = policy;
        this.stop = stop;
        detector = new StationaryTrip(TimeUnit.MINUTES.toNanos(policy.firstMinutes), TimeUnit.MINUTES.toNanos(policy.secondMinutes));
        reminder = policy.reminder ? new StationaryReminder(context) : null;
        if (reminder != null) {
            reminderUnavailable = !StationaryReminder.isAvailable(context);
            context.registerReceiver(actions, StationaryReminder.actionFilter(), null, worker, Context.RECEIVER_NOT_EXPORTED);
        }
    }

    void fix(long elapsedNanos, double latitude, double longitude, float accuracy, boolean mock, float speed) {
        if (!closed) detector.fix(elapsedNanos, latitude, longitude, accuracy, mock, speed);
    }

    boolean check(long elapsedNanos, long utcMs, boolean preciseLocation) {
        if (closed) return false;
        if (!preciseLocation) detector.loseLocation();
        long previousResponse = detector.responseStartedNanos();
        boolean available = reminder == null || StationaryReminder.isAvailable(context);
        StationaryTrip.Step step = detector.check(elapsedNanos, policy.reminder, policy.autoStop, available);
        if (previousResponse < 0 && detector.responseStartedNanos() >= 0) responseUtcMs = utcMs;
        switch (step) {
            case REMIND:
                reminderUnavailable = !reminder.show(sessionId, actionToken(), policy);
                if (reminderUnavailable) {
                    detector.continueRecording(detector.episode());
                    reminder.cancel();
                }
                break;
            case UNAVAILABLE:
                if (reminder != null) reminder.cancel();
                reminderUnavailable = true;
                break;
            case CANCEL:
                if (reminder != null) reminder.cancel();
                break;
            case AUTO_STOP:
                stop.stop(true, policy.trim ? detector.responseStartedNanos() : 0, policy.trim ? responseUtcMs : 0);
                return true;
            default:
                break;
        }
        return false;
    }

    boolean reminderUnavailable() { return reminderUnavailable; }

    private long actionToken() { return actionTokenBase + detector.episode(); }

    @Override public void close() {
        if (closed) return;
        closed = true;
        if (reminder != null) {
            reminder.cancel();
            context.unregisterReceiver(actions);
        }
    }
}
