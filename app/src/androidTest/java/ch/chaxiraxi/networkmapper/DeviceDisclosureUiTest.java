package ch.chaxiraxi.networkmapper;

import android.content.Context;

import androidx.test.core.app.ActivityScenario;
import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.junit.Test;
import org.junit.runner.RunWith;

import static androidx.test.espresso.Espresso.onView;
import static androidx.test.espresso.action.ViewActions.click;
import static androidx.test.espresso.action.ViewActions.scrollTo;
import static androidx.test.espresso.assertion.ViewAssertions.matches;
import static androidx.test.espresso.matcher.ViewMatchers.isDisplayed;
import static androidx.test.espresso.matcher.ViewMatchers.withText;
import static org.hamcrest.Matchers.containsString;
import static org.junit.Assume.assumeTrue;

/** Verifies the disclosure before login without submitting credentials or starting a recording. */
@RunWith(AndroidJUnit4.class)
public class DeviceDisclosureUiTest {
    @Test public void loginDisclosesProfileAndNoTripTransfer() {
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assumeTrue("Only the isolated package may run this UI test",
                "ch.chaxiraxi.networkmapper.v01test".equals(app.getPackageName()));
        try (ActivityScenario<MainActivity> scenario = ActivityScenario.launch(MainActivity.class)) {
            scenario.onActivity(activity -> {
                activity.setShowWhenLocked(true);
                activity.setTurnScreenOn(true);
            });
            onView(withText("Réglages")).perform(click());
            onView(withText("Se connecter avec un identifiant")).perform(scrollTo(), click());
            onView(withText(containsString("Le profil transmis comprend le fabricant")))
                    .check(matches(isDisplayed()));
            onView(withText(containsString("Cette opération ne transmet aucun trajet")))
                    .check(matches(isDisplayed()));
        }
    }
}
