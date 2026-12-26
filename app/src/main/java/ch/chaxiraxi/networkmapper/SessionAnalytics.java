package ch.chaxiraxi.networkmapper;

import org.json.JSONArray;
import org.json.JSONObject;
import java.io.Serial;
import java.io.Serializable;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Comparator;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;

/** Recomputes statistics from monotonic evidence with explicit unknown intervals. */
final class SessionAnalytics {
    private static final long FRESHNESS_MS = 5000;
    private static final double EARTH_RADIUS_M = 6371000;
    private static final double GRID_METRES = 250;
    private static final double GRID_LATITUDE = 46.8;
    private static final double GRID_LONGITUDE = 8.2;
    private static final double LONGITUDE_SCALE = Math.cos(Math.toRadians(GRID_LATITUDE));

    static final class Group {
        long millis;
        long observedMs;
        long outageMs;
        int samples;
        final List<Double> download = new ArrayList<>();
        final List<Double> upload = new ArrayList<>();
    }

    static final class SpatialCell implements Serializable {
        @Serial
        private static final long serialVersionUID = 1L;
        final String key;
        final double latitude;
        final double longitude;
        int visits;
        int incidentVisits;
        long observedMs;
        long outageMs;
        private final Set<Long> sessions = new HashSet<>();
        private final Set<Long> incidentSessions = new HashSet<>();
        SpatialCell(String key, double latitude, double longitude) {
            this.key = key;
            this.latitude = latitude;
            this.longitude = longitude;
        }
        SpatialCell(long x, long y) {
            this(x + "/" + y,
                    GRID_LATITUDE + Math.toDegrees((y + .5) * GRID_METRES / EARTH_RADIUS_M),
                    GRID_LONGITUDE + Math.toDegrees((x + .5) * GRID_METRES / (EARTH_RADIUS_M * LONGITUDE_SCALE)));
        }
    }

    private static final class WeightedValue {
        final double value;
        final long millis;
        WeightedValue(double value, long millis) { this.value = value; this.millis = millis; }
    }
    private static final class RadioSummary {
        long millis;
        final Map<String, List<WeightedValue>> metrics = new LinkedHashMap<>();
    }

    static final class Observation {
        final Store.Event event;
        final JSONObject data;
        final long time;
        Observation(Store.Event event) {
            this.event = event;
            switch (event.kind) {
                case "sample": case "location": case "measurement_gap": case "probe": case "battery":
                case "throughput": case "connectivity": case "speed_phase": case "operator_change":
                    data = event.data();
                    break;
                default:
                    data = new JSONObject();
            }
            time = event.elapsedNanos / 1000000;
        }
    }
    private static final class Frame {
        final long start;
        final long end;
        final JSONObject context;
        final Group group;
        Frame(long start, long end, JSONObject context, Group group) {
            this.start = start;
            this.end = end;
            this.context = context;
            this.group = group;
        }
    }

    final Map<String, List<Double>> latencies = new LinkedHashMap<>();
    final Map<String, int[]> attempts = new LinkedHashMap<>();
    final Map<String, Group> operators = new LinkedHashMap<>();
    final Map<String, Long> technologies = new LinkedHashMap<>();
    final List<Double> downloads = new ArrayList<>();
    final List<Double> uploads = new ArrayList<>();
    final Map<String, Integer> spatialVisits = new LinkedHashMap<>();
    private final Map<String, RadioSummary> radioSummaries = new LinkedHashMap<>();
    private final Set<Long> probeCadences = new HashSet<>();
    private final Set<Long> speedCadences = new HashSet<>();
    private final List<Frame> frames = new ArrayList<>();
    final List<long[]> loads;
    private final List<long[]> measured = new ArrayList<>();
    private final List<long[]> measuredDown = new ArrayList<>();
    final long totalMs;
    final long collectionMs;
    final long observedMs;
    final long outageMs;
    long maximumOutageMs;
    long roamingMs;
    long transferredBytes;
    final int outageCount;
    int partialTests;
    double distanceM;
    int firstBattery = -1;
    int lastBattery = -1;
    int maxThermal;
    double maxTemperature = Double.NaN;
    final boolean filtered;

