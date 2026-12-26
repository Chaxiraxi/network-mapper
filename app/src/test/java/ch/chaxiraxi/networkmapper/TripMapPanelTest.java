package ch.chaxiraxi.networkmapper;

import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Test;
import java.util.Arrays;
import java.util.ArrayList;
import java.util.List;
import java.util.Collections;
import static org.junit.Assert.*;

public class TripMapPanelTest {
    private Store.Event event(long sessionId, String kind, long elapsedMs, JSONObject data) {
        Store.Event event = new Store.Event();
        event.sessionId = sessionId;
        event.kind = kind;
        event.elapsedNanos = elapsedMs * 1000000;
        event.utc = 12345;
        event.json = data.toString();
        return event;
    }

    @Test public void throughputSelectionUsesWholeFlowIntervalDespiteCivilClockJump() throws Exception {
        JSONObject flow1 = new JSONObject().put("callStartElapsedMs", 1200).put("callEndElapsedMs", 11200);
        JSONObject flow2 = new JSONObject().put("callStartElapsedMs", 1300).put("callEndElapsedMs", 11500);
        Store.Event throughput = event(1, "throughput", 12000, new JSONObject()
                .put("startElapsedMs", 1000).put("endElapsedMs", 12000)
                .put("flows", new JSONArray().put(flow1).put(flow2)));
        throughput.utc = -999999;
        assertArrayEquals(new long[]{1200, 11500}, TripMapPanel.interval(throughput, Collections.singletonList(throughput)));
    }

    @Test public void outageSelectionHonorsBackdatedStartAndExplicitEnd() throws Exception {
        Store.Event outage = event(1, "connectivity", 5000, new JSONObject().put("state", "outage").put("firstFailureElapsedMs", 2000));
        Store.Event unrelated = event(2, "connectivity", 5500, new JSONObject().put("state", "online"));
        Store.Event recovery = event(1, "connectivity", 9000, new JSONObject().put("state", "unknown").put("outageEndElapsedMs", 7000));
        assertArrayEquals(new long[]{2000, 7000}, TripMapPanel.interval(outage, Arrays.asList(outage, unrelated, recovery)));
    }

    @Test public void recorderGapClosesSelectedOutageAtLastObservation() throws Exception {
        Store.Event outage = event(1, "connectivity", 5000, new JSONObject().put("state", "no_cellular"));
        Store.Event gap = event(1, "measurement_gap", 20000, new JSONObject().put("startElapsedMs", 6000).put("endElapsedMs", 20000));
        assertArrayEquals(new long[]{5000, 6000}, TripMapPanel.interval(outage, Arrays.asList(outage, gap)));
    }

    @Test public void technologyAndOperatorFiltersBothApply() throws Exception {
        JSONObject context = new JSONObject().put("operatorName", "Swisscom").put("operator", "22801").put("technology", "4G LTE");
        String operator = SessionAnalytics.operator(context);
        assertTrue(TripMapPanel.matches(context, operator, "4G LTE"));
        assertFalse(TripMapPanel.matches(context, operator, "5G NR"));
        assertFalse(TripMapPanel.matches(context, "Orange 20801", "4G LTE"));
    }

    @Test public void outageSelectionUsesSessionConnectivityValidityBeyondFiveSeconds() throws Exception {
        Store.Event outage = event(1, "connectivity", 0, new JSONObject().put("state", "outage")
                .put("firstFailureElapsedMs", 0).put("validForMs", 21000));
        List<Store.Event> events = new ArrayList<>();
        events.add(outage);
        for (int second = 0; second <= 10; second++) events.add(event(1, "sample", second * 1000,
                new JSONObject().put("status", "outage")));
        assertArrayEquals(new long[]{0, 10000}, TripMapPanel.interval(outage, events));
    }

    @Test public void latestValidGpsFixIsAvailableBeforeNextSampleAndDoesNotBridgeGpsLoss() throws Exception {
        JSONObject first = new JSONObject().put("latitude", 46.1).put("longitude", 7.0);
        JSONObject next = new JSONObject().put("latitude", 46.2).put("longitude", 7.0);
        JSONObject raw = new JSONObject().put("latitude", 46.3).put("longitude", 7.0).put("measuredElapsedNanos", 4_000_000_000L);
        JSONObject stale = new JSONObject().put("latitude", 46.4).put("longitude", 7.0).put("locationAgeMs", 4000);
        List<Store.Event> events = Arrays.asList(event(1, "sample", 1000, first),
                event(1, "sample", 2000, new JSONObject()), event(1, "sample", 3000, next),
                event(1, "location", 4000, raw), event(1, "sample", 5000, stale));

        SessionAnalytics.Input input = new SessionAnalytics.Input(events);
        SessionAnalytics analytics = new SessionAnalytics(input, 4000, null, null);
        TripPresentation trip = new TripPresentation(1, 0, new TripPresentation.Summary(analytics, input.ordered, null),
                input, analytics, 4000, null, null);
        assertEquals(46.3, trip.latestPosition.latitude, 0.00001);
        assertEquals(2, trip.positions.size());
        assertEquals(2, trip.route.size());
        assertNotEquals(trip.positions.get(0).run, trip.positions.get(1).run);
        assertEquals(5, trip.observationCount);
    }
}
