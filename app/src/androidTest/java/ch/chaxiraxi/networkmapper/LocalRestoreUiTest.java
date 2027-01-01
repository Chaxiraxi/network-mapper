package ch.chaxiraxi.networkmapper;

import android.app.KeyguardManager;
import android.content.Context;
import android.os.Bundle;
import android.os.PowerManager;

import androidx.test.core.app.ActivityScenario;
import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;

import static androidx.test.espresso.Espresso.onView;
import static androidx.test.espresso.action.ViewActions.click;
import static androidx.test.espresso.action.ViewActions.scrollTo;
import static androidx.test.espresso.assertion.ViewAssertions.matches;
import static androidx.test.espresso.matcher.ViewMatchers.isDisplayed;
import static androidx.test.espresso.matcher.ViewMatchers.withText;
import static androidx.test.espresso.matcher.RootMatchers.isDialog;
import static org.hamcrest.Matchers.containsString;
import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Requires an already interactive, unlocked screen and test-only pinned CA overlay. */
@RunWith(AndroidJUnit4.class)
public class LocalRestoreUiTest {
    @Test public void assistantLoadsOnMainThreadWithoutWakingPhone() throws Exception {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Opt-in isolated interop", "true".equals(args.getString("interopEnabled")));
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assertEquals("ch.chaxiraxi.networkmapper.v01test", app.getPackageName());
        assumeTrue("Screen must already be available", app.getSystemService(PowerManager.class).isInteractive()
                && !app.getSystemService(KeyguardManager.class).isKeyguardLocked());
        Settings settings = new Settings(app);
        assertNull("Do not replace an existing account", settings.account());
        assertTrue(Store.get(app).syncSessions().isEmpty());
        String base = args.getString("interopBaseUrl");
        assertNotNull(base);
        assertTrue(base.startsWith("https://127.0.0.1:") || base.startsWith("https://localhost:"));
        AccountApi api = new AccountApi(LocalServerInteropTest.testClient(args.getString("tlsCertificate")));
        AccountApi.Login login = api.login(base, "alice", args.getString("alicePassword"));
        Settings.Credentials credentials = new Settings.Credentials(base, login.token, login.identity, true);
        try {
            settings.saveAccount(base, login, true);
            if (api.resolveDevice(credentials, settings.installationId()).id == null) {
                api.linkDevice(credentials, settings.installationId(), null, new JSONObject());
            }
            try (ActivityScenario<MainActivity> scenario = ActivityScenario.launch(MainActivity.class)) {
                onView(withText("Réglages")).perform(click());
                for (int attempt = 0; attempt < 30; attempt++) {
                    AccountModel model = AccountModel.get((android.app.Application) app.getApplicationContext());
                    if (model.device() != null && model.device().id != null) break;
                    Thread.sleep(200);
                }
                onView(withText("Assistant de restauration")).perform(scrollTo(), click());
                for (int attempt = 0; attempt < 30; attempt++) {
                    AccountModel.RestoreStatus status = AccountModel.get((android.app.Application) app.getApplicationContext()).restoreState.getValue();
                    if (status != null && !status.busy && status.estimate != null) break;
                    Thread.sleep(200);
                }
                onView(withText(containsString("Trajets manquants sur ce téléphone : 0"))).check(matches(isDisplayed()));
                onView(withText(containsString("Archives ZIP à télécharger"))).check(matches(isDisplayed()));
                onView(withText(containsString("Données décompressées"))).check(matches(isDisplayed()));
                scenario.recreate();
                java.util.concurrent.atomic.AtomicBoolean dialogReady = new java.util.concurrent.atomic.AtomicBoolean();
                for (int attempt = 0; attempt < 50 && !dialogReady.get(); attempt++) {
                    scenario.onActivity(activity -> {
                        try {
                            java.lang.reflect.Field field = MainActivity.class.getDeclaredField("restoreDialog");
                            field.setAccessible(true);
                            android.app.Dialog dialog = (android.app.Dialog) field.get(activity);
                            dialogReady.set(dialog != null && dialog.isShowing() && dialog.getWindow().getDecorView().hasWindowFocus());
                        } catch (ReflectiveOperationException error) {
                            throw new AssertionError(error);
                        }
                    });
                    if (!dialogReady.get()) Thread.sleep(200);
                }
                assertTrue("Restoration dialog must reopen and receive focus", dialogReady.get());
                onView(withText(containsString("Trajets manquants sur ce téléphone : 0"))).inRoot(isDialog()).check(matches(isDisplayed()));
                onView(withText(containsString("Archives ZIP à télécharger"))).inRoot(isDialog()).check(matches(isDisplayed()));
                onView(withText(containsString("Données décompressées"))).inRoot(isDialog()).check(matches(isDisplayed()));
                onView(withText("Fermer")).inRoot(isDialog()).perform(click());
                AccountModel model = AccountModel.get((android.app.Application) app.getApplicationContext());
                assertNotNull(model.restoreState.getValue().estimate);
                scenario.onActivity(activity -> {
                    model.connect(base, "bob", args.getString("bobPassword"), false);
                    assertNull("Changing account must invalidate the previous preview", model.restoreState.getValue());
                });
                for (int attempt = 0; attempt < 30; attempt++) {
                    if (!model.busy() && settings.account() != null && "bob".equals(settings.account().username)) break;
                    Thread.sleep(200);
                }
                assertEquals("bob", settings.account().username);
                assertNull("The previous account preview must stay cleared", model.restoreState.getValue());
            }
        } finally {
            Settings.Credentials finalCredentials = settings.credentials();
            settings.clearAccount();
            if (finalCredentials.account != null && !finalCredentials.account.id.equals(login.identity.id)) {
                api.logout(finalCredentials);
            }
            api.logout(credentials);
        }
    }
}
