package ch.chaxiraxi.networkmapper;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.nio.charset.StandardCharsets;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.zip.ZipEntry;
import java.util.zip.ZipInputStream;
import static org.junit.Assert.*;

@RunWith(AndroidJUnit4.class)
public class SessionExportTest {
    @Test public void intervalFieldsAcceptOnlyPositiveWholeSecondsWithinAndroidRange() {
        assertEquals(2000, MainActivity.parseIntervalMillis("2"));
        assertEquals(60000, MainActivity.parseIntervalMillis(" 60 "));
        assertEquals(2147483000L, MainActivity.parseIntervalMillis("2147483"));
        for (String invalid : new String[]{"", "0", "-1", "2.5", "2147484", "99999999999999999999"}) {
            try { MainActivity.parseIntervalMillis(invalid); fail("Valeur invalide acceptée " + invalid); }
            catch (IllegalArgumentException expected) { assertTrue(expected.getMessage().contains("secondes")); }
        }
    }
    @Test public void archiveKeepsProfileAndEscapesObservationJson() throws Exception {
        Store.Session session = new Store.Session();
        session.id = 42;
        session.uuid = "0a40cf98-442c-4086-a6ec-72435ef0a829";
        session.startedUtc = 1700000000000L;
        session.endedUtc = 1700000010000L;
        session.status = "interrupted";
        session.profile = "{\"network\":\"cellular\",\"version\":1}";
        Store.Event event = new Store.Event();
        event.id = 101;
        event.sessionId = 42;
        event.kind = "probe";
        event.utc = 1700000005000L;
        event.elapsedNanos = 1234567890000L;
        event.json = new JSONObject().put("error", "Échec, \"réseau\"\nfrançais").toString();
        ByteArrayOutputStream output = new ByteArrayOutputStream();
        SessionArchiveWriter.write(output, Collections.singletonList(session), id -> Collections.singletonList(event));
        Map<String, String> files = new LinkedHashMap<>();
        try (ZipInputStream zip = new ZipInputStream(new ByteArrayInputStream(output.toByteArray()))) {
            ZipEntry entry;
            while ((entry = zip.getNextEntry()) != null) {
                ByteArrayOutputStream value = new ByteArrayOutputStream();
                byte[] buffer = new byte[1024];
                int read;
                while ((read = zip.read(buffer)) != -1) value.write(buffer, 0, read);
                files.put(entry.getName(), value.toString(StandardCharsets.UTF_8.name()));
            }
        }
        assertEquals(2, files.size());
        JSONObject metadata = new JSONObject(files.get("session-42/metadata.json"));
        assertEquals(1, metadata.getInt("formatVersion"));
        assertEquals(session.uuid, metadata.getString("uuid"));
        assertEquals("interrupted", metadata.getString("status"));
        assertEquals("cellular", metadata.getJSONObject("profile").getString("network"));
        String csv = files.get("session-42/observations.csv");
        assertTrue(csv.startsWith("id,utcMs,elapsedNanos,kind,json\n"));
        assertTrue(csv.contains("101,1700000005000,1234567890000,\"probe\""));
        assertTrue(csv.contains("Échec,"));
        String escaped = "\"" + event.json.replace("\"", "\"\"") + "\"";
        assertTrue(csv.endsWith(escaped + "\n"));
        assertFalse(csv.contains("Authorization"));
    }
}
