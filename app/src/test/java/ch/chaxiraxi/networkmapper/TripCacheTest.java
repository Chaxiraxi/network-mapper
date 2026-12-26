package ch.chaxiraxi.networkmapper;

import org.json.JSONObject;
import org.junit.Rule;
import org.junit.Test;
import org.junit.rules.TemporaryFolder;
import java.io.File;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import static org.junit.Assert.*;

public class TripCacheTest {
    @Rule public TemporaryFolder folder = new TemporaryFolder();

    @Test public void restoresPreparedRouteChartAndSelectionAfterRestart() throws Exception {
        File directory = folder.newFolder();
        Store.Session session = session(40);
        String key = TripCache.key(session, 3, null, null);
        TripPresentation trip = trip(session);
        new TripCache(directory).put(key, true, trip, () -> true);

        TripPresentation restored = new TripCache(directory).get(key, true);
        assertNotNull(restored);
        assertEquals(trip.summary.report, restored.summary.report);
        assertEquals(trip.observationCount, restored.observationCount);
        assertEquals(trip.recordedSpanMs, restored.recordedSpanMs);
        assertEquals(trip.latestPosition.latitude, restored.latestPosition.latitude, 0);
        assertEquals(2, restored.positions.size());
        assertEquals(2, restored.route.size());
        assertEquals(TripPresentation.OUTAGE, restored.route.get(0).color);
        TripPresentation.Selection selected = restored.chart.nearest(TripPresentation.CONNECTION, 1500);
        assertNotNull(selected);
        assertEquals(1, selected.eventId);
        assertEquals(1000, selected.start);
        assertEquals(2000, selected.end);
        assertNull(new TripCache(directory).get(TripCache.key(session, 4, null, null), true));
        assertNull(new TripCache(directory).get(TripCache.key(session, 3, null, "5G NR"), true));
    }

    @Test public void rejectsCorruptionAndStaleWritesAndRemovesAllVariants() throws Exception {
        File directory = folder.newFolder();
        Store.Session session = session(7);
        TripPresentation trip = trip(session);
        String key = TripCache.key(session, 3, null, null);
        String filtered = TripCache.key(session, 3, "Provider", null);
        TripCache cache = new TripCache(directory);
        cache.put(key, true, trip, () -> false);
        assertNull(cache.get(key, true));
        cache.put(key, true, trip, () -> true);
        cache.put(filtered, true, trip, () -> true);
        assertNotNull(new TripCache(directory).get(filtered, true));
        Files.write(new File(directory, key + ".trip").toPath(), new byte[]{1, 2, 3});
        assertNull(new TripCache(directory).get(key, true));
        cache.remove(Collections.singletonList(7L));
        assertNull(cache.get(key, true));
        assertNull(cache.get(filtered, true));
        assertEquals(0, directory.list().length);
    }

    @Test public void evictsOldFilesAndKeepsActiveSnapshotsInMemory() throws Exception {
        File directory = folder.newFolder();
        Store.Session first = session(1), second = session(2);
        String a = TripCache.key(first, 3, null, null), b = TripCache.key(second, 3, null, null);
        TripPresentation one = trip(first);
        new TripCache(directory).put(a, true, one, () -> true);
        File original = new File(directory, a + ".trip");
        assertTrue(original.setLastModified(1000));
        TripCache limited = new TripCache(directory, original.length() + 128);
        limited.put(b, true, trip(second), () -> true);
        assertFalse(original.exists());
        assertNotNull(new TripCache(directory).get(b, true));
        limited.put(a, false, one, () -> true);
        assertSame(one, limited.get(a, false));
        assertNull(new TripCache(directory).get(a, false));
    }

    private static Store.Session session(long id) {
        Store.Session session = new Store.Session();
        session.id = id;
        session.status = "completed";
        return session;
    }

    private static TripPresentation trip(Store.Session session) throws Exception {
        List<Store.Event> events = new ArrayList<>();
        events.add(event(session, 1, 1000, "connectivity", new JSONObject().put("state", "outage")));
        JSONObject fix = new JSONObject().put("latitude", 46.8).put("longitude", 8.2).put("accuracy", 5)
                .put("status", "outage").put("technology", "4G LTE");
        events.add(event(session, 2, 1000, "sample", fix));
        events.add(event(session, 3, 2000, "sample", fix));
        SessionAnalytics.Input input = new SessionAnalytics.Input(events);
        SessionAnalytics analytics = new SessionAnalytics(input, 1000, null, null);
        return new TripPresentation(session.id, session.startedUtc,
                new TripPresentation.Summary(analytics, input.ordered, null), input, analytics, 1000, null, null);
    }

    private static Store.Event event(Store.Session session, long id, long time, String kind, JSONObject data) {
        Store.Event event = new Store.Event();
        event.id = id;
        event.sessionId = session.id;
        event.elapsedNanos = time * 1000000;
        event.kind = kind;
        event.json = data.toString();
        return event;
    }
}