    SessionAnalytics(List<Store.Event> input) { this(input, 0, null, null); }
    SessionAnalytics(List<Store.Event> input, long sessionDurationMs) { this(input, sessionDurationMs, null, null); }
    SessionAnalytics(List<Store.Event> input, long sessionDurationMs, String operatorFilter, String technologyFilter) {
        this(new Input(input), sessionDurationMs, operatorFilter, technologyFilter);
    }

    static final class Input {
        private static final Comparator<Observation> ORDER = Comparator
                .comparingLong((Observation item) -> item.event.elapsedNanos)
                .thenComparingLong(item -> item.event.id);
        final List<Observation> ordered = new ArrayList<>();

        Input(List<Store.Event> events) {
            append(events);
        }

        /** Room supplies each committed ID once, but recording time can precede a prior batch. */
        void append(List<Store.Event> events) {
            int previousSize = ordered.size();
            for (Store.Event event : events) {
                TripPresentation.checkCancelled();
                ordered.add(new Observation(event));
            }
            if (!events.isEmpty() && (previousSize == 0
                    || ORDER.compare(ordered.get(previousSize - 1), ordered.get(previousSize)) > 0)) {
                ordered.sort(ORDER);
            }
        }

        long spanMs() {
            if (ordered.isEmpty()) return 0;
            return (ordered.get(ordered.size() - 1).event.elapsedNanos - ordered.get(0).event.elapsedNanos) / 1_000_000;
        }
    }

