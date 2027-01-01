package ch.chaxiraxi.networkmapper;

import android.Manifest;
import androidx.appcompat.app.AlertDialog;
import androidx.activity.OnBackPressedCallback;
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
import android.text.Editable;
import android.text.InputType;
import android.text.TextWatcher;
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
import android.widget.Switch;
import android.widget.ArrayAdapter;
import android.widget.AdapterView;
import android.widget.TextView;
import android.widget.Toast;
import androidx.appcompat.app.AppCompatActivity;
import org.json.JSONObject;
import org.mapsforge.map.android.graphics.AndroidGraphicFactory;
import java.io.OutputStream;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Date;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Objects;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.CancellationException;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicLong;
import androidx.lifecycle.ViewModelProvider;
import okhttp3.OkHttpClient;
import okhttp3.Call;
import okhttp3.Request;
import okhttp3.Response;

public final class MainActivity extends AppCompatActivity {
    private static final int PERMISSIONS = 10;
    private static final String COMMUNITY_UPLOAD_NOTE = "\n\nSi ta participation communautaire est active, les mesures envoyées alimenteront aussi les statistiques.";
    private static final String DEVICE_PROFILE_NOTE = "Le profil transmis comprend le fabricant, le modèle, la version Android, la date d’installation de l’application et le temps depuis le dernier redémarrage lors du relevé. Cette opération ne transmet aucun trajet.";
    private final ExecutorService io = Executors.newSingleThreadExecutor();
    private final ExecutorService tripWorker = Executors.newSingleThreadExecutor();
    private final ExecutorService mapWorker = Executors.newSingleThreadExecutor();
    private TripDetails tripDetails;
    private final OnBackPressedCallback detailBack = new OnBackPressedCallback(false) {
        @Override public void handleOnBackPressed() { historyPage(); }
    };
    private boolean resumed;
    private long[] detailIds = new long[0];
    private String detailOperator;
    private String detailTechnology;
    private TripPresentation.Selection selectedObservation;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private final SimpleDateFormat date = new SimpleDateFormat("dd MMM yyyy · HH:mm:ss", Locale.FRANCE);
    private LinearLayout body;
    private AlertDialog restoreDialog;
    private boolean pendingRestoreReattach;
    private Store store;
    private ch.chaxiraxi.networkmapper.Settings settings;
    private TextView live;
    private Button recordingButton;
    private Button liveTripButton;
    private long activeTripId;
    private final List<Button> navigationTabs = new ArrayList<>(3);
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
    private TripImportModel imports;
    private AccountModel account;
    private LinearLayout accountSettings;
    private AlertDialog importDialog;
    private final ActivityResultLauncher<String[]> importDocuments = registerForActivityResult(
            new ActivityResultContracts.OpenMultipleDocuments(), uris -> {
                if (!uris.isEmpty()) imports.start(uris);
            });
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
        String[] labels = {"Enregistrer", "Trajets", "Réglages"};
        Runnable[] actions = {this::recordPage, this::historyPage, this::settingsPage};
        int[][] tabStates = {{android.R.attr.state_selected}, {}};
        ColorStateList tabBackground = new ColorStateList(tabStates, new int[]{
                getColor(R.color.nm_primary), getColor(R.color.nm_secondary_surface)});
        ColorStateList tabText = new ColorStateList(tabStates, new int[]{
                getColor(R.color.nm_on_primary), getColor(R.color.nm_on_secondary)});
        for (int i = 0; i < labels.length; i++) {
            Button button = new Button(this);
            button.setText(labels[i]);
            button.setTextSize(10);
            button.setAllCaps(false);
            button.setBackgroundTintList(tabBackground);
            button.setTextColor(tabText);
            navigationTabs.add(button);
            final Runnable action = actions[i];
            button.setOnClickListener(v -> action.run());
            navigation.addView(button, new LinearLayout.LayoutParams(0, dp(50), 1));
        }
        selectNavigationTab(restoredPage);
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
        getOnBackPressedDispatcher().addCallback(this, detailBack);
        store.observeActiveSessionId().observe(this, id -> {
            activeTripId = id == null ? 0 : id;
            refreshRecordingButton();
        });
        imports = new ViewModelProvider(this).get(TripImportModel.class);
        imports.state.observe(this, this::renderImport);
        account = AccountModel.get(getApplication());
        account.state.observe(this, ignored -> renderAccountState());
        int lightBars = WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS | WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;
        WindowInsetsController controller = getWindow().getInsetsController();
        if (controller != null) controller.setSystemBarsAppearance(AppTheme.isDark(this) ? 0 : lightBars, lightBars);
        if (getSupportActionBar() != null) getSupportActionBar().hide();
        boolean reopenRestore = saved != null && saved.getBoolean("restoreAssistant");
        pendingRestoreReattach = reopenRestore;
        io.execute(() -> {
            if (!RecordingService.isRunning()) {
                store.recoverInterrupted();
                if (!RecordingService.isRunning()) StationaryReminder.clear(this);
            }
            SyncJob.configure(getApplication(), account.automatic(), !reopenRestore);
            ready = true;
            postUi(() -> {
                if (restoredPage.equals("map-download")) mapTransferPage();
                else if (restoredPage.equals("settings")) {
                    settingsPage();
                    reattachRestoreWhenFocused();
                }
                else if (restoredPage.equals("history")) historyPage();
                else if (restoredPage.equals("details")) {
                    if (detailIds.length == 1) showDetails(detailIds[0], detailOperator, detailTechnology);
                    else historyPage();
                }
                else recordPage();
            });
        });
    }

    @Override protected void onResume() {
        super.onResume();
        resumed = true;
        if (tripDetails != null) tripDetails.controller.resume();
        mapTransfer.listen(transferListener);
        handler.removeCallbacks(refresh);
        handler.post(refresh);
        reattachRestoreWhenFocused();
    }

    @Override public void onWindowFocusChanged(boolean hasFocus) {
        super.onWindowFocusChanged(hasFocus);
        if (hasFocus) reattachRestoreWhenFocused();
    }

    private void reattachRestoreWhenFocused() {
        if (!pendingRestoreReattach || accountSettings == null || !resumed || !hasWindowFocus() || destroyed) return;
        pendingRestoreReattach = false;
        if (account.restoreState.getValue() != null) showRestoreAssistant(true);
        else account.setRestorationAssistantOpen(false);
    }
    @Override protected void onPause() {
        resumed = false;
        if (tripDetails != null) tripDetails.controller.pause();
        mapTransfer.detach(transferListener);
        handler.removeCallbacks(refresh);
        super.onPause();
    }
    @Override protected void onSaveInstanceState(Bundle state) {
        state.putBoolean("restoreAssistant", pendingRestoreReattach || restoreDialog != null && restoreDialog.isShowing());
        state.putLongArray("exportSessions", exportSessionIds);
        state.putString("page", pageGeneration.get() == 0 ? restoredPage : page);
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
        if (tripDetails != null) tripDetails.controller.close();
        if (importDialog != null) importDialog.dismiss();
        if (restoreDialog != null) {
            restoreDialog.setOnDismissListener(null);
            restoreDialog.dismiss();
        }
        if (!isChangingConfigurations() && (restoreDialog != null || pendingRestoreReattach)) {
            account.cancelRestoration();
            account.setRestorationAssistantOpen(false);
        }
        handler.removeCallbacksAndMessages(null);
        mapTransfer.detach(transferListener);
        cancelVerification();
        if (map != null) map.destroy();
        tripWorker.shutdown();
        mapWorker.shutdown();
        io.shutdown();
        super.onDestroy();
    }

    private void clear(String next) {
        pageGeneration.incrementAndGet();
        if (tripDetails != null) {
            tripDetails.controller.close();
            tripDetails = null;
        }
        selectedObservation = null;
        accountSettings = null;
        page = next;
        selectNavigationTab(next);
        detailBack.setEnabled(next.equals("details"));
        recordingButton = null;
        liveTripButton = null;
        if (map != null) { map.destroy(); map = null; }
        body.removeAllViews();
        timelines.clear();
        mapProgressText = null;
        mapProgress = null;
        transferPauseButton = null;
        transferResumeButton = null;
        resetScroll();
    }
    private void selectNavigationTab(String destination) {
        int selected;
        switch (destination) {
            case "history":
            case "details":
            case "deleting":
                selected = 1;
                break;
            case "settings":
            case "map-download":
                selected = 2;
                break;
            default:
                selected = 0;
        }
        for (int i = 0; i < navigationTabs.size(); i++) navigationTabs.get(i).setSelected(i == selected);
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
        boolean primary = label.startsWith("Démarrer") || label.startsWith("Enregistrer les") || label.startsWith("Télécharger");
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
        recordingButton = button(getString(R.string.recording_start), () -> toggleRecording(false));
        liveTripButton = button(getString(R.string.recording_view_active), this::openActiveTrip);
        liveTripButton.setVisibility(View.GONE);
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
        refreshRecordingButton();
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
            if (settings.account() == null && !settings.legacyNuc()) value.append("\nConnecte un compte dans Réglages pour les tests de débit");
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

    private void refreshRecordingButton() {
        if (recordingButton == null) return;
        boolean running = RecordingService.isRunning();
        String label = getString(running ? R.string.recording_stop : R.string.recording_start);
        if (!label.contentEquals(recordingButton.getText())) {
            recordingButton.setText(label);
            recordingButton.setBackgroundTintList(ColorStateList.valueOf(
                    getColor(running ? R.color.nm_recording_stop : R.color.nm_primary)));
            recordingButton.setTextColor(getColor(running ? R.color.nm_on_recording_stop : R.color.nm_on_primary));
            recordingButton.setOnClickListener(view -> toggleRecording(running));
            recordingButton.setEnabled(true);
        }
        boolean canOpen = canOpenActiveTrip(RecordingService.currentSessionId, activeTripId,
                running && recordingButton.isEnabled());
        liveTripButton.setVisibility(canOpen ? View.VISIBLE : View.GONE);
    }

    static boolean canOpenActiveTrip(long expectedId, long activeId, boolean stopEnabled) {
        return stopEnabled && expectedId != 0 && expectedId == activeId;
    }

    private void openActiveTrip() {
        long id = activeTripId;
        long generation = pageGeneration.get();
        io.execute(() -> {
            long active = id == 0 ? 0 : store.activeSessionId();
            postUi(() -> {
                if (!resumed || generation != pageGeneration.get()) return;
                if (RecordingService.currentSessionId == id && canOpenActiveTrip(id, active, recordingButton.isEnabled())) {
                    showDetails(id, null, null);
                } else {
                    refreshRecordingButton();
                    Toast.makeText(this, R.string.recording_trip_ended, Toast.LENGTH_SHORT).show();
                }
            });
        });
    }

    private void toggleRecording(boolean running) {
        if (running != RecordingService.isRunning()) {
            refreshLive();
            return;
        }
        if (!running) {
            requestRecording();
            return;
        }
        try {
            startService(new Intent(this, RecordingService.class).setAction(RecordingService.ACTION_STOP));
            recordingButton.setEnabled(false);
            refreshRecordingButton();
            handler.postDelayed(this::refreshLive, 700);
        } catch (RuntimeException error) { error(error); }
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
        if (account.busy()) {
            message("Compte en cours d’opération", "Attends la fin de l’opération ou de la synchronisation avant d’enregistrer.");
            return;
        }
        if (checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) != PackageManager.PERMISSION_GRANTED
                && checkSelfPermission(Manifest.permission.ACCESS_COARSE_LOCATION) != PackageManager.PERMISSION_GRANTED) {
            message("Localisation requise", "Autorise la localisation dans les réglages de l’application pour démarrer le service de trajet.");
            button("Permissions de l’application", () -> startActivity(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:" + getPackageName()))));
            return;
        }
        try {
            RecordingService.starting = true;
            startForegroundService(new Intent(this, RecordingService.class).setAction(RecordingService.ACTION_START));
            refreshRecordingButton();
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
                for (Store.Session session : sessions) if (exportable(session)) eligible.add(session.id);
                selectedHistoryIds.retainAll(eligible);
                if (sessions.isEmpty()) historySelectionMode = false;
                if (!historySelectionMode) button("Importer des trajets", () -> io.execute(() -> {
                    boolean recording = store.activeSessionId() != 0;
                    postUi(() -> {
                        if (generation != pageGeneration.get()) return;
                        if (recording) message("Enregistrement en cours",
                                "Termine le trajet avant d’importer des archives pour éviter de retarder les mesures.");
                        else importDocuments.launch(new String[]{"application/zip", "application/x-zip-compressed"});
                    });
                }));
                if (sessions.isEmpty()) {
                    paragraph("Les sessions enregistrées apparaîtront ici.");
                } else if (historySelectionMode) {
                    renderHistorySelection(sessions, eligible);
                } else {
                    button("Sélectionner des trajets", () -> {
                        historySelectionMode = true;
                        historyPage();
                    }).setEnabled(!eligible.isEmpty());
                    for (Store.Session session : sessions) {
                        Button row = button(sessionLabel(session), () -> showDetails(session.id, null, null));
                        row.setTag(session.id);
                        row.setOnLongClickListener(view -> {
                            if (!eligible.contains(session.id)) return false;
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
        Button export = button("Exporter la sélection", () ->
                chooseExport(selectedHistoryIds.stream().mapToLong(Long::longValue).toArray()));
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
            export.setEnabled(!selectedHistoryIds.isEmpty());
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
        long duration = sessionDuration(session, session.recordedDurationMs);
        return date.format(new Date(session.startedUtc)) + "\n" + (session.status.equals("active") ? "En cours" : session.status.equals("interrupted") ? "Interrompu" : "Terminé")
                + (duration > 0 ? " · " + SessionAnalytics.duration(duration) : "");
    }
    private static long sessionDuration(Store.Session session, long recordedSpanMs) {
        try {
            JSONObject profile = new JSONObject(session.profile);
            long start = profile.optLong("startedElapsedNanos");
            long end = profile.optLong("endedElapsedNanos");
            if (start > 0 && end >= start) return (end - start) / 1000000;
            if (start > 0 && session.status.equals("active")) return Math.max(0, (android.os.SystemClock.elapsedRealtimeNanos() - start) / 1000000);
        } catch (org.json.JSONException ignored) { }
        return Math.max(session.recordedDurationMs, recordedSpanMs);
    }
    private void showDetails(long id, String operator, String technology) {
        clear("details");
        detailIds = new long[]{id};
        detailOperator = operator;
        detailTechnology = technology;
        heading("Détail du trajet");
        tripDetails = new TripDetails(detailIds);
        if (resumed) tripDetails.controller.resume();
    }

    private final class TripDetails {
        final long[] ids;
        final long generation = pageGeneration.get();
        final long openedAt = android.os.SystemClock.elapsedRealtime();
        final LinearLayout actions = detailSection();
        final LinearLayout upload = new LinearLayout(MainActivity.this);
        final LinearLayout summaries = detailSection();
        final LinearLayout route = detailSection();
        final LinearLayout fullReports = detailSection();
        final LinearLayout charts = detailSection();
        final LinearLayout events = detailSection();
        final LiveTripController controller;
        final List<TextView> statuses = new ArrayList<>();
        final List<TextView> overviews = new ArrayList<>();
        final List<LinearLayout> reports = new ArrayList<>();
        final List<DetailEventList> eventLists = new ArrayList<>();
        Spinner operatorPicker;
        Spinner technologyPicker;
        private int filterVersion;
        private DetailSnapshot calculated; // Worker only.
        private DetailSnapshot shown;

        TripDetails(long[] ids) {
            this.ids = ids;
            upload.setOrientation(LinearLayout.VERTICAL);
            loading(summaries, "Calcul des statistiques du trajet…");
            loading(route, "Préparation du tracé…");
            loading(charts, "Préparation de la chronologie…");
            afterDraw(generation, openedAt, "shell", actions);
            controller = new LiveTripController(store.tripInvalidationTracker(), handler, tripWorker, this::read, this::updateClock);
        }

        private Runnable read() {
            int version = filterVersion;
            String operator = detailOperator, technology = detailTechnology;
            return () -> load(version, operator, technology);
        }

        private void load(int version, String operator, String technology) {
            try {
                boolean filtersChanged = calculated == null || calculated.filterVersion != version;
                boolean changed = filtersChanged;
                List<PendingTrip> trips = new ArrayList<>(ids.length);
                for (int i = 0; i < ids.length; i++) {
                    TripPresentation.checkCancelled();
                    PendingTrip previous = calculated == null ? null : calculated.trips.get(i);
                    if (previous != null && previous.finished && !filtersChanged) {
                        trips.add(previous);
                        continue;
                    }
                    Store.TripHead head = store.tripHead(ids[i]);
                    if (head.session == null) throw new IllegalStateException("Trajet supprimé");
                    boolean unchanged = !filtersChanged && previous.revision == head.revision
                            && previous.session.status.equals(head.session.status);
                    trips.add(unchanged ? previous : new PendingTrip(head, previous, operator, technology));
                    changed |= !unchanged;
                }
                if (changed) {
                    if (calculated == null) tripTiming(openedAt, "presentation_ready");
                    calculated = new DetailSnapshot(trips, version);
                }
                DetailSnapshot result = calculated;
                postUi(() -> {
                    if (resumed && tripDetails == this && filterVersion == result.filterVersion) render(result);
                });
                if (changed) for (PendingTrip trip : trips) trip.save();
            } catch (CancellationException ignored) {
                // Navigation superseded this request.
            } catch (RuntimeException error) {
                android.util.Log.e("TripDetail", "Lecture du trajet impossible", error);
                postUi(() -> {
                    if (!resumed || tripDetails != this || shown != null || version != filterVersion) return;
                    summaries.removeAllViews();
                    loading(summaries, "Impossible de charger le trajet.");
                    actions.removeAllViews();
                    actions.addView(createButton("Réessayer", () -> controller.request(true)));
                });
            }
        }

        void applyFilters() {
            String operator = detailChoice(operatorPicker), technology = detailChoice(technologyPicker);
            if (Objects.equals(operator, detailOperator) && Objects.equals(technology, detailTechnology)) return;
            detailOperator = operator;
            detailTechnology = technology;
            filterVersion++;
            controller.request(true);
        }

        private void render(DetailSnapshot next) {
            if (shown == next) return;
            boolean first = shown == null;
            boolean filtersChanged = first || shown.filterVersion != next.filterVersion;
            if (first || shown.activeId != next.activeId || !shown.operators.equals(next.operators)
                    || !shown.technologies.equals(next.technologies)) detailActions(this, next);
            if (first) initializeViews(next);
            else map.update(next.presentations, next.cells, next.activeId);
            TripPresentation.Selection oldSelection = selectedObservation;
            for (int i = 0; i < next.trips.size(); i++) {
                PendingTrip trip = next.trips.get(i);
                if (!first && trip == shown.trips.get(i)) continue;
                TripPresentation presentation = trip.prepared;
                setText(overviews.get(i), trip.summary.overview);
                LinearLayout report = reports.get(i);
                putReportText(report, 1, trip.summary.report);
                for (int j = 0; j < trip.summary.groups.size(); j++) putReportText(report, j + 2, trip.summary.groups.get(j));
                while (report.getChildCount() > trip.summary.groups.size() + 2) report.removeViewAt(report.getChildCount() - 1);
                timelines.get(i).update(presentation.chart);
                eventLists.get(i).update(presentation.eventRows);
                selectedObservation = presentation.refreshSelection(selectedObservation, trip.stationaryTrimmed);
            }
            if (oldSelection != null && selectedObservation == null) map.clearSelection();
            else if (selectedObservation != null && (filtersChanged || !selectedObservation.extended || oldSelection.start != selectedObservation.start
                    || oldSelection.end != selectedObservation.end)) map.renderSelection(selectedObservation, false);
            for (TripMapPanel.Timeline timeline : timelines) timeline.selectEvent(selectedObservation);
            shown = next;
            updateClock();
            if (next.activeId == 0) controller.stopWatching();
            else if (first) controller.request(true);
        }

        private void initializeViews(DetailSnapshot snapshot) {
            actions.requestLayout();
            summaries.removeAllViews();
            route.removeAllViews();
            charts.removeAllViews();
            map = new TripMapPanel(MainActivity.this, snapshot.presentations, snapshot.cells, snapshot.activeId,
                    MainActivity.this::clearDetailSelection);
            route.addView(map);
            map.loadBackground(settings.mapFile(), mapWorker);
            for (PendingTrip trip : snapshot.trips) {
                String started = date.format(new Date(trip.session.startedUtc));
                TextView status = text("", 14), overview = text("", 14);
                statuses.add(status);
                overviews.add(overview);
                summaries.addView(status);
                summaries.addView(overview);
                LinearLayout report = verticalSection(fullReports);
                reports.add(report);
                report.addView(text(started, 18));
                TripMapPanel.Timeline timeline = new TripMapPanel.Timeline(MainActivity.this, trip.prepared.chart, MainActivity.this::selectEvent);
                timelines.add(timeline);
                charts.addView(timeline, new LinearLayout.LayoutParams(-1, dp(420)));
                eventLists.add(new DetailEventList(verticalSection(events), started, !trip.finished));
            }
            charts.addView(text("Touche une mesure dans la chronologie pour retrouver sa position et sa durée sur la carte.", 14));
            afterDraw(generation, openedAt, "summary", summaries);
            afterDraw(generation, openedAt, "route", route);
            afterDraw(generation, openedAt, "timeline", charts);
        }

        private void updateClock() {
            if (shown == null) return;
            for (int i = 0; i < shown.trips.size(); i++) {
                PendingTrip trip = shown.trips.get(i);
                String status = trip.finished ? (trip.session.status.equals("interrupted") ? "Interrompu" : "Terminé") : "En cours";
                if (trip.stationaryStop) status = trip.stationaryTrimmed
                        ? "Arrêté après immobilité · délai d’attente retiré" : "Arrêté après immobilité";
                long duration = trip.startedElapsedNanos <= 0 || trip.finished ? trip.duration
                        : Math.max(trip.duration, (android.os.SystemClock.elapsedRealtimeNanos() - trip.startedElapsedNanos) / 1_000_000);
                setText(statuses.get(i), status + " · " + SessionAnalytics.duration(duration)
                        + " · " + trip.prepared.observationCount + " mesures");
                if (trip.summary.unfiltered) {
                    setText(overviews.get(i), trip.summary.overview(duration));
                    putReportText(reports.get(i), 1, trip.summary.report(duration));
                }
            }
        }
    }

    private final class DetailSnapshot {
        final List<PendingTrip> trips;
        final int filterVersion;
        final List<TripPresentation> presentations = new ArrayList<>();
        final Set<String> operators = new LinkedHashSet<>(), technologies = new LinkedHashSet<>();
        final List<SessionAnalytics.SpatialCell> cells;
        final long activeId;

        DetailSnapshot(List<PendingTrip> trips, int filterVersion) {
            this.trips = trips;
            this.filterVersion = filterVersion;
            long recording = 0;
            for (PendingTrip trip : trips) {
                presentations.add(trip.prepared);
                operators.addAll(trip.summary.operators);
                technologies.addAll(trip.summary.technologies);
                if (!trip.finished) recording = trip.session.id;
            }
            activeId = recording;
            cells = TripPresentation.combineCells(presentations);
        }
    }

    private static final class TripHistory {
        final SessionAnalytics.Input input = new SessionAnalytics.Input(Collections.emptyList());
        long revision;
    }

    private final class PendingTrip {
        final Store.Session session;
        final long revision;
        final boolean finished;
        final boolean stationaryStop, stationaryTrimmed;
        final String key;
        final TripPresentation.Summary summary;
        final long startedElapsedNanos, duration;
        final TripPresentation prepared;
        final TripHistory history;
        private boolean needsSave;

        PendingTrip(Store.TripHead head, PendingTrip previous, String operator, String technology) {
            session = Objects.requireNonNull(head.session);
            revision = head.revision;
            finished = !session.status.equals("active");
            key = TripCache.key(session, revision, operator, technology);
            JSONObject profile;
            try { profile = new JSONObject(session.profile); }
            catch (org.json.JSONException ignored) { profile = new JSONObject(); }
            startedElapsedNanos = profile.optLong("startedElapsedNanos");
            stationaryStop = finished && "stationary_timeout".equals(profile.optString("stopReason"));
            stationaryTrimmed = stationaryStop && profile.optBoolean("stationaryTrimmed");
            TripPresentation cached = finished ? store.tripCache.get(key, true) : null;
            if (cached != null) {
                prepared = cached;
                summary = prepared.summary;
                duration = sessionDuration(session, prepared.recordedSpanMs);
                history = null;
                android.util.Log.d("TripDetail", "cache_hit");
                return;
            }
            TripHistory loaded = previous == null || stationaryTrimmed ? null : previous.history;
            if (loaded == null || loaded.revision > revision) loaded = new TripHistory();
            long readingAt = android.os.SystemClock.elapsedRealtime();
            if (loaded.revision < revision) {
                loaded.input.append(store.tripEventsAfter(session.id, loaded.revision, revision));
                loaded.revision = revision;
            }
            tripTiming(readingAt, "read");
            history = finished ? null : loaded;
            SessionAnalytics.Input input = loaded.input;
            duration = sessionDuration(session, input.spanMs());
            SessionAnalytics analytics = new SessionAnalytics(input, duration, operator, technology);
            summary = new TripPresentation.Summary(analytics, input.ordered, operator);
            prepared = new TripPresentation(session.id, session.startedUtc, summary, input, analytics, duration, operator, technology);
            if (previous != null && !stationaryTrimmed) prepared.reuseRoute(previous.prepared);
            needsSave = finished;
        }

        void save() {
            if (!needsSave) return;
            TripPresentation.checkCancelled();
            store.tripCache.put(key, true, prepared, () -> {
                Store.TripHead current = store.tripHead(session.id);
                return current.session != null && current.session.status.equals(session.status) && current.revision == revision;
            });
            needsSave = false;
        }
    }

    private LinearLayout detailSection() {
        return verticalSection(body);
    }

    private LinearLayout verticalSection(LinearLayout parent) {
        LinearLayout section = new LinearLayout(this);
        section.setOrientation(LinearLayout.VERTICAL);
        parent.addView(section, new LinearLayout.LayoutParams(-1, -2));
        return section;
    }

    private void loading(LinearLayout section, String label) { section.addView(text(label, 14)); }

    private static void setText(TextView view, String value) {
        if (!value.contentEquals(view.getText())) view.setText(value);
    }

    private void putReportText(LinearLayout section, int index, String value) {
        if (section.getChildCount() == index) section.addView(text(value, 14));
        else setText((TextView) section.getChildAt(index), value);
    }

    private void detailActions(TripDetails detail, DetailSnapshot snapshot) {
        LinearLayout section = detail.actions;
        long[] ids = detail.ids;
        List<PendingTrip> trips = snapshot.trips;
        String operator = detail.operatorPicker == null ? detailOperator : detailChoice(detail.operatorPicker);
        String technology = detail.technologyPicker == null ? detailTechnology : detailChoice(detail.technologyPicker);
        section.removeAllViews();
        if (trips.get(0).finished) section.addView(createButton("Supprimer ce trajet", () -> confirmDelete(Collections.singletonList(ids[0]))));
        else loading(section, "Arrête le trajet en cours pour pouvoir le supprimer.");
        List<String> operators = new ArrayList<>(), technologies = new ArrayList<>();
        operators.add("Tous les opérateurs");
        technologies.add("Toutes les technologies");
        operators.addAll(snapshot.operators);
        technologies.addAll(snapshot.technologies);
        if (operator != null && !operators.contains(operator)) operators.add(operator);
        if (technology != null && !technologies.contains(technology)) technologies.add(technology);
        detail.operatorPicker = detailFilter(section, operators, operator);
        detail.technologyPicker = detailFilter(section, technologies, technology);
        section.addView(createButton("Appliquer les filtres", detail::applyFilters));
        if (trips.stream().allMatch(trip -> exportable(trip.session))) {
            section.addView(createButton("Exporter au format ZIP", () -> chooseExport(ids)));
        }
        section.addView(detail.upload);
        renderTripUpload(detail, trips.size() == 1 ? trips.get(0).session : null);
    }

    private void renderTripUpload(TripDetails detail, Store.Session session) {
        LinearLayout section = detail.upload;
        section.removeAllViews();
        if (!exportable(session)) return;
        AccountApi.Identity identity = settings.account();
        if (identity == null) {
            section.addView(createButton("Connecter un compte pour envoyer le trajet", this::settingsPage));
            return;
        }
        section.addView(text("Compte Web · " + identity.username, 14));
        DeviceResolution device = account.device();
        if (device == null || device.id == null) {
            section.addView(createButton("Vérifier le rattachement avant l’envoi", this::settingsPage));
            return;
        }
        String status = account.uploadStatus(session.uuid);
        if (!status.isEmpty()) section.addView(text(status, 14));
        Button send = createButton("Envoyer ce trajet", () -> new AlertDialog.Builder(this)
                .setTitle("Envoyer ce trajet ?")
                .setMessage("Le tracé GPS et les mesures du trajet seront enregistrés dans l’espace Web privé de "
                        + identity.username + "." + COMMUNITY_UPLOAD_NOTE)
                .setPositiveButton("Envoyer", (dialog, which) -> account.upload(session))
                .setNegativeButton("Annuler", null).show());
        send.setEnabled(!account.busy() && !RecordingService.isRunning());
        section.addView(send);
    }

    private static String detailChoice(Spinner picker) {
        return picker.getSelectedItemPosition() <= 0 ? null : (String) picker.getSelectedItem();
    }

    private Spinner detailFilter(LinearLayout section, List<String> choices, String selected) {
        Spinner picker = new Spinner(this);
        picker.setAdapter(new ArrayAdapter<>(this, android.R.layout.simple_spinner_dropdown_item, choices));
        picker.setSelection(Math.max(0, choices.indexOf(selected)));
        section.addView(picker);
        return picker;
    }

    private final class DetailEventList {
        private static final int PAGE_SIZE = 20;
        final LinearLayout section;
        final boolean newestFirst;
        final Button more;
        private int visibleCount = PAGE_SIZE;
        private List<TripPresentation.Selection> rows = Collections.emptyList();

        DetailEventList(LinearLayout container, String started, boolean newestFirst) {
            this.newestFirst = newestFirst;
            container.addView(text("Événements · " + started, 18));
            section = verticalSection(container);
            more = createButton("Afficher plus d’événements", () -> {
                visibleCount += PAGE_SIZE;
                update(rows);
            });
            container.addView(more);
        }

        void update(List<TripPresentation.Selection> rows) {
            this.rows = rows;
            int count = Math.min(visibleCount, rows.size());
            for (int i = 0; i < count; i++) {
                TripPresentation.Selection item = rows.get(newestFirst ? rows.size() - 1 - i : i);
                Button row;
                if (i >= section.getChildCount()) {
                    row = createButton("", () -> {});
                    row.setOnClickListener(view -> selectEvent((TripPresentation.Selection) view.getTag()));
                    section.addView(row);
                } else row = (Button) section.getChildAt(i);
                TripPresentation.Selection bound = (TripPresentation.Selection) row.getTag();
                if (!item.sameEvent(bound)) setText(row, date.format(new Date(item.utc)) + " · " + item.label);
                row.setTag(item);
            }
            if (section.getChildCount() > count) section.removeViews(count, section.getChildCount() - count);
            more.setVisibility(count < rows.size() ? View.VISIBLE : View.GONE);
        }
    }

    private void clearDetailSelection() {
        selectedObservation = null;
        for (TripMapPanel.Timeline timeline : timelines) timeline.selectEvent(null);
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
                if (generation == pageGeneration.get() && event.sameEvent(selectedObservation)) {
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
        heading("Compte et serveur de mesure");
        accountSettings = new LinearLayout(this);
        accountSettings.setOrientation(LinearLayout.VERTICAL);
        body.addView(accountSettings);
        renderAccountState();
        if (settings.account() != null && account.device() == null) account.refreshDevice();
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
            final long probeMs;
            final long speedMs;
            try {
                probeMs = parseIntervalMillis(probeInterval.getText().toString());
                speedMs = parseIntervalMillis(speedInterval.getText().toString());
            } catch (IllegalArgumentException error) { message("Intervalle invalide", error.getMessage()); return; }
            io.execute(() -> {
                try {
                    settings.saveIntervals(probeMs, speedMs);
                    postUi(() -> message("Réglages enregistrés", "La configuration sera utilisée pour la prochaine session."));
                }
                catch (Exception error) { error(error); }
            });
        });
        stationarySettings();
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

    private void stationarySettings() {
        heading("Immobilité GPS");
        ch.chaxiraxi.networkmapper.Settings.StationaryPolicy policy = settings.stationaryPolicy();
        Switch reminder = settingsSwitch("Rappeler après une immobilité", policy.reminder);
        Switch autoStop = settingsSwitch("Arrêter automatiquement après le second délai", policy.autoStop);
        Switch trim = settingsSwitch("Supprimer les mesures du second délai lors de l’arrêt automatique", policy.trim);
        trim.setEnabled(autoStop.isChecked());

        EditText first = stationaryDelay("Premier délai d’immobilité (minutes)", policy.firstMinutes);
        EditText second = stationaryDelay("Second délai avant l’arrêt automatique (minutes)", policy.secondMinutes);
        TextView total = text("", 15);
        body.addView(total);
        Runnable updateTotal = () -> {
            try {
                long firstMinutes = parseStationaryDelayMinutes(first.getText().toString());
                long minutes = firstMinutes + parseStationaryDelayMinutes(second.getText().toString());
                if (reminder.isChecked() && autoStop.isChecked()) {
                    total.setText("Rappel après " + firstMinutes + " min · sans réponse, arrêt à " + minutes + " min d’immobilité au total");
                } else if (autoStop.isChecked()) {
                    total.setText("Délai total avant l’arrêt automatique · " + minutes + " min");
                } else if (reminder.isChecked()) {
                    total.setText("Rappel après " + firstMinutes + " min");
                } else total.setText("Rappel et arrêt automatique désactivés");
            } catch (IllegalArgumentException invalid) {
                total.setText("Saisis deux délais en minutes entières positives.");
            }
        };
        TextWatcher delayChanges = new TextWatcher() {
            @Override public void beforeTextChanged(CharSequence value, int start, int count, int after) { }
            @Override public void onTextChanged(CharSequence value, int start, int before, int count) { updateTotal.run(); }
            @Override public void afterTextChanged(Editable value) { }
        };
        first.addTextChangedListener(delayChanges);
        second.addTextChangedListener(delayChanges);
        updateTotal.run();
        paragraph("La localisation précise est requise. Reprendre le déplacement annule le rappel et l’arrêt automatique. Les réglages s’appliquent au prochain trajet.");
        TextView notice = text("", 15);
        body.addView(notice);
        Runnable updateNotice = () -> {
            boolean unavailable = reminder.isChecked() && !StationaryReminder.isAvailable(this);
            notice.setText("Autorise les notifications de rappel. Tant qu’elles sont indisponibles, le trajet continue avec toutes ses mesures.");
            notice.setVisibility(unavailable ? View.VISIBLE : View.GONE);
        };
        reminder.setOnCheckedChangeListener((view, checked) -> {
            updateNotice.run();
            updateTotal.run();
        });
        autoStop.setOnCheckedChangeListener((view, checked) -> {
            trim.setEnabled(checked);
            updateTotal.run();
        });
        updateNotice.run();
        button("Enregistrer les réglages d’immobilité", () -> {
            try {
                ch.chaxiraxi.networkmapper.Settings.StationaryPolicy configured =
                        new ch.chaxiraxi.networkmapper.Settings.StationaryPolicy(reminder.isChecked(), autoStop.isChecked(), trim.isChecked(),
                                parseStationaryDelayMinutes(first.getText().toString()), parseStationaryDelayMinutes(second.getText().toString()));
                io.execute(() -> {
                    try {
                        settings.saveStationaryPolicy(configured);
                        postUi(() -> message("Réglages enregistrés", "La configuration sera utilisée pour le prochain trajet."));
                    } catch (RuntimeException failure) { error(failure); }
                });
            } catch (IllegalArgumentException invalid) { message("Délai invalide", invalid.getMessage()); }
        });
    }

    private Switch settingsSwitch(String label, boolean checked) {
        Switch toggle = new Switch(this);
        toggle.setText(label);
        toggle.setTextColor(getColor(R.color.nm_text));
        toggle.setChecked(checked);
        toggle.setMinHeight(dp(48));
        body.addView(toggle, new LinearLayout.LayoutParams(-1, -2));
        return toggle;
    }

    private EditText stationaryDelay(String label, long minutes) {
        EditText field = input();
        field.setId(View.generateViewId());
        TextView caption = text(label, 15);
        caption.setLabelFor(field.getId());
        body.addView(caption);
        field.setInputType(InputType.TYPE_CLASS_NUMBER);
        field.setSingleLine(true);
        field.setText(Long.toString(minutes));
        body.addView(field);
        return field;
    }

    static long parseStationaryDelayMinutes(String text) {
        try {
            long minutes = Long.parseLong(text.trim());
            if (ch.chaxiraxi.networkmapper.Settings.StationaryPolicy.validDelay(minutes)) return minutes;
        } catch (NumberFormatException ignored) { }
        throw new IllegalArgumentException("Saisis deux délais en minutes entières positives.");
    }

    private void renderAccountState() {
        if (tripDetails != null && tripDetails.shown != null) {
            List<PendingTrip> trips = tripDetails.shown.trips;
            renderTripUpload(tripDetails, trips.size() == 1 ? trips.get(0).session : null);
        }
        if (accountSettings == null) return;
        accountSettings.removeAllViews();
        AccountApi.Identity identity = settings.account();
        String baseUrl = settings.baseUrl();
        if (identity != null) {
            accountSettings.addView(text("Compte connecté · " + identity.username, 16));
            accountSettings.addView(text(baseUrl, 14));
            DeviceResolution device = account.device();
            boolean linked = device != null && device.id != null;
            renderDevice(device);
            accountSettings.addView(text("Le test de débit sur le NUC reste disponible même sans rattachement.", 14));
            addAccountButton("Vérifier le NUC sur données mobiles", this::verifyNuc);
            if (linked) addAccountButton("Assistant de restauration", this::showRestoreAssistant);
            if (linked) addAccountButton("Synchroniser tout", () -> {
                if (RecordingService.isRunning()) {
                    message("Trajet en cours", "Clôture le trajet avant de synchroniser.");
                    return;
                }
                new AlertDialog.Builder(this).setTitle("Synchroniser tout l’historique ?")
                        .setMessage("Synchronisation dans les deux sens. Les trajets clôturés absents du serveur sont envoyés. Les versions du serveur ont priorité en cas de divergence et les suppressions définitives sont appliquées. Les trajets supprimés uniquement de ce téléphone peuvent être restaurés." + COMMUNITY_UPLOAD_NOTE)
                        .setPositiveButton("Synchroniser", (dialog, which) -> account.fullSync())
                        .setNegativeButton("Annuler", null).show();
            });
            boolean automatic = account.automatic();
            if (linked || automatic) addAccountButton(automatic ? "Désactiver la synchronisation automatique" : "Activer la synchronisation automatique", () -> {
                if (RecordingService.isRunning()) {
                    message("Trajet en cours", "Clôture le trajet avant de modifier la synchronisation.");
                    return;
                }
                if (automatic) account.setAutomatic(false);
                else new AlertDialog.Builder(this).setTitle("Activer la synchronisation automatique ?")
                        .setMessage("Envoie les nouveaux trajets après leur clôture sur le Wi-Fi ou le réseau mobile, et applique les changements du serveur. Les suppressions uniquement sur ce téléphone restent en place." + COMMUNITY_UPLOAD_NOTE)
                        .setPositiveButton("Activer", (dialog, which) -> account.setAutomatic(true))
                        .setNegativeButton("Annuler", null).show();
            });
            addAccountButton("Se déconnecter", () -> {
                if (RecordingService.isRunning()) {
                    message("Trajet en cours", "Clôture le trajet pour changer la connexion du NUC.");
                    return;
                }
                cancelVerification();
                account.disconnect();
            });
        } else {
            accountSettings.addView(text("Tu peux enregistrer et consulter tes trajets sur ce téléphone sans compte.", 14));
            addAccountButton("Se connecter avec un identifiant", () -> connectDialog(false));
            addAccountButton("Se connecter avec un jeton personnel", () -> connectDialog(true));
            if (settings.legacyNuc()) {
                addAccountButton("Vérifier l’ancienne configuration NUC", this::verifyNuc);
                addAccountButton("Oublier l’ancien jeton NUC", () -> {
                    if (RecordingService.isRunning()) {
                        message("Trajet en cours", "Clôture le trajet pour modifier la configuration du NUC.");
                        return;
                    }
                    cancelVerification();
                    account.disconnect();
                });
            }
        }
        AccountModel.State state = account.state.getValue();
        if (state != null && state.receipt == null && !state.message.isEmpty()) {
            TextView status = text(state.message, 14);
            status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
            accountSettings.addView(status);
        }
        if (!account.busy() && account.takeRestoreOffer()) handler.post(this::showRestoreAssistant);
    }

    private void showRestoreAssistant() {
        showRestoreAssistant(false);
    }

    private void showRestoreAssistant(boolean reattach) {
        DeviceResolution resolution = account.device();
        if (destroyed || isFinishing() || accountSettings == null || restoreDialog != null || (account.busy() && !reattach)
                || resolution == null || resolution.id == null) {
            if (reattach && restoreDialog == null) account.setRestorationAssistantOpen(false);
            return;
        }
        if (RecordingService.isRunning()) {
            if (reattach) account.setRestorationAssistantOpen(false);
            message("Trajet en cours", "Clôture le trajet avant de lancer la restauration.");
            return;
        }
        LinearLayout content = new LinearLayout(this);
        content.setOrientation(LinearLayout.VERTICAL);
        content.setPadding(dp(20), dp(10), dp(20), dp(8));
        content.addView(text("Appareil · " + resolution.find(resolution.id).displayName(), 16));
        content.addView(text("Restaure les trajets manquants depuis le serveur. Cette action n’envoie aucun trajet et n’active pas la synchronisation automatique.", 14));
        TextView information = text("Vérification des trajets sur le serveur…", 15);
        information.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        content.addView(information);
        ScrollView scroll = new ScrollView(this);
        scroll.addView(content);
        AlertDialog dialog = new AlertDialog.Builder(this).setTitle("Assistant de restauration")
                .setView(scroll)
                .setPositiveButton("Restaurer", null)
                .setNeutralButton("Actualiser", null)
                .setNegativeButton("Fermer", null).create();
        restoreDialog = dialog;
        account.setRestorationAssistantOpen(true);
        dialog.show();
        Button restore = dialog.getButton(AlertDialog.BUTTON_POSITIVE);
        Button refresh = dialog.getButton(AlertDialog.BUTTON_NEUTRAL);
        Button close = dialog.getButton(AlertDialog.BUTTON_NEGATIVE);
        restore.setOnClickListener(view -> account.restoreMissing());
        refresh.setOnClickListener(view -> account.inspectRestoration());
        close.setOnClickListener(view -> {
            AccountModel.RestoreStatus current = account.restoreState.getValue();
            if (current != null && current.busy) account.cancelRestoration();
            else dialog.dismiss();
        });
        androidx.lifecycle.Observer<AccountModel.RestoreStatus> observer = current -> {
            if (current == null) {
                dialog.dismiss();
                return;
            }
            information.setText(current.estimate == null ? current.message : describeRestoration(current.estimate));
            restore.setEnabled(!current.busy && current.estimate != null && current.estimate.missing > 0);
            refresh.setEnabled(!current.busy);
            close.setText(current.busy ? "Interrompre" : "Fermer");
        };
        dialog.setOnDismissListener(closed -> {
            account.restoreState.removeObserver(observer);
            if (!isChangingConfigurations()) {
                account.cancelRestoration();
                account.setRestorationAssistantOpen(false);
            }
            if (restoreDialog == dialog) restoreDialog = null;
        });
        if (!reattach || account.restoreState.getValue() == null) account.inspectRestoration();
        account.restoreState.observe(this, observer);
    }

    private String describeRestoration(TripSync.RestoreEstimate estimate) {
        return "Trajets manquants sur ce téléphone : " + estimate.missing
                + "\nArchives ZIP à télécharger : " + restorationSize(estimate.bytes, estimate.unknown)
                + "\nDonnées décompressées : " + restorationSize(estimate.unpackedBytes, estimate.unknownUnpacked)
                + "\nL’espace nécessaire peut être supérieur, notamment pour la base de données et les fichiers temporaires.";
    }

    private String restorationSize(long bytes, int unknown) {
        if (unknown > 0 && bytes == 0) return "taille inconnue";
        String size = android.text.format.Formatter.formatFileSize(this, bytes);
        return unknown > 0 ? "au moins " + size + " (taille inconnue pour " + unknown + ")" : size;
    }

    private void addAccountButton(String label, Runnable click) {
        Button action = createButton(label, click);
        action.setEnabled(!account.busy());
        accountSettings.addView(action);
    }

    private void renderDevice(DeviceResolution resolution) {
        if (resolution == null) {
            accountSettings.addView(text("Le rattachement de cette installation reste à vérifier.", 14));
            addAccountButton("Vérifier le rattachement", account::refreshDevice);
        } else if (resolution.id == null) {
            accountSettings.addView(text("Cette installation n’est rattachée à aucun appareil de ce compte. L’envoi et la synchronisation attendent ton choix.", 14));
            addAccountButton("Rattacher ce téléphone", () -> chooseDevice(resolution));
            addAccountButton("Actualiser les appareils du compte", account::refreshDevice);
        } else {
            DeviceResolution.Entry entry = resolution.find(resolution.id);
            accountSettings.addView(text("Appareil rattaché · " + entry.displayName(), 16));
            String hardware = (entry.manufacturer + " " + entry.model).trim();
            accountSettings.addView(text("Fabricant et modèle · " + knownDeviceValue(hardware)
                    + "\nVersion Android · " + knownDeviceValue(entry.systemVersion)
                    + "\nDisponibilité du modèle (marché indiqué) · " + entry.availability()
                    + "\nInstallation de l’application · " + deviceDate(entry.firstInstallAtMs)
                    + "\nPremière mesure encore associée · " + deviceDate(entry.firstMeasurementAtMs)
                    + "\nTemps depuis redémarrage au dernier relevé · " + deviceUptime(entry.uptimeMs)
                    + "\nProfil relevé le · " + deviceDate(entry.profileObservedAtMs)
                    + "\nÂge physique et dernière réinitialisation · inconnus", 14));
            addAccountButton("Actualiser le profil de l’appareil", account::refreshDevice);
        }
    }

    private String deviceDate(Long millis) {
        return millis == null ? "Inconnue" : date.format(new Date(millis));
    }

    private static String knownDeviceValue(String value) {
        return value.isBlank() ? "Inconnu" : value;
    }

    private static String deviceUptime(Long millis) {
        if (millis == null) return "Inconnu";
        long minutes = millis / 60_000L;
        return minutes < 1 ? "Moins d’une minute" : minutes / 1440 + " j " + minutes / 60 % 24 + " h " + minutes % 60 + " min";
    }

    private void chooseDevice(DeviceResolution resolution) {
        List<DeviceResolution.Entry> devices = resolution.entries;
        String[] choices = new String[devices.size() + 1];
        choices[0] = "Créer un nouvel appareil";
        for (int i = 0; i < devices.size(); i++) {
            DeviceResolution.Entry entry = devices.get(i);
            choices[i + 1] = entry.displayName() + " · première mesure : " + deviceDate(entry.firstMeasurementAtMs);
        }
        new AlertDialog.Builder(this).setTitle("Rattacher cette installation")
                .setItems(choices, (dialog, which) -> {
                    DeviceResolution.Entry target = which == 0 ? null : devices.get(which - 1);
                    new AlertDialog.Builder(this).setTitle(target == null ? "Créer un nouvel appareil ?" : "Rattacher à " + target.displayName() + " ?")
                            .setMessage("Ce choix associe cette installation à ton compte sur ce serveur.\n\n" + DEVICE_PROFILE_NOTE)
                            .setPositiveButton(target == null ? "Créer l’appareil" : "Confirmer le rattachement",
                                    (confirmation, action) -> account.linkDevice(target == null ? null : target.id))
                            .setNegativeButton("Annuler", null).show();
                }).setNegativeButton("Annuler", null).show();
    }

    private void connectDialog(boolean personalToken) {
        LinearLayout form = new LinearLayout(this);
        form.setOrientation(LinearLayout.VERTICAL);
        form.setPadding(dp(20), dp(8), dp(20), dp(8));
        EditText address = input();
        address.setHint("Adresse HTTPS du serveur");
        address.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        address.setSingleLine(true);
        address.setText(settings.baseUrl().isEmpty() ? "https://netmap.chaxiraxi.ch" : settings.baseUrl());
        form.addView(address);
        EditText username = input();
        if (!personalToken) {
            username.setHint("Identifiant");
            username.setSingleLine(true);
            form.addView(username);
        }
        EditText secret = input();
        secret.setHint(personalToken ? "Jeton personnel" : "Mot de passe");
        secret.setSingleLine(true);
        secret.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        secret.setSaveEnabled(false);
        secret.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        secret.setImeOptions(android.view.inputmethod.EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING);
        form.addView(secret);
        form.addView(text("Si ce compte reconnaît cette installation, son profil est actualisé. " + DEVICE_PROFILE_NOTE, 14));
        ScrollView scroll = new ScrollView(this);
        scroll.addView(form);
        new AlertDialog.Builder(this).setTitle(personalToken ? "Connexion par jeton" : "Connexion au compte")
                .setView(scroll).setPositiveButton("Se connecter", (dialog, which) -> {
                    String value = secret.getText().toString();
                    secret.getText().clear();
                    account.connect(address.getText().toString(), username.getText().toString(), value, personalToken);
                }).setNegativeButton("Annuler", null)
                .setOnDismissListener(dialog -> secret.getText().clear()).show();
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
        try {
            verification = new NucCheck(settings.credentials());
        } catch (IllegalStateException invalidCredential) {
            message("Vérification impossible", invalidCredential.getMessage());
            return;
        }
        verification.start();
    }
    private void cancelVerification() {
        if (verification != null) { verification.close(); verification = null; }
    }
    private final class NucCheck {
        final ConnectivityManager manager = (ConnectivityManager) getSystemService(CONNECTIVITY_SERVICE);
        final AtomicBoolean cancelled = new AtomicBoolean();
        final AtomicBoolean started = new AtomicBoolean();
        final ch.chaxiraxi.networkmapper.Settings.Credentials credentials;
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
        NucCheck(ch.chaxiraxi.networkmapper.Settings.Credentials credentials) { this.credentials = credentials; }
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
                Request.Builder request = new Request.Builder().url(credentials.baseUrl + "/v1/capabilities")
                        .header("Cache-Control", "no-cache");
                if (!credentials.token.isEmpty()) request.header("Authorization", "Bearer " + credentials.token);
                call = client.newCall(request.build());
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
                // This client only uses execute(), which never starts the dispatcher's async executor.
                client.connectionPool().evictAll();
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
    private static boolean exportable(Store.Session session) {
        return SessionArchiveWriter.isExportable(session);
    }
    private void chooseExport(long[] ids) {
        if (ids.length == 0) return;
        exportSessionIds = ids.clone();
        exportDocument.launch("network-mapper-" + (ids.length == 1 ? ids[0] : ids.length + "-trajets") + ".zip");
    }
    private void exportTo(Uri uri) {
        long[] selectedIds = exportSessionIds.clone();
        io.execute(() -> {
            try {
                List<Store.Session> sessions = new ArrayList<>();
                for (long id : selectedIds) {
                    Store.Session session = store.session(id);
                    if (!exportable(session)) throw new java.io.IOException("Trajet indisponible ou encore en cours.");
                    sessions.add(session);
                }
                if (sessions.isEmpty()) throw new java.io.IOException("Les sessions à exporter ne sont plus disponibles.");
                try (OutputStream target = getContentResolver().openOutputStream(uri)) {
                    if (target == null) throw new java.io.IOException("Le document de destination ne peut pas être ouvert.");
                    SessionArchiveWriter.write(target, sessions, store::exportEvents);
                }
                postUi(() -> message("Export terminé", sessions.size() + " session(s) exportée(s)."));
            } catch (Exception error) { error(error); }
        });
    }
    private void renderImport(TripImportModel.State state) {
        if (importDialog != null) importDialog.dismiss();
        if (state == null || destroyed || isFinishing()) return;
        AlertDialog.Builder dialog = new AlertDialog.Builder(this).setTitle(state.title);
        if (state.report != null) {
            if (page.equals("history")) historyPage();
            dialog.setMessage(state.report).setPositiveButton("Fermer", (d, which) -> imports.state.setValue(null))
                    .setOnCancelListener(ignored -> imports.state.setValue(null));
        } else if (state.conflict != null) {
            ImportCoordinator.Conflict conflict = state.conflict;
            ScrollView container = new ScrollView(this);
            LinearLayout content = new LinearLayout(this);
            content.setOrientation(LinearLayout.VERTICAL);
            content.setPadding(dp(22), dp(10), dp(22), dp(12));
            container.addView(content);
            content.addView(text("Version retenue\n" + describeImport(conflict.current), 14));
            content.addView(text("Version entrante\n" + describeImport(conflict.incoming), 14));
            CheckBox all = new CheckBox(this);
            all.setText(R.string.import_apply_all);
            all.setTextColor(getColor(R.color.nm_text));
            if (conflict.number < conflict.total) {
                all.setChecked(settings.applyToAllDuplicates());
                content.addView(all);
            }
            addImportChoice(content, all, "Écraser", ImportCoordinator.Action.REPLACE);
            addImportChoice(content, all, "Ignorer", ImportCoordinator.Action.SKIP);
            addImportChoice(content, all, "Garder les deux", ImportCoordinator.Action.COPY);
            addImportChoice(content, all, "Annuler", ImportCoordinator.Action.CANCEL);
            dialog.setView(container).setOnCancelListener(ignored -> imports.choose(ImportCoordinator.Action.CANCEL, false));
        } else {
            dialog.setView(new ProgressBar(this)).setCancelable(false);
        }
        importDialog = dialog.show();
        importDialog.setCanceledOnTouchOutside(false);
    }

    private String describeImport(ImportCoordinator.Entry entry) {
        Store.Session s = entry.session;
        return entry.source + "\n" + date.format(new Date(s.startedUtc)) + " · "
                + android.text.format.DateUtils.formatElapsedTime(Math.max(0, s.endedUtc - s.startedUtc) / 1000)
                + " · " + entry.count + " mesures";
    }

    private void addImportChoice(LinearLayout content, CheckBox all, String label, ImportCoordinator.Action action) {
        content.addView(createButton(label, () -> {
            if (all.getParent() != null && action != ImportCoordinator.Action.CANCEL) {
                settings.saveApplyToAllDuplicates(all.isChecked());
            }
            imports.choose(action, all.isChecked());
        }));
    }
}
