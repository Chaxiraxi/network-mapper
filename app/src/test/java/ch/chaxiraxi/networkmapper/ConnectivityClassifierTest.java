package ch.chaxiraxi.networkmapper;

import org.junit.Test;
import static org.junit.Assert.*;

public class ConnectivityClassifierTest {
    @Test public void twoFailuresConfirmAndRetainFirstAttempt() {
        ConnectivityClassifier classifier = new ConnectivityClassifier();
        assertEquals("online", classifier.observe(true, true, false, 100, 120));
        assertEquals("suspected_outage", classifier.observe(false, false, false, 200, 230));
        assertEquals("outage", classifier.observe(false, false, false, 300, 330));
        assertEquals(200, classifier.firstFailure());
        assertEquals(120, classifier.lastSuccess());
        assertEquals("online", classifier.observe(true, true, false, 400, 420));
        assertEquals(-1, classifier.firstFailure());
    }
    @Test public void respondingServerErrorIsPartialAccessibility() {
        ConnectivityClassifier classifier = new ConnectivityClassifier();
        assertEquals("partial", classifier.observe(true, false, false, 100, 120));
        assertEquals("partial", classifier.observe(true, false, false, 200, 220));
    }
    @Test public void certificateErrorDoesNotBecomeGeneralOutage() {
        ConnectivityClassifier classifier = new ConnectivityClassifier();
        assertEquals("partial", classifier.observe(false, false, true, 100, 120));
        assertEquals("partial", classifier.observe(false, false, true, 200, 220));
    }
    @Test public void gapBreaksConfirmationSequence() {
        ConnectivityClassifier classifier = new ConnectivityClassifier();
        classifier.observe(false, false, false, 100, 120);
        classifier.gap();
        assertEquals("unknown", classifier.state());
        assertEquals("suspected_outage", classifier.observe(false, false, false, 500, 530));
        assertEquals(500, classifier.firstFailure());
    }
    @Test public void missingCellularIsImmediateAndNewEvidenceCanRecover() {
        ConnectivityClassifier classifier = new ConnectivityClassifier();
        assertEquals("no_cellular", classifier.unavailable());
        assertEquals("online", classifier.observe(true, true, false, 100, 120));
    }
}
