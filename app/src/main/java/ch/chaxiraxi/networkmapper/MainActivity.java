package ch.chaxiraxi.networkmapper;

import android.Manifest;
import androidx.appcompat.app.AlertDialog;
import androidx.activity.result.ActivityResultLauncher;
import androidx.activity.result.contract.ActivityResultContracts;
import androidx.annotation.NonNull;
import android.content.Intent;
import android.content.Context;
import android.content.pm.PackageManager;
import android.graphics.drawable.GradientDrawable;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.PowerManager;
import android.provider.Settings;
import android.text.InputType;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.content.res.ColorStateList;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.ScrollView;
import android.widget.Spinner;
import android.widget.ArrayAdapter;
import android.widget.AdapterView;
import android.widget.TextView;
import androidx.appcompat.app.AppCompatActivity;
import org.json.JSONObject;
import org.mapsforge.map.android.graphics.AndroidGraphicFactory;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Date;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.CancellationException;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicLong;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;
import okhttp3.OkHttpClient;
import okhttp3.Call;
import okhttp3.Request;
import okhttp3.Response;

public final class MainActivity extends AppCompatActivity {
    private static final int PERMISSIONS = 10;
    private final ExecutorService io = Executors.newSingleThreadExecutor();
    private final ExecutorService tripWorker = Executors.newSingleThreadExecutor();
    private final ExecutorService mapWorker = Executors.newSingleThreadExecutor();
    private Future<?> tripTask;
    private long[] detailIds = new long[0];
    private String detailOperator;
    private String detailTechnology;
    private TripPresentation.Selection selectedObservation;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private final SimpleDateFormat date = new SimpleDateFormat("dd MMM yyyy · HH:mm:ss", Locale.FRANCE);
    private LinearLayout body;
    private Store store;
    private ch.chaxiraxi.networkmapper.Settings settings;
    private TextView live;
    private TextView cadenceDescription;
    private ScrollView scroll;
    private String page = "record";
    private final AtomicLong pageGeneration = new AtomicLong();
    private TripMapPanel map;
    private final List<TripMapPanel.Timeline> timelines = new ArrayList<>();
    private MapTransfer mapTransfer;
    private TextView mapProgressText;
    private ProgressBar mapProgress;
    private Button transferPauseButton;
    private Button transferResumeButton;
    private final MapTransfer.Listener transferListener = this::renderTransferProgress;
    private Store.Session liveSession;
    private volatile boolean ready;
    private volatile boolean destroyed;
    private NucCheck verification;
    private long[] exportSessionIds = new long[0];
    private final ActivityResultLauncher<String[]> importMap = registerForActivityResult(
            new ActivityResultContracts.OpenDocument() {
                @NonNull @Override public Intent createIntent(@NonNull Context context, @NonNull String[] input) {
                    return super.createIntent(context, input).addCategory(Intent.CATEGORY_OPENABLE);
                }
            }, uri -> { if (uri != null) prepareMap(uri); });
    private final ActivityResultLauncher<String> exportDocument = registerForActivityResult(
            new ActivityResultContracts.CreateDocument("application/zip") {
                @NonNull @Override public Intent createIntent(@NonNull Context context, @NonNull String input) {
                    return super.createIntent(context, input).addCategory(Intent.CATEGORY_OPENABLE);
                }
            }, uri -> { if (uri != null) exportTo(uri); });
    private String restoredPage = "record";
    private boolean historySelectionMode;
    private final Set<Long> selectedHistoryIds = new LinkedHashSet<>();
    private final Runnable refresh = new Runnable() {
        @Override public void run() {
            if (page.equals("record")) refreshLive();
            handler.postDelayed(this, 2000);
        }
    };

    @Override public void onCreate(Bundle saved) {
        AppTheme.applySaved(this);
        super.onCreate(saved);
        AndroidGraphicFactory.createInstance(getApplication());
        store = Store.get(this);
        settings = new ch.chaxiraxi.networkmapper.Settings(this);
        mapTransfer = MapTransfer.get(this);
        if (saved != null) {
            long[] savedSelection = saved.getLongArray("exportSessions");
            if (savedSelection != null) exportSessionIds = savedSelection;
            restoredPage = saved.getString("page", "record");
            long[] savedDetails = saved.getLongArray("details");
            if (savedDetails != null) detailIds = savedDetails;
            detailOperator = saved.getString("detailOperator");
            detailTechnology = saved.getString("detailTechnology");
            historySelectionMode = saved.getBoolean("historySelectionMode");
            long[] selected = saved.getLongArray("selectedHistoryIds");
            if (selected != null) for (long id : selected) selectedHistoryIds.add(id);
        }
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackgroundColor(getColor(R.color.nm_background));
        root.setOnApplyWindowInsetsListener((view, insets) -> {
            android.graphics.Insets bars = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
            view.setPadding(bars.left, bars.top, bars.right, bars.bottom);
            return insets;
        });
        TextView title = text("Network Mapper", 26);
        title.setTextColor(getColor(R.color.nm_primary));
        title.setPadding(dp(20), dp(18), dp(20), dp(8));
        root.addView(title);
        LinearLayout navigation = new LinearLayout(this);
        navigation.setPadding(dp(6), 0, dp(6), 0);
        String[] labels = {"Enregistrer", "Trajets", "Comparer", "Réglages"};
        Runnable[] actions = {this::recordPage, this::historyPage, this::comparePicker, this::settingsPage};
        for (int i = 0; i < labels.length; i++) {
            Button button = new Button(this);
            button.setText(labels[i]);
            button.setTextSize(10);
            button.setAllCaps(false);
            button.setBackgroundTintList(ColorStateList.valueOf(getColor(R.color.nm_secondary_surface)));
            button.setTextColor(getColor(R.color.nm_on_secondary));
            final Runnable action = actions[i];
            button.setOnClickListener(v -> action.run());
            navigation.addView(button, new LinearLayout.LayoutParams(0, dp(50), 1));
        }
        root.addView(navigation);
        scroll = new ScrollView(this);
        scroll.setDescendantFocusability(ViewGroup.FOCUS_BEFORE_DESCENDANTS);
        scroll.setFocusableInTouchMode(true);
        body = new LinearLayout(this);
        body.setOrientation(LinearLayout.VERTICAL);
        body.setPadding(dp(18), dp(14), dp(18), dp(24));
        scroll.addView(body);
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        setContentView(root);
        int lightBars = WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS | WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;
        WindowInsetsController controller = getWindow().getInsetsController();
        if (controller != null) controller.setSystemBarsAppearance(AppTheme.isDark(this) ? 0 : lightBars, lightBars);
        if (getSupportActionBar() != null) getSupportActionBar().hide();
        io.execute(() -> {
            if (!RecordingService.isRunning()) store.recoverInterrupted();
            ready = true;
            postUi(() -> {
                if (restoredPage.equals("map-download")) mapTransferPage();
                else if (restoredPage.equals("settings")) settingsPage();
                else if (restoredPage.equals("history")) historyPage();
                else if (restoredPage.equals("compare")) comparePicker();
                else if (restoredPage.equals("details") && detailIds.length > 0) {
                    showDetails(detailIds, detailOperator, detailTechnology);
                }
                else recordPage();
            });
        });
    }

