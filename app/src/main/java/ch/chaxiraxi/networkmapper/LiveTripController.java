package ch.chaxiraxi.networkmapper;

import android.os.Handler;
import androidx.annotation.NonNull;
import androidx.room.InvalidationTracker;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Future;
import java.util.function.Supplier;

/** Coalesces Room notifications while the detail page is visible. Called on the UI thread. */
final class LiveTripController {
    private static final long COALESCE_MS = 500;
    private final InvalidationTracker tracker;
    private final Handler ui;
    private final ExecutorService worker;
    private final Supplier<Runnable> read;
    private final Runnable clock;
    private final Runnable dispatch = this::dispatchRead;
    private final Runnable durationTick = this::tick;
    private final InvalidationTracker.Observer observer = new InvalidationTracker.Observer("sessions", "events") {
        @Override public void onInvalidated(@NonNull Set<String> tables) {
            ui.post(() -> { if (watching) request(false); });
        }
    };
    private boolean visible;
    private boolean watching = true;
    private boolean scheduled;
    private boolean dirty;
    private boolean immediate;
    private Future<?> inFlight;

    LiveTripController(InvalidationTracker tracker, Handler ui, ExecutorService worker, Supplier<Runnable> read, Runnable clock) {
        this.tracker = tracker;
        this.ui = ui;
        this.worker = worker;
        this.read = read;
        this.clock = clock;
    }

    void resume() {
        if (visible) return;
        visible = true;
        if (watching) {
            worker.execute(() -> tracker.addObserver(observer));
            tick();
        }
        request(true);
    }

    void pause() {
        if (!visible) return;
        visible = false;
        if (watching) worker.execute(() -> tracker.removeObserver(observer));
        ui.removeCallbacks(durationTick);
        ui.removeCallbacks(dispatch);
        scheduled = false;
    }

    void stopWatching() {
        if (watching && visible) worker.execute(() -> tracker.removeObserver(observer));
        watching = false;
        ui.removeCallbacks(durationTick);
    }

    void close() {
        pause();
        watching = false;
        if (inFlight != null) inFlight.cancel(true);
    }

    void request(boolean now) {
        if (!visible) return;
        dirty = true;
        immediate |= now;
        if (inFlight != null) return;
        if (scheduled && !immediate) return;
        if (scheduled) ui.removeCallbacks(dispatch);
        scheduled = true;
        ui.postDelayed(dispatch, immediate ? 0 : COALESCE_MS);
    }

    private void dispatchRead() {
        scheduled = false;
        if (!visible || !dirty) return;
        dirty = false;
        immediate = false;
        Runnable work = read.get();
        inFlight = worker.submit(() -> {
            try { work.run(); }
            finally {
                ui.post(() -> {
                    inFlight = null;
                    if (dirty) request(true);
                });
            }
        });
    }

    private void tick() {
        if (!visible || !watching) return;
        clock.run();
        ui.postDelayed(durationTick, 1000);
    }
}
