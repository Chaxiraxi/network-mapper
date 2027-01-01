package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.content.SharedPreferences;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;
import java.util.function.BooleanSupplier;
import java.util.concurrent.CancellationException;

final class TripSync {
    private final Store store;
    private final AccountApi api;
    private final File cache;
    private final SharedPreferences state;

    TripSync(Context context, Store store, Settings settings, AccountApi api) {
        this.store = store;
        this.api = api;
        cache = context.getCacheDir();
        state = context.getSharedPreferences("trip_sync_v1", Context.MODE_PRIVATE);
    }

    boolean automatic(AccountApi.Identity account, String address, String device) {
        return account != null && state.getBoolean(scope(account, address, device) + "automatic", false);
    }

    void enableAutomatic(Settings.Credentials credentials, String device) {
        String scope = scope(credentials, device);
        if (state.getBoolean(scope + "automatic", false)) return;
        long floor = 0;
        for (Store.Session session : store.syncSessions()) floor = Math.max(floor, session.id);
        save(state.edit().putBoolean(scope + "automatic", true).putLong(scope + "floor", floor)
                .putLong(scope + "cursor", -1));
    }

    void disableAutomatic(Settings.Credentials credentials, String device) {
        save(state.edit().putBoolean(scope(credentials, device) + "automatic", false));
    }

    Report run(Settings.Credentials credentials, String device, boolean full, Consumer<String> progress) throws Exception {
        return run(credentials, device, full, progress, () -> false);
    }

    Report run(Settings.Credentials credentials, String device, boolean full, Consumer<String> progress,
               BooleanSupplier stopped) throws Exception {
        return run(credentials, device, device, full, progress, stopped);
    }

    Report run(Settings.Credentials credentials, String device, String canonicalDevice, boolean full,
               Consumer<String> progress, BooleanSupplier stopped) throws Exception {
        String scope = scope(credentials, device);
        if (!full && !state.getBoolean(scope + "automatic", false)) return new Report();
        checkIdle();
        long cursor = full ? 0 : state.getLong(scope + "cursor", -1);
        boolean baseline = cursor < 0;
        cursor = Math.max(0, cursor);
        progress.accept("Lecture de l’historique du serveur…");
        Manifest manifest = readManifest(credentials, device, canonicalDevice, cursor, stopped, null);
        Map<String, Change> changes = manifest.changes;

        Report report = new Report();
        int step = 0;
        boolean changesApplied = true;
        for (Change change : changes.values()) {
            cancelIfStopped(stopped);
            progress.accept("Historique serveur · " + ++step + "/" + changes.size());
            checkIdle();
            try {
                applyChange(credentials, device, scope, change, full, baseline, report);
            } catch (Exception error) {
                changesApplied = false;
                report.failed++;
            }
        }
        // Complete the download checkpoint before uploads. A lost upload acknowledgement is safe
        // because the same trip UUID is reused, even after restarting the app.
        if (changesApplied) save(state.edit().putLong(scope + "cursor", manifest.cursor));
        for (Store.Session session : store.syncSessions()) {
            cancelIfStopped(stopped);
            String digest = state.getString(scope + "deleted:" + session.uuid, "");
            if (changes.containsKey(session.uuid) || digest.isEmpty()) continue;
            try {
                applyTombstone(scope, session.uuid, store.syncHead(session.uuid),
                        digest.equals("deleted") ? null : new AccountApi.SyncProof(0, digest), report);
            } catch (Exception error) {
                report.failed++;
            }
        }
        long floor = full ? 0 : state.getLong(scope + "floor", 0);
        List<Store.Session> uploads = store.syncSessions().stream()
                .filter(session -> session.id > floor && SessionArchiveWriter.isExportable(session))
                .filter(session -> !changes.containsKey(session.uuid) && !blocked(scope, session.uuid)
                        && !state.getBoolean(scope + "other:" + session.uuid, false))
                .toList();
        step = 0;
        for (Store.Session session : uploads) {
            cancelIfStopped(stopped);
            progress.accept("Envoi depuis ce téléphone · " + ++step + "/" + uploads.size());
            checkIdle();
            try {
                Store.TripHead head = store.syncHead(session.uuid);
                if (head.session == null || head.session.id != session.id || copy(scope, head)) continue;
                upload(credentials, device, scope, head, report);
            } catch (Exception error) {
                report.failed++;
            }
        }
        return report;
    }

    private static void cancelIfStopped(BooleanSupplier stopped) {
        if (stopped.getAsBoolean()) throw new CancellationException();
    }

