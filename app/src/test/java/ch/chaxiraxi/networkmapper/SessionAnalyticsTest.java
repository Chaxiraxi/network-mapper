package ch.chaxiraxi.networkmapper;

import org.json.JSONObject;
import org.junit.Test;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import static org.junit.Assert.*;

public class SessionAnalyticsTest {
    private Store.Event event(long session, String kind, long ms, JSONObject data) {
        Store.Event event = new Store.Event();
        event.sessionId = session;
        event.kind = kind;
        event.elapsedNanos = ms * 1000000;
        event.utc = 1700000000000L + ms;
        event.json = data.toString();
        return event;
    }
    private JSONObject context(String operator, String technology, String status) throws Exception {
        return new JSONObject().put("operator", operator).put("technology", technology).put("status", status)
                .put("latitude", 46.8002).put("longitude", 8.2002).put("accuracy", 5).put("locationAgeMs", 0);
    }
    private List<Store.Event> trip(long id, String status) throws Exception {
        return Arrays.asList(event(id, "sample", 0, context("22801", "4G LTE", status)),
                event(id, "sample", 1000, context("22801", "4G LTE", status)),
                event(id, "sample", 2000, context("22801", "4G LTE", status)));
    }

    @Test public void unknownAndCollectorGapsDoNotImproveAvailability() throws Exception {
        List<Store.Event> events = Arrays.asList(
                event(1, "sample", 0, context("22801", "4G LTE", "unknown")),
                event(1, "sample", 1000, context("22801", "4G LTE", "outage")),
                event(1, "sample", 2000, context("22801", "4G LTE", "outage")),
                event(1, "sample", 20000, context("22801", "4G LTE", "online")),
                event(1, "sample", 21000, context("22801", "4G LTE", "online")));
        SessionAnalytics result = new SessionAnalytics(events, 21000);
        assertEquals(3000, result.collectionMs);
        assertEquals(2000, result.observedMs);
        assertEquals(1000, result.outageMs);
        assertEquals(1, result.outageCount);
        assertEquals(21000, result.totalMs);
    }

    @Test public void lateRoomBatchMatchesFullReadAndKeepsPreviouslyParsedObservations() throws Exception {
        Store.Event first = event(1, "sample", 1000, context("22801", "4G LTE", "online"));
        first.id = 1;
        Store.Event last = event(1, "sample", 3000, context("22801", "4G LTE", "online"));
        last.id = 2;
        Store.Event delayed = event(1, "sample", 2000, context("22801", "4G LTE", "outage"));
        delayed.id = 3;
        Store.Event sameTime = event(1, "sample", 3000, context("22801", "4G LTE", "partial"));
        sameTime.id = 4;

        SessionAnalytics.Input live = new SessionAnalytics.Input(Arrays.asList(first, last));
        SessionAnalytics.Observation parsedFirst = live.ordered.get(0);
        live.append(Arrays.asList(delayed, sameTime));
        assertSame(parsedFirst, live.ordered.get(0));
        assertSame(delayed, live.ordered.get(1).event);
        assertSame(last, live.ordered.get(2).event);
        assertSame(sameTime, live.ordered.get(3).event);
        assertEquals(2000, live.spanMs());

        String operator = SessionAnalytics.operator(first.data());
        SessionAnalytics full = new SessionAnalytics(Arrays.asList(first, delayed, last, sameTime), 2000, operator, "4G LTE");
        SessionAnalytics incremental = new SessionAnalytics(live, 2000, operator, "4G LTE");
        assertEquals(1000, incremental.outageMs);
        assertEquals(full.report(), incremental.report());
    }

    @Test public void backdatedOutageStopsAtExplicitBoundaryBeforeUnknown() throws Exception {
        List<Store.Event> events = new ArrayList<>();
        for (int second = 0; second <= 8; second++) events.add(event(1, "sample", second * 1000, context("22801", "4G LTE", "unknown")));
        events.add(event(1, "connectivity", 1000, new JSONObject().put("state", "online")));
        events.add(event(1, "connectivity", 5000, new JSONObject().put("state", "outage").put("firstFailureElapsedMs", 2000)));
        events.add(event(1, "connectivity", 8000, new JSONObject().put("state", "unknown")
                .put("outageStartElapsedMs", 2000).put("outageEndElapsedMs", 6000)));
        SessionAnalytics result = new SessionAnalytics(events, 8000);
        assertEquals(4000, result.outageMs);
        assertEquals(5000, result.observedMs);
        assertEquals(1, result.outageCount);
        assertEquals(4000, result.maximumOutageMs);
    }

