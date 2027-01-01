package ch.chaxiraxi.networkmapper;

import java.util.concurrent.TimeUnit;

/** Tracks one trip on a single thread using elapsed realtime for fixes and decisions. */
final class StationaryTrip {
    enum Step { WAIT, REMIND, AUTO_STOP, CANCEL, UNAVAILABLE }

    static final long FRESH_FIX_NANOS = TimeUnit.SECONDS.toNanos(5);
    static final long FIX_GAP_NANOS = TimeUnit.SECONDS.toNanos(15);
    private static final long CONFIRM_NANOS = TimeUnit.SECONDS.toNanos(2);
    private static final float MAX_ACCURACY_METERS = 35;
    private static final long WALK_CONFIRM_NANOS = TimeUnit.SECONDS.toNanos(4);
    private static final float WALK_SPEED_MPS = 1f;
    private static final float FAST_SPEED_MPS = 1.5f;

    private final long firstDelayNanos;
    private final long secondDelayNanos;
    private double anchorLatitude, anchorLongitude;
    private float anchorAccuracy;
    private long lastFix = -1, lastStationaryFix = -1, stationarySince = -1, movingSince = -1;
    private long stableSince = -1, decisiveSince = -1;
    private int stationaryFixes, movingFixes, decisiveFixes;
    private long episode, responseStartedNanos = -1;
    private boolean suppressed, cancelPending, autoDue;

    StationaryTrip(long firstDelayNanos, long secondDelayNanos) {
        if (firstDelayNanos <= 0 || secondDelayNanos <= 0) throw new IllegalArgumentException("Délais invalides");
        this.firstDelayNanos = firstDelayNanos;
        this.secondDelayNanos = secondDelayNanos;
    }

    void fix(long elapsedNanos, double latitude, double longitude, float accuracyMeters, boolean mock) {
        fix(elapsedNanos, latitude, longitude, accuracyMeters, mock, Float.NaN);
    }

    void fix(long elapsedNanos, double latitude, double longitude, float accuracyMeters, boolean mock, float speedMps) {
        if (elapsedNanos < 0 || elapsedNanos <= lastFix || mock || !(accuracyMeters > 0 && accuracyMeters <= MAX_ACCURACY_METERS)
                || !(latitude >= -90 && latitude <= 90 && longitude >= -180 && longitude <= 180)) return;
        if (hasGap(elapsedNanos)) clearAfterGap();
        lastFix = elapsedNanos;
        boolean movingBySpeed = Float.isFinite(speedMps) && speedMps >= WALK_SPEED_MPS;
        if (stationarySince < 0 && !suppressed) {
            if (!movingBySpeed) setAnchor(elapsedNanos, latitude, longitude, accuracyMeters);
            return;
        }

        double distance = distanceMeters(anchorLatitude, anchorLongitude, latitude, longitude);
        float uncertainty = anchorAccuracy + accuracyMeters;
        if (!movingBySpeed && distance <= Math.max(25, uncertainty)) {
            movingSince = -1;
            movingFixes = 0;
            decisiveSince = -1;
            decisiveFixes = 0;
            if (stableSince < 0) stableSince = elapsedNanos;
            stationaryFixes++;
            lastStationaryFix = elapsedNanos;
            return;
        }
        stableSince = -1;
        stationaryFixes = 0;
        boolean movedAway = distance >= Math.max(45, uncertainty + 20);
        if (movingBySpeed || movedAway) {
            if (movingSince < 0) movingSince = elapsedNanos;
            movingFixes++;
            if (movedAway || speedMps >= FAST_SPEED_MPS) {
                if (decisiveSince < 0) decisiveSince = elapsedNanos;
                decisiveFixes++;
            } else {
                decisiveSince = -1;
                decisiveFixes = 0;
            }
            if ((decisiveFixes >= 3 && elapsedNanos - decisiveSince >= CONFIRM_NANOS)
                    || (movingFixes >= 3 && elapsedNanos - movingSince >= WALK_CONFIRM_NANOS)) {
                cancelResponse();
                suppressed = false;
                stationarySince = -1;
                lastStationaryFix = -1;
                if (!movingBySpeed) setAnchor(elapsedNanos, latitude, longitude, accuracyMeters);
            }
        } else {
            movingSince = -1;
            movingFixes = 0;
            decisiveSince = -1;
            decisiveFixes = 0;
        }
    }

