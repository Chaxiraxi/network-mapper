package ch.chaxiraxi.networkmapper;

import org.json.JSONArray;
import org.json.JSONObject;
import java.io.Serial;
import java.io.Serializable;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.HashMap;
import java.util.concurrent.CancellationException;

import ch.chaxiraxi.networkmapper.SessionAnalytics.Observation;
import ch.chaxiraxi.networkmapper.SessionAnalytics.SpatialCell;

/** The prepared values contain no Views, theme colors, or raw observation JSON. */
final class TripPresentation implements Serializable {
    @Serial
    private static final long serialVersionUID = 1L;
    static final String[] SIGNAL_FIELDS = {"rsrp", "ssRsrp", "signalDbm"};
    static final int CONNECTION = 0, LATENCY = 1, RATE = 2, SIGNAL = 3;
    static final int UNKNOWN = 0, ONLINE = 1, PARTIAL = 2, OUTAGE = 3;
    static final int TEAL = 4, BLUE = 5, PURPLE = 6, TEXT = 7;
    static final int BAND = 0, LINE = 1, DOT = 2, CROSS = 3, BAR = 4, MARKER = 5;
    private static final int ROUTE_CHUNK_POINTS = 256;
    private static final String COLLECTION_GAPS = "\nLacunes de collecte  ";

    final long sessionStartedUtc;
    final Summary summary;
    final Chart chart;
    final List<Position> positions = new ArrayList<>();
    final List<RouteSegment> route = new ArrayList<>();
    final List<SpatialCell> cells;
    final List<Selection> eventRows = new ArrayList<>();
    final int observationCount;
    final long recordedSpanMs;
    final Position latestPosition;
    private final transient Map<Long, Selection> selectionById = new HashMap<>();

    static final class Summary implements Serializable {
        @Serial
        private static final long serialVersionUID = 1L;
        final String report, overview;
        final long durationMs, collectionMs;
        final boolean unfiltered;
        final Set<String> operators = new LinkedHashSet<>(), technologies = new LinkedHashSet<>();
        final List<String> groups = new ArrayList<>();

        Summary(SessionAnalytics analytics, List<Observation> events, String operator) {
            durationMs = analytics.totalMs;
            collectionMs = analytics.collectionMs;
            unfiltered = !analytics.filtered;
            report = analytics.report();
            overview = "Durée " + SessionAnalytics.duration(analytics.totalMs) + " · Réseau observé "
                    + SessionAnalytics.duration(analytics.observedMs) + " · Coupures "
                    + SessionAnalytics.duration(analytics.outageMs);
            for (Observation event : events) if (event.event.kind.equals("sample")) {
                operators.add(SessionAnalytics.operator(event.data));
                technologies.add(SessionAnalytics.technology(event.data));
            }
            for (Map.Entry<String, SessionAnalytics.Group> entry : analytics.operators.entrySet()) {
                if (operator != null && !operator.equals(entry.getKey())) continue;
                SessionAnalytics.Group group = entry.getValue();
                groups.add(entry.getKey() + "\n" + SessionAnalytics.duration(group.millis)
                        + " · coupure " + SessionAnalytics.duration(group.outageMs)
                        + " · ↓ " + SessionAnalytics.rate(SessionAnalytics.median(group.download))
                        + " · ↑ " + SessionAnalytics.rate(SessionAnalytics.median(group.upload)) + "\n"
                        + (group.download.size() + group.upload.size()) + " phases complètes");
            }
        }

        String overview(long duration) { return updateDuration(overview, "Durée ", duration); }
        String report(long duration) {
            if (!unfiltered || duration == durationMs) return report;
            return updateDuration(report, "Durée  ", duration).replace(
                    COLLECTION_GAPS + SessionAnalytics.duration(Math.max(0, durationMs - collectionMs)),
                    COLLECTION_GAPS + SessionAnalytics.duration(Math.max(0, duration - collectionMs)));
        }

