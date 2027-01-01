package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.os.SystemClock;
import androidx.annotation.NonNull;
import androidx.annotation.Nullable;
import androidx.lifecycle.LiveData;
import androidx.room.*;
import androidx.room.migration.Migration;
import androidx.sqlite.db.SupportSQLiteDatabase;
import org.json.JSONObject;
import java.util.Iterator;
import java.util.List;
import java.util.NoSuchElementException;
import java.util.UUID;

/** Durable observations. Call database methods on a worker thread. */
public final class Store {
    private static final int EXPORT_BATCH_SIZE = 500;
    private static final Migration MIGRATION_1_2 = new Migration(1, 2) {
        @Override public void migrate(@NonNull SupportSQLiteDatabase database) {
            database.execSQL("ALTER TABLE sessions ADD COLUMN uuid TEXT NOT NULL DEFAULT ''");
            // Generate an RFC 4122 version 4 UUID for each row without changing its local ID.
            database.execSQL("UPDATE sessions SET uuid = lower(hex(randomblob(4)) || '-' || "
                    + "hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-' || "
                    + "substr('89ab', (random() & 3) + 1, 1) || substr(hex(randomblob(2)), 2) || '-' || "
                    + "hex(randomblob(6)))");
            database.execSQL("CREATE UNIQUE INDEX index_sessions_uuid ON sessions (uuid)");
            database.execSQL("CREATE INDEX index_events_sessionId_id ON events (sessionId, id)");
        }
    };
    private static volatile Store instance;
    private final Database database;
    private final Settings settings;
    final TripCache tripCache;

    private Store(Context context) {
        settings = new Settings(context);
        tripCache = new TripCache(new java.io.File(context.getCacheDir(), "trip-presentations"));
        database = Room.databaseBuilder(context.getApplicationContext(), Database.class,
                "network-mapper.db").addMigrations(MIGRATION_1_2)
                .setJournalMode(RoomDatabase.JournalMode.WRITE_AHEAD_LOGGING).build();
    }

    public static Store get(Context context) {
        if (instance == null) {
            synchronized (Store.class) {
                if (instance == null) instance = new Store(context);
            }
        }
        return instance;
    }

    public synchronized long startSession() {
        final long[] result = new long[1];
        database.runInTransaction(() -> {
            Session active = database.dao().active();
            if (active != null) { result[0] = active.id; return; }
            Session session = new Session();
            session.startedUtc = System.currentTimeMillis();
            session.status = "active";
            session.profile = initialProfile();
            result[0] = database.dao().insertSession(session);
        });
        return result[0];
    }

    public synchronized void finishSession(long id, String status) {
        database.runInTransaction(() -> finish(id, System.currentTimeMillis(), SystemClock.elapsedRealtimeNanos(), status));
    }

    synchronized void finishStationarySession(long id, long cutoffNanos, long cutoffUtcMs) {
        database.runInTransaction(() -> {
            Session session = database.dao().session(id);
            if (session == null || !session.status.equals("active")) return;
            try {
                JSONObject profile = new JSONObject(session.profile);
                boolean trim = cutoffNanos > 0;
                long endedNanos = trim ? cutoffNanos : SystemClock.elapsedRealtimeNanos();
                long endedUtc = trim ? cutoffUtcMs : System.currentTimeMillis();
                if (trim) {
                    if (cutoffNanos < profile.optLong("startedElapsedNanos") || cutoffUtcMs <= 0) {
                        throw new IllegalArgumentException("Borne d’immobilité invalide");
                    }
                    database.dao().deleteRecordingTail(id, cutoffNanos);
                    profile.put("stationaryTrimmed", true);
                }
                profile.put("stopReason", "stationary_timeout").put("endedElapsedNanos", endedNanos);
                database.dao().finish(id, Math.max(session.startedUtc, endedUtc), "completed", profile.toString());
            } catch (org.json.JSONException failure) { throw new IllegalStateException(failure); }
        });
    }

