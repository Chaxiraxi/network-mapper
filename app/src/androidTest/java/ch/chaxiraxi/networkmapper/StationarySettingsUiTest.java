package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.view.View;
import android.widget.EditText;

import androidx.test.core.app.ActivityScenario;
import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.junit.Test;
import org.junit.runner.RunWith;

import java.io.File;
import java.io.FileOutputStream;

import static androidx.test.espresso.Espresso.onView;
import static androidx.test.espresso.action.ViewActions.click;
import static androidx.test.espresso.action.ViewActions.closeSoftKeyboard;
import static androidx.test.espresso.action.ViewActions.replaceText;
import static androidx.test.espresso.action.ViewActions.scrollTo;
import static androidx.test.espresso.assertion.ViewAssertions.matches;
import static androidx.test.espresso.matcher.ViewMatchers.*;
import static org.hamcrest.Matchers.*;
import static org.junit.Assume.assumeTrue;

@RunWith(AndroidJUnit4.class)
public class StationarySettingsUiTest {
    @Test public void defaultsTogglesSummaryAndInvalidDelays() throws Exception {
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assumeTrue(app.getPackageName().equals("ch.chaxiraxi.networkmapper.v01test"));
        Settings settings = new Settings(app);
        Settings.StationaryPolicy previous = settings.stationaryPolicy();
        settings.saveStationaryPolicy(new Settings.StationaryPolicy(false,false,false,15,30));
        try (ActivityScenario<MainActivity> scenario = ActivityScenario.launch(MainActivity.class)) {
            onView(withText("Réglages")).perform(click());
            onView(withText("Immobilité GPS")).perform(scrollTo()).check(matches(isDisplayed()));
            onView(withText("Rappeler après une immobilité")).check(matches(isNotChecked())).perform(scrollTo(),click());
            onView(withText("Arrêter automatiquement après le second délai")).check(matches(isNotChecked())).perform(scrollTo(),click());
            onView(withText("Supprimer les mesures du second délai lors de l’arrêt automatique"))
                    .check(matches(isEnabled())).check(matches(isNotChecked()));
            onView(withText(containsString("sans réponse, arrêt à 45 min d’immobilité au total")))
                    .perform(scrollTo()).check(matches(isDisplayed()));
            scenario.onActivity(activity -> {
                try {
                    View content=activity.findViewById(android.R.id.content);
                    Bitmap image=Bitmap.createBitmap(content.getWidth(),content.getHeight(),Bitmap.Config.ARGB_8888);
                    content.draw(new Canvas(image));
                    try(FileOutputStream out=new FileOutputStream(new File(app.getCacheDir(),"stationary-ui-synthetic.png"))) {
                        image.compress(Bitmap.CompressFormat.PNG,100,out);
                    }
                    image.recycle();
                } catch (Exception error) { throw new AssertionError(error); }
            });
            onView(allOf(isAssignableFrom(EditText.class),withText("15"))).perform(scrollTo(),replaceText("0"));
            onView(allOf(isAssignableFrom(EditText.class),withText("0"))).perform(closeSoftKeyboard());
            onView(withText("Enregistrer les réglages d’immobilité")).perform(scrollTo(),click());
            onView(withText("Délai invalide")).check(matches(isDisplayed()));
            onView(withText("Fermer")).perform(click());
            onView(allOf(isAssignableFrom(EditText.class),withText("0"))).perform(scrollTo(),replaceText("12"));
            onView(allOf(isAssignableFrom(EditText.class),withText("12"))).perform(closeSoftKeyboard());
            onView(allOf(isAssignableFrom(EditText.class),withText("30"))).perform(scrollTo(),replaceText("7"));
            onView(allOf(isAssignableFrom(EditText.class),withText("7"))).perform(closeSoftKeyboard());
            onView(withText("Supprimer les mesures du second délai lors de l’arrêt automatique")).perform(scrollTo(),click());
            onView(withText("Enregistrer les réglages d’immobilité")).perform(scrollTo(),click());
            long deadline=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(10);
            while (settings.stationaryPolicy().firstMinutes!=12 && System.nanoTime()<deadline) Thread.sleep(20);
            onView(withText("Réglages enregistrés")).check(matches(isDisplayed()));
            onView(withText("Fermer")).perform(click());
            onView(withText("Enregistrer")).perform(click());
            onView(withText("Réglages")).perform(click());
            onView(withText("Rappeler après une immobilité")).perform(scrollTo()).check(matches(isChecked()));
            onView(withText("Arrêter automatiquement après le second délai")).check(matches(isChecked()));
            onView(withText("Supprimer les mesures du second délai lors de l’arrêt automatique")).check(matches(isChecked()));
            onView(allOf(isAssignableFrom(EditText.class),withText("12"))).perform(scrollTo()).check(matches(isDisplayed()));
            onView(allOf(isAssignableFrom(EditText.class),withText("7"))).perform(scrollTo()).check(matches(isDisplayed()));
            onView(withText(containsString("arrêt à 19 min d’immobilité au total"))).perform(scrollTo()).check(matches(isDisplayed()));
        } finally {
            settings.saveStationaryPolicy(previous);
        }
    }
}
