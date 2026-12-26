package ch.chaxiraxi.networkmapper;

import org.json.JSONObject;
import org.junit.Rule;
import org.junit.Test;
import org.junit.rules.TemporaryFolder;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.zip.CRC32;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;
import static org.junit.Assert.*;

public class SessionArchiveReaderTest {
    private static final String UUID = "95bc01cd-aa06-4d6a-9c1a-1be7d4fbdf54";
    private static final String OTHER_UUID = "86325976-bf50-4bbd-a8b0-989c16154a91";
    private static final String HEADER = "id,utcMs,elapsedNanos,kind,json\n";
    @Rule public final TemporaryFolder temporary = new TemporaryFolder();

    @Test public void readsGroupedExportAndReplaysMultilineFields() throws Exception {
        Store.Session completed = session(42, UUID, "completed");
        Store.Session interrupted = session(50, OTHER_UUID, "interrupted");
        Store.Event event = new Store.Event();
        event.id = 101;
        event.utc = completed.startedUtc;
        event.elapsedNanos = 989_032_003L;
        event.kind = "échantillon, \"type\"\r\nradio";
        event.json = new JSONObject().put("message", "Échec, \"radio\"\nligne").toString(2);
        ByteArrayOutputStream output = new ByteArrayOutputStream();
        SessionArchiveWriter.write(output, List.of(completed, interrupted),
                id -> id == completed.id ? List.of(event) : List.of());

        File cache = temporary.newFolder();
        try (SessionArchiveReader.Result result = read(output, cache)) {
            assertEquals(List.of(), result.errors);
            assertEquals(2, result.candidates.size());
            SessionArchiveReader.Candidate candidate = result.candidates.get(0);
            assertEquals("session-42", candidate.folder);
            assertEquals(completed.id, candidate.session.id);
            assertEquals(UUID, candidate.session.uuid);
            assertEquals(completed.profile, candidate.session.profile);
            assertEquals(completed.endedUtc, candidate.session.endedUtc);
            assertEquals(1L, candidate.eventCount);
            for (int pass = 0; pass < 2; pass++) {
                List<Store.Event> observations = new ArrayList<>();
                candidate.events.forEach(observations::add);
                assertEquals(1, observations.size());
                Store.Event recovered = observations.get(0);
                assertEquals(event.id, recovered.id);
                assertEquals(completed.id, recovered.sessionId);
                assertEquals(event.utc, recovered.utc);
                assertEquals(event.elapsedNanos, recovered.elapsedNanos);
                assertEquals(event.kind, recovered.kind);
                assertEquals(event.json, recovered.json);
            }
            assertEquals(OTHER_UUID, result.candidates.get(1).session.uuid);
            assertEquals("interrupted", result.candidates.get(1).session.status);
            assertEquals(0L, result.candidates.get(1).eventCount);
            assertFalse(result.candidates.get(1).events.iterator().hasNext());
        }
        assertEquals(0, cache.list().length);
    }

    @Test public void rejectsIncompleteAndInvalidTripsWhileKeepingValidEntries() throws Exception {
        ByteArrayOutputStream output = new ByteArrayOutputStream();
        try (ZipOutputStream archive = new ZipOutputStream(output)) {
            JSONObject legacy = metadata(1);
            legacy.remove("formatVersion");
            legacy.remove("uuid");
            writeTrip(archive, 1, legacy, HEADER);
            writeTrip(archive, 2, metadata(2).put("uuid", "1-1-1-1-1"), HEADER);
            writeTrip(archive, 3, metadata(3).put("status", "active"), HEADER);
            writeTrip(archive, 4, metadata(4).put("endedUtcMs", 1), HEADER);
            writeTrip(archive, 5, metadata(5), HEADER + "1,1700000000001,123,probe,\"{}\"suite");
            writeTrip(archive, 6, metadata(6), HEADER + "1,1700000000001,123,probe,\"{} suite\"\n");
            writeTrip(archive, 7, metadata(7).put("profile", "{}"), HEADER);
            entry(archive, "session-8/metadata.json", metadata(8).toString());

            entry(archive, "session-99/observations.csv", HEADER.replace("\n", "\r\n")
                    + "1,1700000000001,123,probe,{}\r\n2,1700000000002,2000123,probe,{}");
            entry(archive, "session-99/metadata.json", metadata(9).toString());
        }
        try (SessionArchiveReader.Result result = read(output, temporary.newFolder())) {
            assertEquals(8, result.errors.size());
            for (int folder = 1; folder <= 8; folder++) {
                String error = result.errors.get(folder - 1);
                assertTrue(error, error.startsWith("session-" + folder + " "));
            }
            assertEquals(1, result.candidates.size());
            SessionArchiveReader.Candidate candidate = result.candidates.get(0);
            assertEquals("session-99", candidate.folder);
            assertEquals(9L, candidate.session.id);
            assertEquals(2L, candidate.eventCount);
            assertEquals(2L, candidate.session.recordedDurationMs);
        }
    }