    private Manifest readManifest(Settings.Credentials credentials, String device, String canonicalDevice,
                                  long cursor, BooleanSupplier stopped, RestoreCancellation cancellation) throws Exception {
        Map<String, Change> changes = new LinkedHashMap<>();
        while (true) {
            cancelIfStopped(stopped);
            checkIdle();
            JSONObject page = api.syncPage(credentials, device, cursor, cancellation);
            if (page.getInt("version") != 1) throw new AccountApi.BadReply();
            JSONArray rows = page.getJSONArray("changes");
            long next = page.getLong("cursor");
            boolean more = page.getBoolean("hasMore");
            if (rows.length() > 200 || next < cursor || (more && next <= cursor)) throw new AccountApi.BadReply();
            long previous = cursor;
            for (int i = 0; i < rows.length(); i++) {
                JSONObject item = rows.getJSONObject(i);
                String uuid = SessionArchiveWriter.canonicalUuid(item.getString("uuid"));
                boolean deleted = item.getBoolean("deleted");
                AccountApi.SyncProof proof = AccountApi.readProof(item);
                if (proof == null || proof.revision <= previous || proof.revision > next
                        || (!deleted && !canonicalDevice.equals(item.optString("deviceId")))) throw new AccountApi.BadReply();
                previous = proof.revision;
                changes.put(uuid, new Change(uuid, deleted, proof, item.optLong("archiveBytes", 0),
                        item.optLong("unpackedBytes", 0)));
            }
            cursor = next;
            if (!more) return new Manifest(cursor, changes);
        }
    }

    RestoreEstimate estimateMissing(Settings.Credentials credentials, String installation, String device,
                                    RestoreCancellation cancellation) throws Exception {
        List<Change> missing = missingChanges(credentials, installation, device, cancellation);
        long bytes = 0;
        long unpackedBytes = 0;
        int unknown = 0;
        int unknownUnpacked = 0;
        for (Change change : missing) {
            if (change.bytes <= 0 || Long.MAX_VALUE - bytes < change.bytes) unknown++;
            else bytes += change.bytes;
            if (change.unpackedBytes <= 0 || Long.MAX_VALUE - unpackedBytes < change.unpackedBytes) unknownUnpacked++;
            else unpackedBytes += change.unpackedBytes;
        }
        return new RestoreEstimate(missing.stream().map(change -> change.uuid).collect(java.util.stream.Collectors.toUnmodifiableSet()),
                bytes, unknown, unpackedBytes, unknownUnpacked);
    }

    RestoreReport restoreMissing(Settings.Credentials credentials, String installation, String device,
                                 RestoreEstimate preview, RestoreCancellation cancellation, Consumer<String> progress) throws Exception {
        String scope = scope(credentials, installation);
        List<Change> missing = missingChanges(credentials, installation, device, cancellation).stream()
                .filter(change -> preview.uuids.contains(change.uuid)).toList();
        RestoreReport report = new RestoreReport();
        int step = 0;
        for (Change change : missing) {
            if (cancellation.cancelled()) break;
            checkIdle();
            Store.TripHead head = store.syncHead(change.uuid);
            if (head.session != null || blocked(scope, change.uuid)) continue;
            progress.accept("Téléchargement · " + ++step + "/" + missing.size());
            try {
                restore(credentials, installation, scope, change.uuid, head, change.proof, report.counts, cancellation);
            } catch (AccountApi.Rejected rejected) {
                if (rejected.status == 401 || rejected.status == 403) throw rejected;
                if (rejected.status == 410) report.unavailable++;
                else report.counts.failed++;
            } catch (Exception error) {
                if (cancellation.cancelled()) break;
                report.counts.failed++;
            }
        }
        report.interrupted = cancellation.cancelled();
        return report;
    }

    private List<Change> missingChanges(Settings.Credentials credentials, String installation, String device,
                                        RestoreCancellation cancellation) throws Exception {
        String scope = scope(credentials, installation);
        Manifest manifest = readManifest(credentials, installation, device, 0, cancellation::cancelled, cancellation);
        cancellation.check();
        var local = store.syncSessions().stream().map(session -> session.uuid).collect(java.util.stream.Collectors.toSet());
        return manifest.changes.values().stream().filter(change -> !change.deleted)
                .filter(change -> !local.contains(change.uuid) && !blocked(scope, change.uuid)).toList();
    }