    @Test public void staleRepeatedOutageCannotFillUnobservedProbeInterval() throws Exception {
        List<Store.Event> events = new ArrayList<>();
        for (int second = 0; second <= 22; second++) events.add(event(1, "sample", second * 1000, context("22801", "4G LTE", "outage")));
        events.add(event(1, "connectivity", 4000, new JSONObject().put("state", "outage").put("firstFailureElapsedMs", 2000)));
        events.add(event(1, "connectivity", 20000, new JSONObject().put("state", "outage").put("firstFailureElapsedMs", 2000)));
        SessionAnalytics result = new SessionAnalytics(events);
        assertEquals(9000, result.outageMs);
        assertEquals(9000, result.observedMs);
        assertEquals(2, result.outageCount);
        assertEquals(7000, result.maximumOutageMs);
    }

    @Test public void probeGapRetainsGpsCollectionButExcludesConnectivity() throws Exception {
        List<Store.Event> events = new ArrayList<>();
        for (int second = 0; second <= 4; second++) events.add(event(1, "sample", second * 1000, context("22801", "4G LTE", "online")));
        events.add(event(1, "measurement_gap", 3000, new JSONObject().put("kind", "probes").put("fromElapsedMs", 1000).put("toElapsedMs", 3000)));
        SessionAnalytics result = new SessionAnalytics(events);
        assertEquals(4000, result.collectionMs);
        assertEquals(2000, result.observedMs);
    }

    @Test public void filtersApplyToTimingProbesAndThroughputTogether() throws Exception {
        JSONObject swiss = context("22801", "4G LTE", "online");
        JSONObject french = context("20801", "5G NR", "outage");
        List<Store.Event> events = Arrays.asList(
                event(1, "sample", 0, swiss), event(1, "sample", 1000, swiss),
                event(1, "probe", 1100, new JSONObject().put("target", "google").put("success", true).put("durationMs", 40).put("context", swiss)),
                event(1, "throughput", 1200, new JSONObject().put("direction", "download").put("complete", true).put("mbps", 100).put("context", swiss)),
                event(1, "sample", 2000, french),
                event(1, "probe", 2100, new JSONObject().put("target", "google").put("success", false).put("context", french)),
                event(1, "throughput", 2200, new JSONObject().put("direction", "download").put("complete", true).put("mbps", 30).put("context", french)),
                event(1, "sample", 3000, french));
        SessionAnalytics result = new SessionAnalytics(events, 3000, SessionAnalytics.operator(swiss), "4G LTE");
        assertEquals(2000, result.totalMs);
        assertEquals(2000, result.observedMs);
        assertEquals(0, result.outageMs);
        assertEquals(1, result.attempts.get("google · au repos")[0]);
        assertEquals(0, result.attempts.get("google · au repos")[1]);
        assertEquals(Collections.singletonList(100.0), result.downloads);
    }

    @Test public void cancelledProbesAreNotCountedAsNetworkFailures() throws Exception {
        List<Store.Event> events = Arrays.asList(event(1, "probe", 1000, new JSONObject().put("target", "google")
                .put("success", false).put("cancelled", true)));
        assertTrue(new SessionAnalytics(events).attempts.isEmpty());
    }

    @Test public void gridCountsSessionsInsteadOfSamplesAndExcludesUnknownAndImpreciseFixes() throws Exception {
        List<List<Store.Event>> trips = Arrays.asList(trip(1, "online"), trip(2, "outage"), trip(3, "unknown"));
        List<SessionAnalytics.SpatialCell> cells = SessionAnalytics.spatialCells(trips, null, null);
        assertEquals(1, cells.size());
        SessionAnalytics.SpatialCell cell = cells.get(0);
        assertEquals(2, cell.visits);
        assertEquals(1, cell.incidentVisits);
        assertEquals(4000, cell.observedMs);
        assertEquals(2000, cell.outageMs);
        assertEquals(0, SessionAnalytics.spatialCells(trips, null, "3G").size());
        JSONObject imprecise = context("22801", "4G LTE", "online").put("accuracy", 51);
        assertFalse(SessionAnalytics.validPosition(imprecise));
        assertFalse(SessionAnalytics.validPosition(new JSONObject(imprecise.toString()).put("accuracy", -1)));
        assertFalse(SessionAnalytics.validPosition(new JSONObject(imprecise.toString()).put("accuracy", 5).put("locationAgeMs", -1)));
    }

    @Test public void fixedProjectionPreservesCellAcrossNearbyLatitudes() throws Exception {
        JSONObject first = context("22801", "4G LTE", "online").put("latitude", 46.8002).put("longitude", 6.6002);
        JSONObject next = new JSONObject(first.toString()).put("latitude", 46.8003);
        List<Store.Event> events = Arrays.asList(event(1, "sample", 0, first), event(1, "sample", 1000, next), event(1, "sample", 2000, next));
        assertEquals(1, SessionAnalytics.spatialCells(Collections.singletonList(events), null, null).size());
    }

