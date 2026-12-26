package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.annotation.SuppressLint;
import androidx.annotation.NonNull;
import android.widget.FrameLayout;
import android.graphics.Canvas;
import android.graphics.Picture;
import android.os.Handler;
import android.os.Looper;
import android.view.MotionEvent;
import android.view.View;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.LinearLayout;
import android.widget.TextView;
import org.json.JSONObject;
import org.mapsforge.core.graphics.Paint;
import org.mapsforge.core.graphics.Style;
import org.mapsforge.core.model.LatLong;
import org.mapsforge.core.model.Point;
import org.mapsforge.map.android.graphics.AndroidGraphicFactory;
import org.mapsforge.map.android.util.AndroidUtil;
import org.mapsforge.map.android.view.MapView;
import org.mapsforge.map.layer.Layer;
import org.mapsforge.map.layer.GroupLayer;
import org.mapsforge.map.layer.cache.TileCache;
import org.mapsforge.map.layer.overlay.Circle;
import org.mapsforge.map.layer.overlay.Polyline;
import org.mapsforge.map.layer.overlay.Polygon;
import org.mapsforge.map.reader.MapFile;
import org.mapsforge.map.rendertheme.internal.MapsforgeThemes;
import org.mapsforge.map.view.InputListener;
import java.io.File;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.function.Consumer;
import java.util.concurrent.Executor;
import java.util.LinkedHashMap;
import java.util.IdentityHashMap;
import java.util.Map;

import static ch.chaxiraxi.networkmapper.TripPresentation.*;

/** Route and selected measurement intervals use the recorder's monotonic clock. */
@SuppressLint("ViewConstructor") // Created in code with the trip data required for rendering.
final class TripMapPanel extends LinearLayout {
    private static final String LEGEND = "Vert · connecté    Orange · accès partiel    Rouge · coupure    Gris · inconnu";
    private final MapView map;
    private final Map<Long, TripPresentation> trips = new LinkedHashMap<>();
    private final List<Layer> selection = new ArrayList<>();
    private final GroupLayer routes = new GroupLayer();
    private final GroupLayer spatial = new GroupLayer();
    private Map<RouteSegment, Layer> routeLayers = new IdentityHashMap<>();
    private Map<String, IncidentLayer> incidentLayers = new LinkedHashMap<>();
    private final TextView detail;
    private final TextView attribution;
    private final CheckBox zones;
    private final Button recenter;
    private final boolean dark;
    private boolean following;
    private boolean waitingForFirstPosition;
    private long activeId;
    private LatLong currentPosition;
    private boolean destroyed;

