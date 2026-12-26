package ch.chaxiraxi.networkmapper;

import org.junit.Test;
import java.util.List;
import java.util.UUID;
import static org.junit.Assert.*;
import static ch.chaxiraxi.networkmapper.ImportCoordinator.*;

public class ImportCoordinatorTest {
    private static Entry item(String uuid) {
        Store.Session s = new Store.Session();
        s.uuid = uuid;
        return new Entry("test", s, 0, List.of());
    }

    @Test public void cancellationDiscardsCopiesReplacementsAndNewSessions() {
        ImportCoordinator plan = new ImportCoordinator();
        plan.add(item("new"), null);
        plan.add(item("a"), item("a"));
        plan.add(item("b"), item("b"));
        plan.add(item("c"), item("c"));
        plan.decide(Action.COPY, false);
        plan.decide(Action.REPLACE, false);
        assertThrows(IllegalStateException.class, plan::writes);
        plan.decide(Action.CANCEL, true);
        assertTrue(plan.writes().isEmpty());
    }

    @Test public void applyAllOnlyAffectsRemainingDuplicates() {
        ImportCoordinator plan = new ImportCoordinator();
        for (String id : List.of("a", "b", "c")) plan.add(item(id), item(id));
        assertEquals(3, plan.next().total);
        plan.decide(Action.SKIP, false);
        assertEquals(2, plan.next().number);
        plan.decide(Action.COPY, true);
        assertNull(plan.next());
        assertEquals(1, plan.ignored);
        List<Write> writes = plan.writes();
        assertEquals(2, writes.size());
        for (Write write : writes) {
            assertTrue(write.copy);
            assertFalse(write.replace);
            assertEquals(4, UUID.fromString(write.entry.session.uuid).version());
        }
        assertNotEquals(writes.get(0).entry.session.uuid, writes.get(1).entry.session.uuid);
    }

    @Test public void repeatedUuidInArchivesTracksTheRetainedVersion() {
        ImportCoordinator plan = new ImportCoordinator();
        Entry first = item("a"), second = item("a");
        plan.add(first, null);
        plan.add(second, null);
        plan.add(item("a"), null);
        assertSame(first, plan.next().current);
        plan.decide(Action.REPLACE, false);
        assertSame(second, plan.next().current);
        plan.decide(Action.SKIP, false);
        assertEquals(1, plan.writes().size());
        assertSame(second, plan.writes().get(0).entry);
        assertFalse(plan.writes().get(0).replace);
    }

    @Test public void overwriteExistingOnlyOnceAcrossSeveralArchives() {
        ImportCoordinator plan = new ImportCoordinator();
        Entry local = item("a"), last = item("a");
        plan.add(item("a"), local);
        plan.add(last, local);
        plan.decide(Action.REPLACE, true);
        assertEquals(1, plan.writes().size());
        assertSame(last, plan.writes().get(0).entry);
        assertTrue(plan.writes().get(0).replace);
    }
}
