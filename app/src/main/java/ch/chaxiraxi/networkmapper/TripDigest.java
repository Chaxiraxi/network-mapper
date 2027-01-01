package ch.chaxiraxi.networkmapper;

import android.util.JsonReader;
import android.util.JsonToken;

import org.json.JSONObject;

import java.io.IOException;
import java.io.StringReader;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.Arrays;
import java.util.Map;
import java.util.TreeMap;

/** Fingerprint shared with the server and independent of SQLite row IDs and ZIP timestamps. */
final class TripDigest {
    private static final char[] HEX = "0123456789abcdef".toCharArray();

    private TripDigest() { }

    static String digest(Store.Session session, Iterable<Store.Event> events) throws Exception {
        MessageDigest digest = MessageDigest.getInstance("SHA-256");
        update(digest, "[" + quote(SessionArchiveWriter.canonicalUuid(session.uuid)) + "," + session.startedUtc
                + "," + session.endedUtc + "," + quote(session.status) + ","
                + canonical(new JSONObject(session.profile).toString(2)) + "]\n");
        for (Store.Event event : events) {
            update(digest, "[" + event.utc + "," + event.elapsedNanos + ","
                    + quote(event.kind.replace("\r\n", "\n")) + "," + canonical(event.json) + "]\n");
        }
        byte[] bytes = digest.digest();
        char[] hex = new char[bytes.length * 2];
        for (int i = 0; i < bytes.length; i++) {
            hex[2 * i] = HEX[(bytes[i] & 0xff) >>> 4];
            hex[2 * i + 1] = HEX[bytes[i] & 0xf];
        }
        return new String(hex);
    }

    private static void update(MessageDigest digest, String line) {
        digest.update(line.getBytes(StandardCharsets.UTF_8));
    }

    private static String canonical(String json) throws IOException {
        try (JsonReader reader = new JsonReader(new StringReader(json))) {
            String value = canonical(reader, 0);
            if (reader.peek() != JsonToken.END_DOCUMENT) throw new IOException("JSON de trajet invalide.");
            return value;
        }
    }

    private static String canonical(JsonReader reader, int depth) throws IOException {
        if (depth > 96) throw new IOException("JSON de trajet trop imbriqué.");
        switch (reader.peek()) {
            case BEGIN_OBJECT:
                reader.beginObject();
                Map<String, String> members = new TreeMap<>(TripDigest::compareUtf8);
                while (reader.hasNext()) {
                    String key = reader.nextName();
                    members.put(key, canonical(reader, depth + 1));
                }
                reader.endObject();
                StringBuilder object = new StringBuilder("{");
                for (Map.Entry<String, String> member : members.entrySet()) {
                    if (object.length() > 1) object.append(',');
                    object.append(quote(member.getKey())).append(':').append(member.getValue());
                }
                return object.append('}').toString();
            case BEGIN_ARRAY:
                reader.beginArray();
                StringBuilder array = new StringBuilder("[");
                while (reader.hasNext()) {
                    if (array.length() > 1) array.append(',');
                    array.append(canonical(reader, depth + 1));
                }
                reader.endArray();
                return array.append(']').toString();
            case STRING: return quote(reader.nextString());
            case NUMBER: return reader.nextString();
            case BOOLEAN: return Boolean.toString(reader.nextBoolean());
            case NULL:
                reader.nextNull();
                return "null";
            default: throw new IOException("JSON de trajet invalide.");
        }
    }

    private static int compareUtf8(String left, String right) {
        return Arrays.compareUnsigned(left.getBytes(StandardCharsets.UTF_8), right.getBytes(StandardCharsets.UTF_8));
    }

    private static String quote(String value) {
        StringBuilder quoted = new StringBuilder().append('"');
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            switch (c) {
                case '"': quoted.append("\\\""); break;
                case '\\': quoted.append("\\\\"); break;
                case '\b': quoted.append("\\b"); break;
                case '\f': quoted.append("\\f"); break;
                case '\n': quoted.append("\\n"); break;
                case '\r': quoted.append("\\r"); break;
                case '\t': quoted.append("\\t"); break;
                default:
                    if (c < ' ' || c == '<' || c == '>' || c == '&' || c == 0x2028 || c == 0x2029) {
                        quoted.append("\\u").append(HEX[c >>> 12]).append(HEX[(c >>> 8) & 15])
                                .append(HEX[(c >>> 4) & 15]).append(HEX[c & 15]);
                    } else quoted.append(c);
            }
        }
        return quoted.append('"').toString();
    }
}
