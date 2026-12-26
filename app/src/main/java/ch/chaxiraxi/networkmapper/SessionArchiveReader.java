package ch.chaxiraxi.networkmapper;

import org.json.JSONException;
import org.json.JSONObject;
import org.json.JSONTokener;
import java.io.BufferedReader;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.io.PushbackReader;
import java.io.UncheckedIOException;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Enumeration;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.NoSuchElementException;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.zip.CRC32;
import java.util.zip.ZipEntry;
import java.util.zip.ZipFile;

final class SessionArchiveReader {
    private static final long MIB = 1L << 20;
    static final long MAX_ZIP_BYTES = 256 * MIB;
    static final long MAX_UNCOMPRESSED_BYTES = 512 * MIB;
    static final long MAX_METADATA_BYTES = MIB;
    static final long MAX_OBSERVATION_BYTES = 256 * MIB;
    static final int MAX_ZIP_ENTRIES = 4096;
    static final int MAX_ROW_CHARS = (int) MIB;
    private static final Pattern ARCHIVE_PATH = Pattern.compile("(session-[0-9]{1,19})/(metadata\\.json|observations\\.csv)?");
    private static final List<String> CSV_HEADER = List.of(SessionArchiveWriter.OBSERVATION_HEADER.split(","));

    private SessionArchiveReader() { }

    static final class Candidate {
        final String folder;
        final Store.Session session;
        final Iterable<Store.Event> events;
        final long eventCount;

        Candidate(String folder, Store.Session session, Iterable<Store.Event> events, long eventCount) {
            this.folder = folder;
            this.session = session;
            this.events = events;
            this.eventCount = eventCount;
        }
    }

    static final class Result implements AutoCloseable {
        final List<Candidate> candidates;
        final List<String> errors;
        private final Path temporary;
        private final ZipFile archive;

        Result(List<Candidate> candidates, List<String> errors, Path temporary, ZipFile archive) {
            this.candidates = List.copyOf(candidates);
            this.errors = List.copyOf(errors);
            this.temporary = temporary;
            this.archive = archive;
        }

        @Override public void close() throws IOException {
            try {
                // Closing the ZIP also closes any partially consumed observation iterators.
                archive.close();
            } finally {
                Files.deleteIfExists(temporary);
            }
        }
    }

    /** The caller owns source. The result owns the private copy needed to replay observations. */
    static Result read(InputStream source, File cacheDirectory) throws IOException {
        Path temporary = Files.createTempFile(cacheDirectory.toPath(), "network-mapper-import-", ".zip");
        ZipFile archive = null;
        try {
            copyZip(source, temporary);
            archive = new ZipFile(temporary.toFile());
            return readArchive(temporary, archive);
        } catch (IOException | RuntimeException failure) {
            if (archive != null) {
                try { archive.close(); }
                catch (IOException cleanup) { failure.addSuppressed(cleanup); }
            }
            try { Files.deleteIfExists(temporary); }
            catch (IOException cleanup) { failure.addSuppressed(cleanup); }
            throw failure;
        }
    }

    private static void copyZip(InputStream source, Path temporary) throws IOException {
        byte[] buffer = new byte[64 * 1024];
        long total = 0;
        try (OutputStream output = Files.newOutputStream(temporary)) {
            int count;
            while ((count = source.read(buffer)) != -1) {
                total += count;
                if (total > MAX_ZIP_BYTES) throw new IOException("Archive ZIP trop volumineuse.");
                output.write(buffer, 0, count);
            }
        }
    }

