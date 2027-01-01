package ch.chaxiraxi.networkmapper;

import android.app.Application;
import android.net.Uri;
import android.os.SystemClock;
import androidx.test.platform.app.InstrumentationRegistry;
import org.junit.Test;
import java.io.File;
import java.io.FileOutputStream;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.Predicate;
import static org.junit.Assert.*;

public class TripImportTest {
    private static void main(Runnable task) {
        InstrumentationRegistry.getInstrumentation().runOnMainSync(task);
    }

    private static TripImportModel.State await(TripImportModel model, Predicate<TripImportModel.State> test) {
        long limit = SystemClock.elapsedRealtime() + 10000;
        do {
            TripImportModel.State state = model.state.getValue();
            if (test.test(state)) return state;
            SystemClock.sleep(25);
        } while (SystemClock.elapsedRealtime() < limit);
        throw new AssertionError("Import non terminé");
    }

    @Test public void twoArchivesCancelThenReplaceWithAnInvalidFile() throws Exception {
        Application app = (Application) InstrumentationRegistry.getInstrumentation().getTargetContext().getApplicationContext();
        org.junit.Assume.assumeTrue("Only the isolated package may run this test",
                "ch.chaxiraxi.networkmapper.v01test".equals(app.getPackageName()));
        Store store = Store.get(app);
        AtomicReference<TripImportModel> ref = new AtomicReference<>();
        main(() -> ref.set(new TripImportModel(app)));
        TripImportModel model = ref.get();
        File valid = File.createTempFile("roundtrip", ".zip", app.getCacheDir());
        File broken = File.createTempFile("broken", ".zip", app.getCacheDir());
        List<Store.Session> fixtures = new ArrayList<>();
        try {
            for (String status : List.of("completed", "interrupted")) {
                Store.Session trip = new Store.Session();
                trip.id = 100 + fixtures.size();
                trip.startedUtc = 1900000000000L;
                trip.endedUtc = trip.startedUtc + 5000;
                trip.status = status;
                fixtures.add(trip);
            }
            Store.Event event = new Store.Event();
            event.id = 100;
            event.kind = "probe";
            event.json = "{\"text\":\"A, B\"}";
            event.utc = fixtures.get(0).startedUtc;
            event.elapsedNanos = 7000000L;
            try (FileOutputStream out = new FileOutputStream(valid)) {
                SessionArchiveWriter.write(out, fixtures, id -> List.of(event));
            }
            List<Uri> files = List.of(Uri.fromFile(valid), Uri.fromFile(broken), Uri.fromFile(valid));
            main(() -> model.start(files));
            assertEquals(2, await(model, s -> s != null && s.conflict != null).conflict.total);
            main(() -> model.choose(ImportCoordinator.Action.COPY, false));
            await(model, s -> s != null && s.conflict != null && s.conflict.number == 2);
            main(() -> model.choose(ImportCoordinator.Action.CANCEL, false));
            await(model, s -> s == null);
            for (Store.Session trip : fixtures) assertNull(store.sessionByUuid(trip.uuid));

            store.importSession(fixtures.get(0), List.of(), false);
            main(() -> model.start(files));
            assertEquals(3, await(model, s -> s != null && s.conflict != null).conflict.total);
            main(() -> model.choose(ImportCoordinator.Action.REPLACE, true));
            String report = await(model, s -> s != null && s.report != null).report;
            assertTrue(report, report.contains("Remplacements : 1"));
            assertTrue(report, report.contains("Ajouts : 1"));
            assertTrue(report, report.contains("Erreurs : 1"));
            for (Store.Session trip : fixtures) {
                Store.Session restored = store.sessionByUuid(trip.uuid);
                assertEquals(trip.status, restored.status);
                assertEquals(event.json, store.events(restored.id).get(0).json);
            }
        } finally {
            main(model::onCleared);
            for (Store.Session trip : fixtures) {
                Store.Session restored = store.sessionByUuid(trip.uuid);
                if (restored != null) store.deleteSessions(List.of(restored.id));
            }
            java.nio.file.Files.deleteIfExists(valid.toPath());
            java.nio.file.Files.deleteIfExists(broken.toPath());
        }
    }
}
