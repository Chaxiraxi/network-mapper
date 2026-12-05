package ch.chaxiraxi.networkmapper;

import org.junit.Test;

import static org.junit.Assert.assertEquals;

public class NetworkMeasurementCadenceTest {
    @Test public void lateTickResumesOnFirstFutureDeadline() {
        long intervalMs = 2_000;
        long scheduledMs = 10_000;
        long resumedMs = 17_350;

        long nextMs = NetworkMeasurementEngine.nextDeadlineMs(scheduledMs, resumedMs, intervalMs);

        assertEquals(18_000, nextMs);
        assertEquals(20_000, NetworkMeasurementEngine.nextDeadlineMs(nextMs, 18_030, intervalMs));
        assertEquals(20_000, NetworkMeasurementEngine.nextDeadlineMs(scheduledMs, nextMs, intervalMs));
    }
}
