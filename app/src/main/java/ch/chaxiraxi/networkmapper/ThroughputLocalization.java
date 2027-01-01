package ch.chaxiraxi.networkmapper;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;

/** Associates complete per-flow windows with a conservatively bracketed GPS observation. */
final class ThroughputLocalization {
    private static final long SECOND = ThroughputWindows.SECOND_NS;
    private static final long WARMUP = 2 * SECOND;
    private static final long MIN_COMMON = 750_000_000L;
    private static final long MAX_UPLOAD_UNCERTAINTY = SECOND;
    private static final long MAX_FIX_GAP = 2 * SECOND;
    private static final long MAX_FIX_AGE = 2 * SECOND;
    private static final double MAX_ACCURACY_METERS = 50;
    private static final int MAX_RECENT_FIXES = 96;
    private static final long HISTORY_NANOS = 45 * SECOND;

    static JSONArray localize(String direction, JSONArray flows, List<Fix> fixes) throws JSONException {
        JSONArray localized = new JSONArray();
        boolean upload = direction.equals("upload");
        if ((!upload && !direction.equals("download")) || flows.length() == 0 || flows.length() > 4) return localized;
        List<Flow> parsed = new ArrayList<>();
        Set<Integer> identities = new HashSet<>();
        int windows = Integer.MAX_VALUE;
        for (int i = 0; i < flows.length(); i++) {
            Flow flow = Flow.read(flows.optJSONObject(i), upload);
            if (flow == null || !identities.add(flow.streamId)) return localized;
            parsed.add(flow);
            windows = Math.min(windows, flow.windows.length());
        }
        for (int index = 0; index < windows; index++) {
            JSONObject view = align(parsed, index, fixes);
            if (view != null) localized.put(view);
        }
        return localized;
    }

    private static JSONObject align(List<Flow> flows, int index, List<Fix> fixes) throws JSONException {
        long first = Long.MAX_VALUE;
        long last = 0;
        long commonStart = 0;
        long commonEnd = Long.MAX_VALUE;
        long bytes = 0;
        JSONArray members = new JSONArray();
        for (Flow flow : flows) {
            JSONObject row = flow.windows.optJSONObject(index);
            if (row == null) return null;
            long offset = row.optLong("offsetNs", -1);
            long count = row.optLong("receivedBytes", -1);
            if (offset != WARMUP + index * SECOND || row.optLong("durationNs") != SECOND
                    || count < 0 || count > Long.MAX_VALUE - bytes
                    || flow.latest > Long.MAX_VALUE - offset - SECOND) return null;
            long nominal = flow.earliest + (flow.latest - flow.earliest) / 2 + offset;
            long nominalEnd = nominal + SECOND;
            long upperEnd = flow.latest + offset + SECOND;
            if (upperEnd > flow.observedUntil) return null;
            first = Math.min(first, flow.earliest + offset);
            last = Math.max(last, upperEnd);
            commonStart = Math.max(commonStart, nominal);
            commonEnd = Math.min(commonEnd, nominalEnd);
            bytes += count;
            members.put(new JSONObject().put("streamId", flow.streamId).put("windowIndex", index)
                    .put("startElapsedNanos", nominal).put("endElapsedNanos", nominalEnd));
        }
        if (commonEnd - commonStart < MIN_COMMON) return null;
        PositionMatch position = representative(fixes, first, last);
        if (position == null) return null;
        return new JSONObject().put("startElapsedNanos", first).put("endElapsedNanos", last)
                .put("latitude", position.center.latitude).put("longitude", position.center.longitude)
                .put("accuracyMeters", position.maxAccuracyMeters)
                .put("streamCount", flows.size()).put("receivedBytes", bytes).put("flows", members);
    }

