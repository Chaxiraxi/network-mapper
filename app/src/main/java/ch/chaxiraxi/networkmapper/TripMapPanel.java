package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.graphics.Canvas;
import android.view.MotionEvent;
import android.view.View;
import android.widget.CheckBox;
import android.widget.LinearLayout;
import android.widget.TextView;
import org.json.JSONArray;
import org.json.JSONObject;
import org.mapsforge.core.graphics.Paint;
import org.mapsforge.core.graphics.Style;
import org.mapsforge.core.model.LatLong;
import org.mapsforge.core.model.Point;
import org.mapsforge.map.android.graphics.AndroidGraphicFactory;
import org.mapsforge.map.android.util.AndroidUtil;
import org.mapsforge.map.android.view.MapView;
import org.mapsforge.map.layer.Layer;
import org.mapsforge.map.layer.cache.TileCache;
import org.mapsforge.map.layer.overlay.Circle;
import org.mapsforge.map.layer.overlay.Polyline;
import org.mapsforge.map.layer.overlay.Polygon;
import org.mapsforge.map.reader.MapFile;
import org.mapsforge.map.rendertheme.internal.MapsforgeThemes;
import java.io.File;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.function.Consumer;

/** Route and selected measurement intervals use the recorder's monotonic clock. */
final class TripMapPanel extends LinearLayout {
    private final MapView map;
    private final List<Store.Event> samples = new ArrayList<>();
    private final List<List<Store.Event>> trips;
    private final List<Layer> selection = new ArrayList<>();
    private final List<Layer> spatialLayers = new ArrayList<>();
    private final TextView detail;
    private final String operatorFilter;
    private final String technologyFilter;