    SessionAnalytics(Input input, long sessionDurationMs, String operatorFilter, String technologyFilter) {
        List<Observation> parsed = input.ordered;
        filtered = operatorFilter != null || technologyFilter != null;
        List<long[]> collection = new ArrayList<>();
        List<long[]> known = new ArrayList<>();
        List<long[]> down = new ArrayList<>();
        List<long[]> gaps = new ArrayList<>();
        List<long[]> collectionGaps = new ArrayList<>();
        Observation previousSample = null;
        Observation previousLocation = null;
        List<Observation> states = new ArrayList<>();
        List<Observation> contextSamples = new ArrayList<>();
        for (Observation item : parsed) {
            if (item.event.kind.equals("connectivity")) {
                states.add(item);
                long probeCadence = item.data.optLong("probeIntervalMs", 0);
                long speedCadence = item.data.optLong("speedIntervalMs", 0);
                if (probeCadence > 0) probeCadences.add(probeCadence);
                if (speedCadence > 0) speedCadences.add(speedCadence);
            }
            if (item.event.kind.equals("sample")) contextSamples.add(item);
        }
        states.sort(Comparator.comparingLong(SessionAnalytics::observationTime));
        boolean hasStateEvents = !states.isEmpty();
        long finalTime = parsed.isEmpty() ? 0 : parsed.get(parsed.size() - 1).time;
        loads = loadIntervalsFromParsed(parsed);

        for (Observation item : parsed) {
            TripPresentation.checkCancelled();
            JSONObject data = item.data;
            switch (item.event.kind) {
                case "sample":
                    if (previousSample != null && item.time > previousSample.time
                            && item.time - previousSample.time <= FRESHNESS_MS
                            && matches(previousSample.data, operatorFilter, technologyFilter)) {
                        Group group = operators.computeIfAbsent(operator(previousSample.data), ignored -> new Group());
                        Frame frame = new Frame(previousSample.time, item.time, previousSample.data, group);
                        frames.add(frame);
                        collection.add(new long[]{frame.start, frame.end});
                        if (!hasStateEvents) {
                            String state = previousSample.data.optString("status", "unknown");
                            if (knownState(state)) known.add(new long[]{frame.start, frame.end});
                            if (downState(state)) down.add(new long[]{frame.start, frame.end});
                        }
                    }
                    previousSample = item;
                    break;
                case "location":
                    if (validPosition(data)) {
                        if (previousLocation != null && item.time > previousLocation.time
                                && item.time - previousLocation.time <= FRESHNESS_MS
                                && matches(contextAt(contextSamples, item.time), operatorFilter, technologyFilter)
                                && matches(contextAt(contextSamples, previousLocation.time), operatorFilter, technologyFilter)) {
                            distanceM += distance(previousLocation.data.optDouble("latitude"), previousLocation.data.optDouble("longitude"),
                                    data.optDouble("latitude"), data.optDouble("longitude"));
                        }
                        previousLocation = item;
                    } else previousLocation = null;
                    break;
                case "measurement_gap":
                    long start = data.optLong("startElapsedMs", data.optLong("fromElapsedMs", item.time));
                    long end = data.optLong("endElapsedMs", data.optLong("toElapsedMs", item.time));
                    if (end > start) {
                        gaps.add(new long[]{start, end});
                        if (!data.optString("kind").equals("probes")) collectionGaps.add(new long[]{start, end});
                    }
                    break;
                case "probe":
                    if (!data.optBoolean("cancelled") && matches(data.optJSONObject("context"), operatorFilter, technologyFilter)) {
                        String target = data.optString("target", "?") + (probeUnderLoad(data, loads) ? " · sous charge" : " · au repos");
                        int[] counts = attempts.computeIfAbsent(target, ignored -> new int[2]);
                        counts[0]++;
                        if (!data.optBoolean("success")) counts[1]++;
                        double duration = data.optDouble("durationMs", Double.NaN);
                        if (data.optBoolean("success") && Double.isFinite(duration) && duration >= 0) {
                            latencies.computeIfAbsent(target, ignored -> new ArrayList<>()).add(duration);
                        }
                    }
                    break;
                case "battery":
                    if (matches(contextAt(contextSamples, item.time), operatorFilter, technologyFilter)) {
                        int percent = data.optInt("percent", -1);
                        if (percent >= 0 && percent <= 100) {
                            if (firstBattery < 0) firstBattery = percent;
                            lastBattery = percent;
                        }
                        maxThermal = Math.max(maxThermal, data.optInt("thermalStatus"));
                        double temperature = data.optDouble("temperatureC", Double.NaN);
                        if (Double.isFinite(temperature) && (Double.isNaN(maxTemperature) || temperature > maxTemperature)) maxTemperature = temperature;
                    }
                    break;
                case "throughput":
                    if (!matches(data.optJSONObject("context"), operatorFilter, technologyFilter)) break;
                    transferredBytes += transferBytes(data);
                    if (!data.optBoolean("complete")) { partialTests++; break; }
                    double mbps = data.optDouble("mbps", Double.NaN);
                    if (!Double.isFinite(mbps) || mbps < 0) break;
                    Group speedGroup = operators.computeIfAbsent(operator(data.optJSONObject("context")), ignored -> new Group());
                    if (data.optString("direction").equals("download")) { downloads.add(mbps); speedGroup.download.add(mbps); }
                    else if (data.optString("direction").equals("upload")) { uploads.add(mbps); speedGroup.upload.add(mbps); }
                    break;
                default:
                    break;
            }
        }

        long latestUnknown = Long.MIN_VALUE;
        for (int index = 0; index < states.size(); index++) {
            Observation item = states.get(index);
            JSONObject data = item.data;
            String state = data.optString("state", "unknown");
            long time = observationTime(item);
            if (index > 0) {
                long previousExpiry = connectivityExpiry(states.get(index - 1));
                if (time > previousExpiry) latestUnknown = Math.max(latestUnknown, previousExpiry);
            }
            long next = index + 1 < states.size() ? observationTime(states.get(index + 1)) : finalTime;
            long end = Math.min(next, Math.min(finalTime, connectivityExpiry(item)));
            if (downState(state) && index + 1 < states.size()) {
                end = Math.min(end, states.get(index + 1).data.optLong("outageEndElapsedMs", end));
            }
            long explicitStart = data.optLong("outageStartElapsedMs", -1);
            long explicitEnd = Math.min(time, data.optLong("outageEndElapsedMs", -1));
            if (explicitStart >= latestUnknown && explicitStart >= 0 && explicitEnd > explicitStart) {
                down.add(new long[]{explicitStart, explicitEnd});
                known.add(new long[]{explicitStart, explicitEnd});
            }
            if (!knownState(state)) { latestUnknown = time; continue; }
            if (end > time) known.add(new long[]{time, end});
            if (downState(state)) {
                long start = data.optLong("firstFailureElapsedMs", data.optLong("outageStartElapsedMs", time));
                if (start < latestUnknown || start < 0 || start > time) start = time;
                long downEnd = end;
                if (index + 1 < states.size()) {
                    downEnd = Math.min(downEnd, states.get(index + 1).data.optLong("outageEndElapsedMs", downEnd));
                }
                if (downEnd > start) {
                    down.add(new long[]{start, downEnd});
                    known.add(new long[]{start, downEnd});
                }
            }
        }
        collection = merge(collection);
        List<long[]> exclusions = merge(gaps);
        List<long[]> available = subtract(collection, merge(collectionGaps));
        List<long[]> knownIntervals = subtract(merge(known), exclusions);
        measured.addAll(intersect(available, knownIntervals));
        measuredDown.addAll(intersect(measured, subtract(merge(down), exclusions)));
        collectionMs = length(available);
        observedMs = length(measured);
        outageMs = length(measuredDown);
        outageCount = measuredDown.size();
        for (long[] interval : measuredDown) maximumOutageMs = Math.max(maximumOutageMs, interval[1] - interval[0]);
        int knownCursor = 0;
        int downCursor = 0;
        int collectionCursor = 0;
        for (Frame frame : frames) {
            TripPresentation.checkCancelled();
            while (knownCursor < measured.size() && measured.get(knownCursor)[1] <= frame.start) knownCursor++;
            while (downCursor < measuredDown.size() && measuredDown.get(downCursor)[1] <= frame.start) downCursor++;
            while (collectionCursor < available.size() && available.get(collectionCursor)[1] <= frame.start) collectionCursor++;
            Group group = frame.group;
            long collected = overlap(available, collectionCursor, frame.start, frame.end);
            group.millis += collected;
            if (collected > 0) group.samples++;
            String technology = technology(frame.context);
            technologies.merge(technology, collected, Long::sum);
            if (frame.context.optBoolean("roaming")) roamingMs += collected;
            group.observedMs += overlap(measured, knownCursor, frame.start, frame.end);
            group.outageMs += overlap(measuredDown, downCursor, frame.start, frame.end);
            collectRadio(frame, available, collectionCursor);
            if (validPosition(frame.context)) {
                long[] grid = grid(frame.context);
                spatialVisits.put(grid[0] + "/" + grid[1], 1);
            }
        }
        long recordedSpan = parsed.isEmpty() ? 0 : finalTime - parsed.get(0).time;
        totalMs = filtered ? collectionMs : Math.max(recordedSpan, sessionDurationMs);
    }

