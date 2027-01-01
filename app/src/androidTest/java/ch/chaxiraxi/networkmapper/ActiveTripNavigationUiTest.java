package ch.chaxiraxi.networkmapper;

import android.app.KeyguardManager;
import android.content.Context;
import android.os.PowerManager;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.TextView;

import androidx.lifecycle.Lifecycle;
import androidx.test.core.app.ActivityScenario;
import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;

import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.util.List;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicLong;
import java.util.function.Predicate;

import static androidx.test.espresso.Espresso.pressBack;
import static androidx.test.espresso.Espresso.onView;
import static androidx.test.espresso.action.ViewActions.click;
import static androidx.test.espresso.matcher.ViewMatchers.withText;
import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Exercises a synthetic active Room session without starting the recording service. */
@RunWith(AndroidJUnit4.class)
public class ActiveTripNavigationUiTest {
    @Test public void syntheticActiveTripStaysLiveAndRejectsStaleClick() throws Exception {
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assumeTrue("Only the isolated package may run this UI test",
                "ch.chaxiraxi.networkmapper.v01test".equals(app.getPackageName()));
        assumeTrue("Screen must already be available", app.getSystemService(PowerManager.class).isInteractive()
                && !app.getSystemService(KeyguardManager.class).isKeyguardLocked());
        Store store = Store.get(app);
        assertFalse("No actual recording may be running", RecordingService.isRunning());
        assertEquals(0, store.activeSessionId());
        assertTrue("Isolated package must not contain prior sessions", store.syncSessions().isEmpty());
        assertNull("No account is needed for this test", new Settings(app).account());
        Store.Session old = new Store.Session();
        old.startedUtc = 1700000000000L;
        old.endedUtc = old.startedUtc + 2000;
        old.status = "completed";
        old.profile = "{}";
        Store.Event oldEvent = new Store.Event();
        oldEvent.utc = old.startedUtc;
        oldEvent.elapsedNanos = 1_000_000L;
        oldEvent.kind = "sample";
        oldEvent.json = "{\"status\":\"online\"}";
        long active = 0, stale = 0;
        long originalServiceId = RecordingService.currentSessionId;
        try {
            store.importSession(old, List.of(oldEvent), false);
            try (ActivityScenario<MainActivity> scenario = ActivityScenario.launch(MainActivity.class)) {
                waitFor(scenario, activity -> (Boolean) field(activity, "ready"), "initial screen");
                waitFor(scenario, activity -> field(activity, "liveTripButton") != null, "record controls");
                scenario.onActivity(activity -> assertEquals(View.GONE, ((View) field(activity, "liveTripButton")).getVisibility()));
                active = store.startSession();
                RecordingService.currentSessionId = active;
                store.add(active, "sample", new JSONObject().put("status", "online").put("operator", "22801")
                        .put("latitude", 46.8).put("longitude", 6.6).put("accuracy", 5));
                store.add(active, "probe", new JSONObject().put("target", "nuc").put("success", true).put("durationMs", 42));
                store.add(active, "connectivity", new JSONObject().put("state", "online"));
                waitFor(scenario, activity -> ((View) field(activity, "liveTripButton")).getVisibility() == View.VISIBLE,
                        "active-trip button");
                scenario.onActivity(activity -> {
                    Button stop = (Button) field(activity, "recordingButton");
                    Button view = (Button) field(activity, "liveTripButton");
                    assertEquals("Arrêter l’enregistrement", stop.getText().toString());
                    ViewGroup parent = (ViewGroup) stop.getParent();
                    assertEquals(parent.indexOfChild(stop) + 1, parent.indexOfChild(view));
                    assertTrue("Button must fit the screen", view.getWidth() > 0 && view.getRight() <= parent.getWidth());
                    view.performClick();
                });
                final long expected = active;
                waitFor(scenario, activity -> "details".equals(field(activity, "page"))
                        && field(activity, "map") != null && detailId(activity) == expected, "live details and map");
                waitFor(scenario, activity -> detailCount(activity) >= 3, "initial observations");
                scenario.onActivity(activity -> assertTrue(((Button) ((List<?>) field(activity, "navigationTabs")).get(1)).isSelected()));
                selectFirstEvent(scenario);
                waitForEventDialog();
                onView(withText("Fermer")).inRoot(androidx.test.espresso.matcher.RootMatchers.isDialog()).perform(click());
                AtomicLong selection = new AtomicLong();
                scenario.onActivity(activity -> selection.set(((TripPresentation.Selection) field(activity, "selectedObservation")).eventId));
                store.add(active, "probe", new JSONObject().put("target", "nuc").put("success", true).put("durationMs", 37));
                waitFor(scenario, activity -> detailCount(activity) >= 4, "new live observation");
                scenario.onActivity(activity -> assertEquals(selection.get(), ((TripPresentation.Selection) field(activity, "selectedObservation")).eventId));
                scenario.moveToState(Lifecycle.State.STARTED);
                store.add(active, "sample", new JSONObject().put("status", "online").put("operator", "22801")
                        .put("latitude", 46.8001).put("longitude", 6.6001).put("accuracy", 5));
                scenario.moveToState(Lifecycle.State.RESUMED);
                waitFor(scenario, activity -> detailCount(activity) >= 5, "observations after resume");
                scenario.recreate();
                waitFor(scenario, activity -> "details".equals(field(activity, "page"))
                        && field(activity, "map") != null && detailId(activity) == expected, "details after recreation");
                waitFor(scenario, activity -> detailCount(activity) >= 5, "observations after recreation");
                pressBack();
                waitFor(scenario, activity -> "history".equals(field(activity, "page")), "back to trips");
                onView(withText("Enregistrer")).perform(click());
                waitFor(scenario, activity -> field(activity, "liveTripButton") != null
                        && ((View) field(activity, "liveTripButton")).getVisibility() == View.VISIBLE, "reopen active trip");
                scenario.onActivity(activity -> ((View) field(activity, "liveTripButton")).performClick());
                waitFor(scenario, activity -> "details".equals(field(activity, "page")) && detailId(activity) == expected, "reopened details");
                store.finishSession(active, "completed");
                RecordingService.currentSessionId = 0;
                waitFor(scenario, activity -> detailStatus(activity).startsWith("Terminé"), "finished detail");
                pressBack();
                onView(withText("Enregistrer")).perform(click());
                waitFor(scenario, activity -> field(activity, "liveTripButton") != null
                        && ((View) field(activity, "liveTripButton")).getVisibility() == View.GONE, "button hidden after finish");

                stale = store.startSession();
                RecordingService.currentSessionId = stale;
                waitFor(scenario, activity -> ((View) field(activity, "liveTripButton")).getVisibility() == View.VISIBLE, "second active session");
                final View[] captured = new View[1];
                scenario.onActivity(activity -> captured[0] = (View) field(activity, "liveTripButton"));
                store.finishSession(stale, "completed");
                RecordingService.currentSessionId = 0;
                scenario.onActivity(activity -> captured[0].performClick());
                Thread.sleep(600);
                scenario.onActivity(activity -> assertEquals("record", field(activity, "page")));
            }
        } finally {
            RecordingService.currentSessionId = originalServiceId;
            if (active != 0 && store.session(active) != null) {
                store.finishSession(active, "interrupted");
                store.deleteSessions(List.of(active));
            }
            if (stale != 0 && store.session(stale) != null) {
                store.finishSession(stale, "interrupted");
                store.deleteSessions(List.of(stale));
            }
            Store.Session previous = store.sessionByUuid(old.uuid);
            if (previous != null) store.deleteSessions(List.of(previous.id));
        }
    }

