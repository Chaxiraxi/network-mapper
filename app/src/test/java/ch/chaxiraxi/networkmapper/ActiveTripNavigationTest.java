package ch.chaxiraxi.networkmapper;

import org.junit.Test;

import static org.junit.Assert.*;

public class ActiveTripNavigationTest {
    @Test public void requiresSameNonzeroSessionAndEnabledStopControl() {
        assertFalse(MainActivity.canOpenActiveTrip(0, 0, true));
        assertFalse(MainActivity.canOpenActiveTrip(9, 0, true));
        assertFalse(MainActivity.canOpenActiveTrip(9, 10, true));
        assertFalse(MainActivity.canOpenActiveTrip(9, 9, false));
        assertTrue(MainActivity.canOpenActiveTrip(9, 9, true));
    }
}