    TripMapPanel(Context context, File countryMap, List<List<Store.Event>> trips, String operatorFilter) {
        this(context, countryMap, trips, operatorFilter, null);
    }
    TripMapPanel(Context context, File countryMap, List<List<Store.Event>> trips,
                 String operatorFilter, String technologyFilter) {
        super(context);
        this.trips = trips;
        this.operatorFilter = operatorFilter;
        this.technologyFilter = technologyFilter;
        setOrientation(VERTICAL);
        map = new MapView(context);
        boolean dark = AppTheme.isDark(context);
        int mapBackground = context.getColor(R.color.nm_background);
        map.setBackgroundColor(mapBackground);
        map.getModel().displayModel.setBackgroundColor(mapBackground);
        map.getModel().displayModel.setThemeCallback(OfflineMapTheme.callback(context, dark));
        map.setClickable(true);
        map.setBuiltInZoomControls(true);
        map.setOnTouchListener((view, event) -> {
            if (event.getActionMasked() == MotionEvent.ACTION_DOWN && getParent() != null)
                getParent().requestDisallowInterceptTouchEvent(true);
            if ((event.getActionMasked() == MotionEvent.ACTION_UP || event.getActionMasked() == MotionEvent.ACTION_CANCEL) && getParent() != null)
                getParent().requestDisallowInterceptTouchEvent(false);
            return false;
        });
        addView(map, new LayoutParams(LayoutParams.MATCH_PARENT, dp(340)));
        TextView attribution = label("© OpenStreetMap contributors · fond suisse hors ligne", 11);
        addView(attribution);
        if (countryMap.isFile()) {
            try {
                TileCache cache = AndroidUtil.createTileCache(context, OfflineMapTheme.cacheKey(dark),
                        map.getModel().displayModel.getTileSize(), 1f,
                        map.getModel().frameBufferModel.getOverdrawFactor());
                map.getLayerManager().getLayers().add(AndroidUtil.createTileRendererLayer(cache,
                        map.getModel().mapViewPosition, new MapFile(countryMap), MapsforgeThemes.DEFAULT));
            } catch (Exception error) { attribution.setText("Fond illisible · " + error.getMessage()); }
        } else attribution.setText("Fond suisse à télécharger dans Réglages · tracé disponible hors ligne");
        detail = label("Vert · connecté    Orange · accès partiel    Rouge · coupure    Gris · inconnu", 12);
        addView(detail);
        addSpatialIncidents();
        for (List<Store.Event> trip : trips) addTrip(trip);
        map.setCenter(samples.isEmpty() ? new LatLong(46.8, 8.2) : position(samples.get(0)));
        map.setZoomLevel((byte) (samples.isEmpty() ? 8 : 12));
    }
    private TextView label(String value, int size) {
        TextView view = new TextView(getContext());
        view.setText(value); view.setTextSize(size);
        view.setPadding(dp(8), dp(5), dp(8), dp(5));
        view.setTextColor(getContext().getColor(R.color.nm_text));
        return view;
    }
    private void addSpatialIncidents() {
        List<SessionAnalytics.SpatialCell> cells = SessionAnalytics.spatialCells(trips, operatorFilter, technologyFilter);
        if (cells.isEmpty()) return;
        for (SessionAnalytics.SpatialCell cell : cells) {
            if (cell.incidentVisits == 0) continue;
            int alpha = 35 + (int) (115.0 * cell.incidentVisits / Math.max(1, cell.visits));
            double halfLatitude = Math.toDegrees(125 / 6371000.0);
            double halfLongitude = halfLatitude / Math.cos(Math.toRadians(46.8));
            Polygon layer = new Polygon(fill(withAlpha(getContext().getColor(R.color.nm_state_outage), alpha)), null, AndroidGraphicFactory.INSTANCE) {
                @Override public boolean onTap(LatLong tapped, Point layerXY, Point tapXY) {
                    if (Math.abs(tapped.latitude - cell.latitude) > halfLatitude
                            || Math.abs(tapped.longitude - cell.longitude) > halfLongitude) return false;
                    detail.setText(String.format(Locale.FRANCE,
                            "Zone de 250 m · %d passage(s), %d avec incident · %s de coupure sur %s observées",
                            cell.visits, cell.incidentVisits, SessionAnalytics.duration(cell.outageMs),
                            SessionAnalytics.duration(cell.observedMs)));
                    return true;
                }
            };
            layer.addPoint(new LatLong(cell.latitude - halfLatitude, cell.longitude - halfLongitude));
            layer.addPoint(new LatLong(cell.latitude - halfLatitude, cell.longitude + halfLongitude));
            layer.addPoint(new LatLong(cell.latitude + halfLatitude, cell.longitude + halfLongitude));
            layer.addPoint(new LatLong(cell.latitude + halfLatitude, cell.longitude - halfLongitude));
            spatialLayers.add(layer);
            map.getLayerManager().getLayers().add(layer);
        }
        CheckBox toggle = new CheckBox(getContext());
        toggle.setText("Zones avec incidents · mailles de 250 m · toucher pour comparer les passages");
        toggle.setTextSize(12); toggle.setChecked(true);
        toggle.setOnCheckedChangeListener((button, checked) -> {
            for (Layer layer : spatialLayers) layer.setVisible(checked);
            map.getLayerManager().redrawLayers();
        });
        addView(toggle);
    }
    private void addTrip(List<Store.Event> events) {
        List<long[]> outages = outageIntervals(events);
        List<long[]> observed = SessionAnalytics.observedIntervals(events);
        String state = "unknown";
        Polyline line = null;
        Store.Event previous = null;
        int lastColor = 0;
        for (Store.Event event : events) {
            JSONObject data = event.data();
            if (event.kind.equals("connectivity")) state = data.optString("state", "unknown");
            if (!event.kind.equals("sample")) continue;
            if (!matches(data, operatorFilter, technologyFilter) || !mapPosition(data)) {
                previous = null; line = null; continue;
            }
            String current = containsTime(time(event), observed) ? data.optString("status", state) : "unknown";
            int color = stateColor(getContext(), containsTime(time(event), outages) ? "outage" : current);
            boolean contiguous = previous != null && time(event) - time(previous) <= 5000;
            if (line == null || color != lastColor || !contiguous) {
                line = line(color, 4);
                // Bridge a state transition while preserving real GPS and collection gaps.
                if (contiguous) line.getLatLongs().add(position(previous));
                map.getLayerManager().getLayers().add(line);
            }
            line.getLatLongs().add(position(event));
            samples.add(event); previous = event; lastColor = color;
        }
    }
    void select(Store.Event event) {
        for (Layer layer : selection) map.getLayerManager().getLayers().remove(layer);
        selection.clear();
        long[] range = interval(event, sessionEvents(event.sessionId));
        List<Store.Event> path = new ArrayList<>();
        for (Store.Event sample : samples) if (sample.sessionId == event.sessionId
                && time(sample) >= range[0] && time(sample) <= range[1]) path.add(sample);
        boolean extended = event.kind.equals("throughput") || isOutage(event.data().optString("state"));
        if (extended) {
            Polyline highlight = null;
            Store.Event previous = null;
            for (Store.Event sample : sessionEvents(event.sessionId)) {
                if (!sample.kind.equals("sample") || time(sample) < range[0] || time(sample) > range[1]) continue;
                if (!matches(sample.data(), operatorFilter, technologyFilter) || !mapPosition(sample.data())) {
                    highlight = null; previous = null; continue;
                }
                if (highlight == null || previous == null || time(sample) - time(previous) > 5000) {
                    highlight = line(getContext().getColor(R.color.nm_chart_blue), 8);
                    selection.add(highlight); map.getLayerManager().getLayers().add(highlight);
                }
                highlight.getLatLongs().add(position(sample)); previous = sample;
            }
        }
        Store.Event nearest = nearestSample(event.sessionId, range[0]);
        if (nearest == null && !path.isEmpty()) nearest = path.get(0);
        String title = event.kind.equals("throughput") ? "Fenêtre de débit" : extended ? "Coupure" : "Instant sélectionné";
        detail.setText(title + " · " + SessionAnalytics.duration(Math.max(0, range[1] - range[0]))
                + (nearest == null ? " · aucune position récente associable" : " · précision GPS ±"
                + Math.round(nearest.data().optDouble("accuracy", 0)) + " m"));
        if (nearest != null) {
            addSelectionCircle(nearest, withAlpha(getContext().getColor(R.color.nm_chart_blue), 150)); map.setCenter(position(nearest));
            if (path.size() > 1) addSelectionCircle(path.get(path.size() - 1), withAlpha(getContext().getColor(R.color.nm_chart_purple), 150));
        }
        map.getLayerManager().redrawLayers();
    }
    private void addSelectionCircle(Store.Event event, int color) {
        Circle circle = new Circle(position(event), Math.max(15, (float) event.data().optDouble("accuracy", 15)), fill(color), null);
        selection.add(circle); map.getLayerManager().getLayers().add(circle);
    }
    private Store.Event nearestSample(long sessionId, long instant) {
        Store.Event nearest = null;
        long delta = 3001;
        for (Store.Event sample : samples) {
            long difference = Math.abs(time(sample) - instant);
            if (sample.sessionId == sessionId && difference < delta) { delta = difference; nearest = sample; }
        }
        return nearest;
    }
    private List<Store.Event> sessionEvents(long sessionId) {
        for (List<Store.Event> trip : trips) if (!trip.isEmpty() && trip.get(0).sessionId == sessionId) return trip;
        return new ArrayList<>();
    }
    static long[] interval(Store.Event event, List<Store.Event> events) {
        return interval(event, events, null);
    }
    private static long[] interval(Store.Event event, List<Store.Event> events, List<long[]> cachedOutages) {
        JSONObject data = event.data();
        long start = time(event);
        long end = start;
        if (event.kind.equals("throughput")) {
            start = data.optLong("startElapsedMs", start); end = data.optLong("endElapsedMs", start);
            JSONArray flows = data.optJSONArray("flows");
            long first = Long.MAX_VALUE;
            long last = Long.MIN_VALUE;
            if (flows != null) for (int i = 0; i < flows.length(); i++) {
                JSONObject flow = flows.optJSONObject(i);
                if (flow == null) continue;
                long a = flow.optLong("callStartElapsedMs", -1);
                long b = flow.optLong("callEndElapsedMs", -1);
                if (a >= 0 && b >= a) { first = Math.min(first, a); last = Math.max(last, b); }
            }
            if (first != Long.MAX_VALUE) { start = first; end = last; }
        } else if (event.kind.equals("connectivity") && isOutage(data.optString("state"))) {
            long observed = data.optLong("observationElapsedMs", time(event));
            List<long[]> eligible = cachedOutages == null ? outageIntervals(events) : cachedOutages;
            for (long[] outage : eligible) {
                if (observed >= outage[0] && observed <= outage[1]) return outage.clone();
            }
            long firstFailure = data.optLong("firstFailureElapsedMs", start);
            if (firstFailure >= 0 && firstFailure <= start) start = firstFailure;
            long expiry = observed + SessionAnalytics.connectivityValidForMs(data);
            for (Store.Event next : events) {
                if (next.sessionId != event.sessionId || time(next) <= time(event)) continue;
                end = Math.min(time(next), expiry);
                if (next.kind.equals("measurement_gap")) {
                    end = Math.min(expiry, next.data().optLong("fromElapsedMs", next.data().optLong("startElapsedMs", end)));
                    break;
                }
                if (next.kind.equals("connectivity") && !isOutage(next.data().optString("state"))) {
                    end = Math.min(expiry, next.data().optLong("outageEndElapsedMs", end)); break;
                }
                if (time(next) > expiry) break;
                if (next.kind.equals("connectivity")) expiry = next.data().optLong("observationElapsedMs", time(next))
                        + SessionAnalytics.connectivityValidForMs(next.data());
            }
        } else if (event.kind.equals("probe")) {
            start = data.optLong("attemptStartElapsedMs", start); end = data.optLong("attemptEndElapsedMs", start);
        }
        return new long[]{start, Math.max(start, end)};
    }
    private static List<long[]> outageIntervals(List<Store.Event> events) {
        return SessionAnalytics.outageIntervals(events);
    }
    private static boolean containsTime(long instant, List<long[]> intervals) {
        for (long[] interval : intervals) if (instant >= interval[0] && instant < interval[1]) return true;
        return false;
    }
    private Polyline line(int color, int width) {
        Paint paint = AndroidGraphicFactory.INSTANCE.createPaint();
        paint.setColor(color); paint.setStrokeWidth(dp(width)); paint.setStyle(Style.STROKE);
        return new Polyline(paint, AndroidGraphicFactory.INSTANCE);
    }
    private static Paint fill(int color) {
        Paint paint = AndroidGraphicFactory.INSTANCE.createPaint();
        paint.setColor(color); paint.setStyle(Style.FILL); return paint;
    }
    private static LatLong position(Store.Event event) {
        JSONObject data = event.data(); return new LatLong(data.optDouble("latitude"), data.optDouble("longitude"));
    }
    private static boolean mapPosition(JSONObject data) {
        double latitude = data.optDouble("latitude", Double.NaN);
        double longitude = data.optDouble("longitude", Double.NaN);
        return Double.isFinite(latitude) && latitude >= -90 && latitude <= 90
                && Double.isFinite(longitude) && longitude >= -180 && longitude <= 180
                && data.optLong("locationAgeMs", 0) >= 0 && data.optLong("locationAgeMs", 0) <= 3000;
    }
    static boolean matches(JSONObject data, String operator, String technology) {
        return data != null && (operator == null || SessionAnalytics.operator(data).equals(operator))
                && (technology == null || data.optString("technology", "Inconnue").equals(technology));
    }
    private static boolean isOutage(String state) { return state.equals("outage") || state.equals("no_cellular"); }
    private static long time(Store.Event event) { return event.elapsedNanos / 1000000; }
    void destroy() { map.destroyAll(); }
    static int stateColor(Context context, String state) {
        if (state.equals("online")) return context.getColor(R.color.nm_state_online);
        if (isOutage(state)) return context.getColor(R.color.nm_state_outage);
        if (state.equals("partial") || state.equals("suspected_outage")) return context.getColor(R.color.nm_state_partial);
        return context.getColor(R.color.nm_state_unknown);
    }
    private static int withAlpha(int color, int alpha) { return alpha << 24 | color & 0x00ffffff; }
    private int dp(float value) { return (int) (value * getResources().getDisplayMetrics().density + .5f); }