    private static Result readArchive(Path temporary, ZipFile archive) throws IOException {
        if (archive.size() > MAX_ZIP_ENTRIES) throw new IOException("Archive ZIP contenant trop d’entrées.");
        Map<String, TripEntries> trips = new LinkedHashMap<>();
        Enumeration<? extends ZipEntry> entries = archive.entries();
        while (entries.hasMoreElements()) {
            ZipEntry entry = entries.nextElement();
            Matcher path = ARCHIVE_PATH.matcher(entry.getName());
            if (path.matches()) {
                TripEntries trip = trips.computeIfAbsent(path.group(1), folder -> new TripEntries());
                trip.add(path.group(2), entry);
            }
        }
        List<Candidate> candidates = new ArrayList<>();
        List<String> errors = new ArrayList<>();
        if (trips.isEmpty()) errors.add("Aucun dossier de trajet Network Mapper dans l’archive.");
        long remainingBytes = MAX_UNCOMPRESSED_BYTES;
        for (Map.Entry<String, TripEntries> trip : trips.entrySet()) {
            String folder = trip.getKey();
            TripEntries pair = trip.getValue();
            try {
                pair.validate();
                long size = pair.metadata.getSize() + pair.observations.getSize();
                if (size > remainingBytes) throw new IOException("Limite de décompression de l’archive dépassée.");
                remainingBytes -= size;
                candidates.add(readCandidate(folder, archive, pair));
            } catch (IOException | IllegalArgumentException failure) {
                errors.add(folder + " — " + failure.getMessage());
            }
        }
        return new Result(candidates, errors, temporary, archive);
    }

    private static final class TripEntries {
        ZipEntry metadata;
        ZipEntry observations;
        boolean duplicates;

        void add(String filename, ZipEntry entry) {
            if ("metadata.json".equals(filename)) {
                duplicates |= metadata != null;
                metadata = entry;
            } else if ("observations.csv".equals(filename)) {
                duplicates |= observations != null;
                observations = entry;
            }
        }

        void validate() throws IOException {
            if (duplicates) throw new IOException("Fichier de trajet présent plusieurs fois.");
            if (metadata == null || observations == null) {
                throw new IOException("Paire metadata.json et observations.csv incomplète.");
            }
            validateSize(metadata, MAX_METADATA_BYTES);
            validateSize(observations, MAX_OBSERVATION_BYTES);
        }

        private static void validateSize(ZipEntry entry, long limit) throws IOException {
            if (entry.getSize() < 0 || entry.getSize() > limit) {
                throw new IOException("Taille décompressée invalide pour " + entry.getName().substring(entry.getName().indexOf('/') + 1) + ".");
            }
        }
    }

    private static Candidate readCandidate(String folder, ZipFile archive, TripEntries pair) throws IOException {
        Store.Session session = readMetadata(archive, pair.metadata);
        long count = 0;
        long firstElapsed = Long.MAX_VALUE;
        long lastElapsed = 0;
        try (Csv csv = openCsv(archive, pair.observations)) {
            List<String> row;
            while ((row = csv.readRow()) != null) {
                count++;
                Store.Event event = readEvent(session.id, row, count + 1);
                try { jsonObject(event.json); }
                catch (JSONException invalid) { throw new IOException("JSON invalide à l’observation " + count + ".", invalid); }
                firstElapsed = Math.min(firstElapsed, event.elapsedNanos);
                lastElapsed = Math.max(lastElapsed, event.elapsedNanos);
            }
        }
        session.recordedDurationMs = count == 0 ? 0 : (lastElapsed - firstElapsed) / 1_000_000;
        return new Candidate(folder, session, () -> new EventIterator(archive, pair.observations, session.id), count);
    }

