package ch.chaxiraxi.networkmapper;

import java.util.concurrent.CancellationException;

import okhttp3.Call;

/** Cancels the current read, including streaming a ZIP, without affecting the shared HTTP client. */
final class RestoreCancellation {
    private Call current;
    private boolean cancelled;

    synchronized void attach(Call call) {
        check();
        current = call;
    }

    synchronized void detach(Call call) {
        if (current == call) current = null;
    }

    synchronized void cancel() {
        cancelled = true;
        if (current != null) current.cancel();
    }

    synchronized boolean cancelled() {
        return cancelled;
    }

    synchronized void check() {
        if (cancelled) throw new CancellationException();
    }
}
