package ch.chaxiraxi.networkmapper;

import java.io.BufferedInputStream;
import java.io.BufferedOutputStream;
import java.io.File;
import java.io.FileFilter;
import java.io.IOException;
import java.io.ObjectInputStream;
import java.io.ObjectOutputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;
import java.nio.file.attribute.FileTime;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.Arrays;
import java.util.Comparator;
import java.util.HexFormat;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.function.BooleanSupplier;
import java.util.logging.Level;
import java.util.logging.Logger;
import java.util.zip.GZIPInputStream;
import java.util.zip.GZIPOutputStream;

/** Disposable, private cache. The Room database owns the original observations. */
final class TripCache {
    private static final Logger LOG = Logger.getLogger(TripCache.class.getName());
    private static final int VERSION = 1;
    static final long MAX_BYTES = 64L * 1024 * 1024;
    private final File directory;
    private final long limit;
    private boolean initialized;
    private final LinkedHashMap<String, TripPresentation> memory = new LinkedHashMap<>(4, .75f, true);

    TripCache(File directory) { this(directory, MAX_BYTES); }

    TripCache(File directory, long limit) {
        this.directory = directory;
        this.limit = limit;
    }

    static String key(Store.Session session, long revision, String operator, String technology) {
        String value = VERSION + "\\n" + session.startedUtc + "\\n" + session.endedUtc + "\\n" + session.status + "\\n"
                + field(session.profile) + revision + "\\n" + field(operator) + field(technology);
        try {
            byte[] digest = MessageDigest.getInstance("SHA-256").digest(value.getBytes(StandardCharsets.UTF_8));
            return session.id + "-" + HexFormat.of().formatHex(digest);
        } catch (NoSuchAlgorithmException impossible) {
            throw new AssertionError(impossible);
        }
    }

    private static String field(String value) { return value == null ? "-1:" : value.length() + ":" + value; }

    synchronized TripPresentation get(String key, boolean finished) {
        TripPresentation trip = memory.get(key);
        if (trip != null || !finished) return trip;
        cleanInterruptedWrites();
        File file = file(key);
        if (!file.isFile()) return null;
        if (file.length() > limit) {
            delete(file);
            return null;
        }
        try (ObjectInputStream in = new ObjectInputStream(new GZIPInputStream(new BufferedInputStream(Files.newInputStream(file.toPath()))))) {
            if (!key.equals(in.readUTF())) throw new IOException("Cache key mismatch");
            trip = (TripPresentation) in.readObject();
            // Consume the trailer so gzip validates the checksum.
            if (trip == null || in.read() != -1) throw new IOException("Invalid cached trip");
        } catch (IOException | ClassNotFoundException | ClassCastException | SecurityException invalid) {
            delete(file);
            return null;
        }
        try {
            Files.setLastModifiedTime(file.toPath(), FileTime.fromMillis(System.currentTimeMillis()));
        } catch (IOException | SecurityException error) {
            LOG.log(Level.FINE, "Could not update trip cache access time", error);
        }
        remember(key, trip);
        return trip;
    }

    synchronized void put(String key, boolean finished, TripPresentation trip, BooleanSupplier current) {
        if (!current.getAsBoolean()) return;
        remember(key, trip);
        if (!finished) return;
        cleanInterruptedWrites();
        File temporary = null;
        try {
            Files.createDirectories(directory.toPath());
            temporary = File.createTempFile("trip-", ".tmp", directory);
            try (ObjectOutputStream out = new ObjectOutputStream(new GZIPOutputStream(new BufferedOutputStream(Files.newOutputStream(temporary.toPath()))))) {
                out.writeUTF(key);
                out.writeObject(trip);
            }
            if (temporary.length() > limit) return;
            Files.move(temporary.toPath(), file(key).toPath(), StandardCopyOption.ATOMIC_MOVE, StandardCopyOption.REPLACE_EXISTING);
            trim();
        } catch (IOException | SecurityException ignored) {
            // A low-space or interrupted write must not affect the trip screen.
        } finally {
            if (temporary != null) delete(temporary);
        }
    }

    synchronized void remove(List<Long> ids) {
        File[] files = entries();
        for (Long id : ids) {
            if (id == null) continue;
            String prefix = id + "-";
            memory.keySet().removeIf(key -> key.startsWith(prefix));
            for (File file : files) if (file.getName().startsWith(prefix)) delete(file);
        }
    }

    private void remember(String key, TripPresentation trip) {
        memory.put(key, trip);
        while (memory.size() > 2) memory.remove(memory.keySet().iterator().next());
    }

    private File file(String key) { return new File(directory, key + ".trip"); }

    private File[] entries() {
        return filesMatching(file -> file.getName().endsWith(".trip"));
    }

    private File[] filesMatching(FileFilter filter) {
        try {
            File[] files = directory.listFiles(filter);
            if (files != null) return files;
        } catch (SecurityException error) {
            LOG.log(Level.FINE, "Could not list trip cache files", error);
        }
        return new File[0];
    }

    private static boolean delete(File file) {
        try {
            return Files.deleteIfExists(file.toPath());
        } catch (IOException | SecurityException error) {
            LOG.log(Level.FINE, "Could not delete trip cache file", error);
            return false;
        }
    }

    private void cleanInterruptedWrites() {
        if (initialized) return;
        initialized = true;
        for (File file : filesMatching(entry -> entry.getName().startsWith("trip-") && entry.getName().endsWith(".tmp"))) {
            delete(file);
        }
    }

    private void trim() {
        File[] files = entries();
        Arrays.sort(files, Comparator.comparingLong(File::lastModified));
        long bytes = 0;
        for (File file : files) bytes += file.length();
        for (File file : files) {
            if (bytes <= limit) break;
            long length = file.length();
            if (delete(file)) bytes -= length;
        }
    }
}