    private static long observationTime(Observation item) {
        long time = item.data.optLong("observationElapsedMs", item.time);
        return time >= 0 && time <= item.time ? time : item.time;
    }

    static long connectivityValidForMs(JSONObject data) {
        return Math.max(FRESHNESS_MS, data.optLong("validForMs", FRESHNESS_MS));
    }

    private static long connectivityExpiry(Observation item) {
        long time = observationTime(item);
        long validity = connectivityValidForMs(item.data);
        return validity > Long.MAX_VALUE - time ? Long.MAX_VALUE : time + validity;
    }

    static JSONObject contextAt(List<Observation> samples, long time) {
        int low = 0;
        int high = samples.size();
        while (low < high) {
            int middle = (low + high) >>> 1;
            if (samples.get(middle).time <= time) low = middle + 1;
            else high = middle;
        }
        if (low == 0) return null;
        Observation item = samples.get(low - 1);
        return time - item.time <= FRESHNESS_MS ? item.data : null;
    }

    static boolean matches(JSONObject data, String operatorFilter, String technologyFilter) {
        return (operatorFilter == null || data != null && operator(data).equals(operatorFilter))
                && (technologyFilter == null || data != null && technology(data).equals(technologyFilter));
    }

    static String technology(JSONObject data) {
        if (data == null) return "Inconnue";
        String value = data.optString("technology", "").trim();
        if (value.equalsIgnoreCase("inconnu") || value.equalsIgnoreCase("unknown")) return "Inconnue";
        if (!value.isEmpty() && !value.equalsIgnoreCase("null")) return value;
        switch (data.optInt("radioType")) {
            case 1: case 2: case 16: return "2G";
            case 3: case 8: case 9: case 10: case 15: case 17: return "3G";
            case 13: case 19: return "4G LTE";
            case 20: return "5G NR";
            default: return "Inconnue";
        }
    }

    private static boolean knownState(String state) {
        return state.equals("online") || state.equals("partial") || state.equals("suspected_outage") || downState(state);
    }
    private static boolean downState(String state) { return state.equals("outage") || state.equals("no_cellular"); }

