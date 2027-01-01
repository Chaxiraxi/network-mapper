package ch.chaxiraxi.networkmapper;

import static org.junit.Assert.*;
import android.Manifest;
import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.res.Configuration;
import android.os.SystemClock;
import android.view.ContextThemeWrapper;
import android.view.View;
import android.view.ViewGroup;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.Spinner;
import android.widget.TextView;
import androidx.appcompat.app.AppCompatDelegate;
import androidx.core.graphics.ColorUtils;
import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;
import androidx.test.runner.lifecycle.ActivityLifecycleMonitorRegistry;
import androidx.test.runner.lifecycle.Stage;
import org.junit.Assume;
import org.junit.Test;
import org.junit.runner.RunWith;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.BooleanSupplier;

@RunWith(AndroidJUnit4.class)
public class ThemeInstrumentedTest {
    @Test public void textInputsAndDropdownsContrastWithResolvedLightAndDarkSurfaces() {
        Context app = context();
        for (int mode : new int[]{Configuration.UI_MODE_NIGHT_NO, Configuration.UI_MODE_NIGHT_YES}) {
            Context themed = configuredContext(app, mode);
            main(() -> {
                int surface = themed.getColor(R.color.nm_surface);
                EditText address = new EditText(themed);
                address.setText("https://example.com");
                assertTrue("La saisie doit rester lisible sur la surface du thème",
                        ColorUtils.calculateContrast(address.getCurrentTextColor(), surface) >= 4.5);
                ArrayAdapter<String> adapter = new ArrayAdapter<>(themed,
                        android.R.layout.simple_spinner_dropdown_item, new String[]{"4G LTE"});
                TextView option = (TextView) adapter.getDropDownView(0, null, new FrameLayout(themed));
                assertTrue("Le texte du menu doit rester lisible sur la surface du thème",
                        ColorUtils.calculateContrast(option.getCurrentTextColor(), surface) >= 4.5);
                assertTrue(ColorUtils.calculateContrast(themed.getColor(R.color.nm_text), surface) >= 4.5);
                assertTrue(ColorUtils.calculateContrast(themed.getColor(R.color.nm_on_primary), themed.getColor(R.color.nm_primary)) >= 4.5);
                assertTrue(ColorUtils.calculateContrast(themed.getColor(R.color.nm_on_secondary), themed.getColor(R.color.nm_secondary_surface)) >= 4.5);
            });
        }
    }

    @Test public void choicePersistsAndSystemModeFollowsTheCurrentConfiguration() {
        Context app = context();
        String original = AppTheme.mode(app);
        try {
            String[] modes = {"light", "dark", "system"};
            int[] delegates = {AppCompatDelegate.MODE_NIGHT_NO, AppCompatDelegate.MODE_NIGHT_YES, AppCompatDelegate.MODE_NIGHT_FOLLOW_SYSTEM};
            for (int i = 0; i < modes.length; i++) {
                String mode = modes[i];
                main(() -> AppTheme.setMode(app, mode));
                assertEquals(mode, AppTheme.mode(app));
                assertEquals(mode, new Settings(app).themeMode());
                assertEquals(delegates[i], AppCompatDelegate.getDefaultNightMode());
            }
            Context light = configuredContext(app, Configuration.UI_MODE_NIGHT_NO);
            Context dark = configuredContext(app, Configuration.UI_MODE_NIGHT_YES);
            assertFalse(AppTheme.isDark(light));
            assertTrue(AppTheme.isDark(dark));
            assertNotEquals(light.getColor(R.color.nm_surface), dark.getColor(R.color.nm_surface));
        } finally { main(() -> AppTheme.setMode(app, original)); }
    }

