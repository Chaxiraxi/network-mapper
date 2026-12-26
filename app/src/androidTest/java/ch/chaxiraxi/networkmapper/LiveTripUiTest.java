package ch.chaxiraxi.networkmapper;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.os.SystemClock;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import androidx.test.platform.app.InstrumentationRegistry;
import org.json.JSONObject;
import org.junit.Assume;
import org.junit.Test;
import org.mapsforge.map.android.view.MapView;
import java.util.List;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.BooleanSupplier;
import java.util.function.Predicate;
import static org.junit.Assert.*;

/** Exercise live updates with deterministic positions, without requesting GPS or making network calls. */
public class LiveTripUiTest {
    private View root;
    private static void main(Runnable action) { InstrumentationRegistry.getInstrumentation().runOnMainSync(action); }

    private static View find(View view, Predicate<View> test) {
        if (test.test(view)) return view;
        if (view instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) view;
            for (int i = 0; i < group.getChildCount(); i++) {
                View match = find(group.getChildAt(i), test);
                if (match != null) return match;
            }
        }
        return null;
    }

    private Button button(String suffix) {
        return (Button) find(root, v -> v instanceof Button && ((Button) v).getText().toString().endsWith(suffix));
    }

    private MapView map() { return (MapView) find(root, v -> v instanceof MapView); }
    private boolean centered(double latitude) {
        return map() != null && Math.abs(map().getModel().mapViewPosition.getCenter().latitude - latitude) < 0.0001;
    }

    private void await(String label, BooleanSupplier condition) {
        AtomicBoolean ok = new AtomicBoolean();
        long limit = SystemClock.elapsedRealtime() + 12000;
        do {
            main(() -> ok.set(condition.getAsBoolean()));
            if (ok.get()) return;
            SystemClock.sleep(50);
        } while (SystemClock.elapsedRealtime() < limit);
        fail(label);
    }

    private static void sample(Store store, long id, double latitude) throws Exception {
        store.add(id, "sample", new JSONObject().put("latitude", latitude).put("longitude", 7.0)
                .put("locationAgeMs", 0).put("accuracy", 5));
    }

    @Test public void longTripKeepsTheRouteWhenAnObservationArrivesLate() throws Exception {
        List<Store.Event> rows = new java.util.ArrayList<>();
        for (int i = 0; i < 10800; i++) {
            Store.Event e = new Store.Event();
            e.id = i + 1;
            e.sessionId = 1;
            e.kind = "sample";
            e.elapsedNanos = (i + 1L) * 1_000_000_000L;
            e.utc = 1900000000000L + e.elapsedNanos / 1_000_000;
            e.json = new JSONObject().put("latitude", 46.0 + i * 0.00001).put("longitude", 7.0).toString();
            rows.add(e);
        }
        Store.Event delayed = rows.remove(rows.size() - 2);
        delayed.id = 10801;
        SessionAnalytics.Input input = new SessionAnalytics.Input(rows);
        TripPresentation first = prepare(input);
        long start = SystemClock.elapsedRealtime();
        input.append(List.of(delayed));
        TripPresentation updated = prepare(input);
        updated.reuseRoute(first);
        android.util.Log.i("LiveTripTest", "10800 samples, append + analysis + presentation (ms) = "
                + (SystemClock.elapsedRealtime() - start));
        assertEquals(10800, updated.positions.size());
        assertSame(first.route.get(0), updated.route.get(0));
        assertEquals(46.10799, updated.latestPosition.latitude, 0.000001);
    }

    private static TripPresentation prepare(SessionAnalytics.Input input) {
        SessionAnalytics stats = new SessionAnalytics(input, input.spanMs(), null, null);
        TripPresentation.Summary summary = new TripPresentation.Summary(stats, input.ordered, null);
        return new TripPresentation(1, 1900000000000L, summary, input, stats, input.spanMs(), null, null);
    }

    @Test public void liveSelectionRecenterAndStop() throws Exception {
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        Store store = Store.get(app);
        Assume.assumeTrue(store.activeSessionId() == 0 && !RecordingService.isRunning());
        Activity activity = InstrumentationRegistry.getInstrumentation().startActivitySync(
                new Intent(app, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        main(() -> root = activity.findViewById(android.R.id.content));
        long id = 0;
        try {
            await("Accueil", () -> button("Démarrer l’enregistrement") != null);
            long active = store.startSession();
            id = active;
            sample(store, id, 46.0);
            store.add(id, "connectivity", new JSONObject().put("state", "online"));
            SystemClock.sleep(100);
            sample(store, id, 46.1);
            main(() -> button("Trajets").performClick());
            await("Trajet actif", () -> root.findViewWithTag(active) != null);
            main(() -> root.findViewWithTag(active).performClick());
            await("Dernière position", () -> centered(46.1) && button("Connexion confirmée") != null);
            main(() -> {
                assertNull(button("Exporter au format ZIP"));
                map().setZoomLevel((byte) 14);
            });
            long start = SystemClock.elapsedRealtime();
            sample(store, id, 46.2);
            await("Suivi", () -> centered(46.2));
            android.util.Log.i("LiveTripTest", "Room to camera (ms) = " + (SystemClock.elapsedRealtime() - start));
            main(() -> button("Connexion confirmée").performClick());
            await("Position passée", () -> centered(46.0));
            sample(store, id, 46.3);
            store.add(id, "connectivity", new JSONObject().put("state", "partial"));
            await("Actualisation durant la sélection", () -> button("Accessibilité partielle") != null);
            main(() -> {
                assertTrue(centered(46.0));
                assertEquals(14, map().getModel().mapViewPosition.getZoomLevel());
                button("Recentrer sur la position actuelle").performClick();
            });
            await("Recentrage", () -> centered(46.3));
            store.finishSession(id, "interrupted");
            await("Export après arrêt", () -> button("Exporter au format ZIP") != null);
            main(() -> button("Trajets").performClick());
            await("Historique", () -> root.findViewWithTag(active) != null);
            main(() -> root.findViewWithTag(active).performClick());
            await("Départ à la réouverture", () -> centered(46.0));
        } finally {
            main(activity::finish);
            if (id != 0) {
                store.finishSession(id, "completed");
                store.deleteSessions(List.of(id));
            }
        }
    }
}
