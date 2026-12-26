package ch.chaxiraxi.networkmapper;

import org.json.JSONObject;
import java.io.IOException;
import java.io.OutputStream;
import java.io.FilterOutputStream;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.UUID;
import java.util.function.Function;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

final class SessionArchiveWriter {
    static final int FORMAT_VERSION = 1;
    static final String OBSERVATION_HEADER = "id,utcMs,elapsedNanos,kind,json";

    private SessionArchiveWriter() { }

    static boolean isExportable(Store.Session session) {
        return session != null && ("completed".equals(session.status) || "interrupted".equals(session.status));
    }

    static String canonicalUuid(String value) {
        if (value == null || value.length() != 36) throw new IllegalArgumentException("UUID de trajet invalide.");
        String uuid = UUID.fromString(value).toString();
        if (!uuid.equalsIgnoreCase(value)) throw new IllegalArgumentException("UUID de trajet invalide.");
        return uuid;
    }

    static void write(OutputStream target, List<Store.Session> sessions,
                      Function<Long, ? extends Iterable<Store.Event>> observations) throws Exception {
        if (sessions.isEmpty()) throw new IOException("Aucun trajet à exporter.");
        if (sessions.size() > SessionArchiveReader.MAX_ZIP_ENTRIES / 2)
            throw new IOException("Trop de trajets pour un ZIP. Réduis la sélection.");
        for (Store.Session session : sessions) {
            if (!isExportable(session)) throw new IOException("Seuls les trajets terminés ou interrompus peuvent être exportés.");
            canonicalUuid(session.uuid);
        }
        try (ZipOutputStream zip = new ZipOutputStream(new LimitedOutput(target))) {
            long remaining = SessionArchiveReader.MAX_UNCOMPRESSED_BYTES;
            for (Store.Session session : sessions) {
                String folder = "session-" + session.id + "/";
                JSONObject metadata = new JSONObject().put("formatVersion", FORMAT_VERSION)
                        .put("uuid", canonicalUuid(session.uuid)).put("id", session.id)
                        .put("startedUtcMs", session.startedUtc).put("endedUtcMs", session.endedUtc)
                        .put("status", session.status).put("profile", new JSONObject(session.profile));
                zip.putNextEntry(new ZipEntry(folder + "metadata.json"));
                remaining -= writeUtf8(zip, metadata.toString(2), Math.min(remaining, SessionArchiveReader.MAX_METADATA_BYTES));
                zip.closeEntry();

                zip.putNextEntry(new ZipEntry(folder + "observations.csv"));
                long limit = Math.min(remaining, SessionArchiveReader.MAX_OBSERVATION_BYTES);
                long bytes = writeUtf8(zip, OBSERVATION_HEADER + "\n", limit);
                for (Store.Event event : observations.apply(session.id)) {
                    String row = event.id + "," + event.utc + "," + event.elapsedNanos + ","
                            + csv(event.kind) + "," + csv(event.json) + "\n";
                    if (row.length() > SessionArchiveReader.MAX_ROW_CHARS)
                        throw new IOException("Observation trop volumineuse pour le format CSV.");
                    bytes += writeUtf8(zip, row, limit - bytes);
                }
                remaining -= bytes;
                zip.closeEntry();
            }
        }
    }

    private static int writeUtf8(OutputStream output, String value, long limit) throws IOException {
        byte[] bytes = value.getBytes(StandardCharsets.UTF_8);
        if (bytes.length > limit) throw new IOException("Limite de taille du format dépassée. Réduis la sélection.");
        output.write(bytes);
        return bytes.length;
    }

    private static final class LimitedOutput extends FilterOutputStream {
        private long remaining = SessionArchiveReader.MAX_ZIP_BYTES;
        LimitedOutput(OutputStream target) { super(target); }
        @Override public void write(int value) throws IOException {
            check(1);
            out.write(value);
        }
        @Override public void write(byte[] buffer, int offset, int length) throws IOException {
            check(length);
            out.write(buffer, offset, length);
        }
        private void check(int length) throws IOException {
            remaining -= length;
            if (remaining < 0) throw new IOException("ZIP trop volumineux. Réduis la sélection.");
        }
    }

    private static String csv(String value) {
        return "\"" + value.replace("\"", "\"\"") + "\"";
    }
}
