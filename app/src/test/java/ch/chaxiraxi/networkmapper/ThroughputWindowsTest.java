package ch.chaxiraxi.networkmapper;

import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Test;

import static org.junit.Assert.*;

public class ThroughputWindowsTest {
    private static final long SECOND = ThroughputWindows.SECOND_NS;
    private static final long WARMUP = 2 * SECOND;

    @Test public void keepsObservedZeroAndFinalFractionWithoutExtrapolation() throws Exception {
        ThroughputWindows counter = new ThroughputWindows(WARMUP, 10 * SECOND);
        counter.record(0, 100);
        counter.record(WARMUP - 1, 75);
        counter.record(WARMUP + SECOND, 12);
        counter.record(WARMUP + 2 * SECOND + SECOND / 4, 20);
        JSONArray rows = counter.rows();
        assertEquals(3, rows.length());
        assertWindow(rows, 0, WARMUP, SECOND, 12);
        assertWindow(rows, 1, WARMUP + SECOND, SECOND, 0);
        assertWindow(rows, 2, WARMUP + 2 * SECOND, SECOND / 4, 20);
    }

    @Test public void exactWarmupCanReportBytesWithZeroDuration() throws Exception {
        ThroughputWindows counter = new ThroughputWindows(WARMUP, 10 * SECOND);
        counter.record(WARMUP, 17);
        assertWindow(counter.rows(), 0, WARMUP, 0, 17);
        assertEquals(1, counter.rows().length());
        JSONObject ack = aggregate(151, 17, WARMUP, 0)
                .put("receiveWindows", new JSONArray().put(row(WARMUP, 0, 17)));
        JSONObject flow = NetworkMeasurementEngine.decodeUploadAck(ack.toString(), "fixture", 0, 151);
        assertWindow(flow.getJSONArray("receiveWindows"), 0, WARMUP, 0, 17);
        assertFalse(flow.getBoolean("complete"));
    }

    @Test public void stalledReadPastDeadlineDoesNotCountLateBlock() throws Exception {
        ThroughputWindows counter = new ThroughputWindows(WARMUP, 3 * SECOND);
        counter.record(3 * SECOND + 250, 17);
        assertEquals(1, counter.rows().length());
        assertWindow(counter.rows(), 0, WARMUP, SECOND, 0);
    }

    @Test public void newPeerCountersAreAuthoritativeAndArchivedOnce() throws Exception {
        JSONArray windows = new JSONArray().put(row(WARMUP, SECOND, 138))
                .put(row(WARMUP + SECOND, SECOND, 0)).put(row(WARMUP + 2 * SECOND, 250, 12));
        JSONObject ack = aggregate(200, 150, 4 * SECOND + 250, 2 * SECOND + 250).put("receiveWindows", windows);
        JSONObject flow = NetworkMeasurementEngine.decodeUploadAck(ack.toString(), "fixture", 0, 200);
        assertEquals("nuc", flow.getString("receiveWindowSource"));
        assertEquals(150, flow.getLong("measuredBytes"));
        assertFalse(flow.getJSONObject("server").has("receiveWindows"));
        assertWindow(flow.getJSONArray("receiveWindows"), 1, WARMUP + SECOND, SECOND, 0);
    }

    @Test public void olderOrInconsistentWindowsLeaveTheLegacyAggregateIntact() throws Exception {
        JSONObject ack = aggregate(200, 150, 3 * SECOND, SECOND);
        JSONObject old = NetworkMeasurementEngine.decodeUploadAck(ack.toString(), "fixture", 0, 200);
        assertFalse(old.has("receiveWindows"));
        assertEquals(150, old.getLong("measuredBytes"));
        JSONArray invalidWindows = new JSONArray().put(row(WARMUP + 1, SECOND, 150));
        for (JSONArray series : new JSONArray[]{invalidWindows, new JSONArray().put(row(WARMUP, SECOND, 149)),
                new JSONArray().put(row(WARMUP, SECOND / 2, 150)), new JSONArray().put(row(WARMUP, SECOND, -1)),
                new JSONArray().put(row(WARMUP, SECOND, 150).put("receivedBytes", 150.5))}) {
            ack.put("receiveWindows", series);
            JSONObject flow = NetworkMeasurementEngine.decodeUploadAck(ack.toString(), "fixture", 0, 200);
            assertFalse(flow.has("receiveWindows"));
            assertFalse(flow.getJSONObject("server").has("receiveWindows"));
            assertEquals("invalid", flow.getString("receiveWindowsStatus"));
            assertEquals(150, flow.getLong("measuredBytes"));
        }
        ack.put("receiveWindowsAvailable", false).put("receiveWindows", new JSONArray());
        JSONObject unavailable = NetworkMeasurementEngine.decodeUploadAck(ack.toString(), "fixture", 0, 200);
        assertEquals("unavailable", unavailable.getString("receiveWindowsStatus"));
        assertEquals(150, unavailable.getLong("measuredBytes"));
    }

    @Test public void rejectsOverlongSeriesAndNonBooleanAvailability() throws Exception {
        JSONArray series = new JSONArray();
        for (int index = 0; index < 21; index++) series.put(row(WARMUP + index * SECOND, SECOND, 1));
        JSONObject ack = aggregate(30, 21, WARMUP + 21 * SECOND, 21 * SECOND).put("receiveWindows", series);
        JSONObject flow = NetworkMeasurementEngine.decodeUploadAck(ack.toString(), "fixture", 0, 30);
        assertEquals("invalid", flow.getString("receiveWindowsStatus"));
        assertFalse(flow.has("receiveWindows"));
        assertEquals(21, flow.getLong("measuredBytes"));

        ack = aggregate(10, 5, WARMUP + SECOND, SECOND)
                .put("receiveWindows", new JSONArray().put(row(WARMUP, SECOND, 5)))
                .put("receiveWindowsAvailable", "true");
        flow = NetworkMeasurementEngine.decodeUploadAck(ack.toString(), "fixture", 0, 10);
        assertEquals("unavailable", flow.getString("receiveWindowsStatus"));
        assertFalse(flow.has("receiveWindows"));
        assertEquals(5, flow.getLong("measuredBytes"));
    }

    private static JSONObject aggregate(long bytes, long measured, long duration, long measuredDuration) throws Exception {
        return new JSONObject().put("testId", "fixture").put("streamId", 0).put("complete", true)
                .put("receivedBytes", bytes).put("measuredBytes", measured).put("receiveDurationNs", duration)
                .put("measuredDurationNs", measuredDuration);
    }

    private static JSONObject row(long offset, long duration, long bytes) throws Exception {
        return new JSONObject().put("offsetNs", offset).put("durationNs", duration).put("receivedBytes", bytes);
    }

    private static void assertWindow(JSONArray rows, int index, long offset, long duration, long bytes) throws Exception {
        JSONObject window = rows.getJSONObject(index);
        assertEquals(offset, window.getLong("offsetNs"));
        assertEquals(duration, window.getLong("durationNs"));
        assertEquals(bytes, window.getLong("receivedBytes"));
    }
}
