package ch.chaxiraxi.networkmapper;

import android.Manifest;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.PackageManager;
import android.content.pm.ServiceInfo;
import android.location.Location;
import android.location.LocationListener;
import android.location.LocationManager;
import android.location.LocationRequest;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.net.TelephonyNetworkSpecifier;
import android.os.BatteryManager;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.IBinder;
import android.os.PowerManager;
import android.os.SystemClock;
import android.telephony.AccessNetworkConstants;
import android.telephony.CellIdentity;
import android.telephony.CellIdentityLte;
import android.telephony.CellIdentityNr;
import android.telephony.CellInfo;
import android.telephony.CellInfoLte;
import android.telephony.CellInfoNr;
import android.telephony.CellSignalStrength;
import android.telephony.CellSignalStrengthLte;
import android.telephony.CellSignalStrengthNr;
import android.telephony.NetworkRegistrationInfo;
import android.telephony.ServiceState;
import android.telephony.SignalStrength;
import android.telephony.SubscriptionManager;
import android.telephony.TelephonyCallback;
import android.telephony.TelephonyDisplayInfo;
import android.telephony.TelephonyManager;
import android.util.Log;

import androidx.annotation.NonNull;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.List;
import java.util.concurrent.Executor;

/** Owns a user-started recording. All acquisition state is confined to the worker looper. */
public class RecordingService extends Service {
    public static final String ACTION_START = "ch.chaxiraxi.networkmapper.START";
    public static final String ACTION_STOP = "ch.chaxiraxi.networkmapper.STOP";
    public static volatile long currentSessionId;
    public static volatile boolean starting;
    public static volatile String statusText = "Enregistrement arrêté";

    public static boolean isRunning() { return starting || currentSessionId != 0; }

    private static final String CHANNEL = "recording";
    private static final int NOTIFICATION_ID = 1;
    private HandlerThread workerThread;
    private Handler worker;
    private Store store;
    private long sessionId;
    private long startElapsed;
    private long lastTick;
    private long lastBattery;
    private long lastNotification;
    private long lastWakeRenewal;
    private Location position;
    private LocationManager locations;
    private ConnectivityManager connectivity;
    private TelephonyManager telephony;
    private RadioCallback radioCallback;
    private CellCallback cellCallback;
    private ConnectivityManager.NetworkCallback networkCallback;
    private Network network;
    private NetworkCapabilities capabilities;
    private boolean networkBlocked;
    private Boolean previousVpnActive;
    private int previousRestrictionStatus = -1;
    private int subscriptionId = SubscriptionManager.INVALID_SUBSCRIPTION_ID;
    private String previousOperator;
    private ServiceState serviceState;
    private SignalStrength signal;
    private long signalElapsed;
    private List<CellInfo> cells;
    private TelephonyDisplayInfo displayInfo;
    private JSONObject radio = new JSONObject();
    private PowerManager.WakeLock wakeLock;
    private NetworkMeasurementEngine engine;
    private boolean receiverRegistered;
    private int networkGeneration;
    private PowerManager.OnThermalStatusChangedListener thermalListener;
    private volatile int latestStartId;
    private volatile int manualStopRequestedAt;
    private int manualStopHandledAt;
    private ActiveSubscriptionCallback activeSubscriptionCallback;
    private long trackingStartedNanos;
    private StationaryRecording stationaryRecording;

    private final LocationListener locationListener = new LocationListener() {
        @Override public void onLocationChanged(@NonNull Location location) {
            if (sessionId == 0) return;
            long observed = location.getElapsedRealtimeNanos();
            long now = SystemClock.elapsedRealtimeNanos();
            if (observed < trackingStartedNanos || observed > now) return;
            if (position == null || observed > position.getElapsedRealtimeNanos()) {
                position = new Location(location);
            }
            if (stationaryRecording != null && has(Manifest.permission.ACCESS_FINE_LOCATION)
                    && now - observed <= StationaryTrip.FRESH_FIX_NANOS) {
                float speed = location.hasSpeed() && (!location.hasSpeedAccuracy() || location.getSpeedAccuracyMetersPerSecond() <= 1.5f)
                        ? location.getSpeed() : Float.NaN;
                stationaryRecording.fix(observed, location.getLatitude(), location.getLongitude(),
                        location.hasAccuracy() ? location.getAccuracy() : Float.NaN, location.isMock(), speed);
            }
            if (engine != null) {
                double accuracy = location.hasAccuracy() && !location.isMock() ? location.getAccuracy() : Double.NaN;
                engine.addPosition(location.getElapsedRealtimeNanos(), location.getLatitude(), location.getLongitude(), accuracy);
            }
            store.addRecordingEvent(sessionId, "location", locationJson(location), observed);
            updateMeasurementContext();
        }

        @Override public void onProviderEnabled(@NonNull String provider) {
            record("location_state", object("provider", provider, "enabled", true));
        }

        @Override public void onProviderDisabled(@NonNull String provider) {
            record("location_state", object("provider", provider, "enabled", false));
        }
    };