    private String initialProfile() {
        long[] intervals = settings.intervals();
        try {
            return new JSONObject().put("version", 1).put("appVersion", BuildConfig.VERSION_NAME).put("network", "cellular")
                    .put("gpsMs", 1000).put("snapshotMs", 1000).put("probeMs", intervals[0]).put("probeTimeoutMs", 3000)
                    .put("speedMs", intervals[1]).put("streams", 4).put("transferMs", 10000).put("warmupMs", 2000)
                    .put("device", android.os.Build.MODEL).put("androidSdk", android.os.Build.VERSION.SDK_INT)
                    .put("startedElapsedNanos", SystemClock.elapsedRealtimeNanos()).toString();
        } catch (org.json.JSONException failure) { throw new IllegalStateException(failure); }
    }

    private void finish(long id, long utc, long elapsed, String status) {
        Session session = database.dao().session(id);
        if (session == null || !session.status.equals("active")) return;
        try {
            JSONObject profile = new JSONObject(session.profile);
            profile.put("endedElapsedNanos", elapsed);
            database.dao().finish(id, utc, status, profile.toString());
        } catch (org.json.JSONException failure) { throw new IllegalStateException(failure); }
    }

    public synchronized long activeSessionId() {
        Session active = database.dao().active();
        return active == null ? 0 : active.id;
    }

    LiveData<Long> observeActiveSessionId() { return database.dao().observeActiveSessionId(); }

    public synchronized void add(long sessionId, String kind, JSONObject data) {
        if (sessionId > 0) insertEvent(sessionId, kind, data, SystemClock.elapsedRealtimeNanos(), System.currentTimeMillis());
    }

    void addRecordingEvent(long sessionId, String kind, JSONObject data) {
        addRecordingEvent(sessionId, kind, data, SystemClock.elapsedRealtimeNanos());
    }

    void addRecordingEvent(long sessionId, String kind, JSONObject data, long elapsedNanos) {
        if (sessionId <= 0) return;
        long ageMs = Math.max(0, (SystemClock.elapsedRealtimeNanos() - elapsedNanos) / 1_000_000);
        long utc = System.currentTimeMillis() - ageMs;
        database.dao().insertRecordingEvent(sessionId, kind, data == null ? "{}" : data.toString(), elapsedNanos, utc);
    }

    private void insertEvent(long sessionId, String kind, JSONObject data, long elapsedNanos, long utc) {
        Event event = new Event();
        event.sessionId = sessionId;
        event.utc = utc;
        event.elapsedNanos = elapsedNanos;
        event.kind = kind;
        event.json = data == null ? "{}" : data.toString();
        database.dao().insertEvent(event);
    }

    public List<Session> sessions() {
        List<Session> sessions = database.dao().sessions();
        for (Session session : sessions) {
            if (!session.profile.contains("startedElapsedNanos")) {
                Long duration = database.dao().recordedDurationMs(session.id);
                session.recordedDurationMs = duration == null ? 0 : duration;
            }
        }
        return sessions;
    }
    @Nullable public Session session(long sessionId) { return database.dao().session(sessionId); }
    @Nullable Session sessionByUuid(String uuid) { return database.dao().sessionByUuid(uuid); }
    List<Session> syncSessions() { return database.dao().sessions(); }

    synchronized TripHead syncHead(String uuid) {
        Session session = sessionByUuid(uuid);
        return session == null ? new TripHead(null, 0) : tripHead(session.id);
    }

    synchronized TripHead syncRestore(SessionArchiveReader.Candidate candidate, TripHead expected) {
        TripHead current = syncHead(candidate.session.uuid);
        if (activeSessionId() != 0 || !sameSyncHead(expected, current)) {
            throw new IllegalStateException("Le trajet local a changé pendant la synchronisation.");
        }
        return tripHead(importSession(candidate.session, candidate.events, current.session != null));
    }