    @Test public void corruptArchiveFailsAndLeavesNoTemporaryCopy() throws IOException {
        File cache = temporary.newFolder();
        assertThrows(IOException.class, () -> SessionArchiveReader.read(
                new ByteArrayInputStream("zip illisible".getBytes(StandardCharsets.UTF_8)), cache));
        assertEquals(0, cache.list().length);
    }

    @Test public void skipsCorruptEntryAndOversizedCsvRecord() throws Exception {
        String row = "1,1700000000001,123,probe,{}\n";
        byte[] storedCsv = (HEADER + row).getBytes(StandardCharsets.UTF_8);
        ByteArrayOutputStream output = new ByteArrayOutputStream();
        try (ZipOutputStream archive = new ZipOutputStream(output)) {
            entry(archive, "session-1/metadata.json", metadata(1).toString());
            ZipEntry observations = new ZipEntry("session-1/observations.csv");
            CRC32 crc = new CRC32();
            crc.update(storedCsv);
            observations.setMethod(ZipEntry.STORED);
            observations.setSize(storedCsv.length);
            observations.setCrc(crc.getValue());
            archive.putNextEntry(observations);
            archive.write(storedCsv);
            archive.closeEntry();
            writeTrip(archive, 2, metadata(2), HEADER + "1,1700000000001,123,probe,\""
                    + " ".repeat(1 << 20) + "{}\"\n");
            writeTrip(archive, 3, metadata(3), HEADER + row);
        }
        byte[] damagedZip = output.toByteArray();
        int storedOffset = new String(damagedZip, StandardCharsets.ISO_8859_1).indexOf(HEADER);
        assertTrue(storedOffset >= 0);
        damagedZip[storedOffset + HEADER.length()] = '9';
        try (SessionArchiveReader.Result result = SessionArchiveReader.read(new ByteArrayInputStream(damagedZip), temporary.newFolder())) {
            assertEquals(2, result.errors.size());
            assertTrue(result.errors.get(0), result.errors.get(0).startsWith("session-1 "));
            assertTrue(result.errors.get(1), result.errors.get(1).contains("volumineux"));
            assertEquals(1, result.candidates.size());
            assertEquals(3L, result.candidates.get(0).session.id);
        }
    }

    @Test public void exportRespectsReaderLimits() {
        Store.Session trip = session(42, UUID, "completed");
        assertThrows(IOException.class, () -> SessionArchiveWriter.write(new ByteArrayOutputStream(),
                java.util.Collections.nCopies(2049, trip), id -> List.of()));
        Store.Event large = new Store.Event();
        large.json = " ".repeat(SessionArchiveReader.MAX_ROW_CHARS) + "{}";
        assertThrows(IOException.class, () -> SessionArchiveWriter.write(new ByteArrayOutputStream(),
                List.of(trip), id -> List.of(large)));
    }

    @Test public void writerRejectsActiveTripsAndPropagatesOutputFailure() {
        ByteArrayOutputStream output = new ByteArrayOutputStream();
        assertThrows(IOException.class, () -> SessionArchiveWriter.write(output,
                List.of(session(42, UUID, "completed"), session(43, OTHER_UUID, "active")), id -> List.of()));
        assertEquals(0, output.size());
        assertThrows(IOException.class, () -> SessionArchiveWriter.write(new java.io.OutputStream() {
            @Override public void write(int value) throws IOException { throw new IOException("destination indisponible"); }
        }, List.of(session(42, UUID, "completed")), id -> List.of()));
    }

    private static Store.Session session(long id, String uuid, String status) {
        Store.Session session = new Store.Session();
        session.id = id;
        session.uuid = uuid;
        session.status = status;
        session.startedUtc = 1700000000000L;
        session.endedUtc = 1700000002000L;
        session.profile = "{\"device\":\"Téléphone\"}";
        return session;
    }

    private static JSONObject metadata(long id) throws Exception {
        Store.Session session = session(id, UUID, "completed");
        return new JSONObject().put("formatVersion", 1).put("uuid", session.uuid).put("id", id)
                .put("startedUtcMs", session.startedUtc).put("endedUtcMs", session.endedUtc)
                .put("status", session.status).put("profile", new JSONObject(session.profile));
    }

    private static void writeTrip(ZipOutputStream zip, long folder, JSONObject metadata, String csv) throws IOException {
        entry(zip, "session-" + folder + "/metadata.json", metadata.toString());
        entry(zip, "session-" + folder + "/observations.csv", csv);
    }

    private static void entry(ZipOutputStream zip, String name, String contents) throws IOException {
        zip.putNextEntry(new ZipEntry(name));
        zip.write(contents.getBytes(StandardCharsets.UTF_8));
        zip.closeEntry();
    }

    private static SessionArchiveReader.Result read(ByteArrayOutputStream output, File cache) throws IOException {
        return SessionArchiveReader.read(new ByteArrayInputStream(output.toByteArray()), cache);
    }
}