    @Test public void completeUnknownTechSpeedDoesNotPolluteTechnologyFilter() throws Exception {
        List<Store.Event> events = Collections.singletonList(event(1, "throughput", 1000,
                new JSONObject().put("direction", "upload").put("complete", true).put("mbps", 20)));
        assertTrue(new SessionAnalytics(events, 1000, null, "4G LTE").uploads.isEmpty());
        assertEquals("Inconnue", SessionAnalytics.technology(new JSONObject()));
        assertEquals("5G NR", SessionAnalytics.technology(new JSONObject().put("radioType", 20)));
    }

    @Test public void radioSummaryWeightsTimeAndIgnoresStaleSignal() throws Exception {
        JSONObject strong = context("22801", "4G LTE", "online").put("rsrp", -80).put("signalAgeMs", 0);
        JSONObject weak = context("22801", "4G LTE", "online").put("rsrp", -120).put("signalAgeMs", 0);
        JSONObject stale = context("22801", "4G LTE", "online").put("rsrp", -140).put("signalAgeMs", 6000);
        List<Store.Event> events = Arrays.asList(event(1, "sample", 0, strong), event(1, "sample", 3000, weak),
                event(1, "sample", 4000, stale), event(1, "sample", 5000, stale));
        SessionAnalytics result = new SessionAnalytics(events);
        assertTrue(result.report(), result.report().contains("rsrp médian pondéré  -80,0 dBm"));
        assertTrue(result.report(), result.report().contains("Temps couvert par un signal récent  0h 00min 04s"));
    }

    @Test public void latencyOverlappingSpeedStartBelongsToLoadedDistribution() throws Exception {
        List<Store.Event> events = Arrays.asList(
                event(1, "probe", 3000, new JSONObject().put("target", "google").put("success", true).put("durationMs", 2000)
                        .put("underLoad", false).put("attemptStartElapsedMs", 1000).put("attemptEndElapsedMs", 3000)),
                event(1, "speed_phase", 2000, new JSONObject().put("testId", "t").put("direction", "download")
                        .put("state", "started").put("startElapsedMs", 2000)),
                event(1, "speed_phase", 12000, new JSONObject().put("testId", "t").put("direction", "download")
                        .put("state", "finished").put("endElapsedMs", 12000)));
        SessionAnalytics result = new SessionAnalytics(events);
        assertEquals(1, result.attempts.get("google · sous charge")[0]);
        assertFalse(result.attempts.containsKey("google · au repos"));
        assertFalse(SessionAnalytics.probeUnderLoad(new JSONObject().put("attemptStartElapsedMs", 0).put("attemptEndElapsedMs", 2000), SessionAnalytics.loadIntervals(events)));
    }

    @Test public void tenSecondProbesKeepConnectivityKnownUntilNextScheduledObservation() throws Exception {
        List<Store.Event> events = new ArrayList<>();
        for (int second = 0; second <= 22; second++) events.add(event(1, "sample", second * 1000, context("22801", "4G LTE", "online")));
        for (int second : new int[]{0, 10, 20}) events.add(event(1, "connectivity", second * 1000,
                new JSONObject().put("state", "online").put("validForMs", 21000)
                        .put("probeIntervalMs", 10000).put("speedIntervalMs", 60000)));
        SessionAnalytics result = new SessionAnalytics(events);
        assertEquals(22000, result.collectionMs);
        assertEquals(22000, result.observedMs);
        assertEquals(0, result.outageMs);
        assertTrue(result.report().contains("Intervalle des sondes  10,0 s"));
        assertTrue(result.report().contains("Intervalle des cycles de débit  60,0 s"));
    }

    @Test public void configurableFreshnessPreservesExplicitGapsAndExpiresMissingObservations() throws Exception {
        List<Store.Event> events = new ArrayList<>();
        for (int second = 0; second <= 32; second++) events.add(event(1, "sample", second * 1000, context("22801", "4G LTE", "online")));
        events.add(event(1, "connectivity", 0, new JSONObject().put("state", "online").put("validForMs", 21000)));
        events.add(event(1, "connectivity", 30000, new JSONObject().put("state", "online").put("validForMs", 21000)));
        events.add(event(1, "measurement_gap", 15000, new JSONObject().put("kind", "probes").put("fromElapsedMs", 10000).put("toElapsedMs", 15000)));
        SessionAnalytics result = new SessionAnalytics(events);
        assertEquals(32000, result.collectionMs);
        assertEquals(18000, result.observedMs);
        assertEquals(0, result.outageMs);
        assertEquals(5000, SessionAnalytics.connectivityValidForMs(new JSONObject()));
        assertEquals(5000, SessionAnalytics.connectivityValidForMs(new JSONObject().put("validForMs", -1)));
    }
}