    private static Store.Session readMetadata(ZipFile archive, ZipEntry entry) throws IOException {
        JSONObject metadata;
        try (InputStream input = openEntry(archive, entry)) {
            metadata = jsonObject(StandardCharsets.UTF_8.newDecoder().decode(ByteBuffer.wrap(input.readAllBytes())).toString());
        } catch (JSONException invalid) {
            throw new IOException("Métadonnées JSON invalides.", invalid);
        }
        if (integer(metadata, "formatVersion") != SessionArchiveWriter.FORMAT_VERSION) {
            throw new IOException("Version d’archive Network Mapper incompatible.");
        }
        Store.Session session = new Store.Session();
        Object uuid = metadata.opt("uuid");
        if (!(uuid instanceof String)) throw new IOException("UUID de trajet manquant ou invalide.");
        try { session.uuid = SessionArchiveWriter.canonicalUuid((String) uuid); }
        catch (IllegalArgumentException invalid) { throw new IOException("UUID de trajet invalide.", invalid); }
        session.id = integer(metadata, "id");
        session.startedUtc = integer(metadata, "startedUtcMs");
        session.endedUtc = integer(metadata, "endedUtcMs");
        if (session.id <= 0) throw new IOException("Identifiant source du trajet invalide.");
        if (session.startedUtc <= 0 || session.endedUtc < session.startedUtc) throw new IOException("Dates du trajet invalides.");
        Object status = metadata.opt("status");
        session.status = status instanceof String ? (String) status : "";
        if (!SessionArchiveWriter.isExportable(session)) throw new IOException("Le statut du trajet doit être terminé ou interrompu.");
        JSONObject profile = metadata.optJSONObject("profile");
        if (profile == null) throw new IOException("Profil du trajet invalide.");
        session.profile = profile.toString();
        return session;
    }

    private static long integer(JSONObject object, String key) throws IOException {
        Object value = object.opt(key);
        if (!(value instanceof Integer || value instanceof Long)) throw new IOException("Valeur entière manquante ou invalide pour " + key + ".");
        return ((Number) value).longValue();
    }

    private static JSONObject jsonObject(String json) throws JSONException {
        JSONTokener tokens = new JSONTokener(json);
        try {
            Object value = tokens.nextValue();
            if (value instanceof JSONObject && tokens.nextClean() == 0 && !tokens.more() && json.indexOf('\0') < 0) return (JSONObject) value;
        } catch (StackOverflowError tooDeep) {
            throw new JSONException("Imbrication JSON trop profonde.");
        }
        throw new JSONException("Objet JSON invalide.");
    }

    private static Store.Event readEvent(long sessionId, List<String> row, long record) throws IOException {
        if (row.size() != CSV_HEADER.size()) throw new IOException("Colonnes invalides à l’enregistrement CSV " + record + ".");
        Store.Event event = new Store.Event();
        try {
            event.id = Long.parseLong(row.get(0));
            event.utc = Long.parseLong(row.get(1));
            event.elapsedNanos = Long.parseLong(row.get(2));
        } catch (NumberFormatException invalid) {
            throw new IOException("Identifiants ou horodatages invalides à l’enregistrement CSV " + record + ".", invalid);
        }
        event.sessionId = sessionId;
        event.kind = row.get(3);
        event.json = row.get(4);
        if (event.id <= 0 || event.utc <= 0 || event.elapsedNanos < 0 || event.kind.isBlank()) {
            throw new IOException("Observation invalide à l’enregistrement CSV " + record + ".");
        }
        return event;
    }

    private static InputStream openEntry(ZipFile archive, ZipEntry entry) throws IOException {
        InputStream source = archive.getInputStream(entry);
        if (source == null) throw new IOException("Entrée ZIP illisible.");
        return new CheckedEntry(source, entry);
    }

    private static final class CheckedEntry extends InputStream {
        private final InputStream source;
        private final ZipEntry entry;
        private final CRC32 crc = new CRC32();
        private long size;

        CheckedEntry(InputStream source, ZipEntry entry) {
            this.source = source;
            this.entry = entry;
        }

        @Override public int read() throws IOException {
            byte[] single = new byte[1];
            return read(single, 0, 1) == -1 ? -1 : single[0] & 0xff;
        }

        @Override public int read(byte[] bytes, int offset, int length) throws IOException {
            int count = source.read(bytes, offset, length);
            if (count == -1) {
                if (size != entry.getSize() || crc.getValue() != entry.getCrc()) throw new IOException("Entrée ZIP corrompue.");
            } else {
                size += count;
                if (size > entry.getSize()) throw new IOException("Taille d’entrée ZIP incohérente.");
                crc.update(bytes, offset, count);
            }
            return count;
        }