        private String updateDuration(String text, String prefix, long duration) {
            if (!unfiltered || duration == durationMs) return text;
            return prefix + SessionAnalytics.duration(duration)
                    + text.substring(prefix.length() + SessionAnalytics.duration(durationMs).length());
        }
    }

    static final class Position implements Serializable {
        @Serial
        private static final long serialVersionUID = 1L;
        final double latitude, longitude, accuracy;
        final long time;
        final int run;

        Position(Observation sample, int run) {
            latitude = sample.data.optDouble("latitude");
            longitude = sample.data.optDouble("longitude");
            accuracy = sample.data.optDouble("accuracy", Double.NaN);
            time = sample.time;
            this.run = run;
        }
    }

    static final class RouteSegment implements Serializable {
        @Serial
        private static final long serialVersionUID = 1L;
        final int color, first;
        int last;

        RouteSegment(int color, int first, int last) {
            this.color = color;
            this.first = first;
            this.last = last;
        }
    }

    static final class Selection implements Serializable {
        @Serial
        private static final long serialVersionUID = 1L;
        final long sessionId, eventId, utc, start, end;
        final String label, kind;
        final boolean extended;

        Selection(Observation observation, long[] interval) {
            Store.Event event = observation.event;
            sessionId = event.sessionId;
            eventId = event.id;
            utc = event.utc;
            kind = event.kind;
            start = interval[0];
            end = interval[1];
            extended = kind.equals("throughput") || isOutage(observation.data.optString("state"));
            label = label(observation);
        }

        boolean sameEvent(Selection other) {
            return other != null && sessionId == other.sessionId && eventId == other.eventId;
        }
    }

    static final class Mark implements Serializable {
        @Serial
        private static final long serialVersionUID = 1L;
        final int shape, row, color, size;
        final long start, end;
        final double from, to;

        Mark(int shape, int row, int color, int size, long start, long end, double from, double to) {
            this.shape = shape; this.row = row; this.color = color; this.size = size;
            this.start = start; this.end = end; this.from = from; this.to = to;
        }
    }

    static final class Chart implements Serializable {
        @Serial
        private static final long serialVersionUID = 1L;
        final long sessionId, begin, end;
        final List<Mark> marks = new ArrayList<>();
        final List<List<Selection>> selections = new ArrayList<>();
        final double[] minimum = {0, 0, 0, -150}, maximum = {1, 1000, 1, -40};

        Chart(long sessionId, List<Observation> events) {
            this.sessionId = sessionId;
            begin = events.isEmpty() ? 0 : events.get(0).time;
            end = events.isEmpty() ? 1 : Math.max(begin + 1, events.get(events.size() - 1).time);
            for (int row = 0; row < 4; row++) selections.add(new ArrayList<>());
        }

        Selection nearest(int row, long target) {
            Selection match = null;
            long best = Long.MAX_VALUE;
            // Preserve the original event order when several intervals include the tap.
            for (Selection selection : selections.get(row)) {
                long distance = target < selection.start ? selection.start - target : Math.max(0, target - selection.end);
                if (distance < best) {
                    match = selection;
                    best = distance;
                    if (best == 0) break;
                }
            }
            return match;
        }
    }

    private static final class Probe {
        final long time;
        final double latency, lineLatency;

        Probe(Observation event, double maximum) {
            time = event.data.optLong("attemptStartElapsedMs", event.time);
            latency = event.data.optDouble("durationMs", maximum);
            lineLatency = event.data.optDouble("durationMs", Double.NaN);
        }
    }