    Report uploadOne(Settings.Credentials credentials, String device, Store.Session selected) throws Exception {
        checkIdle();
        String scope = scope(credentials, device);
        Report report = new Report();
        Store.TripHead head = store.syncHead(selected.uuid);
        if (head.session == null || head.session.id != selected.id) throw new IOException("Trajet local indisponible.");
        if (blocked(scope, selected.uuid)) {
            report.prevented++;
        } else if (state.getBoolean(scope + "other:" + selected.uuid, false)) {
            report.otherDevice++;
        } else {
            upload(credentials, device, scope, head, report);
        }
        return report;
    }

    private void applyChange(Settings.Credentials credentials, String device, String scope, Change change,
                             boolean full, boolean baseline, Report report) throws Exception {
        Store.TripHead local = store.syncHead(change.uuid);
        if (change.deleted) {
            applyTombstone(scope, change.uuid, local, change.proof, report);
        } else if ((!baseline || full) && !copy(scope, local, change.proof)
                && (local.session != null || full || state.getString(scope + change.uuid, "").isEmpty())) {
            if (local.session != null && change.proof.digest.equals(TripDigest.digest(local.session, store.exportEvents(local.session.id)))) {
                if (!Store.sameSyncHead(local, store.syncHead(change.uuid))) throw new IOException("La copie a changé.");
                remember(scope, local, change.proof);
            } else {
                restore(credentials, device, scope, change.uuid, local, change.proof, report);
            }
        }
    }

    private void applyTombstone(String scope, String uuid, Store.TripHead local, AccountApi.SyncProof proof,
                                Report report) throws Exception {
        String tombstone = scope + "deleted:" + uuid;
        save(state.edit().putString(tombstone, proof == null ? "deleted" : proof.digest));
        if (local.session == null) return;
        boolean associated = state.getString(scope + uuid, "").startsWith(local.session.id + ":");
        boolean matching = proof != null && (associated
                || proof.digest.equals(TripDigest.digest(local.session, store.exportEvents(local.session.id))));
        if (matching) {
            checkIdle();
            if (store.syncDelete(uuid, local.session.id, local.revision)) report.deleted++;
            else throw new IOException("La copie locale a changé pendant la suppression.");
        } else {
            report.prevented++;
        }
    }

    private void restore(Settings.Credentials credentials, String device, String scope, String uuid,
                         Store.TripHead local, AccountApi.SyncProof proof, Report report) throws Exception {
        restore(credentials, device, scope, uuid, local, proof, report, null);
    }

    private void restore(Settings.Credentials credentials, String device, String scope, String uuid,
                         Store.TripHead local, AccountApi.SyncProof proof, Report report,
                         RestoreCancellation cancellation) throws Exception {
        checkIdle();
        try (SessionArchiveReader.Result archive = api.download(credentials, device, uuid, proof, cache, cancellation)) {
            if (!archive.errors.isEmpty() || archive.candidates.size() != 1) throw new AccountApi.BadReply();
            SessionArchiveReader.Candidate candidate = archive.candidates.get(0);
            if (!uuid.equals(candidate.session.uuid)
                    || !proof.digest.equals(TripDigest.digest(candidate.session, candidate.events))) throw new AccountApi.BadReply();
            checkIdle();
            if (cancellation != null) cancellation.check();
            Store.TripHead restored = store.syncRestore(candidate, local);
            remember(scope, restored, proof);
            if (local.session == null) report.downloaded++;
            else report.replaced++;
        }
    }

    private void upload(Settings.Credentials credentials, String device, String scope, Store.TripHead name,
                        Report report) throws Exception {
        if (!SessionArchiveWriter.isExportable(name.session)) throw new IOException("Trajet encore en cours.");
        String uuid = name.session.uuid;
        File archive = File.createTempFile("trip-sync-upload-", ".zip", cache);
        try {
            try (FileOutputStream target = new FileOutputStream(archive)) {
                SessionArchiveWriter.write(target, List.of(name.session), store::exportEvents);
            }
            checkIdle();
            if (!Store.sameSyncHead(name, store.syncHead(uuid))) throw new IOException("Le trajet local a changé pendant l’envoi.");
            AccountApi.SyncAck ack = api.syncUpload(credentials, device, uuid, archive);
            if (ack.result == null) {
                applyTombstone(scope, uuid, store.syncHead(uuid), ack.proof, report);
                report.alreadyDeleted++;
                return;
            }
            if (ack.result == AccountApi.UploadResult.CONFLICT && ack.proof == null) {
                save(state.edit().putBoolean(scope + "other:" + uuid, true));
                report.otherDevice++;
                return;
            }
            if (ack.proof == null) throw new AccountApi.BadReply();
            if (ack.result == AccountApi.UploadResult.CONFLICT) {
                restore(credentials, device, scope, uuid, name, ack.proof, report);
            } else {
                if (!Store.sameSyncHead(name, store.syncHead(uuid))) throw new IOException("La copie locale a changé après l’envoi.");
                remember(scope, name, ack.proof);
                if (ack.result == AccountApi.UploadResult.CREATED) report.uploaded++;
                else report.existing++;
            }
        } finally {
            archive.delete();
        }
    }

