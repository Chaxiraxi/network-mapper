package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.os.SystemClock;
import androidx.annotation.NonNull;
import androidx.annotation.Nullable;
import androidx.room.*;
import org.json.JSONObject;
import java.util.List;

/** Durable observations. Call database methods on a worker thread. */
public final class Store {
    private static volatile Store instance;
    private final Database database;
    private final Settings settings;
    final TripCache tripCache;

    private Store(Context context) {
        settings = new Settings(context);
        tripCache = new TripCache(new java.io.File(context.getCacheDir(), "trip-presentations"));
        database = Room.databaseBuilder(context.getApplicationContext(), Database.class,
                "network-mapper.db").setJournalMode(RoomDatabase.JournalMode.WRITE_AHEAD_LOGGING).build();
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

    public synchronized void add(long sessionId, String kind, JSONObject data) {
        if (sessionId <= 0) return;
        Event event = new Event();
        event.sessionId = sessionId;
        event.utc = System.currentTimeMillis();
        event.elapsedNanos = SystemClock.elapsedRealtimeNanos();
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
    public List<Event> events(long sessionId) { return database.dao().events(sessionId); }
    long tripRevision(long sessionId) { return database.dao().tripRevision(sessionId); }
    List<Event> tripEvents(long sessionId, long revision) { return database.dao().tripEvents(sessionId, revision); }
    @Nullable Event observation(long sessionId, long id) { return database.dao().observation(sessionId, id); }
    public List<Event> recentEvents(long sessionId, int limit) { return database.dao().recentEvents(sessionId, limit); }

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

    @Entity(tableName = "sessions")
    public static class Session {
        // Room populates these fields when reading a session.
        @SuppressWarnings("unused")
        @PrimaryKey(autoGenerate = true) public long id;
        public long startedUtc;
        @SuppressWarnings("unused")
        public long endedUtc;
        @Ignore public long recordedDurationMs;
        @NonNull public String status = "active";
        @NonNull public String profile = "{}";
    }

    @Entity(tableName = "events", foreignKeys = @ForeignKey(entity = Session.class,
            parentColumns = "id", childColumns = "sessionId", onDelete = ForeignKey.CASCADE),
            indices = {@Index(value = {"sessionId", "elapsedNanos"}), @Index(value = {"sessionId", "kind"})})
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
        @Query("SELECT * FROM sessions ORDER BY id DESC") List<Session> sessions();
        @Query("SELECT * FROM sessions WHERE id = :sessionId") @Nullable Session session(long sessionId);
        @Query("SELECT * FROM events WHERE sessionId = :sessionId ORDER BY elapsedNanos, id") List<Event> events(long sessionId);
        @Query("SELECT COALESCE(MAX(id), 0) FROM events WHERE sessionId = :sessionId") long tripRevision(long sessionId);
        @Query("SELECT * FROM events WHERE sessionId = :sessionId AND id <= :revision ORDER BY elapsedNanos, id") List<Event> tripEvents(long sessionId, long revision);
        @Query("SELECT * FROM events WHERE sessionId = :sessionId AND id = :id") @Nullable Event observation(long sessionId, long id);
        @Query("SELECT * FROM (SELECT * FROM events WHERE sessionId = :sessionId ORDER BY elapsedNanos DESC, id DESC LIMIT :limit) ORDER BY elapsedNanos, id") List<Event> recentEvents(long sessionId, int limit);
        @Query("UPDATE sessions SET endedUtc = :end, status = :status, profile = :profile WHERE id = :id AND status = 'active'") void finish(long id, long end, String status, String profile);
        @Query("SELECT utc FROM events WHERE sessionId = :sessionId ORDER BY elapsedNanos DESC, id DESC LIMIT 1") @Nullable Long lastEventUtc(long sessionId);
        @Query("SELECT MAX(elapsedNanos) FROM events WHERE sessionId = :sessionId") @Nullable Long lastEventElapsedNanos(long sessionId);
        @Query("SELECT (MAX(elapsedNanos) - MIN(elapsedNanos))/1000000 FROM events WHERE sessionId = :sessionId") @Nullable Long recordedDurationMs(long sessionId);
        @Query("SELECT COUNT(*) FROM sessions WHERE id IN (:ids) AND status = 'active'") int activeCount(List<Long> ids);
        @Query("DELETE FROM sessions WHERE id IN (:ids) AND status != 'active'") int deleteSessions(List<Long> ids);
    }

    @androidx.room.Database(entities = {Session.class, Event.class}, version = 1, exportSchema = false)
    public abstract static class Database extends RoomDatabase {
        public abstract Queries dao();
    }
}
