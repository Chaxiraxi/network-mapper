package ch.chaxiraxi.networkmapper;

import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Test;

import java.util.ArrayList;
import java.util.List;

import static org.junit.Assert.*;

public class ThroughputLocalizationTest {
    private static final long SECOND = ThroughputWindows.SECOND_NS;
    private static final long ORIGIN = 10 * SECOND;

    @Test public void downloadAddsReceiveCountsOnlyForCompatibleWholeWindows() throws Exception {
        JSONArray flows = new JSONArray().put(download(0, ORIGIN, 0)).put(download(1, ORIGIN + 90_000_000L, 900_000));
        JSONArray windows = ThroughputLocalization.localize("download", flows, fixes(11, 17));
        assertEquals(1, windows.length());
        JSONObject sample = windows.getJSONObject(0);
        assertEquals(12 * SECOND, sample.getLong("startElapsedNanos"));
        assertEquals(13 * SECOND + 90_000_000L, sample.getLong("endElapsedNanos"));
        assertEquals(900_000, sample.getLong("receivedBytes"));
        assertEquals(2, sample.getInt("streamCount"));
        assertEquals(1, sample.getJSONArray("flows").getJSONObject(1).getInt("streamId"));
        assertEquals(0, sample.getJSONArray("flows").getJSONObject(0).getInt("windowIndex"));
    }

    @Test public void knownZeroDoesNotDisappearAndNoFixMeansUnknown() throws Exception {
        JSONArray flows = new JSONArray().put(download(0, ORIGIN, 0));
        assertEquals(0, ThroughputLocalization.localize("download", flows, List.of()).length());
        assertEquals(0, ThroughputLocalization.localize("download", flows, fixes(12, 12)).length());
        assertEquals(0, ThroughputLocalization.localize("download", flows, fixes(11, 12)).length());
        JSONArray windows = ThroughputLocalization.localize("download", flows, fixes(12, 13));
        assertEquals(1, windows.length());
        assertEquals(0, windows.getJSONObject(0).getLong("receivedBytes"));
    }

    @Test public void partialOrIncompatibleFlowsAreNotReweighted() throws Exception {
        JSONObject valid = download(0, ORIGIN, 50);
        JSONArray incompatible = new JSONArray().put(valid).put(download(1, ORIGIN + 251_000_000, 50));
        assertEquals(0, ThroughputLocalization.localize("download", incompatible, fixes(9, 17)).length());
        JSONArray interrupted = new JSONArray().put(valid).put(download(1, ORIGIN, 50).put("complete", false));
        assertEquals(0, ThroughputLocalization.localize("download", interrupted, fixes(9, 17)).length());
        JSONArray duplicate = new JSONArray().put(valid).put(valid);
        assertEquals(0, ThroughputLocalization.localize("download", duplicate, fixes(9, 17)).length());
    }

    @Test public void uploadUsesOnlyTheFirstSendAndReceiptBounds() throws Exception {
        JSONArray flows = new JSONArray().put(upload(0, ORIGIN, 400_000_000L))
                .put(upload(1, ORIGIN + 25_000_000L, 400_000_000L));
        JSONObject sample = ThroughputLocalization.localize("upload", flows, fixes(10, 17)).getJSONObject(0);
        assertEquals(12 * SECOND, sample.getLong("startElapsedNanos"));
        assertEquals(13 * SECOND + 425_000_000L, sample.getLong("endElapsedNanos"));
        assertEquals(12 * SECOND + 200_000_000L, sample.getJSONArray("flows").getJSONObject(0).getLong("startElapsedNanos"));
        assertEquals(0, ThroughputLocalization.localize("upload",
                new JSONArray().put(upload(0, ORIGIN, SECOND + 1)), fixes(9, 17)).length());
        assertEquals(0, ThroughputLocalization.localize("upload",
                new JSONArray().put(upload(0, ORIGIN, -1)), fixes(9, 17)).length());
    }

    @Test public void centralFixUsesTheLeastPreciseBracketingRadius() throws Exception {
        List<ThroughputLocalization.Fix> positions = List.of(fix(12, 35),
                new ThroughputLocalization.Fix(12 * SECOND + SECOND / 2, 46.801, 6.601, 4), fix(13, 8));
        JSONObject sample = ThroughputLocalization.localize("download", new JSONArray().put(download(0, ORIGIN, 18)),
                positions).getJSONObject(0);
        assertEquals(46.801, sample.getDouble("latitude"), 1e-8);
        assertEquals(35, sample.getDouble("accuracyMeters"), 0);
        assertEquals(SECOND, sample.getJSONArray("flows").getJSONObject(0).getLong("endElapsedNanos") -
                sample.getJSONArray("flows").getJSONObject(0).getLong("startElapsedNanos"));
    }

    @Test public void preventsStaleGapsAndInaccurateFixesButKeepsCrossingForMapResolution() throws Exception {
        JSONArray flows = new JSONArray().put(download(0, ORIGIN, 20));
        assertEquals(0, ThroughputLocalization.localize("download", flows, List.of(fix(11, 10), fix(14, 10))).length());
        assertEquals(0, ThroughputLocalization.localize("download", flows, List.of(fix(12, 55), fix(13, 10))).length());
        List<ThroughputLocalization.Fix> crossing = List.of(
                new ThroughputLocalization.Fix(12 * SECOND, 46.7, 6.2, 10),
                new ThroughputLocalization.Fix(13 * SECOND, 46.7, 6.21, 10));
        assertEquals(1, ThroughputLocalization.localize("download", flows, crossing).length());
        ThroughputLocalization.History history = new ThroughputLocalization.History();
        history.add(fix(10, 8), 13 * SECOND);
        assertTrue(history.snapshot().isEmpty());
        for (int i = 0; i < 200; i++) history.add(fix(15 + i, 10), (15 + i) * SECOND);
        assertTrue(history.snapshot().size() <= 46);
    }

    private static JSONObject download(int id, long origin, long bytes) throws Exception {
        return flow(id, "android", bytes).put("receiveStartElapsedNs", origin)
                .put("receiveObservedUntilElapsedNs", origin + 4 * SECOND);
    }

    private static JSONObject upload(int id, long origin, long uncertainty) throws Exception {
        return flow(id, "nuc", 150).put("firstSendElapsedNs", origin)
                .put("uploadAckElapsedNs", origin + uncertainty + 4 * SECOND).put("receiveDurationNs", 4 * SECOND);
    }

    private static JSONObject flow(int id, String source, long bytes) throws Exception {
        return new JSONObject().put("complete", true).put("streamId", id).put("receiveWindowSource", source)
                .put("receiveWindows", new JSONArray()
                        .put(new JSONObject().put("offsetNs", 2 * SECOND).put("durationNs", SECOND).put("receivedBytes", bytes))
                        .put(new JSONObject().put("offsetNs", 3 * SECOND).put("durationNs", SECOND / 2).put("receivedBytes", 33)));
    }

    private static List<ThroughputLocalization.Fix> fixes(int first, int last) {
        List<ThroughputLocalization.Fix> fixes = new ArrayList<>();
        for (int sec = first; sec <= last; sec++) fixes.add(fix(sec, 9));
        return fixes;
    }

    private static ThroughputLocalization.Fix fix(int seconds, int accuracy) {
        return new ThroughputLocalization.Fix(seconds * SECOND, 46.8, 6.6, accuracy);
    }
}