    TripMapPanel(Context context, List<TripPresentation> trips, List<SessionAnalytics.SpatialCell> cells,
                 long activeId, Runnable clearSelected) {
        super(context);
        this.activeId = activeId;
        following = activeId > 0;
        setOrientation(VERTICAL);
        map = new MapView(context);
        dark = AppTheme.isDark(context);
        int mapBackground = context.getColor(R.color.nm_background);
        map.setBackgroundColor(mapBackground);
        map.getModel().displayModel.setBackgroundColor(mapBackground);
        map.getModel().displayModel.setThemeCallback(OfflineMapTheme.callback(context, dark));
        map.setClickable(true);
        map.setBuiltInZoomControls(true);
        FrameLayout mapContainer = new FrameLayout(context) {
            @Override public boolean dispatchTouchEvent(MotionEvent event) {
                if (getParent() != null) {
                    if (event.getActionMasked() == MotionEvent.ACTION_DOWN)
                        getParent().requestDisallowInterceptTouchEvent(true);
                    else if (event.getActionMasked() == MotionEvent.ACTION_UP || event.getActionMasked() == MotionEvent.ACTION_CANCEL)
                        getParent().requestDisallowInterceptTouchEvent(false);
                }
                return super.dispatchTouchEvent(event);
            }
        };
        mapContainer.addView(map, new FrameLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT));
        addView(mapContainer, new LayoutParams(LayoutParams.MATCH_PARENT, dp(340)));
        attribution = label("Chargement du fond suisse hors ligne…", 11);
        addView(attribution);
        detail = label(LEGEND, 12);
        addView(detail);
        recenter = new Button(context);
        recenter.setAllCaps(false);
        recenter.setText(R.string.map_recenter);
        recenter.setOnClickListener(view -> {
            following = true;
            clearSelected.run();
            clearSelection();
            centerOnCurrentPosition();
        });
        recenter.setVisibility(following ? VISIBLE : GONE);
        addView(recenter);
        zones = new CheckBox(context);
        zones.setText(R.string.map_incident_zones);
        zones.setTextSize(12);
        zones.setChecked(true);
        zones.setOnCheckedChangeListener((button, checked) -> {
            spatial.setVisible(checked);
            map.getLayerManager().redrawLayers();
        });
        addView(zones);
        map.getLayerManager().getLayers().add(spatial, false);
        map.getLayerManager().getLayers().add(routes, false);
        map.addInputListener(new InputListener() {
            @Override public void onMoveEvent() { suspendFollowing(); }
            @Override public void onZoomEvent() { waitingForFirstPosition = false; }
        });
        Position first = null;
        for (TripPresentation trip : trips) {
            if (following && trip.chart.sessionId == activeId) {
                first = trip.latestPosition;
                break;
            }
            if (!following && !trip.positions.isEmpty()) {
                first = trip.positions.get(0);
                break;
            }
        }
        map.setCenter(first == null ? new LatLong(46.8, 8.2) : position(first));
        map.setZoomLevel((byte) (first == null ? 8 : 12));
        waitingForFirstPosition = following && first == null;
        update(trips, cells, activeId);
    }

    void update(List<TripPresentation> prepared, List<SessionAnalytics.SpatialCell> cells, long recordingId) {
        trips.clear();
        List<Layer> paths = new ArrayList<>();
        Map<RouteSegment, Layer> retained = new IdentityHashMap<>();
        int[] colors = palette(getContext());
        for (TripPresentation trip : prepared) {
            trips.put(trip.chart.sessionId, trip);
            for (RouteSegment segment : trip.route) {
                Layer layer = routeLayers.get(segment);
                if (layer == null) {
                    Polyline path = line(colors[segment.color], 4);
                    path.setPoints(points(trip.positions, segment.first, segment.last + 1));
                    layer = path;
                }
                retained.put(segment, layer);
                paths.add(layer);
            }
        }
        routeLayers = retained;
        replaceLayers(routes, paths);
        updateSpatialIncidents(cells);
        activeId = recordingId;
        recenter.setVisibility(activeId > 0 ? VISIBLE : GONE);
        TripPresentation active = trips.get(activeId);
        if (active == null) following = false;
        else {
            LatLong latest = active.latestPosition == null ? null : position(active.latestPosition);
            recenter.setEnabled(latest != null);
            if (latest != null && !latest.equals(currentPosition)) {
                currentPosition = latest;
                if (following) centerOnCurrentPosition();
            }
        }
        map.getLayerManager().redrawLayers();
    }

    private void centerOnCurrentPosition() {
        if (currentPosition == null) return;
        map.setCenter(currentPosition);
        if (waitingForFirstPosition) map.setZoomLevel((byte) 12);
        waitingForFirstPosition = false;
    }

    private void suspendFollowing() {
        following = false;
        waitingForFirstPosition = false;
    }

    private void replaceLayers(GroupLayer group, List<Layer> layers) {
        synchronized (group) {
            group.layers.clear();
            group.layers.addAll(layers);
            group.setDisplayModel(map.getModel().displayModel);
        }
    }

    void loadBackground(File countryMap, Executor worker) {
        Context context = getContext().getApplicationContext();
        Handler ui = new Handler(Looper.getMainLooper());
        int tileSize = map.getModel().displayModel.getTileSize();
        double overdraw = map.getModel().frameBufferModel.getOverdrawFactor();
        worker.execute(() -> {
            if (!countryMap.isFile()) {
                ui.post(() -> {
                    if (!destroyed) attribution.setText(R.string.map_missing);
                });
                return;
            }
            MapFile file;
            try {
                file = new MapFile(countryMap);
            } catch (Exception error) {
                ui.post(() -> { if (!destroyed) attribution.setText(getContext().getString(R.string.map_unreadable, error.getMessage())); });
                return;
            }
            TileCache cache;
            try {
                cache = AndroidUtil.createTileCache(context, OfflineMapTheme.cacheKey(dark), tileSize, 1f, overdraw);
            } catch (Exception error) {
                file.close();
                ui.post(() -> { if (!destroyed) attribution.setText(getContext().getString(R.string.map_unreadable, error.getMessage())); });
                return;
            }
            ui.post(() -> {
                if (destroyed) {
                    file.close();
                    cache.destroy();
                    return;
                }
                try {
                    map.getLayerManager().getLayers().add(0, AndroidUtil.createTileRendererLayer(cache,
                            map.getModel().mapViewPosition, file, MapsforgeThemes.DEFAULT));
                    attribution.setText(R.string.map_attribution);
                } catch (Exception error) {
                    file.close();
                    cache.destroy();
                    attribution.setText(getContext().getString(R.string.map_unreadable, error.getMessage()));
                }
            });
        });
    }

    private TextView label(String value, int size) {
        TextView view = new TextView(getContext());
        view.setText(value); view.setTextSize(size);
        view.setPadding(dp(8), dp(5), dp(8), dp(5));
        view.setTextColor(getContext().getColor(R.color.nm_text));
        return view;
    }
    private void updateSpatialIncidents(List<SessionAnalytics.SpatialCell> cells) {
        Map<String, IncidentLayer> retained = new LinkedHashMap<>();
        for (SessionAnalytics.SpatialCell cell : cells) {
            if (cell.incidentVisits == 0) continue;
            IncidentLayer previous = incidentLayers.get(cell.key);
            if (previous != null && previous.sameCell(cell)) retained.put(cell.key, previous);
            else retained.put(cell.key, new IncidentLayer(cell));
        }
        incidentLayers = retained;
        replaceLayers(spatial, new ArrayList<>(retained.values()));
        zones.setVisibility(retained.isEmpty() ? GONE : VISIBLE);
    }

    private final class IncidentLayer extends Polygon {
        private final SessionAnalytics.SpatialCell cell;
        private final double halfLatitude = Math.toDegrees(125 / 6371000.0);
        private final double halfLongitude = halfLatitude / Math.cos(Math.toRadians(46.8));

        IncidentLayer(SessionAnalytics.SpatialCell cell) {
            super(null, null, AndroidGraphicFactory.INSTANCE);
            this.cell = cell;
            int alpha = 35 + (int) (115.0 * cell.incidentVisits / Math.max(1, cell.visits));
            setPaintFill(fill(withAlpha(getContext().getColor(R.color.nm_state_outage), alpha)));
            addPoint(new LatLong(cell.latitude - halfLatitude, cell.longitude - halfLongitude));
            addPoint(new LatLong(cell.latitude - halfLatitude, cell.longitude + halfLongitude));
            addPoint(new LatLong(cell.latitude + halfLatitude, cell.longitude + halfLongitude));
            addPoint(new LatLong(cell.latitude + halfLatitude, cell.longitude - halfLongitude));
        }

        boolean sameCell(SessionAnalytics.SpatialCell next) {
            return cell.incidentVisits == next.incidentVisits && cell.visits == next.visits
                    && cell.observedMs == next.observedMs && cell.outageMs == next.outageMs;
        }

        @Override public boolean onTap(LatLong tapped, Point layerXY, Point tapXY) {
            if (!zones.isChecked() || Math.abs(tapped.latitude - cell.latitude) > halfLatitude
                    || Math.abs(tapped.longitude - cell.longitude) > halfLongitude) return false;
            detail.setText(String.format(Locale.FRANCE,
                    "Zone de 250 m · %d passage(s), %d avec incident · %s de coupure sur %s observées",
                    cell.visits, cell.incidentVisits, SessionAnalytics.duration(cell.outageMs),
                    SessionAnalytics.duration(cell.observedMs)));
            return true;
        }
    }
    void select(Selection event) {
        suspendFollowing();
        renderSelection(event, true);
    }

    void clearSelection() { renderSelection(null, false); }

    void renderSelection(Selection event, boolean focus) {
        map.getLayerManager().getLayers().removeAll(selection, false);
        selection.clear();
        if (event == null) {
            detail.setText(LEGEND);
            map.getLayerManager().redrawLayers();
            return;
        }
        TripPresentation trip = trips.get(event.sessionId);
        if (trip == null) return;
        List<Position> positions = trip.positions;
        int first = lowerBound(positions, event.start);
        int after = event.end == Long.MAX_VALUE ? positions.size() : lowerBound(positions, event.end + 1);
        if (event.extended) {
            for (int start = first; start < after; ) {
                int end = start + 1;
                while (end < after && positions.get(end).run == positions.get(start).run) end++;
                Polyline highlight = line(getContext().getColor(R.color.nm_chart_blue), 8);
                highlight.setPoints(points(positions, start, end));
                selection.add(highlight);
                start = end;
            }
        }
        Position nearest = first == 0 ? null : positions.get(lowerBound(positions, positions.get(first - 1).time));
        if (first < positions.size() && (nearest == null
                || positions.get(first).time - event.start < event.start - nearest.time)) nearest = positions.get(first);
        if (nearest != null && Math.abs(nearest.time - event.start) > 3000) nearest = null;
        if (nearest == null && first < after) nearest = positions.get(first);
        String title = event.kind.equals("throughput") ? "Fenêtre de débit" : event.extended ? "Coupure" : "Instant sélectionné";
        detail.setText(nearest == null
                ? getContext().getString(R.string.map_selection_no_position, title, SessionAnalytics.duration(event.end - event.start))
                : getContext().getString(R.string.map_selection_position, title, SessionAnalytics.duration(event.end - event.start), Math.round(nearest.accuracy)));
        if (nearest != null) {
            addSelectionCircle(nearest, withAlpha(getContext().getColor(R.color.nm_chart_blue), 150));
            if (focus) map.setCenter(position(nearest));
            if (after - first > 1) addSelectionCircle(positions.get(after - 1), withAlpha(getContext().getColor(R.color.nm_chart_purple), 150));
        }
        map.getLayerManager().getLayers().addAll(selection);
        map.getLayerManager().redrawLayers();
    }

    private static int lowerBound(List<Position> positions, long time) {
        int low = 0, high = positions.size();
        while (low < high) {
            int mid = (low + high) >>> 1;
            if (positions.get(mid).time < time) low = mid + 1;
            else high = mid;
        }
        return low;
    }

    private void addSelectionCircle(Position point, int color) {
        float radius = Double.isNaN(point.accuracy) ? 15 : Math.max(15, (float) point.accuracy);
        selection.add(new Circle(position(point), radius, fill(color), null));
    }

    private static List<LatLong> points(List<Position> positions, int first, int end) {
        List<LatLong> points = new ArrayList<>(end - first);
        for (int i = first; i < end; i++) points.add(position(positions.get(i)));
        return points;
    }

    static long[] interval(Store.Event event, List<Store.Event> events) {
        SessionAnalytics.Input input = new SessionAnalytics.Input(events);
        SessionAnalytics analytics = new SessionAnalytics(input, 0, null, null);
        return TripPresentation.interval(new SessionAnalytics.Observation(event), input.ordered, analytics.outageIntervals());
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
    private static LatLong position(Position point) { return new LatLong(point.latitude, point.longitude); }

    static boolean matches(JSONObject data, String operator, String technology) {
        return TripPresentation.matches(data, operator, technology);
    }

    void destroy() {
        destroyed = true;
        map.destroyAll();
    }

    private static int[] palette(Context context) {
        return new int[]{context.getColor(R.color.nm_state_unknown), context.getColor(R.color.nm_state_online),
                context.getColor(R.color.nm_state_partial), context.getColor(R.color.nm_state_outage),
                context.getColor(R.color.nm_chart_teal), context.getColor(R.color.nm_chart_blue),
                context.getColor(R.color.nm_chart_purple), context.getColor(R.color.nm_text)};
    }

    private static int withAlpha(int color, int alpha) { return alpha << 24 | color & 0x00ffffff; }
    private int dp(float value) { return (int) (value * getResources().getDisplayMetrics().density + .5f); }

    @SuppressLint("ViewConstructor") // Created in code with a chart and selection callback.
    static final class Timeline extends View {
        private Chart chart;
        private final int[] colors;
        private final Consumer<Selection> select;
        private final android.graphics.Paint paint = new android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG);
        private Picture drawing;
        private Selection selected;
        private float touchDownX;
        private float touchDownY;

        Timeline(Context context, Chart chart, Consumer<Selection> select) {
            super(context);
            this.chart = chart;
            this.select = select;
            colors = palette(context);
            setMinimumHeight(dp(420));
            setContentDescription("Chronologie synchronisée de connectivité, latence HTTPS en millisecondes, débit en Mbit par seconde et signal en dBm. Toucher une ligne sélectionne sa mesure et sa position.");
        }

        @Override protected void onSizeChanged(int width, int height, int oldWidth, int oldHeight) {
            super.onSizeChanged(width, height, oldWidth, oldHeight);
            drawing = null;
        }

        @Override protected void onDraw(@NonNull Canvas canvas) {
            super.onDraw(canvas);
            if (getWidth() <= 0 || getHeight() <= 0) return;
            if (drawing == null) {
                long started = android.os.SystemClock.elapsedRealtime();
                drawing = new Picture();
                drawChart(drawing.beginRecording(getWidth(), getHeight()));
                drawing.endRecording();
                android.util.Log.d("TripDetail", "timeline_draw=" + (android.os.SystemClock.elapsedRealtime() - started) + "ms");
            }
            canvas.drawPicture(drawing);
            if (selected != null) {
                paint.setColor(withAlpha(colors[BLUE], 30));
                canvas.drawRect(x(selected.start), 0, Math.max(x(selected.start) + dp(2), x(selected.end)), getHeight() - dp(25), paint);
                paint.setColor(colors[BLUE]); paint.setStrokeWidth(dp(1));
                canvas.drawLine(x(selected.start), 0, x(selected.start), getHeight() - dp(25), paint);
            }
        }

        private void drawChart(Canvas canvas) {
            canvas.drawColor(getContext().getColor(R.color.nm_surface));
            float row = (getHeight() - dp(28)) / 4f;
            float[] top = {dp(26), row + dp(29), row * 2 + dp(29), row * 3 + dp(29)};
            float[] bottom = {row - dp(7), row * 2 - dp(10), row * 3 - dp(10), getHeight() - dp(30)};
            title(canvas, "Connexion · vert connecté / orange partiel / rouge coupure", 0);
            title(canvas, "HTTPS · Google vert / Mozilla bleu / NUC violet · × échec", row);
            axis(canvas, top[LATENCY], bottom[LATENCY], 0, chart.maximum[LATENCY], "ms");
            title(canvas, "Débit moyen de phase · ↓ vert / ↑ bleu · contour partiel", row * 2);
            axis(canvas, top[RATE], bottom[RATE], 0, chart.maximum[RATE], "Mbit/s");
            title(canvas, "Signal · LTE RSRP vert / NR SS-RSRP violet / autre gris", row * 3);
            axis(canvas, top[SIGNAL], bottom[SIGNAL], chart.minimum[SIGNAL], chart.maximum[SIGNAL], "dBm");
            for (Mark mark : chart.marks) if (mark.shape != MARKER) drawMark(canvas, mark, top[mark.row], bottom[mark.row]);
            for (Mark mark : chart.marks) if (mark.shape == MARKER) drawMark(canvas, mark, top[mark.row], bottom[mark.row]);
            paint.setTextSize(dp(10)); paint.setColor(colors[TEXT]);
            canvas.drawText("0 min", left(), getHeight() - dp(6), paint);
            String total = String.format(Locale.FRANCE, "%.1f min", (chart.end - chart.begin) / 60000.0);
            canvas.drawText(total, getWidth() - dp(8) - paint.measureText(total), getHeight() - dp(6), paint);
        }

        private void drawMark(Canvas canvas, Mark mark, float top, float bottom) {
            paint.setColor(colors[mark.color]);
            float x = x(mark.start);
            double min = chart.minimum[mark.row], max = chart.maximum[mark.row];
            float y = y(mark.from, min, max, top, bottom);
            switch (mark.shape) {
                case BAND:
                    canvas.drawRect(x, top, x(mark.end), bottom, paint);
                    break;
                case MARKER:
                    paint.setStrokeWidth(dp(1));
                    canvas.drawLine(x, top, x, bottom, paint);
                    break;
                case LINE:
                    paint.setStrokeWidth(dp(1.4f));
                    canvas.drawLine(x, y, x(mark.end), y(mark.to, min, max, top, bottom), paint);
                    break;
                case DOT:
                    canvas.drawCircle(x, y, dp(mark.row == SIGNAL ? 1.5f : mark.size), paint);
                    break;
                case CROSS:
                    float size = dp(mark.size);
                    paint.setStrokeWidth(dp(1.5f));
                    canvas.drawLine(x - size, y - size, x + size, y + size, paint);
                    canvas.drawLine(x - size, y + size, x + size, y - size, paint);
                    break;
                case BAR:
                    paint.setStyle(mark.size == 1 ? android.graphics.Paint.Style.FILL : android.graphics.Paint.Style.STROKE);
                    paint.setStrokeWidth(dp(1.5f));
                    canvas.drawRect(x, y, Math.max(x + dp(2), x(mark.end)), bottom, paint);
                    paint.setStyle(android.graphics.Paint.Style.FILL);
                    break;
                default:
                    break;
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
            double fraction = Math.max(0, Math.min(1, (instant - chart.begin) / (double) (chart.end - chart.begin)));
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
            long target = chart.begin + (long) (fraction * (chart.end - chart.begin));
            int row = Math.max(0, Math.min(3, (int) (motion.getY() * 4 / Math.max(1, getHeight() - dp(28)))));
            Selection nearest = chart.nearest(row, target);
            if (nearest != null) select.accept(nearest);
            return true;
        }
        @Override public boolean performClick() { super.performClick(); return true; }
        void update(Chart chart) {
            if (this.chart == chart) return;
            this.chart = chart;
            drawing = null;
            invalidate();
        }

        void selectEvent(Selection event) {
            Selection next = event != null && event.sessionId == chart.sessionId ? event : null;
            if (next == selected) return;
            selected = next;
            invalidate();
        }
        private int dp(float value) { return (int) (value * getResources().getDisplayMetrics().density + .5f); }
    }
}

