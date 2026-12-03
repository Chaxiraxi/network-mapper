package ch.chaxiraxi.networkmapper;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import static org.junit.Assert.*;

@RunWith(AndroidJUnit4.class)
public class SessionAnalyticsTest {
    private Store.Event event(String kind, long elapsedMs, JSONObject data) {
        Store.Event event = new Store.Event();
        event.sessionId = 1;
        event.kind = kind;
        event.elapsedNanos = elapsedMs * 1000000;
        event.utc = 1700000000000L + elapsedMs;
        event.json = data.toString();
        return event;
    }
    @Test public void backdatedFailureAndCollectionGapDoNotInflateOutage() throws Exception {
        List<Store.Event> events = new ArrayList<>();
        for (int i = 0; i <= 4; i++) events.add(event("sample", i * 1000, new JSONObject()));
        events.add(event("connectivity", 4500, new JSONObject().put("state", "outage").put("firstFailureElapsedMs", 2000)));
        events.add(event("sample", 5000, new JSONObject()));
        events.add(event("sample", 20000, new JSONObject()));
        events.add(event("sample", 21000, new JSONObject()));
        events.add(event("connectivity", 22000, new JSONObject().put("state", "online")));
        events.add(event("sample", 22000, new JSONObject()));
        SessionAnalytics analytics = new SessionAnalytics(events, 22000);
        assertEquals(7000, analytics.collectionMs);
        assertEquals(3000, analytics.observedMs);
        assertEquals(3000, analytics.outageMs);
        assertEquals(3000, analytics.maximumOutageMs);
        assertEquals(1, analytics.outageCount);
    }
    @Test public void evenMedianAndFailureRateRetainTheirDefinitions() throws Exception {
        assertEquals(15, SessionAnalytics.median(Arrays.asList(10.0, 20.0)), 0);
        List<Store.Event> events = Arrays.asList(
                event("probe", 0, new JSONObject().put("target", "google").put("success", true).put("durationMs", 10)),
                event("probe", 1000, new JSONObject().put("target", "google").put("success", false).put("durationMs", 3000)));
        SessionAnalytics analytics = new SessionAnalytics(events);
        assertEquals(1, analytics.attempts.get("google · au repos")[1]);
        assertEquals(10, SessionAnalytics.median(analytics.latencies.get("google · au repos")), 0);
    }
    @Test public void projectedGridDoesNotMoveLongitudeWithLatitude() throws Exception {
        JSONObject first = new JSONObject().put("latitude", 46.80001).put("longitude", 6.60001).put("accuracy", 5);
        JSONObject second = new JSONObject(first.toString()).put("latitude", 46.80002);
        SessionAnalytics analytics = new SessionAnalytics(Arrays.asList(event("sample", 0, first), event("sample", 1000, second)));
        assertEquals(1, analytics.spatialVisits.size());
    }
}

