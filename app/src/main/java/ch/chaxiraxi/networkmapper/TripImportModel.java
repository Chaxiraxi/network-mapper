package ch.chaxiraxi.networkmapper;

import android.app.Application;
import android.content.ContentResolver;
import android.database.Cursor;
import android.net.Uri;
import android.provider.OpenableColumns;
import androidx.annotation.NonNull;
import androidx.lifecycle.AndroidViewModel;
import androidx.lifecycle.MutableLiveData;
import java.io.IOException;
import java.io.InputStream;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/** Owns the temporary ZIP files across rotation. All I/O and planning use one worker. */
public final class TripImportModel extends AndroidViewModel {
    static final class State {
        final String title, report;
        final ImportCoordinator.Conflict conflict;
        State(String title, String report, ImportCoordinator.Conflict conflict) {
            this.title = title;
            this.report = report;
            this.conflict = conflict;
        }
    }

    final MutableLiveData<State> state = new MutableLiveData<>();
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private final Store store;
    private final ContentResolver resolver;
    private final List<SessionArchiveReader.Result> archives = new ArrayList<>();
    private final List<String> errors = new ArrayList<>();
    private ImportCoordinator plan;
    private volatile boolean cleared;

    public TripImportModel(@NonNull Application app) {
        super(app);
        resolver = app.getContentResolver();
        store = Store.get(app);
    }

    void start(List<Uri> files) {
        if (state.getValue() != null) return;
        state.setValue(new State("Analyse des archives…", null, null));
        worker.execute(() -> {
            errors.clear();
            plan = new ImportCoordinator();
            if (store.activeSessionId() != 0) {
                cleanup();
                state.postValue(new State("Enregistrement en cours",
                        "Termine le trajet avant d’importer des archives pour éviter de retarder les mesures.", null));
                return;
            }
            for (Uri file : files) {
                if (cleared) return;
                String name = file.getLastPathSegment();
                try {
                    try (Cursor cursor = resolver.query(file, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
                        if (cursor != null && cursor.moveToFirst()) name = cursor.getString(0);
                    }
                    try (InputStream stream = resolver.openInputStream(file)) {
                        if (stream == null) throw new IOException("Lecture impossible");
                        SessionArchiveReader.Result archive = SessionArchiveReader.read(stream, getApplication().getCacheDir());
                        archives.add(archive);
                        for (String error : archive.errors) errors.add(name + " • " + error);
                        for (SessionArchiveReader.Candidate item : archive.candidates) {
                            String label = name + " / " + item.folder;
                            Store.Session local = store.sessionByUuid(item.session.uuid);
                            if (local != null && "active".equals(local.status)) {
                                errors.add(label + " • trajet en cours protégé");
                                continue;
                            }
                            plan.add(new ImportCoordinator.Entry(label, item.session, item.eventCount, item.events),
                                    local == null ? null : new ImportCoordinator.Entry("Téléphone", local,
                                            store.eventCount(local.id), null));
                        }
                    }
                } catch (Exception failure) { errors.add(name + " • " + reason(failure)); }
            }
            advance();
        });
    }

    void choose(ImportCoordinator.Action action, boolean all) {
        State current = state.getValue();
        if (current == null || current.conflict == null) return;
        state.setValue(new State("Préparation de l’import…", null, null));
        worker.execute(() -> {
            plan.decide(action, all);
            if (action == ImportCoordinator.Action.CANCEL) {
                cleanup();
                state.postValue(null);
            } else advance();
        });
    }

    private void advance() {
        if (cleared) return;
        ImportCoordinator.Conflict conflict = plan.next();
        if (conflict != null) {
            state.postValue(new State("Doublon " + conflict.number + " sur " + conflict.total, null, conflict));
            return;
        }
        state.postValue(new State("Enregistrement des trajets…", null, null));
        int added = 0, replaced = 0, copied = 0;
        for (ImportCoordinator.Write write : plan.writes()) {
            try {
                store.importSession(write.entry.session, write.entry.events, write.replace);
                if (write.copy) copied++;
                else if (write.replace) replaced++;
                else added++;
            } catch (RuntimeException failure) { errors.add(write.entry.source + " • " + reason(failure)); }
        }
        int ignored = plan.ignored;
        cleanup();
        String report = "Ajouts : " + added + "\nRemplacements : " + replaced + "\nCopies : " + copied
                + "\nDoublons ignorés : " + ignored + "\nErreurs : " + errors.size();
        if (!errors.isEmpty()) report += "\n\n" + String.join("\n", errors);
        state.postValue(new State(errors.isEmpty() ? "Import terminé" : "Import terminé avec erreurs", report, null));
        errors.clear();
    }

    private static String reason(Exception failure) {
        return failure.getMessage() == null ? "Opération impossible" : failure.getMessage();
    }

    private void cleanup() {
        plan = null;
        for (SessionArchiveReader.Result archive : archives) {
            try { archive.close(); }
            catch (IOException failure) { errors.add(reason(failure)); }
        }
        archives.clear();
    }

    @Override protected void onCleared() {
        cleared = true;
        worker.execute(this::cleanup);
        worker.shutdown();
    }
}