    TripPresentation(long id, long startedUtc, Summary summary, SessionAnalytics.Input input, SessionAnalytics analytics,
                     long duration, String operator, String technology) {
        this.sessionStartedUtc = startedUtc;
        this.summary = summary;
        List<Observation> events = input.ordered;
        observationCount = events.size();
        recordedSpanMs = input.spanMs();
        // Coverage and outage windows were always unfiltered for the map and timeline.
        SessionAnalytics coverage = analytics.filtered ? new SessionAnalytics(input, duration, null, null) : analytics;
        List<long[]> observed = coverage.observedIntervals(), outages = coverage.outageIntervals();
        cells = analytics.spatialCells(id);
        chart = new Chart(id, events);
        List<Observation> samples = new ArrayList<>();
        for (Observation event : events) if (event.event.kind.equals("sample")) samples.add(event);
        boolean[] visible = new boolean[events.size()];
        long maximumProbeGap = 5000;
        for (int i = 0; i < events.size(); i++) {
            checkCancelled();
            Observation event = events.get(i);
            String kind = event.event.kind;
            if (kind.equals("connectivity")) {
                maximumProbeGap = Math.max(maximumProbeGap, SessionAnalytics.connectivityValidForMs(event.data));
            }
            visible[i] = visible(event, samples, operator, technology);
            if (!visible[i]) continue;
            if (kind.equals("probe")) chart.maximum[LATENCY] = Math.max(chart.maximum[LATENCY], event.data.optDouble("durationMs", 0));
            if (kind.equals("throughput")) chart.maximum[RATE] = Math.max(chart.maximum[RATE], event.data.optDouble("mbps", 0));
            if (kind.equals("sample")) for (String field : SIGNAL_FIELDS) {
                double value = event.data.optDouble(field, Double.NaN);
                if (Double.isFinite(value)) {
                    chart.minimum[SIGNAL] = Math.min(chart.minimum[SIGNAL], value - 5);
                    chart.maximum[SIGNAL] = Math.max(chart.maximum[SIGNAL], value + 5);
                }
            }
        }
        chart.maximum[LATENCY] = Math.ceil(chart.maximum[LATENCY] / 500) * 500;
        chart.maximum[RATE] = Math.ceil(chart.maximum[RATE] * 1.1);

        Observation previousSample = null;
        boolean previousVisible = false;
        Position previousPosition = null;
        int run = 0;
        String connection = "unknown";
        RouteSegment segment = null;
        Position latest = null;
        long latestFixNanos = Long.MIN_VALUE;
        Map<String, Probe> probes = new HashMap<>();
        Observation[] previousSignals = new Observation[SIGNAL_FIELDS.length];
        for (int i = 0; i < events.size(); i++) {
            checkCancelled();
            Observation event = events.get(i);
            String kind = event.event.kind;
            JSONObject data = event.data;
            boolean show = visible[i];
            int row = row(kind);
            boolean listEvent = kind.equals("connectivity") || kind.equals("throughput") || kind.equals("network");
            boolean showOnChart = show && row >= 0;
            if ((kind.equals("location") || kind.equals("sample")) && mapPosition(data)) {
                long fixNanos = kind.equals("location") ? data.optLong("measuredElapsedNanos", event.event.elapsedNanos)
                        : event.event.elapsedNanos - data.optLong("locationAgeMs", 0) * 1_000_000;
                if (fixNanos > latestFixNanos && fixNanos <= event.event.elapsedNanos
                        && event.event.elapsedNanos - fixNanos <= 3_000_000_000L) {
                    latest = new Position(event, 0);
                    latestFixNanos = fixNanos;
                }
            }
            if (showOnChart || listEvent) {
                Selection selection = new Selection(event, interval(event, events, outages));
                selectionById.put(selection.eventId, selection);
                if (listEvent) eventRows.add(selection);
                if (showOnChart) {
                    chart.selections.get(row).add(selection);
                    if (row == RATE) {
                        mark(BAR, RATE, data.optString("direction").equals("download") ? TEAL : BLUE,
                                data.optBoolean("complete") ? 1 : 0, selection.start, selection.end, data.optDouble("mbps", 0), 0);
                    }
                }
            }
            switch (kind) {
                case "connectivity":
                    connection = data.optString("state", "unknown");
                    break;
                case "sample":
                    if (previousSample != null && previousVisible && event.time - previousSample.time <= 5000) {
                        int color = connectionColor(previousSample, observed, outages, "unknown");
                        mark(BAND, CONNECTION, color, 0, previousSample.time, event.time, 0, 0);
                    }
                    previousSample = event;
                    previousVisible = show;
                    addSignals(event, show, previousSignals);
                    if (!matches(data, operator, technology) || !mapPosition(data)) {
                        previousPosition = null;
                        segment = null;
                        break;
                    }
                    int color = connectionColor(event, observed, outages, connection);
                    boolean contiguous = previousPosition != null && event.time - previousPosition.time <= 5000;
                    if (!contiguous) run++;
                    int index = positions.size();
                    if (!contiguous || segment == null || color != segment.color || index - segment.first >= ROUTE_CHUNK_POINTS) {
                        segment = new RouteSegment(color, contiguous ? index - 1 : index, index);
                        route.add(segment);
                    }
                    segment.last = index;
                    previousPosition = new Position(event, run);
                    positions.add(previousPosition);
                    break;
                case "operator_change":
                    if (show) mark(MARKER, CONNECTION, TEXT, 0, event.time, event.time, 0, 0);
                    break;
                case "probe":
                    if (show) addProbe(event, probes, maximumProbeGap, coverage.loads);
                    break;
                default:
                    break;
            }
        }
        latestPosition = latest;
    }