    private final BroadcastReceiver environmentReceiver = new BroadcastReceiver() {
        @Override public void onReceive(Context context, Intent intent) {
            record("environment", object("action", intent.getAction(), "airplaneMode",
                    intent.getBooleanExtra("state", false)));
            collectBattery();
        }
    };

    @Override public void onCreate() {
        super.onCreate();
        store = Store.get(this);
        StationaryReminder.clear(this);
        workerThread = new HandlerThread("network-recording");
        workerThread.start();
        worker = new Handler(workerThread.getLooper());
        locations = getSystemService(LocationManager.class);
        connectivity = getSystemService(ConnectivityManager.class);
        getSystemService(NotificationManager.class).createNotificationChannel(
                new NotificationChannel(CHANNEL, "Enregistrement de trajet", NotificationManager.IMPORTANCE_LOW));
    }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        latestStartId = startId;
        if (intent == null || ACTION_STOP.equals(intent.getAction())) {
            manualStopRequestedAt = startId;
            worker.post(() -> {
                manualStopHandledAt = startId;
                stopRecording("completed", startId);
            });
            return START_NOT_STICKY;
        }
        if (!ACTION_START.equals(intent.getAction())) return START_NOT_STICKY;
        if (!has(Manifest.permission.ACCESS_FINE_LOCATION) && !has(Manifest.permission.ACCESS_COARSE_LOCATION)) {
            starting = false;
            statusText = "Autorisation de localisation requise";
            stopSelf();
            return START_NOT_STICKY;
        }
        try {
            starting = true;
            startForeground(NOTIFICATION_ID, notification("Préparation du trajet"),
                    ServiceInfo.FOREGROUND_SERVICE_TYPE_LOCATION | ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
            worker.post(this::startRecording);
        } catch (RuntimeException error) {
            starting = false;
            statusText = "Démarrage refusé par Android : " + error.getClass().getSimpleName();
            Log.e("NetworkMapper", statusText, error);
            stopSelf();
        }
        return START_NOT_STICKY;
    }

