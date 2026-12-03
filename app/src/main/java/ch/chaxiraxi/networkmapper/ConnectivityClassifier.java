package ch.chaxiraxi.networkmapper;

/** Pure classification logic. Endpoint responses and collector gaps remain distinguishable. */
final class ConnectivityClassifier {
    private String state = "unknown";
    private int consecutiveFailures;
    private long firstFailure = -1;
    private long lastSuccess = -1;

    synchronized String observe(boolean hasTransportResponse, boolean allExpected,
            boolean endpointProblem, long attemptStart, long observedAt) {
        if (hasTransportResponse || endpointProblem) {
            consecutiveFailures = 0;
            firstFailure = -1;
            if (hasTransportResponse) lastSuccess = observedAt;
            state = allExpected ? "online" : "partial";
        } else {
            if (consecutiveFailures == 0) firstFailure = attemptStart;
            consecutiveFailures++;
            state = consecutiveFailures >= 2 ? "outage" : "suspected_outage";
        }
        return state;
    }

    synchronized String unavailable() {
        consecutiveFailures = 0;
        firstFailure = -1;
        state = "no_cellular";
        return state;
    }

    synchronized void gap() {
        consecutiveFailures = 0;
        firstFailure = -1;
        state = "unknown";
    }

    synchronized String state() { return state; }
    synchronized long firstFailure() { return firstFailure; }
    synchronized long lastSuccess() { return lastSuccess; }
}
