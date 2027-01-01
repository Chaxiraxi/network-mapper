package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.os.SystemClock;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.TextView;

import androidx.test.core.app.ActivityScenario;
import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.mapsforge.core.model.LatLong;
import org.mapsforge.map.android.view.MapView;
import org.mapsforge.map.layer.GroupLayer;
import org.mapsforge.map.layer.Layer;
import org.mapsforge.map.layer.overlay.Polyline;

import java.util.HashSet;
import java.util.Set;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.Predicate;

import static org.junit.Assert.*;

@RunWith(AndroidJUnit4.class)
public class StationaryTripDetailsUiTest {
    private static final long MS = 1_000_000L;
    private static final double LONGITUDE = 7.1234;

    @Test public void stationaryStopWithTrimDisplaysOnlyTheRetainedMeasurements() throws Exception {
        verifyClosedTrip(true);
    }

    @Test public void stationaryStopWithoutTrimDisplaysMeasurementsFromTheSecondDelay() throws Exception {
        verifyClosedTrip(false);
    }

    private void verifyClosedTrip(boolean trim) throws Exception {
        Context context = InstrumentationRegistry.getInstrumentation().getTargetContext();
        RecordingServiceTest.requireIsolatedSettings(context);
        Store store = Store.get(context);
        assertFalse("The isolated recorder must be idle", RecordingService.isRunning());
        assertEquals(0, store.activeSessionId());
        long id = store.startSession();
        Store.Session created = store.session(id);
        assertNotNull(created);
        String uuid = created.uuid;
        try {
            long start = new JSONObject(created.profile).getLong("startedElapsedNanos");
            connectivity(store, id, start, 100, "online");
            sample(store, id, start, 350, 46.1234);
            sample(store, id, start, 650, 46.1235);
            connectivity(store, id, start, 1_150, "outage");
            sample(store, id, start, 1_400, 46.1236);
            sample(store, id, start, 2_250, 46.1237);
            if (!trim) SystemClock.sleep(2_500);
            store.finishStationarySession(id, trim ? start + 1_000 * MS : 0,
                    trim ? created.startedUtc + 1_000 : 0);
            Store.Session closed = store.session(id);
            assertNotNull(closed);
            JSONObject profile = new JSONObject(closed.profile);
            long elapsed = (profile.getLong("endedElapsedNanos") - start) / MS;
            if (trim) assertEquals(1_000, elapsed);
            else assertTrue("The second delay must be within the recorded duration", elapsed >= 2_250);
            String duration = SessionAnalytics.duration(elapsed);
            String expectedStatus = "Arrêté après immobilité"
                    + (trim ? " · délai d’attente retiré" : "") + " · " + duration
                    + " · " + (trim ? 3 : 6) + " mesures";

            try (ActivityScenario<MainActivity> scenario = ActivityScenario.launch(MainActivity.class)) {
                await(scenario, "Trip history tab", root -> button(root, "Trajets") != null);
                scenario.onActivity(activity -> button(activity.findViewById(android.R.id.content), "Trajets").performClick());
                await(scenario, "Synthetic trip history row", root -> root.findViewWithTag(id) != null);
                scenario.onActivity(activity -> activity.findViewById(android.R.id.content).findViewWithTag(id).performClick());
                await(scenario, "Closed-trip summary and map",
                        root -> text(root, expectedStatus) && find(root, view -> view instanceof MapView) != null);
                scenario.onActivity(activity -> {
                    View root = activity.findViewById(android.R.id.content);
                    TextView overview = (TextView) find(root, view -> view instanceof TextView
                            && ((TextView) view).getText().toString().startsWith("Durée " + duration + " · Réseau observé "));
                    assertNotNull("Summary must reflect the displayed recording duration", overview);
                    if (trim) assertTrue(overview.getText().toString().endsWith("Coupures 0h 00min 00s"));
                    else assertFalse(overview.getText().toString().endsWith("Coupures 0h 00min 00s"));
                    MapView map = (MapView) find(root, view -> view instanceof MapView);
                    Set<LatLong> plotted = routePoints(map);
                    Set<LatLong> retained = new HashSet<>(Set.of(point(46.1234), point(46.1235)));
                    if (!trim) retained.addAll(Set.of(point(46.1236), point(46.1237)));
                    assertEquals(retained, plotted);
                });
            }
        } finally {
            Store.TripHead head = store.syncHead(uuid);
            assertNotNull(head.session);
            assertEquals(id, head.session.id);
            if ("active".equals(head.session.status)) store.finishSession(id, "completed");
            assertTrue(store.syncDelete(uuid, id, store.syncHead(uuid).revision));
        }
    }

    private static void connectivity(Store store, long id, long start, long atMs, String state) throws Exception {
        store.addRecordingEvent(id, "connectivity", new JSONObject().put("state", state), start + atMs * MS);
    }

    private static void sample(Store store, long id, long start, long atMs, double latitude) throws Exception {
        store.addRecordingEvent(id, "sample", new JSONObject().put("latitude", latitude).put("longitude", LONGITUDE)
                .put("locationAgeMs", 0).put("accuracy", 5), start + atMs * MS);
    }

    private static LatLong point(double latitude) { return new LatLong(latitude, LONGITUDE); }

    private static Set<LatLong> routePoints(MapView map) {
        Set<LatLong> result = new HashSet<>();
        for (Layer layer : map.getLayerManager().getLayers()) {
            if (!(layer instanceof GroupLayer)) continue;
            for (Layer child : ((GroupLayer) layer).layers) {
                if (child instanceof Polyline) result.addAll(((Polyline) child).getLatLongs());
            }
        }
        return result;
    }

    private static boolean text(View root, String label) {
        return find(root, view -> view instanceof TextView && label.contentEquals(((TextView) view).getText())) != null;
    }

    private static Button button(View root, String label) {
        return (Button) find(root, view -> view instanceof Button && label.contentEquals(((Button) view).getText()));
    }

    private static View find(View root, Predicate<View> matcher) {
        if (matcher.test(root)) return root;
        if (root instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) root;
            for (int i = 0; i < group.getChildCount(); i++) {
                View match = find(group.getChildAt(i), matcher);
                if (match != null) return match;
            }
        }
        return null;
    }

    private static void await(ActivityScenario<MainActivity> scenario, String message, Predicate<View> ready) {
        AtomicBoolean matched = new AtomicBoolean();
        long deadline = SystemClock.elapsedRealtime() + 12_000;
        do {
            scenario.onActivity(activity -> matched.set(ready.test(activity.findViewById(android.R.id.content))));
            if (matched.get()) return;
            SystemClock.sleep(50);
        } while (SystemClock.elapsedRealtime() < deadline);
        fail(message);
    }
}
