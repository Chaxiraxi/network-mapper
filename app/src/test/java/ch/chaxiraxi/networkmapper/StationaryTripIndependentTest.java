package ch.chaxiraxi.networkmapper;

import org.junit.Test;

import java.util.concurrent.TimeUnit;

import static org.junit.Assert.*;

/** Independent deterministic clock and synthetic locations; no Android GPS. */
public class StationaryTripIndependentTest {
    private static final long SECOND = TimeUnit.SECONDS.toNanos(1);

    private static void stationary(StationaryTrip tracker, int from, int to) {
        for (int second = from; second <= to; second++) {
            tracker.fix(second * SECOND, 46.8, 6.6, 5, false);
        }
    }

    @Test public void defaultDurationsRespectFifteenAndThirtyMinutes() {
        long first = TimeUnit.MINUTES.toNanos(15);
        long second = TimeUnit.MINUTES.toNanos(30);
        StationaryTrip tracker = new StationaryTrip(first, second);
        for (long at=0; at<=first; at+=5*SECOND) tracker.fix(at,46.8,6.6,5,false);
        assertEquals(StationaryTrip.Step.REMIND, tracker.check(first,true,true,true));
        for (long at=first+5*SECOND; at<=first+second; at+=5*SECOND) tracker.fix(at,46.8,6.6,5,false);
        assertEquals(StationaryTrip.Step.WAIT, tracker.check(first+second,true,true,true));
        tracker.fix(first+second+SECOND,46.8,6.6,5,false);
        assertEquals(StationaryTrip.Step.AUTO_STOP, tracker.check(first+second+SECOND,true,true,true));
    }

    @Test public void invalidDelaysAndUnreliableFixesNeverTrigger() {
        assertThrows(IllegalArgumentException.class, () -> new StationaryTrip(0, SECOND));
        assertThrows(IllegalArgumentException.class, () -> new StationaryTrip(SECOND, -1));
        StationaryTrip tracker = new StationaryTrip(15 * SECOND, 30 * SECOND);
        for (int second = 0; second <= 50; second++) {
            tracker.fix(second * SECOND, 46.8, 6.6, 36, false);
            tracker.fix(second * SECOND + 1, 46.8, 6.6, 5, true);
            assertEquals(StationaryTrip.Step.WAIT, tracker.check(second * SECOND + 1, true, true, true));
        }
        assertEquals(-1, tracker.responseStartedNanos());
    }

    @Test public void reminderOnlyDoesNotStopAndRequiresFreshEvidence() {
        StationaryTrip tracker = new StationaryTrip(15 * SECOND, 30 * SECOND);
        stationary(tracker, 0, 14);
        assertEquals(StationaryTrip.Step.WAIT, tracker.check(14 * SECOND, true, false, true));
        stationary(tracker, 15, 15);
        assertEquals(StationaryTrip.Step.REMIND, tracker.check(15 * SECOND, true, false, true));
        long episode = tracker.episode();
        assertTrue(tracker.matches(episode));
        stationary(tracker, 16, 60);
        assertEquals(StationaryTrip.Step.WAIT, tracker.check(60 * SECOND, true, false, true));
        assertTrue(tracker.matches(episode));
    }

    @Test public void silentAutoOnlyRequiresFixStrictlyAfterSecondDelay() {
        StationaryTrip tracker = new StationaryTrip(15 * SECOND, 30 * SECOND);
        stationary(tracker, 0, 15);
        assertEquals(StationaryTrip.Step.WAIT, tracker.check(15 * SECOND, false, true, true));
        assertEquals(15 * SECOND, tracker.responseStartedNanos());
        stationary(tracker, 16, 45);
        assertEquals(StationaryTrip.Step.WAIT, tracker.check(45 * SECOND, false, true, true));
        stationary(tracker, 46, 46);
        assertEquals(StationaryTrip.Step.AUTO_STOP, tracker.check(46 * SECOND, false, true, true));
        assertEquals(StationaryTrip.Step.WAIT, tracker.check(46 * SECOND, false, true, true));
    }

    @Test public void continuingSuppressesUntilConfirmedMovementAndRejectsOldEpisode() {
        StationaryTrip tracker = new StationaryTrip(15 * SECOND, 30 * SECOND);
        stationary(tracker, 0, 15);
        assertEquals(StationaryTrip.Step.REMIND, tracker.check(15 * SECOND, true, true, true));
        long first = tracker.episode();
        assertTrue(tracker.continueRecording(first));
        assertFalse(tracker.continueRecording(first));
        stationary(tracker, 16, 40);
        assertEquals(StationaryTrip.Step.WAIT, tracker.check(40 * SECOND, true, true, true));
        for (int second=41; second<=43; second++) tracker.fix(second * SECOND, 46.801, 6.6, 5, false);
        stationaryAtMovedLocation(tracker, 44, 58);
        assertEquals(StationaryTrip.Step.REMIND, tracker.check(58 * SECOND, true, true, true));
        assertFalse(tracker.matches(first));
        assertTrue(tracker.episode() > first);
    }

