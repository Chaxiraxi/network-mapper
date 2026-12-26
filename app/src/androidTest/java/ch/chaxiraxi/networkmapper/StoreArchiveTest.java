package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.content.ContextWrapper;
import android.database.sqlite.SQLiteConstraintException;
import android.database.sqlite.SQLiteDatabase;

import androidx.test.platform.app.InstrumentationRegistry;

import org.junit.Rule;
import org.junit.Test;
import org.junit.rules.TemporaryFolder;

import java.io.File;
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.util.ArrayList;
import java.util.List;
import java.util.UUID;
import java.util.stream.Collectors;

import static org.junit.Assert.*;

public class StoreArchiveTest {
    private final Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
    @Rule public final TemporaryFolder directory = new TemporaryFolder(app.getCacheDir());

    @Test public void migrationPreservesRowsAndGivesEverySessionAStableUuid() throws Exception {
        Context context = isolatedContext();
        try (SQLiteDatabase database = SQLiteDatabase.openOrCreateDatabase(context.getDatabasePath("network-mapper.db"), null)) {
            createVersionOne(database);
            database.execSQL("INSERT INTO sessions VALUES (10, 100, 200, 'completed', '{\"legacy\":true}')");
            database.execSQL("INSERT INTO sessions VALUES (20, 300, 0, 'active', '{}')");
            database.execSQL("INSERT INTO events VALUES (30, 10, 150, 60000000, 'sample', '{\"legacy\":42}')");
        }

        String uuid;
        try (OpenedStore opened = new OpenedStore(context)) {
            Store store = opened.store;
            Store.Session closed = store.session(10);
            uuid = closed.uuid;
            assertEquals(4, UUID.fromString(uuid).version());
            assertEquals(2, UUID.fromString(uuid).variant());
            assertEquals(100, closed.startedUtc);
            assertEquals(200, closed.endedUtc);
            assertEquals("completed", closed.status);
            assertEquals("{\"legacy\":true}", closed.profile);
            assertEquals(10, store.sessionByUuid(uuid).id);
            assertEquals(20, store.activeSessionId());
            assertNotEquals(uuid, store.session(20).uuid);
            Store.Event event = store.events(10).get(0);
            assertEquals(30, event.id);
            assertEquals(10, event.sessionId);
            assertEquals(42, event.data().getInt("legacy"));
            Store.Session duplicate = new Store.Session();
            duplicate.uuid = uuid;
            assertThrows(SQLiteConstraintException.class, () -> opened.database.dao().insertSession(duplicate));
            store.finishSession(20, "completed");
            long newId = store.startSession();
            assertTrue(newId > 20);
            assertEquals(UUID.fromString(store.session(newId).uuid).toString(), store.session(newId).uuid);
            assertEquals(newId, store.startSession());
        }
        try (OpenedStore reopened = new OpenedStore(context)) {
            assertEquals(uuid, reopened.store.session(10).uuid);
            assertEquals(1, reopened.store.deleteSessions(List.of(10L)));
            assertEquals(0, reopened.store.eventCount(10));
        }
    }

    @Test public void anImportKeepsTheUuidAndAllocatesFreshLocalIds() throws Exception {
        try (OpenedStore opened = new OpenedStore(isolatedContext())) {
            Store store = opened.store;
            Store.Session incoming = new Store.Session();
            incoming.id = 42;
            incoming.status = "interrupted";
            incoming.startedUtc = 100;
            incoming.endedUtc = 200;
            incoming.profile = "{\"startedElapsedNanos\":20}";
            Store.Event observation = event(60, 32);
            observation.sessionId = incoming.id;

            long importedId = store.importSession(incoming, List.of(observation), false);
            assertNotEquals(incoming.id, importedId);
            Store.Session imported = store.sessionByUuid(incoming.uuid);
            assertEquals(importedId, imported.id);
            assertEquals(incoming.startedUtc, imported.startedUtc);
            assertEquals(incoming.endedUtc, imported.endedUtc);
            assertEquals(incoming.status, imported.status);
            assertEquals(incoming.profile, imported.profile);
            Store.Event local = store.events(importedId).get(0);
            assertNotEquals(observation.id, local.id);
            assertEquals(importedId, local.sessionId);
            assertEquals(observation.utc, local.utc);
            assertEquals(observation.elapsedNanos, local.elapsedNanos);
            assertEquals(observation.kind, local.kind);
            assertEquals(observation.json, local.json);
            assertThrows(IllegalStateException.class, () -> store.importSession(incoming, List.of(), false));

            long active = store.startSession();
            Store.Session activeDuplicate = store.session(active);
            assertThrows(IllegalArgumentException.class, () -> store.importSession(activeDuplicate, List.of(), true));
            activeDuplicate.status = "completed";
            assertThrows(IllegalStateException.class, () -> store.importSession(activeDuplicate, List.of(), true));
            assertEquals(active, store.activeSessionId());
            assertEquals(2, store.sessions().size());
        }
    }

