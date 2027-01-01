package ch.chaxiraxi.networkmapper;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/** Counts blocks at their read timestamps in windows anchored after the warmup. */
final class ThroughputWindows {
    static final long SECOND_NS = 1_000_000_000L;
    private static final int MAX_WINDOWS = 20;
    private final long warmupNs;
    private final long limitNs;
    private final long[] received;
    private long observedNs;
    private boolean observed;

    ThroughputWindows(long warmupNs, long limitNs) {
        this.warmupNs = warmupNs;
        this.limitNs = limitNs;
        received = new long[(int) windowCount(limitNs - warmupNs)];
    }

    void record(long offsetNs, long bytes) {
        if (offsetNs < 0 || bytes <= 0) return;
        observed = true;
        observedNs = Math.min(limitNs, Math.max(observedNs, offsetNs));
        if (offsetNs < warmupNs || offsetNs > limitNs) return;
        int index = (int) (Math.max(0, offsetNs - warmupNs - 1) / SECOND_NS);
        received[index] += bytes;
    }

    JSONArray rows() throws JSONException {
        JSONArray rows = new JSONArray();
        if (!observed || observedNs < warmupNs) return rows;
        long duration = observedNs - warmupNs;
        int count = (int) windowCount(duration);
        if (count == 0 && received[0] > 0) count = 1;
        for (int i = 0; i < count; i++) {
            long position = i * SECOND_NS;
            rows.put(row(warmupNs + position, Math.min(SECOND_NS, duration - position), received[i]));
        }
        return rows;
    }

    static JSONArray validateAck(JSONObject ack, long measuredBytes, long measuredNs, long durationNs, long warmupNs)
            throws JSONException {
        JSONArray rows = ack.optJSONArray("receiveWindows");
        if (rows == null || rows.length() > MAX_WINDOWS || measuredNs != Math.max(0, durationNs - warmupNs)) return null;
        long count = windowCount(measuredNs);
        if (count == 0 && measuredBytes > 0 && durationNs == warmupNs) count = 1;
        if (rows.length() != count) return null;
        long total = 0;
        JSONArray verified = new JSONArray();
        for (int i = 0; i < rows.length(); i++) {
            JSONObject window = rows.optJSONObject(i);
            if (window == null) return null;
            long position = i * SECOND_NS;
            long offset = integer(window, "offsetNs");
            long width = integer(window, "durationNs");
            long bytes = integer(window, "receivedBytes");
            if (offset != warmupNs + position || width != Math.min(SECOND_NS, measuredNs - position)
                    || bytes < 0 || bytes > measuredBytes - total) return null;
            total += bytes;
            verified.put(row(offset, width, bytes));
        }
        return total == measuredBytes ? verified : null;
    }

    private static long windowCount(long durationNs) {
        return durationNs == 0 ? 0 : 1 + (durationNs - 1) / SECOND_NS;
    }

    private static long integer(JSONObject object, String key) {
        Object value = object.opt(key);
        return value instanceof Integer || value instanceof Long ? ((Number) value).longValue() : -1;
    }

    private static JSONObject row(long offset, long duration, long bytes) throws JSONException {
        return new JSONObject().put("offsetNs", offset).put("durationNs", duration).put("receivedBytes", bytes);
    }
}