    static final class Timeline extends View {
        private final int teal;
        private final int blue;
        private final int purple;
        private final List<Store.Event> events;
        private final List<Store.Event> selectable = new ArrayList<>();
        private final Consumer<Store.Event> select;
        private final android.graphics.Paint paint = new android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG);
        private final long begin;
        private final long end;
        private final String operatorFilter;
        private final String technologyFilter;
        private final List<long[]> outages;
        private final List<long[]> loadIntervals;
        private final List<long[]> observedIntervals;
        private long maximumProbeGapMs = 5000;
        private Store.Event selected;
        private double maximumLatency = 1000;
        private double maximumRate = 1;
        private double minimumSignal = -150;
        private double maximumSignal = -40;
        private float touchDownX;
        private float touchDownY;

        Timeline(Context context, List<Store.Event> events, Consumer<Store.Event> select) {
            this(context, events, select, null, null);
        }
        Timeline(Context context, List<Store.Event> events, Consumer<Store.Event> select,
                 String operatorFilter, String technologyFilter) {
            super(context);
            teal = context.getColor(R.color.nm_chart_teal);
            blue = context.getColor(R.color.nm_chart_blue);
            purple = context.getColor(R.color.nm_chart_purple);
            this.events = events; this.select = select;
            outages = outageIntervals(events);
            loadIntervals = SessionAnalytics.loadIntervals(events);
            observedIntervals = SessionAnalytics.observedIntervals(events);
            this.operatorFilter = operatorFilter; this.technologyFilter = technologyFilter;
            begin = events.isEmpty() ? 0 : time(events.get(0));
            end = events.isEmpty() ? 1 : Math.max(begin + 1, time(events.get(events.size() - 1)));
            for (Store.Event event : events) {
                if (event.kind.equals("connectivity")) maximumProbeGapMs = Math.max(maximumProbeGapMs,
                        SessionAnalytics.connectivityValidForMs(event.data()));
                if (!visible(event)) continue;
                JSONObject data = event.data();
                if (event.kind.equals("probe")) maximumLatency = Math.max(maximumLatency, data.optDouble("durationMs", 0));
                if (event.kind.equals("throughput")) maximumRate = Math.max(maximumRate, data.optDouble("mbps", 0));
                if (event.kind.equals("sample")) for (String field : new String[]{"rsrp", "ssRsrp", "signalDbm"}) {
                    double value = data.optDouble(field, Double.NaN);
                    if (Double.isFinite(value)) { minimumSignal = Math.min(minimumSignal, value - 5); maximumSignal = Math.max(maximumSignal, value + 5); }
                }
                if (event.kind.equals("sample") || event.kind.equals("probe") || event.kind.equals("throughput")
                        || event.kind.equals("connectivity") || event.kind.equals("operator_change")) selectable.add(event);
            }
            maximumLatency = Math.ceil(maximumLatency / 500) * 500;
            maximumRate = Math.ceil(maximumRate * 1.1);
            setMinimumHeight(dp(420));
            setContentDescription("Chronologie synchronisée de connectivité, latence HTTPS en millisecondes, débit en Mbit par seconde et signal en dBm. Toucher une ligne sélectionne sa mesure et sa position.");
        }
        private boolean visible(Store.Event event) {
            JSONObject data = event.data();
            JSONObject context = data.optJSONObject("context");
            if (context != null) return matches(context, operatorFilter, technologyFilter);
            if (event.kind.equals("sample") || event.kind.equals("radio")) return matches(data, operatorFilter, technologyFilter);
            if (operatorFilter == null && technologyFilter == null) return true;
            Store.Event previous = null;
            for (Store.Event sample : events) {
                if (time(sample) > time(event)) break;
                if (sample.kind.equals("sample")) previous = sample;
            }
            return previous != null && time(event) - time(previous) <= 5000 && matches(previous.data(), operatorFilter, technologyFilter);
        }
        @Override protected void onDraw(Canvas canvas) {
            super.onDraw(canvas);
            canvas.drawColor(getContext().getColor(R.color.nm_surface));
            float row = (getHeight() - dp(28)) / 4f;
            title(canvas, "Connexion · vert connecté / orange partiel / rouge coupure", 0);
            drawConnectivity(canvas, dp(26), row - dp(7));
            title(canvas, "HTTPS · Google vert / Mozilla bleu / NUC violet · × échec", row);
            axis(canvas, row + dp(29), row * 2 - dp(10), 0, maximumLatency, "ms");
            drawLatency(canvas, row + dp(29), row * 2 - dp(10));
            title(canvas, "Débit moyen de phase · ↓ vert / ↑ bleu · contour partiel", row * 2);
            axis(canvas, row * 2 + dp(29), row * 3 - dp(10), 0, maximumRate, "Mbit/s");
            drawRates(canvas, row * 2 + dp(29), row * 3 - dp(10));
            title(canvas, "Signal · LTE RSRP vert / NR SS-RSRP violet / autre gris", row * 3);
            axis(canvas, row * 3 + dp(29), getHeight() - dp(30), minimumSignal, maximumSignal, "dBm");
            drawSignals(canvas, row * 3 + dp(29), getHeight() - dp(30));
            paint.setTextSize(dp(10)); paint.setColor(getContext().getColor(R.color.nm_text));
            canvas.drawText("0 min", left(), getHeight() - dp(6), paint);
            String total = String.format(Locale.FRANCE, "%.1f min", (end - begin) / 60000.0);
            canvas.drawText(total, getWidth() - dp(8) - paint.measureText(total), getHeight() - dp(6), paint);
            if (selected != null) {
                long[] bounds = interval(selected, events, outages);
                paint.setColor(withAlpha(getContext().getColor(R.color.nm_chart_blue), 30));
                canvas.drawRect(x(bounds[0]), 0, Math.max(x(bounds[0]) + dp(2), x(bounds[1])), getHeight() - dp(25), paint);
                paint.setColor(blue); paint.setStrokeWidth(dp(1));
                canvas.drawLine(x(bounds[0]), 0, x(bounds[0]), getHeight() - dp(25), paint);
            }
        }
        private void drawConnectivity(Canvas canvas, float top, float bottom) {
            Store.Event previous = null;
            for (Store.Event event : events) {
                if (!event.kind.equals("sample")) continue;
                if (previous != null && time(event) - time(previous) <= 5000 && visible(previous)) {
                    String state = containsTime(time(previous), observedIntervals) ? previous.data().optString("status", "unknown") : "unknown";
                    paint.setColor(stateColor(getContext(), containsTime(time(previous), outages) ? "outage" : state));
                    canvas.drawRect(x(time(previous)), top, x(time(event)), bottom, paint);
                }
                previous = event;
            }
            paint.setStrokeWidth(dp(1));
            for (Store.Event event : events) if (event.kind.equals("operator_change") && visible(event)) {
                paint.setColor(getContext().getColor(R.color.nm_text)); canvas.drawLine(x(time(event)), top, x(time(event)), bottom, paint);
            }
        }
        private void drawLatency(Canvas canvas, float top, float bottom) {
            Map<String, Store.Event> previous = new HashMap<>();
            for (Store.Event event : events) {
                if (!event.kind.equals("probe") || !visible(event)) continue;
                JSONObject data = event.data();
                String target = data.optString("target");
                long instant = data.optLong("attemptStartElapsedMs", time(event));
                float px = x(instant);
                float py = y(data.optDouble("durationMs", maximumLatency), 0, maximumLatency, top, bottom);
                if (data.optBoolean("cancelled")) { previous.remove(target); continue; }
                if (!data.optBoolean("success")) {
                    paint.setColor(getContext().getColor(R.color.nm_state_outage)); paint.setStrokeWidth(dp(1.5f));
                    canvas.drawLine(px - dp(3), py - dp(3), px + dp(3), py + dp(3), paint);
                    canvas.drawLine(px - dp(3), py + dp(3), px + dp(3), py - dp(3), paint);
                    previous.remove(target); continue;
                }
                paint.setColor(target.equals("google") ? teal : target.equals("mozilla") ? blue : purple);
                paint.setStrokeWidth(dp(1.4f));
                Store.Event prior = previous.get(target);
                if (prior != null) {
                    JSONObject old = prior.data();
                    long priorTime = old.optLong("attemptStartElapsedMs", time(prior));
                    if (instant - priorTime <= maximumProbeGapMs) canvas.drawLine(x(priorTime),
                            y(old.optDouble("durationMs"), 0, maximumLatency, top, bottom), px, py, paint);
                }
                canvas.drawCircle(px, py, SessionAnalytics.probeUnderLoad(data, loadIntervals) ? dp(3) : dp(2), paint);
                previous.put(target, event);
            }
        }
        private void drawRates(Canvas canvas, float top, float bottom) {
            for (Store.Event event : events) {
                if (!event.kind.equals("throughput") || !visible(event)) continue;
                JSONObject data = event.data();
                long[] bounds = interval(event, events, outages);
                paint.setColor(data.optString("direction").equals("download") ? teal : blue);
                paint.setStyle(data.optBoolean("complete") ? android.graphics.Paint.Style.FILL : android.graphics.Paint.Style.STROKE);
                paint.setStrokeWidth(dp(1.5f));
                canvas.drawRect(x(bounds[0]), y(data.optDouble("mbps", 0), 0, maximumRate, top, bottom),
                        Math.max(x(bounds[0]) + dp(2), x(bounds[1])), bottom, paint);
                paint.setStyle(android.graphics.Paint.Style.FILL);
            }
        }
        private void drawSignals(Canvas canvas, float top, float bottom) {
            for (String field : new String[]{"rsrp", "ssRsrp", "signalDbm"}) {
                Store.Event previous = null;
                for (Store.Event event : events) {
                    if (!event.kind.equals("sample")) continue;
                    JSONObject data = event.data();
                    double value = data.optDouble(field, Double.NaN);
                    boolean duplicate = field.equals("signalDbm") && (data.has("rsrp") || data.has("ssRsrp"));
                    if (!visible(event) || !Double.isFinite(value) || duplicate || data.optLong("signalAgeMs", 0) > 5000) { previous = null; continue; }
                    paint.setColor(field.equals("rsrp") ? teal : field.equals("ssRsrp") ? purple : getContext().getColor(R.color.nm_state_unknown));
                    paint.setStrokeWidth(dp(1.4f));
                    float px = x(time(event));
                    float py = y(value, minimumSignal, maximumSignal, top, bottom);
                    if (previous != null && time(event) - time(previous) <= 5000) canvas.drawLine(x(time(previous)),
                            y(previous.data().optDouble(field), minimumSignal, maximumSignal, top, bottom), px, py, paint);
                    canvas.drawCircle(px, py, dp(1.5f), paint); previous = event;
                }
            }
        }
        private void title(Canvas canvas, String value, float top) {
            paint.setColor(getContext().getColor(R.color.nm_text)); paint.setTextSize(dp(10));
            canvas.drawText(value, dp(4), top + dp(15), paint);
        }
        private void axis(Canvas canvas, float top, float bottom, double minimum, double maximum, String unit) {
            paint.setTextSize(dp(9)); paint.setColor(getContext().getColor(R.color.nm_text));
            canvas.drawText(String.format(Locale.FRANCE, "%.0f", maximum), dp(3), top + dp(7), paint);
            canvas.drawText(unit, dp(3), (top + bottom) / 2, paint);
            canvas.drawText(String.format(Locale.FRANCE, "%.0f", minimum), dp(3), bottom, paint);
            paint.setColor(getContext().getColor(R.color.nm_chart_grid)); paint.setStrokeWidth(dp(1));
            canvas.drawLine(left(), bottom, getWidth() - dp(8), bottom, paint);
        }
        private float left() { return dp(47); }
        private float x(long instant) {
            double fraction = Math.max(0, Math.min(1, (instant - begin) / (double) (end - begin)));
            return (float) (left() + (getWidth() - left() - dp(8)) * fraction);
        }
        private float y(double value, double min, double max, float top, float bottom) {
            return (float) (bottom - Math.max(0, Math.min(1, (value - min) / (max - min))) * (bottom - top));
        }
        @Override public boolean onTouchEvent(MotionEvent motion) {
            if (motion.getActionMasked() == MotionEvent.ACTION_DOWN) {
                touchDownX = motion.getX();
                touchDownY = motion.getY();
                return true;
            }
            if (motion.getActionMasked() == MotionEvent.ACTION_MOVE) {
                float horizontal = Math.abs(motion.getX() - touchDownX);
                float vertical = Math.abs(motion.getY() - touchDownY);
                if (getParent() != null) getParent().requestDisallowInterceptTouchEvent(horizontal > dp(8) && horizontal > vertical);
                return true;
            }
            if (motion.getActionMasked() == MotionEvent.ACTION_CANCEL) {
                if (getParent() != null) getParent().requestDisallowInterceptTouchEvent(false);
                return true;
            }
            if (motion.getActionMasked() != MotionEvent.ACTION_UP) return true;
            if (getParent() != null) getParent().requestDisallowInterceptTouchEvent(false);
            performClick();
            double fraction = Math.max(0, Math.min(1, (motion.getX() - left()) / Math.max(1, getWidth() - left() - dp(8))));
            long target = begin + (long) (fraction * (end - begin));
            int row = Math.max(0, Math.min(3, (int) (motion.getY() * 4 / Math.max(1, getHeight() - dp(28)))));
            String kind = row == 0 ? "connectivity" : row == 1 ? "probe" : row == 2 ? "throughput" : "sample";
            Store.Event nearest = null;
            long best = Long.MAX_VALUE;
            for (Store.Event event : selectable) {
                if (!event.kind.equals(kind)) continue;
                long[] bounds = interval(event, events, outages);
                long difference = target < bounds[0] ? bounds[0] - target : target > bounds[1] ? target - bounds[1] : 0;
                if (difference < best) { best = difference; nearest = event; }
            }
            if (nearest != null) { selected = nearest; invalidate(); select.accept(nearest); }
            return true;
        }
        @Override public boolean performClick() { super.performClick(); return true; }
        void selectEvent(Store.Event event) {
            if (!events.isEmpty() && event.sessionId == events.get(0).sessionId) {
                selected = event;
                invalidate();
            }
        }
        private int dp(float value) { return (int) (value * getResources().getDisplayMetrics().density + .5f); }
    }
}