    private static void stationaryAtMovedLocation(StationaryTrip tracker, int from, int to) {
        for (int second=from; second<=to; second++) tracker.fix(second * SECOND, 46.801, 6.6, 5, false);
    }

    @Test public void gpsGapAndUnconfirmedMovementCancelPendingResponse() {
        StationaryTrip tracker = new StationaryTrip(15 * SECOND, 30 * SECOND);
        stationary(tracker, 0, 15);
        assertEquals(StationaryTrip.Step.REMIND, tracker.check(15 * SECOND, true, true, true));
        long episode=tracker.episode();
        assertEquals(StationaryTrip.Step.WAIT, tracker.check(21 * SECOND, true, true, true));
        assertEquals(StationaryTrip.Step.CANCEL, tracker.check(31 * SECOND, true, true, true));
        assertFalse(tracker.matches(episode));
        tracker.fix(32 * SECOND, 46.8, 6.6, 5, false);
        tracker.fix(33 * SECOND, 46.801, 6.6, 5, false);
        tracker.fix(34 * SECOND, 46.801, 6.6, 5, false);
        assertEquals(StationaryTrip.Step.WAIT, tracker.check(34 * SECOND, true, true, true));
    }

    @Test public void noiseDoesNotRearmAndUnavailableNotificationDoesNotStop() {
        StationaryTrip tracker = new StationaryTrip(15 * SECOND, 30 * SECOND);
        for(int second=0;second<=15;second++) tracker.fix(second*SECOND, 46.8+(second%2)*.00004, 6.6, 10, false);
        assertEquals(StationaryTrip.Step.UNAVAILABLE, tracker.check(15 * SECOND, true, true, false));
        stationary(tracker,16,55);
        assertEquals(StationaryTrip.Step.WAIT, tracker.check(55 * SECOND, true, true, true));
        assertFalse(tracker.matches(tracker.episode()));
    }

    @Test public void fastDepartureAtDeadlineBlocksStopInsideTheStationaryRadius() {
        StationaryTrip tracker = new StationaryTrip(15 * SECOND, 30 * SECOND);
        stationary(tracker, 0, 15);
        assertEquals(StationaryTrip.Step.REMIND, tracker.check(15 * SECOND, true, true, true));
        stationary(tracker, 16, 45);
        for (int second=46; second<=48; second++) {
            tracker.fix(second * SECOND, 46.8, 6.6, 5, false, 2f);
            StationaryTrip.Step step=tracker.check(second * SECOND,true,true,true);
            assertEquals(second == 48 ? StationaryTrip.Step.CANCEL : StationaryTrip.Step.WAIT,step);
        }
    }

    @Test public void oneSpeedOutlierRequiresThreeStableFixesBeforeDeadlineCanFire() {
        StationaryTrip tracker = new StationaryTrip(15 * SECOND, 30 * SECOND);
        stationary(tracker,0,15);
        assertEquals(StationaryTrip.Step.REMIND,tracker.check(15*SECOND,true,true,true));
        stationary(tracker,16,45);
        tracker.fix(46*SECOND,46.8,6.6,5,false,2f);
        assertEquals(StationaryTrip.Step.WAIT,tracker.check(46*SECOND,true,true,true));
        stationary(tracker,47,48);
        assertEquals(StationaryTrip.Step.WAIT,tracker.check(48*SECOND,true,true,true));
        stationary(tracker,49,49);
        assertEquals(StationaryTrip.Step.AUTO_STOP,tracker.check(49*SECOND,true,true,true));
    }

    @Test public void prolongedUncertainDistanceCancelsRatherThanStopping() {
        StationaryTrip tracker = new StationaryTrip(15 * SECOND, 30 * SECOND);
        stationary(tracker,0,15);
        assertEquals(StationaryTrip.Step.REMIND,tracker.check(15*SECOND,true,true,true));
        for(int second=16;second<=31;second++) {
            tracker.fix(second*SECOND,46.800315,6.6,5,false,Float.NaN);
            assertNotEquals(StationaryTrip.Step.AUTO_STOP,tracker.check(second*SECOND,true,true,true));
        }
        assertFalse(tracker.matches(tracker.episode()));
    }

    @Test public void walkingSpeedImmediatelyBlocksAndCancelsAfterFourSeconds() {
        StationaryTrip tracker = new StationaryTrip(15 * SECOND, 30 * SECOND);
        stationary(tracker,0,15);
        assertEquals(StationaryTrip.Step.REMIND,tracker.check(15*SECOND,true,true,true));
        stationary(tracker,16,45);
        for(int second=46;second<=50;second++) {
            tracker.fix(second*SECOND,46.8,6.6,5,false,1.2f);
            assertEquals(second==50 ? StationaryTrip.Step.CANCEL : StationaryTrip.Step.WAIT,
                    tracker.check(second*SECOND,true,true,true));
        }
    }
}