        @Override public void close() throws IOException { source.close(); }
    }

    private static Csv openCsv(ZipFile archive, ZipEntry entry) throws IOException {
        Csv csv = new Csv(openEntry(archive, entry));
        try {
            if (!CSV_HEADER.equals(csv.readRow())) throw new IOException("En-tête CSV invalide.");
            return csv;
        } catch (IOException failure) {
            try { csv.close(); }
            catch (IOException cleanup) { failure.addSuppressed(cleanup); }
            throw failure;
        }
    }

    private static final class EventIterator implements Iterator<Store.Event> {
        private final Csv csv;
        private final long sessionId;
        private long record = 1;
        private Store.Event next;
        private boolean done;

        EventIterator(ZipFile archive, ZipEntry entry, long sessionId) {
            this.sessionId = sessionId;
            try { csv = openCsv(archive, entry); }
            catch (IOException error) { throw new UncheckedIOException(error); }
        }

        @Override public boolean hasNext() {
            if (next != null || done) return !done;
            try {
                List<String> row = csv.readRow();
                if (row != null) {
                    next = readEvent(sessionId, row, ++record);
                    return true;
                }
                done = true;
                csv.close();
                return false;
            } catch (IOException error) {
                done = true;
                try { csv.close(); }
                catch (IOException cleanup) { error.addSuppressed(cleanup); }
                throw new UncheckedIOException(error);
            }
        }

        @Override public Store.Event next() {
            if (!hasNext()) throw new NoSuchElementException();
            Store.Event value = next;
            next = null;
            return value;
        }
    }

    private static final class Csv implements AutoCloseable {
        private enum State { START, UNQUOTED, QUOTED, AFTER_QUOTE }

        private final PushbackReader input;

        Csv(InputStream source) {
            input = new PushbackReader(new BufferedReader(new InputStreamReader(source, StandardCharsets.UTF_8.newDecoder())), 1);
        }

        List<String> readRow() throws IOException {
            String[] fields = new String[CSV_HEADER.size()];
            StringBuilder field = new StringBuilder();
            State state = State.START;
            int fieldIndex = 0;
            int chars = 0;
            int character;
            while ((character = input.read()) != -1) {
                if (++chars > MAX_ROW_CHARS) throw new IOException("Enregistrement CSV trop volumineux.");
                if (state == State.QUOTED) {
                    if (character == '"') state = State.AFTER_QUOTE;
                    else field.append((char) character);
                } else if (character == ',' || character == '\r' || character == '\n') {
                    fields[fieldIndex++] = field.toString();
                    if (character != ',') {
                        if (character == '\r') readFollowingLf();
                        return Arrays.asList(fields).subList(0, fieldIndex);
                    }
                    if (fieldIndex == fields.length) throw new IOException("Trop de colonnes dans l’enregistrement CSV.");
                    field.setLength(0);
                    state = State.START;
                } else if (character == '"' && (state == State.START || state == State.AFTER_QUOTE)) {
                    if (state == State.AFTER_QUOTE) field.append('"');
                    state = State.QUOTED;
                } else {
                    if (character == '"' || state == State.AFTER_QUOTE) throw new IOException("Guillemets CSV invalides.");
                    field.append((char) character);
                    state = State.UNQUOTED;
                }
            }
            if (state == State.QUOTED) throw new IOException("Champ CSV entre guillemets incomplet.");
            if (chars == 0) return null;
            fields[fieldIndex++] = field.toString();
            return Arrays.asList(fields).subList(0, fieldIndex);
        }

        private void readFollowingLf() throws IOException {
            int next = input.read();
            if (next != -1 && next != '\n') input.unread(next);
        }

        @Override public void close() throws IOException { input.close(); }
    }
}
