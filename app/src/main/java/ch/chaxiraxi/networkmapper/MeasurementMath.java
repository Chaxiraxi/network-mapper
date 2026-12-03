package ch.chaxiraxi.networkmapper;

final class MeasurementMath {
    private MeasurementMath() {}

    static double megabitsPerSecond(long bytes, long durationNanos) {
        if (bytes <= 0 || durationNanos <= 0) return 0;
        return bytes * 8000.0 / durationNanos;
    }

    static boolean validUploadCounters(long receivedBytes, long measuredBytes,
            long receiveDurationNanos, long measuredDurationNanos, long sentBytes) {
        return receivedBytes >= 0 && receivedBytes <= sentBytes
                && measuredBytes >= 0 && measuredBytes <= receivedBytes
                && receiveDurationNanos > 0 && measuredDurationNanos > 0
                && measuredDurationNanos <= receiveDurationNanos;
    }
}
