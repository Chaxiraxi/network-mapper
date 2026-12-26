package ch.chaxiraxi.networkmapper;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.UUID;

/** Builds a provisional batch. No Room write occurs while a decision is pending. */
final class ImportCoordinator {
    enum Action { REPLACE, SKIP, COPY, CANCEL }

    static final class Entry {
        final String source;
        final Store.Session session;
        final long count;
        final Iterable<Store.Event> events;

        Entry(String source, Store.Session session, long count, Iterable<Store.Event> events) {
            this.source = source;
            this.session = session;
            this.count = count;
            this.events = events;
        }
    }

    static final class Conflict {
        final Entry current, incoming;
        final int number, total;
        Conflict(Entry current, Entry incoming, int number, int total) {
            this.current = current;
            this.incoming = incoming;
            this.number = number;
            this.total = total;
        }
    }

    static final class Write {
        final Entry entry;
        final boolean replace, copy;
        Write(Entry entry, boolean replace, boolean copy) {
            this.entry = entry;
            this.replace = replace;
            this.copy = copy;
        }
    }

    private final Map<String, Entry> originals = new LinkedHashMap<>();
    private final Map<String, Entry> retained = new LinkedHashMap<>();
    private final List<Entry> duplicates = new ArrayList<>();
    private final List<Entry> copies = new ArrayList<>();
    private int index;
    private boolean cancelled;
    int ignored;

    void add(Entry incoming, Entry local) {
        String uuid = incoming.session.uuid;
        if (local != null) {
            originals.putIfAbsent(uuid, local);
            retained.putIfAbsent(uuid, local);
        }
        if (retained.putIfAbsent(uuid, incoming) != null) duplicates.add(incoming);
    }

    Conflict next() {
        if (cancelled || index == duplicates.size()) return null;
        Entry incoming = duplicates.get(index);
        return new Conflict(retained.get(incoming.session.uuid), incoming, index + 1, duplicates.size());
    }

    void decide(Action action, boolean all) {
        if (action == Action.CANCEL) { cancelled = true; return; }
        do {
            Entry incoming = duplicates.get(index++);
            switch (action) {
                case REPLACE:
                    Entry previous = retained.put(incoming.session.uuid, incoming);
                    if (previous != originals.get(incoming.session.uuid)) ignored++;
                    break;
                case SKIP: ignored++; break;
                case COPY:
                    incoming.session.uuid = UUID.randomUUID().toString();
                    copies.add(incoming);
                    break;
                default: throw new IllegalStateException();
            }
        } while (all && index < duplicates.size());
    }

    List<Write> writes() {
        if (cancelled) return List.of();
        if (next() != null) throw new IllegalStateException("Choix incomplets.");
        List<Write> result = new ArrayList<>();
        retained.forEach((uuid, entry) -> {
            Entry original = originals.get(uuid);
            if (entry != original) result.add(new Write(entry, original != null, false));
        });
        for (Entry copy : copies) result.add(new Write(copy, false, true));
        return result;
    }
}