    @Override protected void onResume() {
        super.onResume();
        mapTransfer.listen(transferListener);
        handler.removeCallbacks(refresh);
        handler.post(refresh);
    }
    @Override protected void onPause() {
        mapTransfer.detach(transferListener);
        handler.removeCallbacks(refresh);
        super.onPause();
    }
    @Override protected void onSaveInstanceState(Bundle state) {
        state.putLongArray("exportSessions", exportSessionIds);
        state.putString("page", page);
        state.putLongArray("details", detailIds);
        state.putString("detailOperator", detailOperator);
        state.putString("detailTechnology", detailTechnology);
        state.putBoolean("historySelectionMode", historySelectionMode);
        long[] selected = new long[selectedHistoryIds.size()];
        int index = 0;
        for (long id : selectedHistoryIds) selected[index++] = id;
        state.putLongArray("selectedHistoryIds", selected);
        super.onSaveInstanceState(state);
    }
    @Override protected void onDestroy() {
        destroyed = true;
        handler.removeCallbacksAndMessages(null);
        mapTransfer.detach(transferListener);
        cancelVerification();
        if (map != null) map.destroy();
        tripWorker.shutdownNow();
        mapWorker.shutdown();
        io.shutdown();
        super.onDestroy();
    }

    private void clear(String next) {
        pageGeneration.incrementAndGet();
        if (tripTask != null) {
            tripTask.cancel(true);
            tripTask = null;
        }
        selectedObservation = null;
        page = next;
        if (map != null) { map.destroy(); map = null; }
        body.removeAllViews();
        timelines.clear();
        mapProgressText = null;
        mapProgress = null;
        transferPauseButton = null;
        transferResumeButton = null;
        resetScroll();
    }
    private void resetScroll() {
        long generation = pageGeneration.get();
        scroll.requestFocus();
        scroll.post(() -> { if (!destroyed && generation == pageGeneration.get()) scroll.scrollTo(0, 0); });
    }
    private TextView text(String value, int size) {
        TextView view = new TextView(this);
        view.setText(value);
        view.setTextSize(size);
        view.setTextColor(getColor(R.color.nm_text));
        view.setPadding(0, dp(5), 0, dp(8));
        view.setTextIsSelectable(true);
        return view;
    }
    private void heading(String value) { body.addView(text(value, 23)); }
    private void paragraph(String value) { body.addView(text(value, 15)); }
    private Button button(String label, Runnable action) {
        Button button = createButton(label, action);
        body.addView(button, new LinearLayout.LayoutParams(-1, -2));
        return button;
    }
    private Button createButton(String label, Runnable action) {
        Button button = new Button(this);
        button.setText(label);
        button.setAllCaps(false);
        boolean primary = label.startsWith("Démarrer") || label.startsWith("Enregistrer les") || label.startsWith("Afficher la") || label.startsWith("Télécharger");
        button.setBackgroundTintList(ColorStateList.valueOf(getColor(primary ? R.color.nm_primary : R.color.nm_secondary_surface)));
        button.setTextColor(getColor(primary ? R.color.nm_on_primary : R.color.nm_on_secondary));
        button.setOnClickListener(v -> action.run());
        return button;
    }
    private EditText input() {
        EditText input = new EditText(this);
        input.setTextColor(getColor(R.color.nm_text));
        input.setHintTextColor(getColor(R.color.nm_text));
        GradientDrawable background = new GradientDrawable();
        background.setColor(getColor(R.color.nm_surface));
        background.setCornerRadius(dp(8));
        background.setStroke(dp(1), getColor(R.color.nm_outline));
        input.setBackground(background);
        input.setPadding(dp(12), dp(12), dp(12), dp(12));
        return input;
    }
    private int dp(float value) { return (int) (value * getResources().getDisplayMetrics().density + .5f); }
    private void message(String title, String content) {
        if (!destroyed && !isFinishing()) new AlertDialog.Builder(this).setTitle(title).setMessage(content).setPositiveButton("Fermer", null).show();
    }
    private void error(Exception error) { handler.post(() -> message("Action interrompue", error.getMessage() == null ? error.toString() : error.getMessage())); }
    private void postUi(Runnable action) { handler.post(() -> { if (!destroyed) action.run(); }); }