    Selection refreshSelection(Selection selected, boolean dropMissing) {
        if (selected == null || selected.sessionId != chart.sessionId) return selected;
        if (selectionById == null) return dropMissing ? null : selected;
        return selectionById.getOrDefault(selected.eventId, dropMissing ? null : selected);
    }

    /** Share unchanged chunks so the map can retain their existing polyline layers. */
    void reuseRoute(TripPresentation previous) {
        for (int i = 0; i < Math.min(route.size(), previous.route.size()); i++) {
            checkCancelled();
            RouteSegment candidate = route.get(i), rendered = previous.route.get(i);
            if (candidate.color != rendered.color || candidate.first != rendered.first || candidate.last != rendered.last) continue;
            int point = candidate.first;
            for (; point <= candidate.last; point++) {
                Position a = positions.get(point), b = previous.positions.get(point);
                if (a.latitude != b.latitude || a.longitude != b.longitude) break;
            }
            if (point > candidate.last) route.set(i, rendered);
        }
    }

    private void addProbe(Observation event, Map<String, Probe> previous, long maximumGap, List<long[]> loads) {
        JSONObject data = event.data;
        String target = data.optString("target");
        if (data.optBoolean("cancelled")) {
            previous.remove(target);
            return;
        }
        Probe probe = new Probe(event, chart.maximum[LATENCY]);
        if (!data.optBoolean("success")) {
            mark(CROSS, LATENCY, OUTAGE, 3, probe.time, probe.time, probe.latency, 0);
            previous.remove(target);
            return;
        }
        int color = target.equals("google") ? TEAL : target.equals("mozilla") ? BLUE : PURPLE;
        Probe prior = previous.put(target, probe);
        if (prior != null && probe.time - prior.time <= maximumGap) {
            mark(LINE, LATENCY, color, 0, prior.time, probe.time, prior.lineLatency, probe.latency);
        }
        mark(DOT, LATENCY, color, SessionAnalytics.probeUnderLoad(data, loads) ? 3 : 2,
                probe.time, probe.time, probe.latency, 0);
    }

