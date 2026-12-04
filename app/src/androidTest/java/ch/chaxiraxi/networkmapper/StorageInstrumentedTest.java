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
    private Store isolatedStore() throws Exception {
        java.lang.reflect.Constructor<Store> constructor = Store.class.getDeclaredConstructor(Context.class);
        constructor.setAccessible(true);
        return constructor.newInstance(isolatedContext());
    }

    @Test public void deletionRemovesOnlySelectedSessionsAndTheirObservations() throws Exception {
        Store store = isolatedStore();
        long first = store.startSession();
        store.add(first, "sample", new JSONObject().put("fixture", true));
        store.finishSession(first, "completed");
        long retained = store.startSession();
        store.add(retained, "sample", new JSONObject().put("fixture", true));
        store.finishSession(retained, "interrupted");
        assertEquals(1, store.deleteSessions(java.util.Arrays.asList(first, first, Long.MAX_VALUE)));
        assertNull(store.session(first));
        assertTrue(store.events(first).isEmpty());
        assertNotNull(store.session(retained));
        assertEquals(1, store.events(retained).size());
        assertEquals(0, store.deleteSessions(java.util.Collections.singletonList(first)));
        assertEquals(0, store.deleteSessions(java.util.Collections.emptyList()));
        assertEquals(1, store.deleteSessions(java.util.Collections.singletonList(retained)));
        assertTrue(store.sessions().isEmpty());
    }

    @Test public void largeSelectionRollsBackCompletelyIfItContainsAnActiveSession() throws Exception {
        Store store = isolatedStore();
        long closed = store.startSession();
        store.add(closed, "sample", new JSONObject());
        store.finishSession(closed, "completed");
        long active = store.startSession();
        store.add(active, "sample", new JSONObject());
        java.util.List<Long> selection = new java.util.ArrayList<>();
        selection.add(closed);
        for (long id = 10000; id < 11100; id++) selection.add(id);
        selection.add(active);
        try {
            store.deleteSessions(selection);
            fail("An active session must reject the whole selection");
        } catch (IllegalStateException expected) {
            assertNotNull(store.session(closed));
            assertEquals(1, store.events(closed).size());
            assertEquals(active, store.activeSessionId());
        }
        store.finishSession(active, "completed");
        assertEquals(2, store.deleteSessions(selection));
        assertTrue(store.sessions().isEmpty());
        assertTrue(store.events(closed).isEmpty());
        assertTrue(store.events(active).isEmpty());
    }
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
