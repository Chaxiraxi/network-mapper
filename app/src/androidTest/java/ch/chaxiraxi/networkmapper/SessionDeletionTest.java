package ch.chaxiraxi.networkmapper;

import static org.junit.Assert.*;
import static androidx.test.espresso.Espresso.onView;
import static androidx.test.espresso.matcher.ViewMatchers.withText;
import static androidx.test.espresso.matcher.RootMatchers.isDialog;
import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.os.SystemClock;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.CheckBox;
import androidx.test.platform.app.InstrumentationRegistry;
import androidx.test.runner.lifecycle.ActivityLifecycleMonitorRegistry;
import androidx.test.runner.lifecycle.Stage;
import org.json.JSONObject;
import org.junit.Assume;
import org.junit.Test;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.BooleanSupplier;

/** Exercises only records created by this test. Select-all is inspected and cleared before confirming. */
public class SessionDeletionTest {
    @Test public void singleBulkAndSelectAllRespectConfirmationAndTheActiveSession() throws Exception {
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        Assume.assumeTrue("Only the isolated package may run this test",
                "ch.chaxiraxi.networkmapper.v01test".equals(app.getPackageName()));
        Store store = Store.get(app);
        Assume.assumeFalse(RecordingService.isRunning());
        Assume.assumeTrue(store.activeSessionId() == 0);
        Set<Long> originalIds = new HashSet<>();
        for (Store.Session session : store.sessions()) originalIds.add(session.id);
        List<Long> fixtures = new ArrayList<>();
        AtomicReference<Activity> activity = new AtomicReference<>();
        try {
            activity.set(InstrumentationRegistry.getInstrumentation().startActivitySync(
                    new Intent(app, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)));
            await(() -> hasButton(activity.get(), "Démarrer l’enregistrement"));
            for (int i = 0; i < 3; i++) {
                long id = store.startSession();
                fixtures.add(id);
                store.add(id, "sample", new JSONObject().put("deletionTest", true));
                store.finishSession(id, "completed");
            }
            clickButton(activity.get(), "Trajets");
            await(() -> hasButton(activity.get(), "Sélectionner des trajets"));
            assertTrue(hasButton(activity.get(), "Importer des trajets"));
            clickButton(activity.get(), "Sélectionner des trajets");
            await(() -> choice(activity.get(), fixtures.get(0)) != null);
            main(() -> choice(activity.get(), fixtures.get(0)).setChecked(true));
            Activity previous = activity.get();
            main(previous::recreate);
            await(() -> {
                Activity current = resumed();
                if (current != null && current != previous) activity.set(current);
                return current != null && current != previous && choice(current, fixtures.get(0)) != null;
            });
            main(() -> assertTrue(choice(activity.get(), fixtures.get(0)).isChecked()));
            long active = store.startSession();
            fixtures.add(active);
            store.add(active, "sample", new JSONObject().put("deletionTest", true));
            clickButton(activity.get(), "Trajets");
            await(() -> choice(activity.get(), active) != null);
            main(() -> {
                CheckBox all = findAll(activity.get().findViewById(android.R.id.content));
                assertNotNull(all);
                all.performClick();
                assertFalse(choice(activity.get(), active).isEnabled());
                assertTrue(button(activity.get(), "Exporter la sélection").isEnabled());
                assertFalse(choice(activity.get(), active).isChecked());
                for (long id : originalIds) assertTrue(choice(activity.get(), id).isChecked());
                for (int i = 0; i < 3; i++) assertTrue(choice(activity.get(), fixtures.get(i)).isChecked());
                all.performClick();
                assertTrue(checkedIds(activity.get()).isEmpty());
                assertFalse(button(activity.get(), "Exporter la sélection").isEnabled());
                choice(activity.get(), fixtures.get(0)).setChecked(true);
                choice(activity.get(), fixtures.get(1)).setChecked(true);
                assertEquals(new HashSet<>(fixtures.subList(0, 2)), checkedIds(activity.get()));
            });
            clickButton(activity.get(), "Supprimer la sélection");
            clickDialogButton("Annuler");
            assertNotNull(store.session(fixtures.get(0)));
            assertNotNull(store.session(fixtures.get(1)));
            clickButton(activity.get(), "Supprimer la sélection");
            clickDialogButton("Supprimer");
            await(() -> store.session(fixtures.get(0)) == null && store.session(fixtures.get(1)) == null);
            assertTrue(store.events(fixtures.get(0)).isEmpty());
            assertEquals(active, store.activeSessionId());
            await(() -> hasButton(activity.get(), "Annuler la sélection"));
            clickButton(activity.get(), "Annuler la sélection");
            await(() -> taggedButton(activity.get(), fixtures.get(2)) != null);
            main(() -> taggedButton(activity.get(), fixtures.get(2)).performClick());
            await(() -> hasButton(activity.get(), "Supprimer ce trajet"));
            clickButton(activity.get(), "Supprimer ce trajet");
            clickDialogButton("Supprimer");
            await(() -> store.session(fixtures.get(2)) == null);
            for (long id : originalIds) assertNotNull("Existing user session should survive", store.session(id));
            assertNotNull(store.session(active));
        } finally {
            for (long id : fixtures) {
                Store.Session session = store.session(id);
                if (session != null && session.status.equals("active")) store.finishSession(id, "completed");
            }
            store.deleteSessions(fixtures);
            main(() -> { if (activity.get() != null) activity.get().finish(); });
        }
    }