    static List<long[]> loadIntervals(List<Store.Event> events) {
        List<Observation> parsed = new ArrayList<>();
        for (Store.Event event : events) parsed.add(new Observation(event));
        parsed.sort(Comparator.comparingLong(item -> item.time));
        return loadIntervalsFromParsed(parsed);
    }

    private static List<long[]> loadIntervalsFromParsed(List<Observation> parsed) {
        List<long[]> intervals = new ArrayList<>();
        Map<String, Long> starts = new LinkedHashMap<>();
        long lastTime = 0;
        for (Observation item : parsed) {
            lastTime = item.time;
            JSONObject data = item.data;
            if (item.event.kind.equals("throughput")) {
                long start = data.optLong("startElapsedMs", -1);
                long end = data.optLong("endElapsedMs", item.time);
                if (start >= 0 && end > start) intervals.add(new long[]{start, end});
            }
            if (!item.event.kind.equals("speed_phase")) continue;
            String key = data.optString("testId") + "/" + data.optString("direction");
            if (data.optString("state").equals("started")) starts.put(key, data.optLong("startElapsedMs", item.time));
            if (data.optString("state").equals("finished")) {
                Long start = starts.remove(key);
                long end = data.optLong("endElapsedMs", item.time);
                if (start != null && end > start) intervals.add(new long[]{start, end});
            }
        }
        for (long start : starts.values()) {
            long end = Math.min(lastTime, start + 21000);
            if (end > start) intervals.add(new long[]{start, end});
        }
        return merge(intervals);
    }

    static boolean probeUnderLoad(JSONObject probe, List<long[]> intervals) {
        if (probe.optBoolean("underLoad")) return true;
        long start = probe.optLong("attemptStartElapsedMs", -1);
        long end = probe.optLong("attemptEndElapsedMs", start);
        if (start < 0 || end <= start) return false;
        int low = 0;
        int high = intervals.size();
        while (low < high) {
            int middle = (low + high) >>> 1;
            if (intervals.get(middle)[1] <= start) low = middle + 1;
            else high = middle;
        }
        return low < intervals.size() && intervals.get(low)[0] < end;
    }

    private void collectRadio(Frame frame, List<long[]> available, int cursor) {
        long age = frame.context.optLong("signalAgeMs", -1);
        if (age < 0 || age >= FRESHNESS_MS) return;
        long weight = overlap(available, cursor, frame.start, Math.min(frame.end, frame.start + FRESHNESS_MS - age));
        if (weight <= 0) return;
        String key = operator(frame.context) + " · " + technology(frame.context);
        RadioSummary summary = radioSummaries.computeIfAbsent(key, ignored -> new RadioSummary());
        boolean hasMetric = false;
        String[] metrics = {"signalDbm", "rsrp", "rsrq", "rssnr", "ssRsrp", "ssRsrq", "ssSinr"};
        for (String metric : metrics) {
            double value = frame.context.optDouble(metric, Double.NaN);
            if (Double.isFinite(value) && value != Integer.MAX_VALUE) {
                summary.metrics.computeIfAbsent(metric, ignored -> new ArrayList<>()).add(new WeightedValue(value, weight));
                hasMetric = true;
            }
        }
        if (hasMetric) summary.millis += weight;
    }

    private static double weightedMedian(List<WeightedValue> values) {
        List<WeightedValue> sorted = new ArrayList<>(values);
        sorted.sort(Comparator.comparingDouble(value -> value.value));
        long total = 0;
        for (WeightedValue value : sorted) total += value.millis;
        long accumulated = 0;
        for (int index = 0; index < sorted.size(); index++) {
            accumulated += sorted.get(index).millis;
            if (accumulated * 2 == total && index + 1 < sorted.size()) return (sorted.get(index).value + sorted.get(index + 1).value) / 2;
            if (accumulated * 2 > total) return sorted.get(index).value;
        }
        return Double.NaN;
    }