    private void startRecording() {
        if (sessionId != 0) { starting = false; return; }
        try {
            long startedSessionId = store.startSession();
            Store.Session session = store.session(startedSessionId);
            if (session == null) throw new IllegalStateException("Session introuvable");
            sessionId = startedSessionId;
            JSONObject profile;
            try { profile = new JSONObject(session.profile); }
            catch (JSONException failure) { throw new IllegalStateException("Profil de session invalide", failure); }
            trackingStartedNanos = profile.optLong("startedElapsedNanos", SystemClock.elapsedRealtimeNanos());
            position = null;
            Settings.StationaryPolicy stationaryPolicy = new Settings(this).stationaryPolicy();
            if (stationaryPolicy.reminder || stationaryPolicy.autoStop) {
                stationaryRecording = new StationaryRecording(this, sessionId, stationaryPolicy, worker,
                        (automatic, cutoff, cutoffUtc) -> stopRecording("completed", latestStartId, automatic, cutoff, cutoffUtc));
            }
            currentSessionId = sessionId;
            starting = false;
            startElapsed = SystemClock.elapsedRealtime();
            lastTick = startElapsed;
            lastWakeRenewal = startElapsed;
            lastBattery = 0;
            lastNotification = 0;
            previousVpnActive = null;
            previousRestrictionStatus = -1;
            networkBlocked = false;
            PowerManager power = getSystemService(PowerManager.class);
            wakeLock = power.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, getPackageName() + ":recording");
            wakeLock.setReferenceCounted(false);
            wakeLock.acquire(10 * 60_000L);
            engine = new NetworkMeasurementEngine(this, store, sessionId, profile);
            record("lifecycle", object("state", "started", "profile", "cellular-only-v1",
                    "probeIntervalMs", profile.optLong("probeMs", 2000),
                    "speedIntervalMs", profile.optLong("speedMs", 60000),
                    "preciseLocation", has(Manifest.permission.ACCESS_FINE_LOCATION),
                    "phoneStatePermission", has(Manifest.permission.READ_PHONE_STATE),
                    "batteryExempt", power.isIgnoringBatteryOptimizations(getPackageName()),
                    "manufacturer", android.os.Build.MANUFACTURER, "model", android.os.Build.MODEL,
                    "androidVersion", android.os.Build.VERSION.RELEASE, "sdk", android.os.Build.VERSION.SDK_INT));
            requestLocations();
            IntentFilter filter = new IntentFilter();
            filter.addAction(Intent.ACTION_AIRPLANE_MODE_CHANGED);
            filter.addAction(Intent.ACTION_POWER_CONNECTED);
            filter.addAction(Intent.ACTION_POWER_DISCONNECTED);
            filter.addAction(PowerManager.ACTION_DEVICE_IDLE_MODE_CHANGED);
            filter.addAction(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED);
            registerReceiver(environmentReceiver, filter, null, worker, Context.RECEIVER_NOT_EXPORTED);
            receiverRegistered = true;
            thermalListener = ignored -> collectBattery();
            power.addThermalStatusListener(runnable -> worker.post(runnable), thermalListener);
            activeSubscriptionCallback = new ActiveSubscriptionCallback();
            try {
                getSystemService(TelephonyManager.class).registerTelephonyCallback(
                        runnable -> worker.post(runnable), activeSubscriptionCallback);
            } catch (SecurityException denied) {
                record("radio_permission", object("component", "active_subscription", "available", false));
            }
            configureSubscription();
            worker.post(tick);
        } catch (RuntimeException error) {
            record("error", object("component", "service_start", "error", error.toString()));
            statusText = "Enregistrement interrompu : " + error.getClass().getSimpleName();
            interruptRecording();
        }
    }

    private void requestLocations() {
        Executor executor = runnable -> worker.post(runnable);
        LocationRequest request = new LocationRequest.Builder(1000)
                .setMinUpdateIntervalMillis(1000).setMinUpdateDistanceMeters(0)
                .setQuality(LocationRequest.QUALITY_HIGH_ACCURACY).build();
        for (String provider : new String[]{LocationManager.GPS_PROVIDER, LocationManager.FUSED_PROVIDER}) {
            if (!locations.hasProvider(provider)) continue;
            try {
                locations.requestLocationUpdates(provider, request, executor, locationListener);
            } catch (SecurityException | IllegalArgumentException error) {
                record("location_state", object("provider", provider, "error", error.toString()));
            }
        }
    }

    private final Runnable tick = new Runnable() {
        @Override public void run() {
            if (sessionId == 0) return;
            long now = SystemClock.elapsedRealtime();
            try {
                if (now - lastTick > 5000) {
                    record("measurement_gap", object("startElapsedMs", lastTick, "endElapsedMs", now,
                            "durationMs", now - lastTick));
                }
                lastTick = now;
                configureSubscription();
                if (!has(Manifest.permission.ACCESS_FINE_LOCATION) && !has(Manifest.permission.ACCESS_COARSE_LOCATION)) {
                    record("permission", object("permission", "location", "granted", false));
                    interruptRecording();
                    return;
                }
                if (stationaryRecording != null && manualStopRequestedAt <= manualStopHandledAt
                        && stationaryRecording.check(SystemClock.elapsedRealtimeNanos(), System.currentTimeMillis(),
                                has(Manifest.permission.ACCESS_FINE_LOCATION))) return;
                refreshRadio(false);
                JSONObject sample = snapshot();
                engine.setContext(sample);
                record("sample", sample);
                statusText = "Trajet en cours · " + radio.optString("operatorName", "Opérateur inconnu")
                        + " · " + engine.getConnectivityState();
                if (stationaryRecording != null && stationaryRecording.reminderUnavailable()) {
                    statusText += "\nRappel d’immobilité indisponible · trajet conservé";
                }
                if (now - lastBattery >= 30_000) collectBattery();
                if (now - lastWakeRenewal >= 5 * 60_000L) {
                    wakeLock.acquire(10 * 60_000L);
                    lastWakeRenewal = now;
                }
                if (now - lastNotification >= 5000) {
                    long minutes = (now - startElapsed) / 60_000;
                    getSystemService(NotificationManager.class).notify(NOTIFICATION_ID,
                            notification(minutes + " min · " + radio.optString("operatorName", "Recherche réseau")));
                    lastNotification = now;
                }
            } catch (RuntimeException error) {
                record("error", object("component", "sampling", "error", error.toString()));
                if (engine == null) {
                    interruptRecording();
                    return;
                }
            }
            worker.postDelayed(this, 1000);
        }
    };

    private void configureSubscription() {
        int selected = SubscriptionManager.getActiveDataSubscriptionId();
        if (!SubscriptionManager.isValidSubscriptionId(selected)) selected = SubscriptionManager.getDefaultDataSubscriptionId();
        if (selected == subscriptionId && networkCallback != null) return;
        if (engine != null) engine.invalidateContext("subscription_changed");
        releaseNetwork();
        if (telephony != null && radioCallback != null) {
            try { telephony.unregisterTelephonyCallback(radioCallback); } catch (RuntimeException ignored) { }
        }
        if (telephony != null && cellCallback != null) {
            try { telephony.unregisterTelephonyCallback(cellCallback); } catch (RuntimeException ignored) { }
        }
        subscriptionId = selected;
        previousOperator = null;
        serviceState = null;
        signal = null;
        cells = null;
        displayInfo = null;
        telephony = getSystemService(TelephonyManager.class);
        if (SubscriptionManager.isValidSubscriptionId(selected)) telephony = telephony.createForSubscriptionId(selected);
        radioCallback = new RadioCallback();
        try {
            telephony.registerTelephonyCallback(runnable -> worker.post(runnable), radioCallback);
        } catch (SecurityException error) {
            record("radio_permission", object("available", false, "reason", error.getClass().getSimpleName()));
        }
        cellCallback = new CellCallback();
        if (has(Manifest.permission.ACCESS_FINE_LOCATION) && has(Manifest.permission.READ_PHONE_STATE)) {
            try {
                telephony.registerTelephonyCallback(runnable -> worker.post(runnable), cellCallback);
            } catch (SecurityException error) {
                record("radio_permission", object("component", "cell_info", "available", false));
            }
        }
        record("network", object("state", "requesting_cellular", "subscriptionId", selected));
        refreshRadio(true);
        NetworkRequest.Builder builder = new NetworkRequest.Builder()
                .addTransportType(NetworkCapabilities.TRANSPORT_CELLULAR)
                .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN);
        if (SubscriptionManager.isValidSubscriptionId(selected)) {
            builder.setNetworkSpecifier(new TelephonyNetworkSpecifier.Builder().setSubscriptionId(selected).build());
        }
        networkCallback = new ConnectivityManager.NetworkCallback() {
            private final int generation = networkGeneration;
            @Override public void onAvailable(@NonNull Network available) {
                if (generation != networkGeneration || sessionId == 0) return;
                network = available;
                capabilities = null;
                networkBlocked = false;
                engine.setNetwork(available, snapshot());
                record("network", object("state", "available", "networkHandle", available.getNetworkHandle()));
                updateMeasurementContext();
            }

            @Override public void onCapabilitiesChanged(@NonNull Network available, @NonNull NetworkCapabilities changed) {
                if (generation != networkGeneration || sessionId == 0) return;
                if (!available.equals(network)) return;
                capabilities = changed;
                record("network", object("state", "capabilities", "networkHandle", available.getNetworkHandle(),
                        "validated", changed.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED),
                        "suspended", !changed.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_SUSPENDED),
                        "captivePortal", changed.hasCapability(NetworkCapabilities.NET_CAPABILITY_CAPTIVE_PORTAL)));
                updateMeasurementContext();
            }

            @Override public void onLinkPropertiesChanged(@NonNull Network available, @NonNull LinkProperties properties) {
                if (generation != networkGeneration || sessionId == 0) return;
                if (!available.equals(network)) return;
                record("network", object("state", "link", "networkHandle", available.getNetworkHandle(),
                        "interface", properties.getInterfaceName(), "addresses", properties.getLinkAddresses().toString(),
                        "dnsServers", properties.getDnsServers().toString()));
            }

            @Override public void onLost(@NonNull Network lost) {
                if (generation != networkGeneration || sessionId == 0) return;
                if (!lost.equals(network)) return;
                network = null;
                capabilities = null;
                networkBlocked = false;
                engine.setNetwork(null, snapshot());
                record("network", object("state", "lost", "networkHandle", lost.getNetworkHandle()));
                updateMeasurementContext();
            }

            @Override public void onUnavailable() {
                if (generation != networkGeneration || sessionId == 0) return;
                network = null;
                capabilities = null;
                networkBlocked = false;
                engine.setNetwork(null, snapshot());
                record("network", object("state", "unavailable"));
            }

            @Override public void onBlockedStatusChanged(@NonNull Network selected, boolean blocked) {
                if (generation != networkGeneration || sessionId == 0 || !selected.equals(network)) return;
                networkBlocked = blocked;
                record("network", object("state", "blocked_status", "networkHandle", selected.getNetworkHandle(),
                        "networkBlocked", blocked));
                record("restriction", object("kind", "cellular_network_blocked", "networkHandle", selected.getNetworkHandle(),
                        "networkBlocked", blocked));
                updateMeasurementContext();
            }
        };
        try {
            connectivity.requestNetwork(builder.build(), networkCallback, worker);
        } catch (SecurityException | IllegalArgumentException error) {
            record("network", object("state", "request_rejected", "reason", error.toString()));
            networkCallback = null;
        }
    }

    private final class RadioCallback extends TelephonyCallback implements TelephonyCallback.ServiceStateListener,
            TelephonyCallback.SignalStrengthsListener, TelephonyCallback.DisplayInfoListener,
            TelephonyCallback.DataConnectionStateListener {
        @Override public void onServiceStateChanged(@NonNull ServiceState state) {
            if (this != radioCallback) return;
            serviceState = state; refreshRadio(true);
        }
        @Override public void onSignalStrengthsChanged(@NonNull SignalStrength strength) {
            if (this != radioCallback) return;
            signal = strength; signalElapsed = SystemClock.elapsedRealtime(); refreshRadio(true);
        }
        @Override public void onDisplayInfoChanged(@NonNull TelephonyDisplayInfo info) {
            if (this != radioCallback) return;
            displayInfo = info; refreshRadio(true);
        }
        @Override public void onDataConnectionStateChanged(int state, int type) {
            if (this != radioCallback) return;
            record("radio_data", object("state", state, "radioType", type, "subscriptionId", subscriptionId));
            refreshRadio(true);
        }
    }

    private final class CellCallback extends TelephonyCallback implements TelephonyCallback.CellInfoListener {
        @Override public void onCellInfoChanged(@NonNull List<CellInfo> info) {
            if (this != cellCallback) return;
            cells = info;
            refreshRadio(true);
        }
    }

    private final class ActiveSubscriptionCallback extends TelephonyCallback
            implements TelephonyCallback.ActiveDataSubscriptionIdListener {
        @Override public void onActiveDataSubscriptionIdChanged(int selected) {
            if (sessionId == 0 || this != activeSubscriptionCallback) return;
            record("subscription_change", object("activeDataSubscriptionId", selected));
            configureSubscription();
        }
    }

    private void refreshRadio(boolean emitEvent) {
        if (telephony == null || sessionId == 0) return;
        JSONObject next = object("subscriptionId", subscriptionId);
        String operator = "";
        try {
            operator = telephony.getNetworkOperator();
            put(next, "operatorName", telephony.getNetworkOperatorName());
            put(next, "country", telephony.getNetworkCountryIso());
            put(next, "roaming", telephony.isNetworkRoaming());
            put(next, "mobileDataEnabled", telephony.isDataEnabled());
        } catch (SecurityException ignored) { }
        if (serviceState != null) {
            put(next, "serviceState", serviceState.getState());
            for (NetworkRegistrationInfo registration : serviceState.getNetworkRegistrationInfoList()) {
                if ((registration.getDomain() & NetworkRegistrationInfo.DOMAIN_PS) != 0
                        && registration.getTransportType() == AccessNetworkConstants.TRANSPORT_TYPE_WWAN) {
                    put(next, "dataRegistered", registration.isNetworkRegistered());
                    put(next, "dataRoaming", registration.isNetworkRoaming());
                    if (registration.isNetworkRegistered()) {
                        String registered = registration.getRegisteredPlmn();
                        if (registered != null) operator = registered;
                    } else operator = "";
                }
            }
        }
        put(next, "operator", operator);
        if (operator.length() >= 5) {
            put(next, "mcc", operator.substring(0, 3));
            put(next, "mnc", operator.substring(3));
        }
        if (previousOperator != null && !previousOperator.equals(operator)) {
            // Measurements from the previous operator cannot describe the newly registered network.
            cells = null;
            signal = null;
            displayInfo = null;
            record("operator_change", object("previous", previousOperator, "operator", operator,
                    "subscriptionId", subscriptionId));
        }
        previousOperator = operator;
        int type = TelephonyManager.NETWORK_TYPE_UNKNOWN;
        try { type = telephony.getDataNetworkType(); } catch (SecurityException ignored) { }
        put(next, "radioType", type);
        put(next, "technology", radioName(type));
        if (displayInfo != null) {
            put(next, "displayType", displayInfo.getOverrideNetworkType());
            put(next, "displayNetworkType", displayInfo.getNetworkType());
        }
        if (signal != null) {
            put(next, "signalAgeMs", SystemClock.elapsedRealtime() - signalElapsed);
            for (CellSignalStrength strength : signal.getCellSignalStrengths()) appendSignal(next, strength);
        }
        JSONArray cellData = new JSONArray();
        if (cells != null) {
            for (CellInfo cell : cells) {
                if (!cell.isRegistered() && cell.getCellConnectionStatus() != CellInfo.CONNECTION_SECONDARY_SERVING) continue;
                JSONObject info = object("registered", cell.isRegistered(), "connectionStatus", cell.getCellConnectionStatus(),
                        "ageMs", SystemClock.elapsedRealtime() - cell.getTimestampMillis());
                CellIdentity identity = null;
                if (cell instanceof CellInfoLte) {
                    CellInfoLte lte = (CellInfoLte) cell;
                    identity = lte.getCellIdentity();
                    CellIdentityLte id = lte.getCellIdentity();
                    available(info, "cellId", id.getCi()); available(info, "tac", id.getTac());
                    available(info, "pci", id.getPci()); available(info, "earfcn", id.getEarfcn());
                    put(info, "bands", integers(id.getBands()));
                    appendSignal(info, lte.getCellSignalStrength());
                } else if (cell instanceof CellInfoNr) {
                    CellInfoNr nr = (CellInfoNr) cell;
                    identity = nr.getCellIdentity();
                    if (identity instanceof CellIdentityNr) {
                        CellIdentityNr id = (CellIdentityNr) identity;
                        if (id.getNci() != CellInfo.UNAVAILABLE_LONG) put(info, "cellId", id.getNci());
                        available(info, "tac", id.getTac()); available(info, "pci", id.getPci());
                        available(info, "nrarfcn", id.getNrarfcn());
                        put(info, "bands", integers(id.getBands()));
                    }
                    appendSignal(info, nr.getCellSignalStrength());
                }
                put(info, "type", cell.getClass().getSimpleName());
                if (identity != null) put(info, "identity", identity.toString());
                cellData.put(info);
            }
        }
        put(next, "cells", cellData);
        radio = next;
        if (emitEvent) record("radio", snapshot());
        updateMeasurementContext();
    }

    private static void appendSignal(JSONObject json, CellSignalStrength strength) {
        available(json, "signalDbm", strength.getDbm());
        put(json, "signalLevel", strength.getLevel());
        if (strength instanceof CellSignalStrengthLte) {
            CellSignalStrengthLte lte = (CellSignalStrengthLte) strength;
            available(json, "rsrp", lte.getRsrp()); available(json, "rsrq", lte.getRsrq());
            available(json, "rssnr", lte.getRssnr());
        } else if (strength instanceof CellSignalStrengthNr) {
            CellSignalStrengthNr nr = (CellSignalStrengthNr) strength;
            available(json, "ssRsrp", nr.getSsRsrp()); available(json, "ssRsrq", nr.getSsRsrq());
            available(json, "ssSinr", nr.getSsSinr());
        }
    }

    private JSONObject snapshot() {
        JSONObject result = copy(radio);
        if (position != null) {
            long age = Math.max(0, (SystemClock.elapsedRealtimeNanos() - position.getElapsedRealtimeNanos()) / 1_000_000);
            put(result, "locationAgeMs", age);
            put(result, "ageMs", age);
            if (age <= 3000) {
                put(result, "latitude", position.getLatitude()); put(result, "longitude", position.getLongitude());
                if (position.hasAccuracy()) put(result, "accuracy", position.getAccuracy());
                if (position.hasSpeed()) put(result, "speedMps", position.getSpeed());
            }
        }
        if (network != null) put(result, "networkHandle", network.getNetworkHandle());
        put(result, "cellularAvailable", network != null);
        put(result, "networkBlocked", networkBlocked);
        Network defaultNetwork = connectivity.getActiveNetwork();
        NetworkCapabilities defaultCapabilities = defaultNetwork == null ? null : connectivity.getNetworkCapabilities(defaultNetwork);
        boolean vpnActive = defaultCapabilities != null && defaultCapabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN);
        int restrictionStatus = connectivity.getRestrictBackgroundStatus();
        put(result, "vpnActive", vpnActive);
        put(result, "backgroundRestrictionStatus", restrictionStatus);
        if (previousVpnActive == null || previousVpnActive != vpnActive || previousRestrictionStatus != restrictionStatus) {
            record("restriction", object("kind", "system_network_policy", "vpnActive", vpnActive,
                    "backgroundRestrictionStatus", restrictionStatus));
            previousVpnActive = vpnActive;
            previousRestrictionStatus = restrictionStatus;
        }
        if (capabilities != null) {
            put(result, "validated", capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED));
            put(result, "suspended", !capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_SUSPENDED));
        }
        if (engine != null) put(result, "status", engine.getConnectivityState());
        return result;
    }

    private void updateMeasurementContext() {
        if (engine != null && sessionId != 0) engine.setContext(snapshot());
    }

    private JSONObject locationJson(Location location) {
        JSONObject json = object("latitude", location.getLatitude(), "longitude", location.getLongitude(),
                "provider", location.getProvider(), "fixUtcMs", location.getTime(),
                "measuredElapsedNanos", location.getElapsedRealtimeNanos(), "mock", location.isMock());
        if (location.hasAccuracy()) put(json, "accuracy", location.getAccuracy());
        if (location.hasSpeed()) put(json, "speedMps", location.getSpeed());
        if (location.hasAltitude()) put(json, "altitudeM", location.getAltitude());
        if (location.hasBearing()) put(json, "bearing", location.getBearing());
        return json;
    }

    private void collectBattery() {
        lastBattery = SystemClock.elapsedRealtime();
        Intent battery = registerReceiver(null, new IntentFilter(Intent.ACTION_BATTERY_CHANGED));
        PowerManager power = getSystemService(PowerManager.class);
        JSONObject json = object("thermalStatus", power.getCurrentThermalStatus(),
                "powerSave", power.isPowerSaveMode(), "deviceIdle", power.isDeviceIdleMode());
        if (battery != null) {
            int scale = battery.getIntExtra(BatteryManager.EXTRA_SCALE, 100);
            int level = battery.getIntExtra(BatteryManager.EXTRA_LEVEL, -1);
            if (level >= 0 && scale > 0) put(json, "percent", level * 100.0 / scale);
            put(json, "plugged", battery.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0));
            put(json, "temperatureC", battery.getIntExtra(BatteryManager.EXTRA_TEMPERATURE, 0) / 10.0);
        }
        record("battery", json);
    }

    private void releaseNetwork() {
        networkGeneration++;
        if (networkCallback != null) {
            try { connectivity.unregisterNetworkCallback(networkCallback); } catch (RuntimeException ignored) { }
            networkCallback = null;
        }
        network = null;
        capabilities = null;
        networkBlocked = false;
        if (engine != null) engine.setNetwork(null, snapshot());
    }

    private void interruptRecording() {
        stopRecording("interrupted", latestStartId);
    }

    private void stopRecording(String status, int stopStartId) {
        stopRecording(status, stopStartId, false, 0, 0);
    }

    private void stopRecording(String status, int stopStartId, boolean automatic, long cutoff, long cutoffUtc) {
        worker.removeCallbacks(tick);
        if (stationaryRecording != null) {
            stationaryRecording.close();
            stationaryRecording = null;
        }
        if (engine != null) { engine.close(); engine = null; }
        releaseNetwork();
        if (locations != null) locations.removeUpdates(locationListener);
        if (telephony != null && radioCallback != null) {
            try { telephony.unregisterTelephonyCallback(radioCallback); } catch (RuntimeException ignored) { }
        }
        if (telephony != null && cellCallback != null) {
            try { telephony.unregisterTelephonyCallback(cellCallback); } catch (RuntimeException ignored) { }
        }
        if (receiverRegistered) { unregisterReceiver(environmentReceiver); receiverRegistered = false; }
        if (thermalListener != null) {
            getSystemService(PowerManager.class).removeThermalStatusListener(thermalListener);
            thermalListener = null;
        }
        if (activeSubscriptionCallback != null) {
            try {
                getSystemService(TelephonyManager.class).unregisterTelephonyCallback(activeSubscriptionCallback);
            } catch (RuntimeException ignored) { }
            activeSubscriptionCallback = null;
        }
        if (wakeLock != null && wakeLock.isHeld()) wakeLock.release();
        if (sessionId != 0) {
            try {
                if (automatic && manualStopRequestedAt > manualStopHandledAt) {
                    automatic = false;
                    cutoff = 0;
                }
                if (cutoff == 0) record("lifecycle", object("state", status));
                if (automatic) store.finishStationarySession(sessionId, cutoff, cutoffUtc);
                else store.finishSession(sessionId, status);
            } catch (RuntimeException failure) {
                Log.e("NetworkMapper", "Impossible de clôturer l’enregistrement", failure);
                automatic = false;
                status = "interrupted";
                try { store.finishSession(sessionId, status); }
                catch (RuntimeException retry) { Log.e("NetworkMapper", "Clôture de secours impossible", retry); }
            }
        }
        sessionId = 0;
        currentSessionId = 0;
        starting = latestStartId > stopStartId;
        statusText = automatic ? "Enregistrement arrêté après immobilité"
                : "completed".equals(status) ? "Enregistrement terminé" : "Enregistrement interrompu";
        if (AccountModel.get(getApplication()).automatic()) SyncJob.scheduleSoon(this);
        stopForeground(STOP_FOREGROUND_REMOVE);
        // A subsequent START intent may already be queued while cancellation is finishing.
        // That newer command must be allowed to start its own session on this service instance.
        stopSelf(stopStartId);
    }

    @Override public void onDestroy() {
        worker.post(() -> {
            if (sessionId != 0) interruptRecording();
            workerThread.quitSafely();
        });
        super.onDestroy();
    }

    @Override public IBinder onBind(Intent intent) { return null; }

    private Notification notification(String text) {
        Intent launch = getPackageManager().getLaunchIntentForPackage(getPackageName());
        PendingIntent open = launch == null ? null : PendingIntent.getActivity(this, 0, launch,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        PendingIntent stop = PendingIntent.getService(this, 1, new Intent(this, RecordingService.class).setAction(ACTION_STOP),
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        return new Notification.Builder(this, CHANNEL).setContentTitle("Network Mapper · enregistrement")
                .setContentText(text).setSmallIcon(android.R.drawable.ic_menu_mylocation)
                .setOngoing(true).setOnlyAlertOnce(true).setContentIntent(open)
                .addAction(new Notification.Action.Builder(null, "Arrêter", stop).build()).build();
    }

    private boolean has(String permission) { return checkSelfPermission(permission) == PackageManager.PERMISSION_GRANTED; }

    private void record(String kind, JSONObject data) {
        if (sessionId != 0) store.addRecordingEvent(sessionId, kind, data);
    }

    private static JSONObject object(Object... fields) {
        JSONObject result = new JSONObject();
        for (int i = 0; i < fields.length; i += 2) put(result, (String) fields[i], fields[i + 1]);
        return result;
    }

    private static void put(JSONObject json, String key, Object value) {
        try { json.put(key, value); } catch (JSONException ignored) { }
    }

    private static void available(JSONObject json, String key, int value) {
        if (value != CellInfo.UNAVAILABLE) put(json, key, value);
    }

    private static JSONObject copy(JSONObject value) {
        try { return new JSONObject(value.toString()); } catch (JSONException ignored) { return new JSONObject(); }
    }

    private static JSONArray integers(int[] values) {
        JSONArray result = new JSONArray();
        for (int value : values) result.put(value);
        return result;
    }

    private static String radioName(int type) {
        switch (type) {
            case TelephonyManager.NETWORK_TYPE_NR: return "5G NR";
            case TelephonyManager.NETWORK_TYPE_LTE: return "4G LTE";
            case TelephonyManager.NETWORK_TYPE_HSPAP: return "3G HSPA+";
            case TelephonyManager.NETWORK_TYPE_HSPA:
            case TelephonyManager.NETWORK_TYPE_HSDPA:
            case TelephonyManager.NETWORK_TYPE_HSUPA:
            case TelephonyManager.NETWORK_TYPE_UMTS: return "3G";
            case TelephonyManager.NETWORK_TYPE_EDGE:
            case TelephonyManager.NETWORK_TYPE_GPRS:
            case TelephonyManager.NETWORK_TYPE_GSM: return "2G";
            default: return "Inconnu";
        }
    }
}