    private void recordPage() {
        clear("record");
        heading("Mesurer le réseau mobile");
        cadenceDescription = text("Lecture du profil de mesure…", 15);
        body.addView(cadenceDescription);
        live = text("Lecture de la session…", 17);
        live.setPadding(dp(14), dp(14), dp(14), dp(14));
        live.setBackgroundColor(getColor(R.color.nm_surface));
        body.addView(live);
        button("Démarrer l’enregistrement", this::requestRecording);
        button("Arrêter l’enregistrement", () -> {
            startService(new Intent(this, RecordingService.class).setAction(RecordingService.ACTION_STOP));
            handler.postDelayed(this::refreshLive, 700);
        });
        PowerManager power = (PowerManager) getSystemService(POWER_SERVICE);
        if (!power.isIgnoringBatteryOptimizations(getPackageName())) {
            paragraph("Pour la mesure écran verrouillé, autorise l’activité en arrière-plan dans les réglages de batterie du téléphone.");
            button("Réglages de batterie", () -> startActivity(new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)));
        }
        refreshLive();
        resetScroll();
    }

    private void refreshLive() {
        if (destroyed || io.isShutdown()) return;
        io.execute(() -> {
            long active = store.activeSessionId();
            List<Store.Event> events = active == 0 ? Collections.emptyList() : store.recentEvents(active, 500);
            StringBuilder value = new StringBuilder(active == 0 ? "Prêt à enregistrer" : "Enregistrement en cours · session " + active);
            JSONObject sample = null;
            JSONObject probe = null;
            JSONObject speed = null;
            JSONObject nuc = null;
            long probeInterval = settings.probeIntervalMs();
            long speedInterval = settings.speedIntervalMs();
            for (int i = events.size() - 1; i >= 0; i--) {
                Store.Event item = events.get(i);
                if (sample == null && item.kind.equals("sample")) sample = item.data();
                if (probe == null && item.kind.equals("probe")) probe = item.data();
                if (speed == null && item.kind.equals("throughput")) speed = item.data();
                if (nuc == null && item.kind.equals("nuc_state")) nuc = item.data();
                if (sample != null && probe != null && speed != null && nuc != null) break;
            }
            if (active != 0) {
                if (liveSession == null || liveSession.id != active) liveSession = store.session(active);
                if (liveSession != null) {
                    long elapsedStart = 0;
                    try { elapsedStart = new JSONObject(liveSession.profile).optLong("startedElapsedNanos", 0); }
                    catch (org.json.JSONException ignored) { }
                    try {
                        JSONObject profile = new JSONObject(liveSession.profile);
                        probeInterval = profile.optLong("probeMs", probeInterval);
                        speedInterval = profile.optLong("speedMs", speedInterval);
                    } catch (org.json.JSONException ignored) { }
                    if (elapsedStart > 0) value.append("\n").append(SessionAnalytics.duration(
                            (android.os.SystemClock.elapsedRealtimeNanos() - elapsedStart) / 1000000));
                }
            } else liveSession = null;
            if (sample != null) {
                value.append("\n\n").append(SessionAnalytics.operator(sample)).append("\n").append(sample.optString("technology", "Radio inconnue"));
                if (sample.has("signalDbm")) value.append(" · ").append(sample.optInt("signalDbm")).append(" dBm");
                if (sample.has("latitude")) value.append(String.format(Locale.FRANCE, "\nGPS %.5f, %.5f · ±%.0f m", sample.optDouble("latitude"), sample.optDouble("longitude"), sample.optDouble("accuracy")));
                else value.append("\nPosition en attente");
            }
            if (probe != null) value.append("\nDernière sonde ").append(probe.optString("target")).append(" · ").append(probe.optBoolean("success") ? SessionAnalytics.ms(probe.optDouble("durationMs")) : probe.optString("error", "échec"));
            if (speed != null) value.append("\nDernier débit ").append(speed.optString("direction").equals("download") ? "↓ " : "↑ ").append(SessionAnalytics.rate(speed.optDouble("mbps", Double.NaN))).append(speed.optBoolean("complete") ? "" : " · partiel");
            value.append("\n\n").append(RecordingService.statusText == null ? "" : RecordingService.statusText);
            if (settings.baseUrl().isEmpty()) value.append("\nNUC à configurer dans Réglages");
            else if (nuc != null) value.append("\nNUC · ").append(nuc.optString("state")).append(" ").append(nuc.optString("detail"));
            String cadence = (active == 0 ? "Prochaine session" : "Profil de cette session") + " · GPS et contexte radio chaque seconde. Sondes HTTPS toutes les "
                    + probeInterval / 1000 + " s. Tests de débit toutes les " + speedInterval / 1000 + " s lorsque le NUC est prêt.";
            postUi(() -> {
                if (page.equals("record") && live != null) {
                    live.setText(value.toString());
                    cadenceDescription.setText(cadence);
                }
            });
        });
    }

    private void requestRecording() {
        if (!ready) { message("Préparation en cours", "L’historique est en cours de récupération."); return; }
        if (mapTransfer.isBusy()) { message("Carte en cours de préparation", "Suspends le transfert de carte ou attends sa fin avant de lancer une session."); return; }
        List<String> missing = new ArrayList<>();
        String[] requested = {Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION,
                Manifest.permission.READ_PHONE_STATE, Manifest.permission.POST_NOTIFICATIONS};
        for (String permission : requested) if (checkSelfPermission(permission) != PackageManager.PERMISSION_GRANTED) missing.add(permission);
        if (!missing.isEmpty()) requestPermissions(missing.toArray(new String[0]), PERMISSIONS);
        else beginRecording();
    }
    @Override public void onRequestPermissionsResult(int code, @NonNull String[] permissions, @NonNull int[] results) {
        super.onRequestPermissionsResult(code, permissions, results);
        if (code == PERMISSIONS) beginRecording();
    }
    private void beginRecording() {
        if (checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) != PackageManager.PERMISSION_GRANTED
                && checkSelfPermission(Manifest.permission.ACCESS_COARSE_LOCATION) != PackageManager.PERMISSION_GRANTED) {
            message("Localisation requise", "Autorise la localisation dans les réglages de l’application pour démarrer le service de trajet.");
            button("Permissions de l’application", () -> startActivity(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:" + getPackageName()))));
            return;
        }
        try {
            RecordingService.starting = true;
            startForegroundService(new Intent(this, RecordingService.class).setAction(RecordingService.ACTION_START));
            handler.postDelayed(this::refreshLive, 700);
        } catch (Exception error) { RecordingService.starting = false; error(error); }
    }

    private void historyPage() {
        clear("history");
        long generation = pageGeneration.get();
        heading("Tes trajets");
        io.execute(() -> {
            List<Store.Session> sessions = store.sessions();
            postUi(() -> {
                if (generation != pageGeneration.get()) return;
                Set<Long> eligible = new LinkedHashSet<>();
                for (Store.Session session : sessions) if (!session.status.equals("active")) eligible.add(session.id);
                selectedHistoryIds.retainAll(eligible);
                if (sessions.isEmpty()) {
                    historySelectionMode = false;
                    paragraph("Les sessions enregistrées apparaîtront ici.");
                } else if (historySelectionMode) {
                    renderHistorySelection(sessions, eligible);
                } else {
                    button("Sélectionner des trajets", () -> {
                        historySelectionMode = true;
                        historyPage();
                    }).setEnabled(!eligible.isEmpty());
                    for (Store.Session session : sessions) {
                        Button row = button(sessionLabel(session), () -> loadDetails(Collections.singletonList(session)));
                        row.setTag(session.id);
                        row.setOnLongClickListener(view -> {
                            if (session.status.equals("active")) return false;
                            selectedHistoryIds.add(session.id);
                            historySelectionMode = true;
                            historyPage();
                            return true;
                        });
                    }
                }
                resetScroll();
            });
        });
    }

    private void renderHistorySelection(List<Store.Session> sessions, Set<Long> eligible) {
        CheckBox selectAll = new CheckBox(this);
        selectAll.setText(R.string.select_all);
        selectAll.setTextColor(getColor(R.color.nm_text));
        selectAll.setEnabled(!eligible.isEmpty());
        body.addView(selectAll);
        TextView count = text("", 15);
        body.addView(count);
        Button delete = button("Supprimer la sélection", () -> confirmDelete(new ArrayList<>(selectedHistoryIds)));
        button("Annuler la sélection", () -> {
            selectedHistoryIds.clear();
            historySelectionMode = false;
            historyPage();
        });
        List<CheckBox> choices = new ArrayList<>();
        Runnable update = () -> {
            int selectedCount = selectedHistoryIds.size();
            count.setText(getResources().getQuantityString(R.plurals.selected_trips, selectedCount, selectedCount));
            delete.setEnabled(!selectedHistoryIds.isEmpty());
            selectAll.setChecked(!eligible.isEmpty() && selectedHistoryIds.size() == eligible.size());
        };
        for (Store.Session session : sessions) {
            CheckBox choice = new CheckBox(this);
            choice.setText(sessionLabel(session));
            choice.setTextColor(getColor(R.color.nm_text));
            choice.setTag(session.id);
            choice.setEnabled(eligible.contains(session.id));
            choice.setChecked(selectedHistoryIds.contains(session.id));
            choice.setOnCheckedChangeListener((view, checked) -> {
                if (checked) selectedHistoryIds.add(session.id); else selectedHistoryIds.remove(session.id);
                update.run();
            });
            body.addView(choice);
            choices.add(choice);
        }
        selectAll.setOnClickListener(view -> {
            boolean checked = selectAll.isChecked();
            for (CheckBox choice : choices) if (choice.isEnabled()) choice.setChecked(checked);
            update.run();
        });
        update.run();
    }

    private void confirmDelete(List<Long> sessionIds) {
        List<Long> selected = new ArrayList<>(new LinkedHashSet<>(sessionIds));
        if (selected.isEmpty() || destroyed || isFinishing()) return;
        String title = selected.size() == 1 ? "Supprimer ce trajet ?" : "Supprimer " + selected.size() + " trajets ?";
        new AlertDialog.Builder(this).setTitle(title)
                .setMessage("Les trajets sélectionnés et tous leurs relevés seront définitivement supprimés du téléphone.")
                .setNegativeButton("Annuler", null)
                .setPositiveButton("Supprimer", (dialog, which) -> {
                    clear("deleting");
                    long generation = pageGeneration.get();
                    paragraph("Suppression des trajets…");
                    io.execute(() -> {
                        try {
                            store.deleteSessions(selected);
                            postUi(() -> {
                                for (Long id : selected) selectedHistoryIds.remove(id);
                                if (generation == pageGeneration.get()) historyPage();
                            });
                        } catch (Exception failure) {
                            android.util.Log.e("NetworkMapper", "Suppression des trajets impossible", failure);
                            postUi(() -> {
                                if (generation == pageGeneration.get()) historyPage();
                                message("Suppression interrompue", failure.getMessage());
                            });
                        }
                    });
                }).show();
    }
    private String sessionLabel(Store.Session session) {
        long duration = sessionDuration(session, Collections.emptyList());
        return date.format(new Date(session.startedUtc)) + "\n" + (session.status.equals("active") ? "En cours" : session.status.equals("interrupted") ? "Interrompu" : "Terminé")
                + (duration > 0 ? " · " + SessionAnalytics.duration(duration) : "");
    }
    private static long sessionDuration(Store.Session session, List<Store.Event> events) {
        try {
            JSONObject profile = new JSONObject(session.profile);
            long start = profile.optLong("startedElapsedNanos");
            long end = profile.optLong("endedElapsedNanos");
            if (start > 0 && end >= start) return (end - start) / 1000000;
            if (start > 0 && session.status.equals("active")) return Math.max(0, (android.os.SystemClock.elapsedRealtimeNanos() - start) / 1000000);
        } catch (org.json.JSONException ignored) { }
        return events.isEmpty() ? session.recordedDurationMs : Math.max(0, (events.get(events.size() - 1).elapsedNanos - events.get(0).elapsedNanos) / 1000000);
    }
    private void comparePicker() {
        clear("compare");
        heading("Comparer les trajets");
        paragraph("Choisis les passages à superposer. Les temps et débits restent attribués à l’opérateur utilisé pendant chaque mesure.");
        io.execute(() -> {
            List<Store.Session> sessions = store.sessions();
            postUi(() -> {
                if (!page.equals("compare")) return;
                List<CheckBox> choices = new ArrayList<>();
                for (Store.Session session : sessions) {
                    CheckBox choice = new CheckBox(this);
                    choice.setText(sessionLabel(session));
                    choice.setTextColor(getColor(R.color.nm_text));
                    body.addView(choice);
                    choices.add(choice);
                }
                button("Afficher la comparaison", () -> {
                    List<Store.Session> selected = new ArrayList<>();
                    for (int i = 0; i < choices.size(); i++) if (choices.get(i).isChecked()) selected.add(sessions.get(i));
                    if (selected.isEmpty()) message("Sélection des trajets", "Choisis au moins un trajet.");
                    else loadDetails(selected);
                });
                resetScroll();
            });
        });
    }

    private void loadDetails(List<Store.Session> sessions) {
        long[] ids = new long[sessions.size()];
        for (int i = 0; i < ids.length; i++) ids[i] = sessions.get(i).id;
        showDetails(ids, null, null);
    }

    private void showDetails(long[] ids, String operator, String technology) {
        long tapped = android.os.SystemClock.elapsedRealtime();
        clear("details");
        detailIds = ids;
        detailOperator = operator;
        detailTechnology = technology;
        long generation = pageGeneration.get();
        heading(ids.length == 1 ? "Détail du trajet" : ids.length + " trajets comparés");
        LinearLayout actions = detailSection();
        LinearLayout summaries = detailSection();
        loading(summaries, "Calcul des statistiques du trajet…");
        LinearLayout route = detailSection();
        loading(route, "Préparation du tracé…");
        LinearLayout fullReports = detailSection();
        LinearLayout charts = detailSection();
        loading(charts, "Préparation de la chronologie…");
        LinearLayout events = detailSection();
        afterDraw(generation, tapped, "shell", actions);
        tripTask = tripWorker.submit(() -> {
            try {
                List<PendingTrip> pending = new ArrayList<>();
                List<TripPresentation> prepared = new ArrayList<>();
                for (long id : ids) {
                    PendingTrip trip = new PendingTrip(id, operator, technology);
                    pending.add(trip);
                    tripTiming(tapped, "summary_ready");
                    postUi(() -> {
                        if (generation != pageGeneration.get()) return;
                        if (summaries.getChildCount() == 1 && ids[0] == id) summaries.removeAllViews();
                        if (ids.length > 1) summaries.addView(text(date.format(new Date(trip.session.startedUtc)), 16));
                        summaries.addView(text(trip.summary.overview, 14));
                        appendSummary(fullReports, trip.session, trip.summary);
                        if (ids[0] == id) afterDraw(generation, tapped, "summary", summaries);
                    });
                    prepared.add(trip.prepare(operator, technology));
                }
                postUi(() -> {
                    if (generation == pageGeneration.get()) detailActions(actions, ids, pending, operator, technology);
                });
                List<SessionAnalytics.SpatialCell> cells = TripPresentation.combineCells(prepared);
                tripTiming(tapped, "presentation_ready");
                postUi(() -> {
                    if (generation != pageGeneration.get()) return;
                    route.removeAllViews();
                    map = new TripMapPanel(this, prepared, cells);
                    route.addView(map);
                    if (selectedObservation != null) map.select(selectedObservation);
                    map.loadBackground(settings.mapFile(), mapWorker);
                    afterDraw(generation, tapped, "route", route);
                    charts.removeAllViews();
                    for (int i = 0; i < prepared.size(); i++) {
                        TripMapPanel.Timeline timeline = new TripMapPanel.Timeline(this, prepared.get(i).chart, this::selectEvent);
                        if (prepared.size() > 1) charts.addView(text(date.format(new Date(pending.get(i).session.startedUtc)), 18));
                        timelines.add(timeline);
                        charts.addView(timeline, new LinearLayout.LayoutParams(-1, dp(420)));
                        if (selectedObservation != null) timeline.selectEvent(selectedObservation);
                    }
                    charts.addView(text("Touche une mesure dans la chronologie pour retrouver sa position et sa durée sur la carte.", 14));
                    afterDraw(generation, tapped, "timeline", charts);
                    if (prepared.size() > 1) addRepeatedCells(charts, cells);
                    appendEventRows(events, prepared, 0, 0, generation);
                });
                for (PendingTrip trip : pending) {
                    TripPresentation.checkCancelled();
                    trip.save();
                }
            } catch (CancellationException ignored) {
                // Navigation superseded this request.
            } catch (RuntimeException error) {
                android.util.Log.e("TripDetail", "Lecture du trajet impossible", error);
                postUi(() -> {
                    if (generation != pageGeneration.get()) return;
                    summaries.removeAllViews();
                    loading(summaries, "Impossible de charger le trajet.");
                    route.removeAllViews();
                    fullReports.removeAllViews();
                    charts.removeAllViews();
                    actions.addView(createButton("Réessayer", () -> showDetails(ids, operator, technology)));
                });
            }
        });
    }

    private final class PendingTrip {
        final Store.Session session;
        final long revision;
        final boolean finished;
        final String key;
        final TripPresentation.Summary summary;
        private SessionAnalytics.Input input;
        private SessionAnalytics analytics;
        private long duration;
        private TripPresentation prepared;
        private final boolean needsSave;

        PendingTrip(long id, String operator, String technology) {
            TripPresentation.checkCancelled();
            session = store.session(id);
            if (session == null) throw new IllegalStateException("Trajet supprimé");
            revision = store.tripRevision(id);
            finished = !session.status.equals("active");
            key = TripCache.key(session, revision, operator, technology);
            prepared = store.tripCache.get(key, finished);
            needsSave = prepared == null;
            if (prepared != null) {
                summary = prepared.summary;
                android.util.Log.d("TripDetail", "cache_hit");
                return;
            }
            long start = android.os.SystemClock.elapsedRealtime();
            List<Store.Event> events = store.tripEvents(id, revision);
            tripTiming(start, "read");
            duration = sessionDuration(session, events);
            input = new SessionAnalytics.Input(events);
            analytics = new SessionAnalytics(input, duration, operator, technology);
            summary = new TripPresentation.Summary(analytics, input.ordered, operator);
        }

        TripPresentation prepare(String operator, String technology) {
            if (prepared == null) {
                prepared = new TripPresentation(session.id, session.startedUtc, summary, input, analytics, duration, operator, technology);
                input = null;
                analytics = null;
            }
            return prepared;
        }

        void save() {
            if (needsSave) store.tripCache.put(key, finished, prepared, () -> {
                Store.Session current = store.session(session.id);
                return current != null && current.status.equals(session.status) && store.tripRevision(session.id) == revision;
            });
        }
    }

    private LinearLayout detailSection() {
        LinearLayout section = new LinearLayout(this);
        section.setOrientation(LinearLayout.VERTICAL);
        body.addView(section, new LinearLayout.LayoutParams(-1, -2));
        return section;
    }

    private void loading(LinearLayout section, String label) { section.addView(text(label, 14)); }

    private void appendSummary(LinearLayout section, Store.Session session, TripPresentation.Summary summary) {
        section.addView(text(date.format(new Date(session.startedUtc)), 18));
        section.addView(text(summary.report, 14));
        for (String group : summary.groups) section.addView(text(group, 14));
    }

    private void detailActions(LinearLayout section, long[] ids, List<PendingTrip> trips, String operator, String technology) {
        if (ids.length == 1) {
            if (trips.get(0).finished) section.addView(createButton("Supprimer ce trajet", () -> confirmDelete(Collections.singletonList(ids[0]))));
            else loading(section, "Arrête le trajet en cours pour pouvoir le supprimer.");
        }
        List<String> operators = new ArrayList<>(), technologies = new ArrayList<>();
        operators.add("Tous les opérateurs");
        technologies.add("Toutes les technologies");
        Set<String> operatorNames = new LinkedHashSet<>(), technologyNames = new LinkedHashSet<>();
        for (PendingTrip trip : trips) {
            operatorNames.addAll(trip.summary.operators);
            technologyNames.addAll(trip.summary.technologies);
        }
        operators.addAll(operatorNames);
        technologies.addAll(technologyNames);
        Spinner operatorPicker = detailFilter(section, operators, operator);
        Spinner technologyPicker = detailFilter(section, technologies, technology);
        section.addView(createButton("Appliquer les filtres", () -> showDetails(ids,
                operatorPicker.getSelectedItemPosition() <= 0 ? null : (String) operatorPicker.getSelectedItem(),
                technologyPicker.getSelectedItemPosition() <= 0 ? null : (String) technologyPicker.getSelectedItem())));
        section.addView(createButton("Exporter les observations CSV et JSON", () -> {
            exportSessionIds = ids.clone();
            exportDocument.launch("network-mapper-" + ids[0] + ".zip");
        }));
    }

    private Spinner detailFilter(LinearLayout section, List<String> choices, String selected) {
        Spinner picker = new Spinner(this);
        picker.setAdapter(new ArrayAdapter<>(this, android.R.layout.simple_spinner_dropdown_item, choices));
        picker.setSelection(Math.max(0, choices.indexOf(selected)));
        section.addView(picker);
        return picker;
    }

    private void addRepeatedCells(LinearLayout section, List<SessionAnalytics.SpatialCell> cells) {
        section.addView(text("Zones revisitées · mailles de 250 m", 18));
        int repeated = 0;
        for (SessionAnalytics.SpatialCell cell : cells) {
            if (cell.visits < 2) continue;
            section.addView(text(String.format(Locale.FRANCE, "%.4f, %.4f · %d passages · %d avec incident\n%s observé · %s en coupure",
                    cell.latitude, cell.longitude, cell.visits, cell.incidentVisits,
                    SessionAnalytics.duration(cell.observedMs), SessionAnalytics.duration(cell.outageMs)), 14));
            if (++repeated >= 60) break;
        }
        if (repeated == 0) loading(section, "Aucune maille commune avec une précision GPS annoncée de 50 m ou mieux.");
    }

    private void appendEventRows(LinearLayout section, List<TripPresentation> trips, int index, int offset, long generation) {
        if (destroyed || pageGeneration.get() != generation || index >= trips.size()) return;
        TripPresentation trip = trips.get(index);
        int end = Math.min(offset + 20, trip.eventRows.size());
        if (offset == 0) section.addView(text("Événements · " + date.format(new Date(trip.sessionStartedUtc)), 18));
        for (int i = offset; i < end; i++) {
            TripPresentation.Selection item = trip.eventRows.get(i);
            section.addView(createButton(date.format(new Date(item.utc)) + " · " + item.label, () -> selectEvent(item)));
        }
        boolean last = end == trip.eventRows.size();
        if (last && trip.moreEvents) loading(section, "Les événements suivants restent disponibles dans l’export complet.");
        section.postOnAnimation(() -> appendEventRows(section, trips, last ? index + 1 : index, last ? 0 : end, generation));
    }

    private void selectEvent(TripPresentation.Selection event) {
        selectedObservation = event;
        if (map != null) map.select(event);
        for (TripMapPanel.Timeline timeline : timelines) timeline.selectEvent(event);
        long generation = pageGeneration.get();
        io.execute(() -> {
            Store.Event raw = store.observation(event.sessionId, event.eventId);
            if (raw == null) return;
            JSONObject data = raw.data();
            String formatted;
            try { formatted = data.toString(2); }
            catch (Exception error) { formatted = raw.json; }
            String content = formatted;
            postUi(() -> {
                if (generation == pageGeneration.get() && selectedObservation == event) {
                    message(date.format(new Date(event.utc)) + " · " + event.label, content);
                }
            });
        });
    }

    private void afterDraw(long generation, long start, String stage, View view) {
        android.view.ViewTreeObserver observer = view.getViewTreeObserver();
        observer.addOnPreDrawListener(new android.view.ViewTreeObserver.OnPreDrawListener() {
            @Override public boolean onPreDraw() {
                if (observer.isAlive()) observer.removeOnPreDrawListener(this);
                else view.getViewTreeObserver().removeOnPreDrawListener(this);
                if (!destroyed && generation == pageGeneration.get()) tripTiming(start, stage);
                return true;
            }
        });
    }

    private static void tripTiming(long start, String stage) {
        android.util.Log.d("TripDetail", stage + "=" + (android.os.SystemClock.elapsedRealtime() - start) + "ms");
    }

    private void settingsPage() {
        clear("settings");
        heading("Apparence");
        Spinner appearance = new Spinner(this);
        appearance.setContentDescription("Thème de l’application");
        String[] modes = {"system", "light", "dark"};
        appearance.setAdapter(new ArrayAdapter<>(this, android.R.layout.simple_spinner_dropdown_item, new String[]{"Système", "Clair", "Sombre"}));
        String currentMode = AppTheme.mode(this);
        int selection = currentMode.equals("light") ? 1 : currentMode.equals("dark") ? 2 : 0;
        appearance.setSelection(selection);
        appearance.setOnItemSelectedListener(new AdapterView.OnItemSelectedListener() {
            @Override public void onItemSelected(AdapterView<?> parent, View view, int position, long id) {
                if (!modes[position].equals(AppTheme.mode(MainActivity.this))) AppTheme.setMode(MainActivity.this, modes[position]);
            }
            @Override public void onNothingSelected(AdapterView<?> parent) { }
        });
        body.addView(appearance);
        heading("Serveur de mesure");
        paragraph("Le NUC sera testé depuis la connexion mobile. Les sondes Internet fonctionnent aussi avant sa configuration.");
        EditText address = input();
        address.setHint("https://mesures.exemple.ch");
        address.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        address.setSingleLine(true);
        address.setText(settings.baseUrl());
        body.addView(address);
        EditText token = input();
        token.setHint("Jeton Bearer");
        token.setSingleLine(true);
        token.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        try { token.setText(settings.token()); } catch (Exception error) { paragraph(error.getMessage()); }
        body.addView(token);
        heading("Fréquence des mesures");
        paragraph("Sondes légères · intervalle en secondes");
        EditText probeInterval = input();
        probeInterval.setInputType(InputType.TYPE_CLASS_NUMBER);
        probeInterval.setSingleLine(true);
        probeInterval.setText(String.valueOf(settings.probeIntervalMs() / 1000));
        body.addView(probeInterval);
        paragraph("Tests de débit · intervalle en secondes");
        EditText speedInterval = input();
        speedInterval.setInputType(InputType.TYPE_CLASS_NUMBER);
        speedInterval.setSingleLine(true);
        speedInterval.setText(String.valueOf(settings.speedIntervalMs() / 1000));
        body.addView(speedInterval);
        paragraph("Les valeurs enregistrées s’appliquent à la prochaine session. Les tests de débit se succèdent sans se chevaucher. Un créneau pendant un test en cours est consigné comme ignoré.");
        button("Enregistrer les réglages", () -> {
            String nextAddress = address.getText().toString();
            String nextToken = token.getText().toString();
            final long probeMs;
            final long speedMs;
            try {
                probeMs = parseIntervalMillis(probeInterval.getText().toString());
                speedMs = parseIntervalMillis(speedInterval.getText().toString());
            } catch (IllegalArgumentException error) { message("Intervalle invalide", error.getMessage()); return; }
            io.execute(() -> {
                try {
                    settings.saveConfiguration(nextAddress, nextToken, probeMs, speedMs);
                    postUi(() -> message("Réglages enregistrés", "La configuration sera utilisée pour la prochaine session."));
                }
                catch (Exception error) { error(error); }
            });
        });
        button("Vérifier le NUC sur données mobiles", this::verifyNuc);
        heading("Carte suisse hors ligne");
        paragraph(settings.mapFile().isFile() ? "Carte installée · " + settings.mapFile().length() / 1048576 + " Mio" : "Prévoir environ 320 Mio pour le fond suisse.");
        paragraph("La carte est conservée sur le téléphone. Sa préparation est disponible hors session d’enregistrement.");
        mapProgressText = text("", 14);
        body.addView(mapProgressText);
        renderTransferProgress(mapTransfer.state());
        resetScroll();
        button("Télécharger ou reprendre le fond suisse", () -> prepareMap(null));
        if (mapTransfer.isBusy()) button("Voir ou suspendre le transfert", this::mapTransferPage);
        button("Importer une carte .map", () -> {
            if (RecordingService.isRunning() || mapTransfer.isBusy()) { message("Préparation indisponible", "Termine l’enregistrement ou le transfert en cours."); return; }
            importMap.launch(new String[]{"*/*"});
        });
        paragraph("Fond vectoriel Mapsforge · © OpenStreetMap contributors · licence ODbL");
        button("Autorisations et batterie", () -> startActivity(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:" + getPackageName()))));
        resetScroll();
    }
    static long parseIntervalMillis(String seconds) {
        try {
            long value = Long.parseLong(seconds.trim());
            if (value < 1 || value > Integer.MAX_VALUE / 1000) throw new NumberFormatException();
            return value * 1000;
        } catch (NumberFormatException invalid) {
            throw new IllegalArgumentException("Saisis un nombre entier de secondes entre 1 et 2 147 483.");
        }
    }

    private void verifyNuc() {
        if (settings.baseUrl().isEmpty()) { message("Adresse manquante", "Enregistre d’abord l’adresse HTTPS du NUC."); return; }
        cancelVerification();
        verification = new NucCheck(settings.baseUrl());
        verification.start();
    }
    private void cancelVerification() {
        if (verification != null) { verification.close(); verification = null; }
    }
    private final class NucCheck {
        final ConnectivityManager manager = (ConnectivityManager) getSystemService(CONNECTIVITY_SERVICE);
        final AtomicBoolean cancelled = new AtomicBoolean();
        final AtomicBoolean started = new AtomicBoolean();
        final String baseUrl;
        volatile Call call;
        boolean registered;
        final Runnable timeout = () -> finish("Vérification interrompue", "Le NUC ou le réseau mobile n’a pas répondu dans le délai de vérification.");
        final ConnectivityManager.NetworkCallback callback = new ConnectivityManager.NetworkCallback() {
            @Override public void onAvailable(@NonNull Network network) {
                if (cancelled.get() || destroyed || !started.compareAndSet(false, true)) return;
                io.execute(() -> check(network));
            }
            @Override public void onUnavailable() { finish("Réseau mobile indisponible", "Aucune connexion cellulaire ne permet de joindre le NUC."); }
        };
        NucCheck(String baseUrl) { this.baseUrl = baseUrl; }
        void start() {
            NetworkRequest.Builder request = new NetworkRequest.Builder().addTransportType(NetworkCapabilities.TRANSPORT_CELLULAR)
                    .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET);
            int subscription = android.telephony.SubscriptionManager.getActiveDataSubscriptionId();
            if (android.telephony.SubscriptionManager.isValidSubscriptionId(subscription)) {
                request.setNetworkSpecifier(new android.net.TelephonyNetworkSpecifier.Builder().setSubscriptionId(subscription).build());
            }
            try {
                manager.requestNetwork(request.build(), callback, handler);
                registered = true;
                handler.postDelayed(timeout, 20000);
            } catch (Exception error) { finish("Vérification impossible", error.getMessage()); }
        }
        void check(Network network) {
            if (cancelled.get()) return;
            OkHttpClient client = new OkHttpClient.Builder().socketFactory(network.getSocketFactory())
                    .dns(new CellularDns(network, 3000)).proxy(java.net.Proxy.NO_PROXY).callTimeout(8, java.util.concurrent.TimeUnit.SECONDS)
                    .retryOnConnectionFailure(false).followRedirects(false).followSslRedirects(false).build();
            try {
                call = client.newCall(new Request.Builder().url(baseUrl + "/v1/capabilities")
                        .header("Authorization", "Bearer " + settings.token()).header("Cache-Control", "no-cache").build());
                if (cancelled.get()) { call.cancel(); return; }
                try (Response response = call.execute()) {
                    if (response.code() != 200 || response.body() == null) throw new java.io.IOException("Le NUC répond HTTP " + response.code() + ". Vérifie le jeton et le service.");
                    if (response.body().contentLength() > 65536) throw new java.io.IOException("La réponse de capacités dépasse la taille attendue.");
                    okio.BufferedSource source = response.body().source();
                    if (source.request(65537)) throw new java.io.IOException("La réponse de capacités dépasse la taille attendue.");
                    JSONObject capabilities = new JSONObject(source.readUtf8());
                    boolean compatible = capabilities.optInt("apiVersion") == 1 && capabilities.optInt("maxParallelStreams") >= 4
                            && capabilities.optInt("maxDurationMs") >= 10000 && capabilities.optBoolean("streamingUpload");
                    finish(compatible ? "NUC prêt" : "Profil incompatible", capabilities.toString(2));
                }
            } catch (Exception error) {
                if (!cancelled.get()) finish("Vérification interrompue", error.getMessage());
            } finally {
                client.connectionPool().evictAll();
                // The dispatcher owns this executor; shut it down after the request finishes.
                //noinspection AutoCloseableResource
                client.dispatcher().executorService().shutdown();
            }
        }
        void finish(String title, String detail) {
            handler.post(() -> {
                if (cancelled.get()) return;
                close();
                if (verification == this) { verification = null; message(title, detail); }
            });
        }
        void close() {
            cancelled.set(true);
            handler.removeCallbacks(timeout);
            if (call != null) call.cancel();
            if (registered) {
                registered = false;
                try { manager.unregisterNetworkCallback(callback); } catch (Exception ignored) { }
            }
        }
    }

    private void prepareMap(Uri source) {
        if (!mapTransfer.start(source)) { message("Préparation indisponible", "Termine l’enregistrement ou le transfert en cours."); return; }
        mapTransferPage();
    }
    private void mapTransferPage() {
        clear("map-download");
        heading("Fond suisse hors ligne");
        mapProgressText = text("", 16);
        body.addView(mapProgressText);
        mapProgress = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        mapProgress.setMax(100);
        body.addView(mapProgress);
        transferPauseButton = button("Suspendre le transfert", () -> mapTransfer.cancel());
        transferResumeButton = button("Télécharger ou reprendre", () -> prepareMap(null));
        button("Retour aux réglages", this::settingsPage);
        renderTransferProgress(mapTransfer.state());
    }
    private void renderTransferProgress(MapTransfer.State state) {
        if (destroyed || mapProgressText == null) return;
        String count = state.bytes > 0 ? (state.total > 0
                ? getString(R.string.transfer_size_total, state.bytes / 1048576, state.total / 1048576)
                : getString(R.string.transfer_size, state.bytes / 1048576)) : "";
        mapProgressText.setText(getString(R.string.transfer_message, state.message, count));
        if (transferPauseButton != null) transferPauseButton.setEnabled(state.busy);
        if (transferResumeButton != null) transferResumeButton.setEnabled(!state.busy);
        if (mapProgress != null) {
            mapProgress.setIndeterminate(state.busy && state.total <= 0);
            mapProgress.setProgress(state.total > 0 ? (int) (state.bytes * 100 / state.total) : 0);
        }
    }
    private void exportTo(Uri uri) {
        long[] selectedIds = exportSessionIds.clone();
        io.execute(() -> {
            try {
                List<Store.Session> sessions = new ArrayList<>();
                for (long id : selectedIds) {
                    Store.Session session = store.session(id);
                    if (session != null) sessions.add(session);
                }
                if (sessions.isEmpty()) throw new java.io.IOException("Les sessions à exporter ne sont plus disponibles.");
                try (OutputStream target = getContentResolver().openOutputStream(uri)) {
                    if (target == null) throw new java.io.IOException("Le document de destination ne peut pas être ouvert.");
                    writeSessionArchive(target, sessions, store::events);
                }
                postUi(() -> message("Export terminé", sessions.size() + " session(s) exportée(s)."));
            } catch (Exception error) { error(error); }
        });
    }
    static void writeSessionArchive(OutputStream target, List<Store.Session> sessions,
                                    java.util.function.Function<Long, List<Store.Event>> observations) throws Exception {
        try (ZipOutputStream zip = new ZipOutputStream(target)) {
            for (Store.Session session : sessions) {
                JSONObject metadata = new JSONObject();
                metadata.put("id", session.id).put("startedUtcMs", session.startedUtc).put("endedUtcMs", session.endedUtc)
                        .put("status", session.status).put("profile", new JSONObject(session.profile));
                zip.putNextEntry(new ZipEntry("session-" + session.id + "/metadata.json"));
                zip.write(metadata.toString(2).getBytes(StandardCharsets.UTF_8));
                zip.closeEntry();
                zip.putNextEntry(new ZipEntry("session-" + session.id + "/observations.csv"));
                zip.write("id,utcMs,elapsedNanos,kind,json\n".getBytes(StandardCharsets.UTF_8));
                for (Store.Event event : observations.apply(session.id)) {
                    String row = event.id + "," + event.utc + "," + event.elapsedNanos + "," + csv(event.kind) + "," + csv(event.json) + "\n";
                    zip.write(row.getBytes(StandardCharsets.UTF_8));
                }
                zip.closeEntry();
            }
        }
    }
    private static String csv(String value) { return "\"" + value.replace("\"", "\"\"") + "\""; }
}