    @Test public void settingsSelectorRecreatesAppearanceWhileTheRecordingContinues() throws Exception {
        Context app = context();
        RecordingServiceTest.requireIsolatedSettings(app);
        Assume.assumeFalse("Un enregistrement utilisateur est déjà en cours", RecordingService.isRunning());
        requireNoActiveRoomSession(Store.get(app));
        String original = AppTheme.mode(app);
        AtomicReference<Activity> activity = new AtomicReference<>();
        String[] permissions = {Manifest.permission.ACCESS_COARSE_LOCATION, Manifest.permission.ACCESS_FINE_LOCATION,
                Manifest.permission.READ_PHONE_STATE, Manifest.permission.POST_NOTIFICATIONS};
        for (String permission : permissions) {
            assertEquals("The isolated test launcher must temporarily grant its permissions",
                    PackageManager.PERMISSION_GRANTED, app.checkSelfPermission(permission));
        }
        long fixture = 0;
        try {
            main(() -> AppTheme.setMode(app, "light"));
            activity.set(InstrumentationRegistry.getInstrumentation().startActivitySync(new Intent(app, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)));
            await(() -> hasButton(activity.get(), "Démarrer l’enregistrement"));
            AtomicReference<Button> recordingButton = new AtomicReference<>();
            main(() -> {
                Activity current = activity.get();
                View root = current.findViewById(android.R.id.content);
                assertNull(findButton(root, "Comparer"));
                Button start = findButton(root, "Démarrer l’enregistrement");
                recordingButton.set(start);
                assertEquals(current.getColor(R.color.nm_primary), start.getBackgroundTintList().getDefaultColor());
                assertNull(findButton(root, "Arrêter l’enregistrement"));
                start.performClick();
                Button stop = findButton(root, "Arrêter l’enregistrement");
                assertSame(start, stop);
                assertEquals(current.getColor(R.color.nm_recording_stop), stop.getBackgroundTintList().getDefaultColor());
            });
            await(() -> RecordingService.currentSessionId > 0);
            long session = RecordingService.currentSessionId;
            fixture = session;
            await(() -> Store.get(app).events(session).stream().anyMatch(event -> event.kind.equals("sample")));
            int samplesBefore = (int) Store.get(app).events(session).stream().filter(event -> event.kind.equals("sample")).count();
            MapTransfer transfer = MapTransfer.get(app);
            click(activity.get(), "Réglages");
            await(() -> findAppearance(activity.get()) != null);
            main(() -> findAppearance(activity.get()).setSelection(2));
            await(() -> {
                Activity current = resumedActivity();
                if (current != null && current != activity.get() && AppTheme.isDark(current)) { activity.set(current); return true; }
                return false;
            });
            assertEquals("dark", AppTheme.mode(app));
            assertEquals("Le changement d’apparence doit conserver la session", session, RecordingService.currentSessionId);
            assertSame("Le transfert de carte conserve son propriétaire applicatif", transfer, MapTransfer.get(activity.get()));
            await(() -> Store.get(app).events(session).stream().filter(event -> event.kind.equals("sample")).count() > samplesBefore);
            await(() -> findAppearance(activity.get()) != null);
            main(() -> assertInputsReadable(activity.get().findViewById(android.R.id.content), activity.get().getColor(R.color.nm_surface)));

            // Leave the first detail request before its background result can be posted.
            click(activity.get(), "Trajets");
            await(() -> hasTrip(activity.get(), session));
            main(() -> {
                View root = activity.get().findViewById(android.R.id.content);
                findTrip(root, session).performClick();
                findButton(root, "Enregistrer").performClick();
            });
            await(() -> hasButton(activity.get(), "Arrêter l’enregistrement"));
            main(() -> {
                Activity current = activity.get();
                View root = current.findViewById(android.R.id.content);
                Button stop = findButton(root, "Arrêter l’enregistrement");
                assertEquals(current.getColor(R.color.nm_recording_stop), stop.getBackgroundTintList().getDefaultColor());
                assertTrue(ColorUtils.calculateContrast(stop.getCurrentTextColor(), current.getColor(R.color.nm_recording_stop)) >= 4.5);
            });
            assertFalse(hasButton(activity.get(), "Appliquer les filtres"));
            click(activity.get(), "Trajets");
            await(() -> hasTrip(activity.get(), session));
            main(() -> findTrip(activity.get().findViewById(android.R.id.content), session).performClick());
            await(() -> hasButton(activity.get(), "Appliquer les filtres"));
            assertFalse(hasButton(activity.get(), "Supprimer ce trajet"));

            Activity darkDetail = activity.get();
            main(() -> AppTheme.setMode(darkDetail, "light"));
            await(() -> {
                Activity current = resumedActivity();
                if (current == null || current == darkDetail || !hasButton(current, "Appliquer les filtres")) return false;
                activity.set(current);
                return true;
            });
            assertFalse(AppTheme.isDark(activity.get()));
            assertEquals(session, RecordingService.currentSessionId);
            click(activity.get(), "Enregistrer");
            await(() -> hasButton(activity.get(), "Arrêter l’enregistrement"));
            main(() -> {
                Activity current = activity.get();
                View root = current.findViewById(android.R.id.content);
                Button stop = findButton(root, "Arrêter l’enregistrement");
                assertEquals(current.getColor(R.color.nm_recording_stop), stop.getBackgroundTintList().getDefaultColor());
                recordingButton.set(stop);
                stop.performClick();
            });
            await(() -> !RecordingService.isRunning());
            await(() -> hasButton(activity.get(), "Démarrer l’enregistrement"));
            main(() -> {
                Activity current = activity.get();
                View root = current.findViewById(android.R.id.content);
                Button start = findButton(root, "Démarrer l’enregistrement");
                assertSame(recordingButton.get(), start);
                assertTrue(start.isEnabled());
                assertEquals(current.getColor(R.color.nm_primary), start.getBackgroundTintList().getDefaultColor());
            });
            assertEquals("completed", Store.get(app).session(session).status);
        } finally {
            if (RecordingService.isRunning()) {
                app.startService(new Intent(app, RecordingService.class).setAction(RecordingService.ACTION_STOP));
                await(() -> !RecordingService.isRunning());
            }
            if (fixture != 0) Store.get(app).deleteSessions(java.util.Collections.singletonList(fixture));
            main(() -> {
                Activity current = activity.get();
                Activity resumed = resumedActivityOnMain();
                if (resumed != null) resumed.finish();
                if (current != null && current != resumed) current.finish();
                AppTheme.setMode(app, original);
            });
        }
    }

