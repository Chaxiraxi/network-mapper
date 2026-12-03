package ch.chaxiraxi.networkmapper;

import static org.junit.Assert.*;
import android.content.Context;
import android.content.ContextWrapper;
import android.content.SharedPreferences;
import androidx.test.platform.app.InstrumentationRegistry;
import org.json.JSONObject;
import org.junit.Test;
import java.io.File;
import java.util.UUID;

public class StorageInstrumentedTest {
    private Context isolatedContext() {
        Context base = InstrumentationRegistry.getInstrumentation().getTargetContext();
        String prefix = "verification-" + UUID.randomUUID();
        return new ContextWrapper(base) {
            @Override public Context getApplicationContext() { return this; }
            @Override public File getDatabasePath(String name) {
                return new File(base.getCacheDir(), prefix + "-" + name);
            }
            @Override public SharedPreferences getSharedPreferences(String name, int mode) {
                return base.getSharedPreferences(prefix + name, mode);
            }
        };
    }

    @Test public void interruptedSessionEndsAtLastObservationAndStartIsIdempotent() throws Exception {
        java.lang.reflect.Constructor<Store> constructor = Store.class.getDeclaredConstructor(Context.class);
        constructor.setAccessible(true);
        Store store = constructor.newInstance(isolatedContext());
        long id = store.startSession();
        assertEquals(id, store.startSession());
        store.add(id, "snapshot", new JSONObject().put("operator", "20801"));
        Store.Event observation = store.events(id).get(0);
        store.recoverInterrupted();
        Store.Session session = store.sessions().get(0);
        assertEquals("interrupted", session.status);
        assertEquals(observation.utc, session.endedUtc);
        assertEquals(0, store.activeSessionId());
        assertNotEquals(id, store.startSession());
        assertEquals("20801", store.events(id).get(0).data().getString("operator"));
    }

    @Test public void nucTokenRoundTripsAndInvalidAddressKeepsPreviousConfiguration() {
        Settings settings = new Settings(isolatedContext());
        settings.saveNuc("https://example.com/measure/", "credential-for-test");
        assertEquals("https://example.com/measure", settings.baseUrl());
        assertEquals("credential-for-test", settings.token());
        try {
            settings.saveNuc("http://example.com", "replacement");
            fail("Expected HTTPS validation");
        } catch (IllegalArgumentException expected) {
            assertEquals("credential-for-test", settings.token());
        }
        settings.saveNuc("", "");
        assertEquals("", settings.token());
    }

    @Test public void configuredCadencesPersistAndBecomeTheSessionProfile() throws Exception {
        Context context = isolatedContext();
        Settings settings = new Settings(context);
        assertEquals(2000, settings.probeIntervalMs());
        assertEquals(60000, settings.speedIntervalMs());
        settings.saveConfiguration("https://example.com", "test", 5000, 90000);
        Settings reopened = new Settings(context);
        assertEquals(5000, reopened.probeIntervalMs());
        assertEquals(90000, reopened.speedIntervalMs());
        try {
            reopened.saveConfiguration("https://other.example.com", "replacement", 0, 90000);
            fail("A nonpositive cadence must be rejected atomically");
        } catch (IllegalArgumentException expected) {
            assertEquals("https://example.com", settings.baseUrl());
            assertEquals("test", settings.token());
            assertEquals(5000, settings.probeIntervalMs());
        }
        java.lang.reflect.Constructor<Store> constructor = Store.class.getDeclaredConstructor(Context.class);
        constructor.setAccessible(true);
        Store store = constructor.newInstance(context);
        long session = store.startSession();
        JSONObject profile = new JSONObject(store.session(session).profile);
        assertEquals(5000, profile.getLong("probeMs"));
        assertEquals(90000, profile.getLong("speedMs"));
        assertTrue(profile.getLong("startedElapsedNanos") > 0);
    }
}