    Step check(long nowNanos, boolean reminderEnabled, boolean autoStopEnabled, boolean reminderAvailable) {
        if (hasGap(nowNanos)) clearAfterGap();
        if (cancelPending) {
            cancelPending = false;
            return Step.CANCEL;
        }
        if (suppressed || autoDue || stationarySince < 0 || (!reminderEnabled && !autoStopEnabled)) return Step.WAIT;
        if (responseStartedNanos >= 0 && reminderEnabled && !reminderAvailable) {
            suppressResponse();
            return Step.UNAVAILABLE;
        }
        if (lastStationaryFix != lastFix || lastFix > nowNanos || nowNanos - lastFix > FRESH_FIX_NANOS
                || stationaryFixes < 3 || lastFix - stableSince < CONFIRM_NANOS) return Step.WAIT;
        if (responseStartedNanos < 0) {
            if (lastFix - stationarySince < firstDelayNanos) return Step.WAIT;
            if (reminderEnabled && !reminderAvailable) {
                suppressResponse();
                return Step.UNAVAILABLE;
            }
            responseStartedNanos = nowNanos;
            episode++;
            return reminderEnabled ? Step.REMIND : Step.WAIT;
        }
        if (autoStopEnabled && lastFix - responseStartedNanos > secondDelayNanos) {
            autoDue = true;
            return Step.AUTO_STOP;
        }
        return Step.WAIT;
    }

    boolean matches(long candidateEpisode) {
        return responseStartedNanos >= 0 && !autoDue && episode == candidateEpisode;
    }

    boolean continueRecording(long candidateEpisode) {
        if (!matches(candidateEpisode)) return false;
        suppressResponse();
        return true;
    }

    long episode() { return episode; }
    long responseStartedNanos() { return responseStartedNanos; }

    void loseLocation() { clearAfterGap(); }

    private boolean hasGap(long elapsedNanos) {
        return lastFix >= 0 && elapsedNanos - lastFix > FIX_GAP_NANOS
                || !suppressed && lastStationaryFix >= 0 && elapsedNanos - lastStationaryFix > FIX_GAP_NANOS;
    }

    private void clearAfterGap() {
        cancelResponse();
        lastFix = -1;
        lastStationaryFix = -1;
        stationarySince = -1;
        stableSince = -1;
        movingSince = -1;
        stationaryFixes = 0;
        movingFixes = 0;
        decisiveSince = -1;
        decisiveFixes = 0;
    }

    private void setAnchor(long elapsedNanos, double latitude, double longitude, float accuracyMeters) {
        anchorLatitude = latitude;
        anchorLongitude = longitude;
        anchorAccuracy = accuracyMeters;
        stationarySince = elapsedNanos;
        stableSince = elapsedNanos;
        lastStationaryFix = elapsedNanos;
        stationaryFixes = 1;
        movingSince = -1;
        movingFixes = 0;
        decisiveSince = -1;
        decisiveFixes = 0;
    }

    private void cancelResponse() {
        if (responseStartedNanos >= 0) cancelPending = true;
        responseStartedNanos = -1;
    }

    private void suppressResponse() {
        suppressed = true;
        responseStartedNanos = -1;
    }

    private static double distanceMeters(double latitude, double longitude, double otherLatitude, double otherLongitude) {
        double latitudeTerm = Math.sin(Math.toRadians(otherLatitude - latitude) / 2);
        double longitudeTerm = Math.sin(Math.toRadians(otherLongitude - longitude) / 2);
        double haversine = latitudeTerm * latitudeTerm + Math.cos(Math.toRadians(latitude))
                * Math.cos(Math.toRadians(otherLatitude)) * longitudeTerm * longitudeTerm;
        return 12_742_000 * Math.asin(Math.sqrt(Math.min(1, haversine)));
    }
}
