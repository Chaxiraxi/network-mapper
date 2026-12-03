package ch.chaxiraxi.networkmapper;

import org.junit.Test;
import static org.junit.Assert.*;

public class MeasurementMathTest {
    @Test public void convertsBytesAndNanosecondsToDecimalMbps() {
        assertEquals(100.0, MeasurementMath.megabitsPerSecond(100_000_000, 8_000_000_000L), 0.0001);
        assertEquals(0, MeasurementMath.megabitsPerSecond(10, 0), 0);
        assertEquals(0, MeasurementMath.megabitsPerSecond(0, 100), 0);
    }
    @Test public void rejectsServerCountersExceedingSentData() {
        assertFalse(MeasurementMath.validUploadCounters(101, 90, 10_000, 8_000, 100));
        assertFalse(MeasurementMath.validUploadCounters(100, 110, 10_000, 8_000, 100));
        assertFalse(MeasurementMath.validUploadCounters(100, 90, 10_000, 11_000, 100));
        assertFalse(MeasurementMath.validUploadCounters(100, 90, 10_000, 0, 100));
        assertTrue(MeasurementMath.validUploadCounters(100, 80, 10_000, 8_000, 100));
    }
}