    synchronized boolean syncDelete(String uuid, long localId, long localRevision) {
        TripHead current = syncHead(uuid);
        return activeSessionId() == 0 && SessionArchiveWriter.isExportable(current.session)
                && current.session.id == localId && current.revision == localRevision
                && deleteSessions(List.of(current.session.id)) == 1;
    }

    static boolean sameSyncHead(TripHead expected, TripHead current) {
        if (expected.session == null || current.session == null) return expected.session == current.session;
        return expected.revision == current.revision && expected.session.id == current.session.id
                && expected.session.uuid.equals(current.session.uuid)
                && expected.session.status.equals(current.session.status)
                && expected.session.startedUtc == current.session.startedUtc
                && expected.session.endedUtc == current.session.endedUtc
                && expected.session.profile.equals(current.session.profile);
    }
    public List<Event> events(long sessionId) { return database.dao().events(sessionId); }
    int eventCount(long sessionId) { return database.dao().eventCount(sessionId); }
    long tripRevision(long sessionId) { return database.dao().tripRevision(sessionId); }
    InvalidationTracker tripInvalidationTracker() { return database.getInvalidationTracker(); }
    TripHead tripHead(long sessionId) {
        return database.runInTransaction(() -> new TripHead(session(sessionId), tripRevision(sessionId)));
    }
    List<Event> tripEvents(long sessionId, long revision) { return database.dao().tripEvents(sessionId, revision); }
    List<Event> tripEventsAfter(long sessionId, long afterExclusive, long throughInclusive) {
        return database.dao().tripEventsAfter(sessionId, afterExclusive, throughInclusive);
    }
    @Nullable Event observation(long sessionId, long id) { return database.dao().observation(sessionId, id); }
    public List<Event> recentEvents(long sessionId, int limit) { return database.dao().recentEvents(sessionId, limit); }

    Iterable<Event> exportEvents(long sessionId) {
        long revision = tripRevision(sessionId);
        return () -> new Iterator<Event>() {
            private List<Event> batch = List.of();
            private int index;
            private boolean lastBatch;
            private long lastElapsed = Long.MIN_VALUE;
            private long lastId;

            @Override public boolean hasNext() {
                if (index < batch.size()) return true;
                if (lastBatch) return verifyEnd();
                batch = database.dao().exportEvents(sessionId, revision, lastElapsed, lastId, EXPORT_BATCH_SIZE);
                index = 0;
                lastBatch = batch.size() < EXPORT_BATCH_SIZE;
                return !batch.isEmpty() || verifyEnd();
            }

            private boolean verifyEnd() {
                TripHead current = tripHead(sessionId);
                if (current.session == null || current.revision < revision) {
                    throw new IllegalStateException("Trajet supprimé ou remplacé pendant l’export. Relance l’export.");
                }
                return false;
            }

            @Override public Event next() {
                if (!hasNext()) throw new NoSuchElementException();
                Event event = batch.get(index++);
                lastElapsed = event.elapsedNanos;
                lastId = event.id;
                return event;
            }
        };
    }

    /** Imports one closed session and its observations atomically, assigning fresh local IDs. */
    synchronized long importSession(Session incoming, Iterable<Event> events, boolean replace) {
        if (!"completed".equals(incoming.status) && !"interrupted".equals(incoming.status)) {
            throw new IllegalArgumentException("Seuls les trajets terminés ou interrompus peuvent être importés.");
        }
        if (incoming.uuid == null || incoming.uuid.isEmpty()) {
            throw new IllegalArgumentException("Le trajet à importer doit avoir un UUID.");
        }
        long[] replacedId = {0};
        long importedId = database.runInTransaction(() -> {
            Queries dao = database.dao();
            Session existing = dao.sessionByUuid(incoming.uuid);
            if (dao.active() != null) {
                throw new IllegalStateException("Termine l’enregistrement avant d’importer des trajets.");
            }
            if (existing != null) {
                if (!replace) throw new IllegalStateException("Ce trajet existe déjà.");
                dao.deleteSessions(List.of(existing.id));
                replacedId[0] = existing.id;
            }
            Session session = new Session();
            session.uuid = incoming.uuid;
            session.startedUtc = incoming.startedUtc;
            session.endedUtc = incoming.endedUtc;
            session.status = incoming.status;
            session.profile = incoming.profile;
            long sessionId = dao.insertSession(session);
            for (Event incomingEvent : events) {
                Event event = new Event();
                event.sessionId = sessionId;
                event.utc = incomingEvent.utc;
                event.elapsedNanos = incomingEvent.elapsedNanos;
                event.kind = incomingEvent.kind;
                event.json = incomingEvent.json;
                dao.insertEvent(event);
            }
            return sessionId;
        });
        if (replacedId[0] > 0) tripCache.remove(List.of(replacedId[0]));
        return importedId;
    }