    private void checkIdle() throws IOException {
        if (RecordingService.isRunning() || store.activeSessionId() != 0) {
            throw new IOException("Clôture d’abord l’enregistrement en cours.");
        }
    }

    private boolean blocked(String scope, String uuid) { return state.contains(scope + "deleted:" + uuid); }

    private boolean copy(String scope, Store.TripHead local) {
        return local.session != null && state.getString(scope + local.session.uuid, "").startsWith(localPrefix(local));
    }

    private boolean copy(String scope, Store.TripHead local, AccountApi.SyncProof proof) {
        return local.session != null && state.getString(scope + local.session.uuid, "").equals(localPrefix(local) + proof.digest);
    }

    private static String localPrefix(Store.TripHead local) {
        return local.session.id + ":" + local.revision + ":";
    }

    private void remember(String scope, Store.TripHead local, AccountApi.SyncProof proof) {
        save(state.edit().putString(scope + local.session.uuid, localPrefix(local) + proof.digest));
    }

    private static String scope(Settings.Credentials credentials, String device) {
        return scope(credentials.account, credentials.baseUrl, device);
    }

    private static String scope(AccountApi.Identity account, String address, String device) {
        return address + "|" + account.id + "|" + device + "|";
    }

    private static void save(SharedPreferences.Editor edit) {
        if (!edit.commit()) throw new IllegalStateException("Impossible de mémoriser la synchronisation.");
    }

    private static final class Change {
        final String uuid;
        final boolean deleted;
        final AccountApi.SyncProof proof;
        final long bytes, unpackedBytes;

        Change(String uuid, boolean deleted, AccountApi.SyncProof proof, long bytes, long unpackedBytes) {
            this.uuid = uuid;
            this.deleted = deleted;
            this.proof = proof;
            this.bytes = bytes;
            this.unpackedBytes = unpackedBytes;
        }
    }

    private static final class Manifest {
        final long cursor;
        final Map<String, Change> changes;

        Manifest(long cursor, Map<String, Change> changes) {
            this.cursor = cursor;
            this.changes = changes;
        }
    }

    static final class RestoreEstimate {
        final java.util.Set<String> uuids;
        final int missing, unknown, unknownUnpacked;
        final long bytes, unpackedBytes;

        RestoreEstimate(java.util.Set<String> uuids, long bytes, int unknown, long unpackedBytes, int unknownUnpacked) {
            this.uuids = uuids;
            this.missing = uuids.size();
            this.bytes = bytes;
            this.unknown = unknown;
            this.unpackedBytes = unpackedBytes;
            this.unknownUnpacked = unknownUnpacked;
        }
    }

    static final class RestoreReport {
        final Report counts = new Report();
        boolean interrupted;
        int unavailable;

        String message() {
            String intro = interrupted ? "Restauration interrompue. " : counts.failed > 0 ? "Restauration incomplète. " : "";
            return intro + "Trajets restaurés : " + counts.downloaded
                    + (unavailable > 0 ? " · supprimés du serveur entre-temps : " + unavailable : "")
                    + (counts.failed > 0 ? " · à réessayer : " + counts.failed : "");
        }
    }

    static final class Report {
        int uploaded, existing, downloaded, replaced, deleted, alreadyDeleted, prevented, otherDevice, failed;

        String message() {
            return (failed > 0 ? "Synchronisation incomplète. " : "") +
                    "Envoyés : " + uploaded + " · déjà reçus : " + existing + " · restaurés : " + downloaded
                    + " · versions serveur rétablies : " + replaced + " · supprimés : " + deleted
                    + (prevented > 0 ? " · copies locales non attribuées conservées : " + prevented : "")
                    + (otherDevice > 0 ? " · rattachés à un autre appareil : " + otherDevice : "")
                    + (failed > 0 ? " · à réessayer : " + failed : "");
        }
    }
}