    private static PositionMatch representative(List<Fix> fixes, long first, long last) {
        int start = -1;
        for (int i = 0; i < fixes.size() && fixes.get(i).elapsedNs <= first; i++) start = i;
        if (start < 0) return null;
        long median = first + (last - first) / 2;
        Fix closest = null;
        double maxAccuracy = 0;
        long previous = fixes.get(start).elapsedNs;
        for (int i = start; i < fixes.size(); i++) {
            Fix fix = fixes.get(i);
            if (!fix.usable() || fix.elapsedNs - previous > MAX_FIX_GAP) return null;
            maxAccuracy = Math.max(maxAccuracy, fix.accuracyMeters);
            if (closest == null || Math.abs(fix.elapsedNs - median) < Math.abs(closest.elapsedNs - median)) closest = fix;
            if (fix.elapsedNs >= last) return new PositionMatch(closest, maxAccuracy);
            previous = fix.elapsedNs;
        }
        return null;
    }

    private static final class PositionMatch {
        final Fix center;
        final double maxAccuracyMeters;

        PositionMatch(Fix center, double maxAccuracyMeters) {
            this.center = center;
            this.maxAccuracyMeters = maxAccuracyMeters;
        }
    }

    static final class History {
        private final ArrayDeque<Fix> fixes = new ArrayDeque<>();

        synchronized void add(Fix fix, long observedNs) {
            if (fix.elapsedNs <= 0 || fix.elapsedNs > observedNs || observedNs - fix.elapsedNs > MAX_FIX_AGE
                    || (!fixes.isEmpty() && fixes.getLast().elapsedNs >= fix.elapsedNs)) return;
            fixes.addLast(fix);
            while (fixes.size() > MAX_RECENT_FIXES || observedNs - fixes.getFirst().elapsedNs > HISTORY_NANOS) {
                fixes.removeFirst();
            }
        }

        synchronized List<Fix> snapshot() {
            return List.copyOf(fixes);
        }
    }

    static final class Fix {
        final long elapsedNs;
        final double latitude, longitude, accuracyMeters;

        Fix(long elapsedNs, double latitude, double longitude, double accuracyMeters) {
            this.elapsedNs = elapsedNs;
            this.latitude = latitude;
            this.longitude = longitude;
            this.accuracyMeters = accuracyMeters;
        }

        boolean usable() {
            return elapsedNs > 0 && Double.isFinite(latitude) && Math.abs(latitude) <= 90
                    && Double.isFinite(longitude) && Math.abs(longitude) <= 180
                    && accuracyMeters > 0 && accuracyMeters <= MAX_ACCURACY_METERS;
        }
    }

    private static final class Flow {
        final int streamId;
        final JSONArray windows;
        final long earliest, latest, observedUntil;

        Flow(int streamId, JSONArray windows, long earliest, long latest, long observedUntil) {
            this.streamId = streamId;
            this.windows = windows;
            this.earliest = earliest;
            this.latest = latest;
            this.observedUntil = observedUntil;
        }

        static Flow read(JSONObject data, boolean upload) {
            if (data == null || !data.optBoolean("complete")) return null;
            int id = data.optInt("streamId", -1);
            JSONArray windows = data.optJSONArray("receiveWindows");
            String source = upload ? "nuc" : "android";
            if (id < 0 || id >= 4 || windows == null || windows.length() == 0 || windows.length() > 20
                    || !source.equals(data.optString("receiveWindowSource"))) return null;
            if (!upload) {
                long origin = data.optLong("receiveStartElapsedNs", 0);
                long until = data.optLong("receiveObservedUntilElapsedNs", 0);
                return origin > 0 && until >= origin ? new Flow(id, windows, origin, origin, until) : null;
            }
            long earliest = data.optLong("firstSendElapsedNs", 0);
            long ack = data.optLong("uploadAckElapsedNs", 0);
            long duration = data.optLong("receiveDurationNs", 0);
            if (earliest <= 0 || duration <= 0 || ack <= duration) return null;
            long latest = ack - duration;
            return latest >= earliest && latest - earliest <= MAX_UPLOAD_UNCERTAINTY
                    ? new Flow(id, windows, earliest, latest, ack) : null;
        }
    }
}