    private static void main(Runnable action) { InstrumentationRegistry.getInstrumentation().runOnMainSync(action); }
    private static void clickDialogButton(String label) {
        onView(withText(label)).inRoot(isDialog()).perform(new androidx.test.espresso.ViewAction() {
            @Override public org.hamcrest.Matcher<View> getConstraints() {
                return androidx.test.espresso.matcher.ViewMatchers.isAssignableFrom(Button.class);
            }
            @Override public String getDescription() { return "Click confirmation button " + label; }
            @Override public void perform(androidx.test.espresso.UiController controller, View view) {
                assertTrue(view.isEnabled());
                view.performClick();
                controller.loopMainThreadUntilIdle();
            }
        });
    }
    private static void await(BooleanSupplier predicate) {
        long deadline = SystemClock.elapsedRealtime() + 15000;
        while (!predicate.getAsBoolean() && SystemClock.elapsedRealtime() < deadline) SystemClock.sleep(50);
        assertTrue("Expected UI/database state", predicate.getAsBoolean());
    }
    private static Activity resumed() {
        AtomicReference<Activity> result = new AtomicReference<>();
        main(() -> {
            for (Activity candidate : ActivityLifecycleMonitorRegistry.getInstance().getActivitiesInStage(Stage.RESUMED)) {
                if (candidate instanceof MainActivity) result.set(candidate);
            }
        });
        return result.get();
    }
    private static View find(View root, java.util.function.Predicate<View> predicate) {
        if (predicate.test(root)) return root;
        if (root instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) root;
            for (int i = 0; i < group.getChildCount(); i++) {
                View found = find(group.getChildAt(i), predicate);
                if (found != null) return found;
            }
        }
        return null;
    }
    private static Button button(Activity activity, String label) {
        return (Button) find(activity.findViewById(android.R.id.content),
                view -> view instanceof Button && ((Button) view).getText().toString().equals(label));
    }
    private static boolean hasButton(Activity activity, String label) {
        AtomicReference<Button> result = new AtomicReference<>();
        main(() -> result.set(button(activity, label)));
        return result.get() != null;
    }
    private static void clickButton(Activity activity, String label) {
        main(() -> { Button button = button(activity, label); assertNotNull(label, button); button.performClick(); });
    }
    private static CheckBox choice(Activity activity, long id) {
        AtomicReference<CheckBox> result = new AtomicReference<>();
        Runnable action = () -> result.set((CheckBox) find(activity.findViewById(android.R.id.content),
                view -> view instanceof CheckBox && Long.valueOf(id).equals(view.getTag())));
        if (android.os.Looper.myLooper() == android.os.Looper.getMainLooper()) action.run(); else main(action);
        return result.get();
    }
    private static CheckBox findAll(View root) {
        return (CheckBox) find(root, view -> view instanceof CheckBox && ((CheckBox) view).getText().toString().equals("Tout sélectionner"));
    }
    private static Set<Long> checkedIds(Activity activity) {
        Set<Long> result = new HashSet<>();
        find(activity.findViewById(android.R.id.content), view -> {
            if (view instanceof CheckBox && view.getTag() instanceof Long && ((CheckBox) view).isChecked()) result.add((Long) view.getTag());
            return false;
        });
        return result;
    }
    private static Button taggedButton(Activity activity, long id) {
        AtomicReference<Button> result = new AtomicReference<>();
        Runnable action = () -> result.set((Button) find(activity.findViewById(android.R.id.content),
                view -> view instanceof Button && !(view instanceof CheckBox) && Long.valueOf(id).equals(view.getTag())));
        if (android.os.Looper.myLooper() == android.os.Looper.getMainLooper()) action.run(); else main(action);
        return result.get();
    }
}