    private static long transferBytes(JSONObject data) {
        if (!data.optString("direction").equals("upload")) return Math.max(0, data.optLong("bytes"));
        JSONArray flows = data.optJSONArray("flows");
        if (flows == null) return Math.max(0, data.optLong("bytes"));
        long sent = 0;
        for (int index = 0; index < flows.length(); index++) {
            JSONObject flow = flows.optJSONObject(index);
            if (flow != null) sent += Math.max(0, flow.optLong("sentBytes", flow.optLong("bytes")));
        }
        return Math.max(sent, Math.max(0, data.optLong("bytes")));
    }

    static List<SpatialCell> spatialCells(List<List<Store.Event>> trips, String operatorFilter, String technologyFilter) {
        Map<String, SpatialCell> cells = new LinkedHashMap<>();
        for (int tripIndex = 0; tripIndex < trips.size(); tripIndex++) {
            SessionAnalytics analytics = new SessionAnalytics(trips.get(tripIndex), 0, operatorFilter, technologyFilter);
            long session = trips.get(tripIndex).isEmpty() ? -(tripIndex + 1L) : trips.get(tripIndex).get(0).sessionId;
            if (session <= 0) session = -(tripIndex + 1L);
            analytics.addSpatialCells(cells, session);
        }
        return new ArrayList<>(cells.values());
    }

    List<SpatialCell> spatialCells(long sessionId) {
        Map<String, SpatialCell> cells = new LinkedHashMap<>();
        addSpatialCells(cells, sessionId);
        return new ArrayList<>(cells.values());
    }

    private void addSpatialCells(Map<String, SpatialCell> cells, long session) {
        int knownCursor = 0;
        int downCursor = 0;
        for (Frame frame : frames) {
            if (!validPosition(frame.context)) continue;
            long age = frame.context.optLong("locationAgeMs", frame.context.optLong("ageMs", 0));
            long end = Math.min(frame.end, frame.start + 3000 - age);
            while (knownCursor < measured.size() && measured.get(knownCursor)[1] <= frame.start) knownCursor++;
            while (downCursor < measuredDown.size() && measuredDown.get(downCursor)[1] <= frame.start) downCursor++;
            long observed = overlap(measured, knownCursor, frame.start, end);
            if (observed <= 0) continue;
            long outage = overlap(measuredDown, downCursor, frame.start, end);
            long[] grid = grid(frame.context);
            String key = grid[0] + "/" + grid[1];
            SpatialCell cell = cells.computeIfAbsent(key, ignored -> new SpatialCell(grid[0], grid[1]));
            cell.observedMs += observed;
            cell.outageMs += outage;
            cell.sessions.add(session);
            if (outage > 0) cell.incidentSessions.add(session);
            cell.visits = cell.sessions.size();
            cell.incidentVisits = cell.incidentSessions.size();
        }
    }

    List<long[]> outageIntervals() { return intervalCopies(measuredDown); }

    List<long[]> observedIntervals() { return intervalCopies(measured); }

    private static List<long[]> intervalCopies(List<long[]> intervals) {
        List<long[]> result = new ArrayList<>(intervals.size());
        for (long[] interval : intervals) result.add(interval.clone());
        return result;
    }

    private static long[] grid(JSONObject data) {
        double x = EARTH_RADIUS_M * Math.toRadians(data.optDouble("longitude") - GRID_LONGITUDE) * LONGITUDE_SCALE;
        double y = EARTH_RADIUS_M * Math.toRadians(data.optDouble("latitude") - GRID_LATITUDE);
        return new long[]{(long) Math.floor(x / GRID_METRES), (long) Math.floor(y / GRID_METRES)};
    }

    private static List<long[]> merge(List<long[]> source) {
        List<long[]> sorted = new ArrayList<>();
        for (long[] interval : source) if (interval[1] > interval[0]) sorted.add(interval.clone());
        sorted.sort(Comparator.comparingLong(interval -> interval[0]));
        List<long[]> result = new ArrayList<>();
        for (long[] interval : sorted) {
            if (!result.isEmpty() && result.get(result.size() - 1)[1] >= interval[0]) {
                long[] previous = result.get(result.size() - 1);
                previous[1] = Math.max(previous[1], interval[1]);
            } else result.add(interval);
        }
        return result;
    }

    private static List<long[]> intersect(List<long[]> left, List<long[]> right) {
        List<long[]> result = new ArrayList<>();
        int first = 0;
        int second = 0;
        while (first < left.size() && second < right.size()) {
            long start = Math.max(left.get(first)[0], right.get(second)[0]);
            long end = Math.min(left.get(first)[1], right.get(second)[1]);
            if (end > start) result.add(new long[]{start, end});
            if (left.get(first)[1] <= right.get(second)[1]) first++;
            else second++;
        }
        return merge(result);
    }