    private void addSignals(Observation event, boolean visible, Observation[] previous) {
        for (int i = 0; i < SIGNAL_FIELDS.length; i++) {
            String field = SIGNAL_FIELDS[i];
            JSONObject data = event.data;
            double value = data.optDouble(field, Double.NaN);
            boolean duplicate = i == 2 && (data.has("rsrp") || data.has("ssRsrp"));
            if (!visible || duplicate || !Double.isFinite(value) || data.optLong("signalAgeMs", 0) > 5000) {
                previous[i] = null;
                continue;
            }
            int color = i == 0 ? TEAL : i == 1 ? PURPLE : UNKNOWN;
            Observation prior = previous[i];
            if (prior != null && event.time - prior.time <= 5000) {
                mark(LINE, SIGNAL, color, 0, prior.time, event.time, prior.data.optDouble(field), value);
            }
            mark(DOT, SIGNAL, color, 1, event.time, event.time, value, 0);
            previous[i] = event;
        }
    }

    private void mark(int shape, int row, int color, int size, long start, long end, double from, double to) {
        chart.marks.add(new Mark(shape, row, color, size, start, end, from, to));
    }

    private static int row(String kind) {
        switch (kind) {
            case "connectivity": return CONNECTION;
            case "probe": return LATENCY;
            case "throughput": return RATE;
            case "sample": return SIGNAL;
            default: return -1;
        }
    }

    private static boolean visible(Observation event, List<Observation> samples, String operator, String technology) {
        JSONObject context = event.data.optJSONObject("context");
        if (context != null) return matches(context, operator, technology);
        if (event.event.kind.equals("sample") || event.event.kind.equals("radio")) {
            return matches(event.data, operator, technology);
        }
        return (operator == null && technology == null)
                || matches(SessionAnalytics.contextAt(samples, event.time), operator, technology);
    }

    private static int connectionColor(Observation sample, List<long[]> observed, List<long[]> outages, String fallback) {
        if (findInterval(sample.time, outages, false) != null) return OUTAGE;
        return findInterval(sample.time, observed, false) == null ? UNKNOWN : color(sample.data.optString("status", fallback));
    }

    static int color(String state) {
        if (state.equals("online")) return ONLINE;
        if (isOutage(state)) return OUTAGE;
        if (state.equals("partial") || state.equals("suspected_outage")) return PARTIAL;
        return UNKNOWN;
    }

    private static boolean isOutage(String state) { return state.equals("outage") || state.equals("no_cellular"); }

    private static long[] findInterval(long time, List<long[]> intervals, boolean inclusiveEnd) {
        int low = 0, high = intervals.size();
        while (low < high) {
            int mid = (low + high) >>> 1;
            long end = intervals.get(mid)[1];
            if (end < time || (!inclusiveEnd && end == time)) low = mid + 1;
            else high = mid;
        }
        return low < intervals.size() && intervals.get(low)[0] <= time ? intervals.get(low) : null;
    }

