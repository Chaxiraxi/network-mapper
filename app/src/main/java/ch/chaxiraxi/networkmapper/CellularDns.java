package ch.chaxiraxi.networkmapper;

import android.net.DnsResolver;
import android.net.Network;
import android.os.CancellationSignal;

import androidx.annotation.NonNull;

import java.net.InetAddress;
import java.net.UnknownHostException;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;
import okhttp3.Dns;

/** Network-bound DNS with a deadline even while Android's resolver is stalled. */
final class CellularDns implements Dns {
    private static final ExecutorService CALLBACKS = Executors.newSingleThreadExecutor(runnable -> {
        Thread thread = new Thread(runnable, "cellular-dns-results");
        thread.setDaemon(true);
        return thread;
    });
    private final Network network;
    private final long deadlineMs;

    CellularDns(Network network, long deadlineMs) {
        this.network = network;
        this.deadlineMs = deadlineMs;
    }

    @Override @NonNull public List<InetAddress> lookup(@NonNull String hostname) throws UnknownHostException {
        CountDownLatch completed = new CountDownLatch(1);
        AtomicReference<List<InetAddress>> answer = new AtomicReference<>();
        AtomicReference<Throwable> error = new AtomicReference<>();
        CancellationSignal cancellation = new CancellationSignal();
        try {
            // The replacement constructor requires Android 37 or a newer SDK extension.
            @SuppressWarnings("deprecation")
            DnsResolver resolver = DnsResolver.getInstance();
            resolver.query(network, hostname, DnsResolver.FLAG_EMPTY,
                    CALLBACKS, cancellation, new DnsResolver.Callback<>() {
                        @Override public void onAnswer(@NonNull List<InetAddress> addresses, int rcode) {
                            if (rcode == 0) answer.set(addresses);
                            completed.countDown();
                        }
                        @Override public void onError(@NonNull DnsResolver.DnsException failure) {
                            error.set(failure);
                            completed.countDown();
                        }
                    });
            if (!completed.await(deadlineMs, TimeUnit.MILLISECONDS)) {
                throw new UnknownHostException("Échéance DNS dépassée pour " + hostname);
            }
            List<InetAddress> addresses = answer.get();
            if (addresses == null || addresses.isEmpty()) {
                UnknownHostException failure = new UnknownHostException("Résolution cellulaire impossible pour " + hostname);
                if (error.get() != null) failure.initCause(error.get());
                throw failure;
            }
            return addresses;
        } catch (InterruptedException interrupted) {
            Thread.currentThread().interrupt();
            UnknownHostException failure = new UnknownHostException("Résolution DNS interrompue");
            failure.initCause(interrupted);
            throw failure;
        } catch (RuntimeException resolverFailure) {
            UnknownHostException failure = new UnknownHostException("Résolveur cellulaire indisponible");
            failure.initCause(resolverFailure);
            throw failure;
        } finally {
            cancellation.cancel();
        }
    }
}