    @Test public void activeRoomSessionGuardRejectsAnOrphanWithoutOpeningUi() {
        Context app = context();
        RecordingServiceTest.requireIsolatedSettings(app);
        Assume.assumeFalse("Le service doit être arrêté", RecordingService.isRunning());
        Store store = Store.get(app);
        requireNoActiveRoomSession(store);
        long fixture = store.startSession();
        try {
            try {
                requireNoActiveRoomSession(store);
                fail("An active Room session must block the recording UI test");
            } catch (AssertionError expected) {
                assertEquals("Ne jamais adopter une session Room déjà active expected:<0> but was:<" + fixture + ">",
                        expected.getMessage());
            }
        } finally {
            store.finishSession(fixture, "completed");
            assertEquals(1, store.deleteSessions(java.util.Collections.singletonList(fixture)));
        }
        requireNoActiveRoomSession(store);
    }

    private static void requireNoActiveRoomSession(Store store) {
        assertEquals("Ne jamais adopter une session Room déjà active", 0, store.activeSessionId());
    }

    private static Context context() {
        Context context = InstrumentationRegistry.getInstrumentation().getTargetContext();
        Assume.assumeTrue("Only the isolated package may run this test",
                "ch.chaxiraxi.networkmapper.v01test".equals(context.getPackageName()));
        return context;
    }
    private static void main(Runnable task) { InstrumentationRegistry.getInstrumentation().runOnMainSync(task); }
    private static Context configuredContext(Context app, int mode) {
        Configuration configuration = new Configuration(app.getResources().getConfiguration());
        configuration.uiMode = (configuration.uiMode & ~Configuration.UI_MODE_NIGHT_MASK) | mode;
        return new ContextThemeWrapper(app.createConfigurationContext(configuration), R.style.Theme_NetworkMapper);
    }
    private static void await(BooleanSupplier condition) {
        long end = SystemClock.elapsedRealtime() + 10000;
        boolean reached = condition.getAsBoolean();
        while (!reached && SystemClock.elapsedRealtime() < end) {
            SystemClock.sleep(50);
            reached = condition.getAsBoolean();
        }
        assertTrue("L’état attendu doit être atteint dans le délai du test", reached);
    }
    private static boolean hasButton(Activity activity, String label) {
        AtomicReference<Button> button = new AtomicReference<>();
        main(() -> { if (activity != null) button.set(findButton(activity.findViewById(android.R.id.content), label)); });
        return button.get() != null;
    }
    private static void click(Activity activity, String label) {
        main(() -> {
            Button button = findButton(activity.findViewById(android.R.id.content), label);
            assertNotNull(label, button);
            button.performClick();
        });
    }
    private static Button findButton(View view, String label) {
        if (view instanceof Button && ((Button) view).getText().toString().equals(label)) return (Button) view;
        if (view instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) view;
            for (int i = 0; i < group.getChildCount(); i++) { Button found = findButton(group.getChildAt(i), label); if (found != null) return found; }
        }
        return null;
    }
    private static boolean hasTrip(Activity activity, long id) {
        AtomicReference<Button> result = new AtomicReference<>();
        main(() -> result.set(findTrip(activity.findViewById(android.R.id.content), id)));
        return result.get() != null;
    }
    private static Button findTrip(View view, long id) {
        if (view instanceof Button && Long.valueOf(id).equals(view.getTag())) return (Button) view;
        if (view instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) view;
            for (int i = 0; i < group.getChildCount(); i++) {
                Button button = findTrip(group.getChildAt(i), id);
                if (button != null) return button;
            }
        }
        return null;
    }
    private static Spinner findAppearance(Activity activity) {
        AtomicReference<Spinner> result = new AtomicReference<>();
        Runnable lookup = () -> {
            if (activity != null) result.set(findAppearanceView(activity.findViewById(android.R.id.content)));
        };
        if (android.os.Looper.myLooper() == android.os.Looper.getMainLooper()) lookup.run(); else main(lookup);
        return result.get();
    }
    private static Spinner findAppearanceView(View view) {
        if (view instanceof Spinner && "Thème de l’application".equals(view.getContentDescription())) return (Spinner) view;
        if (view instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) view;
            for (int i = 0; i < group.getChildCount(); i++) { Spinner found = findAppearanceView(group.getChildAt(i)); if (found != null) return found; }
        }
        return null;
    }
    private static Activity resumedActivity() {
        AtomicReference<Activity> result = new AtomicReference<>();
        main(() -> result.set(resumedActivityOnMain()));
        return result.get();
    }
    private static Activity resumedActivityOnMain() {
        for (Activity activity : ActivityLifecycleMonitorRegistry.getInstance().getActivitiesInStage(Stage.RESUMED)) {
            if (activity instanceof MainActivity) return activity;
        }
        return null;
    }
    private static void assertInputsReadable(View view, int surface) {
        if (view instanceof EditText) {
            EditText input = (EditText) view;
            assertTrue(ColorUtils.calculateContrast(input.getCurrentTextColor(), surface) >= 4.5);
            assertTrue(ColorUtils.calculateContrast(input.getCurrentHintTextColor(), surface) >= 4.5);
        }
        if (view instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) view;
            for (int i = 0; i < group.getChildCount(); i++) assertInputsReadable(group.getChildAt(i), surface);
        }
    }
}