    static long[] interval(Observation event, List<Observation> events, List<long[]> outages) {
        JSONObject data = event.data;
        long start = event.time, end = start;
        switch (event.event.kind) {
            case "throughput":
                start = data.optLong("startElapsedMs", start);
                end = data.optLong("endElapsedMs", start);
                JSONArray flows = data.optJSONArray("flows");
                long first = Long.MAX_VALUE, last = Long.MIN_VALUE;
                if (flows != null) for (int i = 0; i < flows.length(); i++) {
                    JSONObject flow = flows.optJSONObject(i);
                    if (flow == null) continue;
                    long a = flow.optLong("callStartElapsedMs", -1), b = flow.optLong("callEndElapsedMs", -1);
                    if (a >= 0 && b >= a) { first = Math.min(first, a); last = Math.max(last, b); }
                }
                if (first != Long.MAX_VALUE) { start = first; end = last; }
                break;
            case "probe":
                start = data.optLong("attemptStartElapsedMs", start);
                end = data.optLong("attemptEndElapsedMs", start);
                break;
            case "connectivity":
                if (!isOutage(data.optString("state"))) break;
                long observed = data.optLong("observationElapsedMs", event.time);
                long[] measured = findInterval(observed, outages, true);
                if (measured != null) return measured;
                long firstFailure = data.optLong("firstFailureElapsedMs", start);
                if (firstFailure >= 0 && firstFailure <= start) start = firstFailure;
                long expiry = observed + SessionAnalytics.connectivityValidForMs(data);
                int low = 0, high = events.size();
                while (low < high) {
                    int mid = (low + high) >>> 1;
                    if (events.get(mid).time <= event.time) low = mid + 1;
                    else high = mid;
                }
                for (int i = low; i < events.size(); i++) {
                    checkCancelled();
                    Observation next = events.get(i);
                    if (next.event.sessionId != event.event.sessionId) continue;
                    end = Math.min(next.time, expiry);
                    if (next.event.kind.equals("measurement_gap")) {
                        end = Math.min(expiry, next.data.optLong("fromElapsedMs", next.data.optLong("startElapsedMs", end)));
                        break;
                    }
                    if (next.event.kind.equals("connectivity") && !isOutage(next.data.optString("state"))) {
                        end = Math.min(expiry, next.data.optLong("outageEndElapsedMs", end));
                        break;
                    }
                    if (next.time > expiry) break;
                    if (next.event.kind.equals("connectivity")) {
                        expiry = next.data.optLong("observationElapsedMs", next.time) + SessionAnalytics.connectivityValidForMs(next.data);
                    }
                }
                break;
            default:
                break;
        }
        return new long[]{start, Math.max(start, end)};
    }

    static List<SpatialCell> combineCells(List<TripPresentation> trips) {
        Map<String, SpatialCell> cells = new LinkedHashMap<>();
        for (TripPresentation trip : trips) for (SpatialCell source : trip.cells) {
            checkCancelled();
            SpatialCell target = cells.computeIfAbsent(source.key, ignored -> new SpatialCell(source.key, source.latitude, source.longitude));
            target.visits += source.visits;
            target.incidentVisits += source.incidentVisits;
            target.outageMs += source.outageMs;
            target.observedMs += source.observedMs;
        }
        return new ArrayList<>(cells.values());
    }

    static boolean matches(JSONObject data, String operator, String technology) {
        return data != null && (operator == null || SessionAnalytics.operator(data).equals(operator))
                && (technology == null || data.optString("technology", "Inconnue").equals(technology));
    }

    private static boolean mapPosition(JSONObject data) {
        double latitude = data.optDouble("latitude", Double.NaN), longitude = data.optDouble("longitude", Double.NaN);
        long age = data.optLong("locationAgeMs", 0);
        return Double.isFinite(latitude) && latitude >= -90 && latitude <= 90
                && Double.isFinite(longitude) && longitude >= -180 && longitude <= 180 && age >= 0 && age <= 3000;
    }

    private static String label(Observation event) {
        JSONObject data = event.data;
        switch (event.event.kind) {
            case "connectivity":
                switch (data.optString("state")) {
                    case "online": return "Connexion confirmée";
                    case "partial": return "Accessibilité partielle";
                    case "suspected_outage": return "Échec à confirmer";
                    case "outage": return "Coupure présumée vers les cibles";
                    case "no_cellular": return "Connexion cellulaire indisponible";
                    default: return "Mesure inconnue";
                }
            case "throughput":
                JSONArray localized = data.optJSONArray("localizedWindows");
                return (data.optString("direction").equals("download") ? "↓ " : "↑ ")
                        + SessionAnalytics.rate(data.optDouble("mbps", Double.NaN)) + (data.optBoolean("complete") ? "" : " · partiel")
                        + (localized == null ? "" : localized.length() == 0 ? " · aucune seconde localisée"
                        : localized.length() == 1 ? " · 1 seconde localisée" : " · " + localized.length() + " secondes localisées");
            default:
                return "Changement de connexion mobile";
        }
    }

    static void checkCancelled() {
        if (Thread.currentThread().isInterrupted()) throw new CancellationException();
    }
}
