package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.database.Cursor;
import android.database.sqlite.SQLiteDatabase;
import android.os.Bundle;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.junit.Test;
import org.junit.runner.RunWith;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Locale;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Explicit, strictly read-only inventory of the installed principal package. */
@RunWith(AndroidJUnit4.class)
public class ReadOnlyMainInventoryTest {
    @Test public void countAndFingerprintSessions() throws Exception {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Only run for the explicitly requested principal inventory",
                "true".equals(args.getString("readOnlyMainInventory")));
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assertEquals("ch.chaxiraxi.networkmapper", app.getPackageName());
        java.io.File file = app.getDatabasePath("network-mapper.db");
        assertTrue("Existing database required", file.isFile());
        List<String> uuids = new ArrayList<>();
        int active = 0;
        int eventCount;
        try (SQLiteDatabase db = SQLiteDatabase.openDatabase(file.getPath(), null,
                SQLiteDatabase.OPEN_READONLY | SQLiteDatabase.NO_LOCALIZED_COLLATORS);
             Cursor rows = db.rawQuery("SELECT uuid, status FROM sessions", null)) {
            while (rows.moveToNext()) {
                String uuid = rows.getString(0);
                assertNotNull(uuid);
                uuids.add(uuid.toLowerCase(Locale.ROOT));
                if ("active".equals(rows.getString(1))) active++;
            }
            try (Cursor events = db.rawQuery("SELECT count(*) FROM events", null)) {
                assertTrue(events.moveToFirst());
                eventCount = events.getInt(0);
            }
        }
        assertEquals("No recording must be active", 0, active);
        Collections.sort(uuids);
        MessageDigest digest = MessageDigest.getInstance("SHA-256");
        for (String uuid : uuids) {
            digest.update(uuid.getBytes(StandardCharsets.UTF_8));
            digest.update((byte) '\n');
        }
        StringBuilder hex = new StringBuilder();
        for (byte value : digest.digest()) hex.append(String.format(Locale.ROOT, "%02x", value & 255));
        Bundle result = new Bundle();
        result.putInt("sessionCount", uuids.size());
        result.putInt("activeCount", active);
        result.putInt("eventCount", eventCount);
        result.putString("uuidSetSha256", hex.toString());
        InstrumentationRegistry.getInstrumentation().sendStatus(0, result);
    }
}