    /** Deletes a fixed selection atomically, including its observations through the foreign key. */
    public synchronized int deleteSessions(List<Long> sessionIds) {
        List<Long> selected = new java.util.ArrayList<>(sessionIds);
        int[] deleted = {0};
        database.runInTransaction(() -> {
            // Keep each IN clause below Android SQLite's parameter limit.
            for (int start = 0; start < selected.size(); start += 500) {
                List<Long> batch = selected.subList(start, Math.min(start + 500, selected.size()));
                if (database.dao().activeCount(batch) > 0) {
                    throw new IllegalStateException("Arrête le trajet en cours avant de le supprimer.");
                }
                deleted[0] += database.dao().deleteSessions(batch);
            }
        });
        tripCache.remove(selected);
        return deleted[0];
    }

    public synchronized void recoverInterrupted() {
        database.runInTransaction(() -> {
            Session active = database.dao().active();
            if (active != null) {
                Long last = database.dao().lastEventUtc(active.id);
                Long elapsed = database.dao().lastEventElapsedNanos(active.id);
                long start = 0;
                try { start = new JSONObject(active.profile).optLong("startedElapsedNanos"); }
                catch (org.json.JSONException ignored) { }
                finish(active.id, last == null ? active.startedUtc : last, elapsed == null ? start : elapsed, "interrupted");
            }
        });
    }

    static final class TripHead {
        @Nullable final Session session;
        final long revision;

        TripHead(@Nullable Session session, long revision) {
            this.session = session;
            this.revision = revision;
        }
    }

    @Entity(tableName = "sessions", indices = @Index(value = "uuid", unique = true))
    public static class Session {
        // Room populates these fields when reading a session.
        @SuppressWarnings("unused")
        @PrimaryKey(autoGenerate = true) public long id;
        @ColumnInfo(defaultValue = "''") @NonNull public String uuid = UUID.randomUUID().toString();
        public long startedUtc;
        @SuppressWarnings("unused")
        public long endedUtc;
        @Ignore public long recordedDurationMs;
        @NonNull public String status = "active";
        @NonNull public String profile = "{}";
    }

    @Entity(tableName = "events", foreignKeys = @ForeignKey(entity = Session.class,
            parentColumns = "id", childColumns = "sessionId", onDelete = ForeignKey.CASCADE),
            indices = {@Index(value = {"sessionId", "elapsedNanos"}), @Index(value = {"sessionId", "kind"}),
                    @Index(value = {"sessionId", "id"})})
    public static class Event {
        // Room populates the generated ID when reading an observation.
        @SuppressWarnings("unused")
        @PrimaryKey(autoGenerate = true) public long id;
        public long sessionId;
        public long utc;
        public long elapsedNanos;
        @NonNull public String kind = "";
        @NonNull public String json = "{}";
        public JSONObject data() {
            try { return new JSONObject(json); }
            catch (org.json.JSONException exception) { return new JSONObject(); }
        }
    }