    private static List<long[]> subtract(List<long[]> intervals, List<long[]> exclusions) {
        List<long[]> result = new ArrayList<>();
        int cursor = 0;
        for (long[] interval : intervals) {
            long start = interval[0];
            while (cursor < exclusions.size() && exclusions.get(cursor)[1] <= start) cursor++;
            int index = cursor;
            while (index < exclusions.size() && exclusions.get(index)[0] < interval[1]) {
                long[] gap = exclusions.get(index);
                if (gap[0] > start) result.add(new long[]{start, Math.min(gap[0], interval[1])});
                start = Math.max(start, gap[1]);
                if (start >= interval[1]) break;
                index++;
            }
            if (start < interval[1]) result.add(new long[]{start, interval[1]});
        }
        return result;
    }

    private static long overlap(List<long[]> intervals, int cursor, long start, long end) {
        long result = 0;
        for (int index = cursor; index < intervals.size() && intervals.get(index)[0] < end; index++) {
            result += Math.max(0, Math.min(end, intervals.get(index)[1]) - Math.max(start, intervals.get(index)[0]));
        }
        return result;
    }
    private static long length(List<long[]> intervals) {
        long result = 0;
        for (long[] interval : intervals) result += interval[1] - interval[0];
        return result;
    }

    String report() {
        StringBuilder report = new StringBuilder();
        report.append(filtered ? "Durée attribuée au filtre  " : "Durée  ").append(duration(totalMs));
        report.append("\nCollecte active  ").append(duration(collectionMs));
        report.append("\nConnectivité observée  ").append(duration(observedMs));
        if (!filtered) report.append("\nLacunes de collecte  ").append(duration(Math.max(0, totalMs - collectionMs)));
        report.append("\nConnectivité indéterminée pendant la collecte  ").append(duration(Math.max(0, collectionMs - observedMs)));
        report.append("\nDistance géolocalisée  ").append(String.format(Locale.FRANCE, "%.2f km", distanceM / 1000));
        report.append("\nCoupures observées  ").append(outageCount).append(" · ").append(duration(outageMs));
        if (observedMs > 0) report.append(String.format(Locale.FRANCE, " · %.1f %% du temps observé", outageMs * 100.0 / observedMs));
        report.append("\nCoupure la plus longue  ").append(duration(maximumOutageMs));
        report.append("\nFrontières des coupures estimées entre les sondes enregistrées.");
        if (!probeCadences.isEmpty()) {
            report.append("\nIntervalle des sondes  ").append(cadences(probeCadences));
            report.append("\nLa détection des coupures brèves dépend de cet intervalle. Comparer les trajets avec la même cadence.");
        }
        if (!speedCadences.isEmpty()) report.append("\nIntervalle des cycles de débit  ").append(cadences(speedCadences));
        report.append("\nItinérance  ").append(duration(roamingMs));
        for (Map.Entry<String, Long> entry : technologies.entrySet()) {
            report.append("\n").append(entry.getKey()).append("  ").append(duration(entry.getValue()));
        }
        report.append("\nDébit descendant médian  ").append(rate(median(downloads)));
        report.append("\nDébit montant médian  ").append(rate(median(uploads)));
        report.append("\nPhases complètes  ").append(downloads.size() + uploads.size()).append(" · partielles  ").append(partialTests);
        report.append("\nDonnées utiles des transferts  ").append(String.format(Locale.FRANCE, "%.1f Mio", transferredBytes / 1048576.0));
        if (firstBattery >= 0) report.append("\nBatterie observée  ").append(firstBattery).append(" % → ").append(lastBattery).append(" %");
        if (!Double.isNaN(maxTemperature)) report.append(String.format(Locale.FRANCE, "\nTempérature maximale  %.1f °C · état thermique %d", maxTemperature, maxThermal));
        for (Map.Entry<String, int[]> entry : attempts.entrySet()) {
            int[] counts = entry.getValue();
            List<Double> values = latencies.get(entry.getKey());
            if (values == null) values = Collections.emptyList();
            report.append("\n\n").append(entry.getKey()).append("\n").append(counts[0]).append(" sondes · ").append(counts[1]).append(" échecs")
                    .append(String.format(Locale.FRANCE, " (%.1f %%)", counts[1] * 100.0 / counts[0]))
                    .append("\nMédiane ").append(ms(median(values))).append(" · P95 ").append(ms(p95(values)));
        }
        for (Map.Entry<String, RadioSummary> entry : radioSummaries.entrySet()) {
            RadioSummary summary = entry.getValue();
            if (summary.metrics.isEmpty()) continue;
            report.append("\n\nRadio · ").append(entry.getKey()).append("\nTemps couvert par un signal récent  ").append(duration(summary.millis));
            for (Map.Entry<String, List<WeightedValue>> metric : summary.metrics.entrySet()) {
                String unit = metric.getKey().equals("signalDbm") || metric.getKey().equals("rsrp") || metric.getKey().equals("ssRsrp") ? "dBm" : "dB";
                report.append(String.format(Locale.FRANCE, "\n%s médian pondéré  %.1f %s", metric.getKey(), weightedMedian(metric.getValue()), unit));
            }
        }
        return report.toString();
    }