    private static void waitFor(ActivityScenario<MainActivity> scenario, Predicate<MainActivity> condition, String label) throws Exception {
        AtomicBoolean ready = new AtomicBoolean();
        for (int attempt = 0; attempt < 100 && !ready.get(); attempt++) {
            scenario.onActivity(activity -> ready.set(condition.test(activity)));
            if (!ready.get()) Thread.sleep(100);
        }
        assertTrue(label, ready.get());
    }

    private static Object field(Object target, String name) {
        try { Field field = target.getClass().getDeclaredField(name); field.setAccessible(true); return field.get(target); }
        catch (ReflectiveOperationException error) { throw new AssertionError(error); }
    }

    private static long detailId(MainActivity activity) { return ((long[]) field(activity, "detailIds"))[0]; }
    private static String detailStatus(MainActivity activity) {
        Object details = field(activity, "tripDetails");
        if (details == null) return "";
        List<?> statuses = (List<?>) field(details, "statuses");
        return statuses.isEmpty() ? "" : ((TextView) statuses.get(0)).getText().toString();
    }
    private static int detailCount(MainActivity activity) {
        String value = detailStatus(activity);
        java.util.regex.Matcher match = java.util.regex.Pattern.compile("(\\d+) mesures").matcher(value);
        return match.find() ? Integer.parseInt(match.group(1)) : 0;
    }
    private static void waitForEventDialog() throws Exception {
        long deadline = System.nanoTime() + java.util.concurrent.TimeUnit.SECONDS.toNanos(10);
        while (System.nanoTime() < deadline) {
            try {
                onView(withText("Fermer")).inRoot(androidx.test.espresso.matcher.RootMatchers.isDialog()).check(androidx.test.espresso.assertion.ViewAssertions.matches(
                        androidx.test.espresso.matcher.ViewMatchers.isDisplayed()));
                return;
            } catch (androidx.test.espresso.NoMatchingViewException | AssertionError notReady) {
                Thread.sleep(50);
            }
        }
        throw new AssertionError("Event details dialog did not open");
    }

    private static void selectFirstEvent(ActivityScenario<MainActivity> scenario) throws Exception {
        waitFor(scenario, activity -> {
            Object details = field(activity, "tripDetails");
            if (details == null) return false;
            List<?> lists = (List<?>) field(details, "eventLists");
            return !lists.isEmpty() && !((List<?>) field(lists.get(0), "rows")).isEmpty();
        }, "event selection available");
        scenario.onActivity(activity -> {
            Object details = field(activity, "tripDetails");
            Object list = ((List<?>) field(details, "eventLists")).get(0);
            TripPresentation.Selection selection = (TripPresentation.Selection) ((List<?>) field(list, "rows")).get(0);
            try {
                Method method = MainActivity.class.getDeclaredMethod("selectEvent", TripPresentation.Selection.class);
                method.setAccessible(true);
                method.invoke(activity, selection);
            } catch (ReflectiveOperationException error) { throw new AssertionError(error); }
        });
    }

}