    // Room generates the implementation at build time.
    @SuppressWarnings("unused")
    @Dao
    public interface Queries {
        @Insert long insertSession(Session session);
        @Insert void insertEvent(Event event);
        @Query("SELECT * FROM sessions WHERE status = 'active' ORDER BY id DESC LIMIT 1") @Nullable Session active();
        @Query("SELECT id FROM sessions WHERE status = 'active' ORDER BY id DESC LIMIT 1")
        LiveData<Long> observeActiveSessionId();
        @Query("SELECT * FROM sessions ORDER BY id DESC") List<Session> sessions();
        @Query("SELECT * FROM sessions WHERE id = :sessionId") @Nullable Session session(long sessionId);
        @Query("INSERT INTO events (sessionId, kind, json, elapsedNanos, utc)"
                + " SELECT :sessionId, :kind, :json, :elapsedNanos, :utc"
                + " WHERE EXISTS (SELECT 1 FROM sessions WHERE id = :sessionId AND status = 'active')")
        void insertRecordingEvent(long sessionId, String kind, String json, long elapsedNanos, long utc);
        @Query("SELECT * FROM sessions WHERE uuid = :uuid") @Nullable Session sessionByUuid(String uuid);
        @Query("SELECT * FROM events WHERE sessionId = :sessionId ORDER BY elapsedNanos, id") List<Event> events(long sessionId);
        @Query("SELECT COUNT(*) FROM events WHERE sessionId = :sessionId") int eventCount(long sessionId);
        @Query("SELECT COALESCE(MAX(id), 0) FROM events WHERE sessionId = :sessionId") long tripRevision(long sessionId);
        @Query("SELECT * FROM events WHERE sessionId = :sessionId AND id <= :revision ORDER BY elapsedNanos, id") List<Event> tripEvents(long sessionId, long revision);
        @Query("SELECT * FROM events INDEXED BY index_events_sessionId_id WHERE sessionId = :sessionId AND id > :afterExclusive AND id <= :throughInclusive ORDER BY elapsedNanos, id")
        List<Event> tripEventsAfter(long sessionId, long afterExclusive, long throughInclusive);
        @Query("SELECT * FROM events WHERE sessionId = :sessionId AND id <= :revision AND elapsedNanos >= :afterElapsed "
                + "AND (elapsedNanos != :afterElapsed OR id > :afterId) ORDER BY elapsedNanos, id LIMIT :limit")
        List<Event> exportEvents(long sessionId, long revision, long afterElapsed, long afterId, int limit);
        @Query("SELECT * FROM events WHERE sessionId = :sessionId AND id = :id") @Nullable Event observation(long sessionId, long id);
        @Query("SELECT * FROM (SELECT * FROM events WHERE sessionId = :sessionId ORDER BY elapsedNanos DESC, id DESC LIMIT :limit) ORDER BY elapsedNanos, id") List<Event> recentEvents(long sessionId, int limit);
        @Query("UPDATE sessions SET endedUtc = :end, status = :status, profile = :profile WHERE id = :id AND status = 'active'") void finish(long id, long end, String status, String profile);
        @Query("SELECT utc FROM events WHERE sessionId = :sessionId ORDER BY elapsedNanos DESC, id DESC LIMIT 1") @Nullable Long lastEventUtc(long sessionId);
        @Query("SELECT MAX(elapsedNanos) FROM events WHERE sessionId = :sessionId") @Nullable Long lastEventElapsedNanos(long sessionId);
        @Query("SELECT (MAX(elapsedNanos) - MIN(elapsedNanos))/1000000 FROM events WHERE sessionId = :sessionId") @Nullable Long recordedDurationMs(long sessionId);
        @Query("SELECT COUNT(*) FROM sessions WHERE id IN (:ids) AND status = 'active'") int activeCount(List<Long> ids);
        @Query("DELETE FROM sessions WHERE id IN (:ids) AND status != 'active'") int deleteSessions(List<Long> ids);
        @Query("DELETE FROM events WHERE sessionId = :sessionId AND elapsedNanos >= :cutoffNanos")
        void deleteRecordingTail(long sessionId, long cutoffNanos);
    }

    @androidx.room.Database(entities = {Session.class, Event.class}, version = 2, exportSchema = false)
    public abstract static class Database extends RoomDatabase {
        public abstract Queries dao();
    }
}