    static boolean validPosition(JSONObject data) {
        if (!validCoordinates(data)) return false;
        double accuracy = data.optDouble("accuracy", Double.NaN);
        long age = data.optLong("locationAgeMs", data.optLong("ageMs", 0));
        return Double.isFinite(accuracy) && accuracy >= 0 && accuracy <= 50 && age >= 0 && age <= 3000;
    }
    private static boolean validCoordinates(JSONObject data) {
        if (data == null) return false;
        double latitude = data.optDouble("latitude", Double.NaN);
        double longitude = data.optDouble("longitude", Double.NaN);
        return Double.isFinite(latitude) && latitude >= -90 && latitude <= 90
                && Double.isFinite(longitude) && longitude >= -180 && longitude <= 180;
    }
    static String operator(JSONObject data) {
        if (data == null) return "Opérateur inconnu";
        return data.optString("operatorName", "") + " " + data.optString("operator", "inconnu") + (data.optBoolean("roaming") ? " · itinérance" : "");
    }
    static double median(List<Double> values) {
        if (values.isEmpty()) return Double.NaN;
        List<Double> sorted = new ArrayList<>(values);
        Collections.sort(sorted);
        int middle = sorted.size() / 2;
        return sorted.size() % 2 == 0 ? (sorted.get(middle - 1) + sorted.get(middle)) / 2 : sorted.get(middle);
    }
    private static double p95(List<Double> values) {
        if (values.isEmpty()) return Double.NaN;
        List<Double> sorted = new ArrayList<>(values);
        Collections.sort(sorted);
        int index = (int) Math.ceil(sorted.size() * .95) - 1;
        return sorted.get(index);
    }
    static String rate(double value) { return Double.isNaN(value) ? "—" : String.format(Locale.FRANCE, "%.2f Mbit/s", value); }
    private static String cadences(Set<Long> values) {
        List<Long> sorted = new ArrayList<>(values);
        Collections.sort(sorted);
        List<String> formatted = new ArrayList<>();
        for (long interval : sorted) formatted.add(String.format(Locale.FRANCE, "%.1f s", interval / 1000.0));
        return String.join(" · ", formatted);
    }
    static String ms(double value) { return Double.isNaN(value) ? "—" : String.format(Locale.FRANCE, "%.0f ms", value); }
    static String duration(long millis) {
        long seconds = Math.max(0, millis / 1000);
        return String.format(Locale.FRANCE, "%dh %02dmin %02ds", seconds / 3600, seconds / 60 % 60, seconds % 60);
    }
    private static double distance(double lat1, double lon1, double lat2, double lon2) {
        double a = Math.pow(Math.sin(Math.toRadians(lat2 - lat1) / 2), 2)
                + Math.cos(Math.toRadians(lat1)) * Math.cos(Math.toRadians(lat2)) * Math.pow(Math.sin(Math.toRadians(lon2 - lon1) / 2), 2);
        return EARTH_RADIUS_M * 2 * Math.atan2(Math.sqrt(Math.min(1, a)), Math.sqrt(Math.max(0, 1 - a)));
    }
}