    @Test public void replacingRollsBackOnStreamFailureAndClearsCacheAfterCommit() throws Exception {
        try (OpenedStore opened = new OpenedStore(isolatedContext())) {
            Store store = opened.store;
            Store.Session incoming = new Store.Session();
            incoming.status = "completed";
            long previous = store.importSession(incoming, List.of(event(10, 40)), false);
            Store.Session existing = store.session(previous);
            long revision = store.tripRevision(previous);
            String key = TripCache.key(existing, revision, null, null);
            SessionAnalytics.Input input = new SessionAnalytics.Input(store.events(previous));
            SessionAnalytics analytics = new SessionAnalytics(input, 0L, null, null);
            TripPresentation trip = new TripPresentation(previous, 0L,
                    new TripPresentation.Summary(analytics, input.ordered, null), input, analytics, 0L, null, null);
            store.tripCache.put(key, true, trip, () -> true);

            Iterable<Store.Event> broken = () -> List.of(1, 2).stream().map(index -> {
                if (index == 2) throw new IllegalStateException("Unreadable observation");
                return event(20, 50);
            }).iterator();
            assertThrows(IllegalStateException.class, () -> store.importSession(incoming, broken, true));
            assertEquals(previous, store.sessionByUuid(incoming.uuid).id);
            assertEquals(revision, store.tripRevision(previous));
            assertSame(trip, store.tripCache.get(key, true));

            long replacement = store.importSession(incoming, List.of(event(20, 50)), true);
            assertTrue(replacement > previous);
            assertEquals(replacement, store.sessionByUuid(incoming.uuid).id);
            assertNull(store.session(previous));
            assertEquals(0, store.eventCount(previous));
            assertEquals(1, store.eventCount(replacement));
            assertNull(store.tripCache.get(key, true));
        }
    }

    @Test public void exportBatchesAndIncrementalReadsUseStableOrderingAndIdBounds() throws Exception {
        try (OpenedStore opened = new OpenedStore(isolatedContext())) {
            Store store = opened.store;
            Store.Session session = new Store.Session();
            session.status = "completed";
            List<Store.Event> incoming = new ArrayList<>();
            for (int index = 1; index <= 510; index++) incoming.add(event(index, 20));
            incoming.add(event(511, 10));
            long id = store.importSession(session, incoming, false);
            List<Store.Event> ordered = store.events(id);
            Iterable<Store.Event> export = store.exportEvents(id);
            store.add(id, "snapshot", null);
            List<Store.Event> paged = new ArrayList<>();
            for (Store.Event event : export) paged.add(event);
            assertEquals(ids(ordered), ids(paged));
            assertEquals(512, store.eventCount(id));

            long after = ordered.get(508).id;
            long through = ordered.get(0).id;
            assertEquals(List.of(through, ordered.get(509).id, ordered.get(510).id),
                    ids(store.tripEventsAfter(id, after, through)));
            java.util.Iterator<Store.Event> partial = store.exportEvents(id).iterator();
            for (int i = 0; i < 500; i++) partial.next();
            store.deleteSessions(List.of(id));
            assertThrows(IllegalStateException.class, partial::hasNext);
        }
    }

    private static Store.Event event(long number, long elapsedNanos) {
        Store.Event event = new Store.Event();
        event.id = number;
        event.utc = 100 + number;
        event.elapsedNanos = elapsedNanos;
        event.kind = "sample";
        event.json = "{\"number\":" + number + "}";
        return event;
    }

    private static List<Long> ids(List<Store.Event> events) {
        return events.stream().map(event -> event.id).collect(Collectors.toList());
    }

    private Context isolatedContext() {
        File root = directory.getRoot();
        return new ContextWrapper(app) {
            @Override public Context getApplicationContext() { return this; }
            @Override public File getDatabasePath(String name) { return new File(root, name); }
            @Override public File getCacheDir() { return root; }
        };
    }

    private static void createVersionOne(SQLiteDatabase database) {
        database.execSQL("CREATE TABLE sessions (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, "
                + "startedUtc INTEGER NOT NULL, endedUtc INTEGER NOT NULL, status TEXT NOT NULL, profile TEXT NOT NULL)");
        database.execSQL("CREATE TABLE events (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, sessionId INTEGER NOT NULL, "
                + "utc INTEGER NOT NULL, elapsedNanos INTEGER NOT NULL, kind TEXT NOT NULL, json TEXT NOT NULL, "
                + "FOREIGN KEY(sessionId) REFERENCES sessions(id) ON UPDATE NO ACTION ON DELETE CASCADE)");
        database.execSQL("CREATE INDEX index_events_sessionId_elapsedNanos ON events (sessionId, elapsedNanos)");
        database.execSQL("CREATE INDEX index_events_sessionId_kind ON events (sessionId, kind)");
        database.execSQL("CREATE TABLE room_master_table (id INTEGER PRIMARY KEY, identity_hash TEXT)");
        database.execSQL("INSERT INTO room_master_table VALUES (42, 'd884dbada5f2fc6161debb8cc6281a22')");
        database.setVersion(1);
    }

    private static final class OpenedStore implements AutoCloseable {
        final Store store;
        final Store.Database database;

        OpenedStore(Context context) throws Exception {
            Constructor<Store> constructor = Store.class.getDeclaredConstructor(Context.class);
            constructor.setAccessible(true);
            store = constructor.newInstance(context);
            Field field = Store.class.getDeclaredField("database");
            field.setAccessible(true);
            database = (Store.Database) field.get(store);
        }

        @Override public void close() { database.close(); }
    }
}
