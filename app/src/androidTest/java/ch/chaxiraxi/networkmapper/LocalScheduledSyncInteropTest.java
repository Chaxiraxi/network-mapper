package ch.chaxiraxi.networkmapper;

import android.app.Application;
import android.app.job.JobScheduler;
import android.content.Context;
import android.os.Bundle;

import androidx.test.ext.junit.runners.AndroidJUnit4;
import androidx.test.platform.app.InstrumentationRegistry;

import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;

import java.util.List;

import okhttp3.OkHttpClient;

import static org.junit.Assert.*;
import static org.junit.Assume.assumeTrue;

/** Schedules a synthetic incremental synchronization, with a targeted fallback trigger. */
@RunWith(AndroidJUnit4.class)
public class LocalScheduledSyncInteropTest {
    @Test public void scheduledJobForAlice() throws Exception { exerciseScheduledJob("alice"); }

    @Test public void scheduledJobForBob() throws Exception { exerciseScheduledJob("bob"); }

    private void exerciseScheduledJob(String username) throws Exception {
        Bundle args = InstrumentationRegistry.getArguments();
        assumeTrue("Opt-in isolated interop", "true".equals(args.getString("interopEnabled")));
        Context app = InstrumentationRegistry.getInstrumentation().getTargetContext();
        assertEquals("ch.chaxiraxi.networkmapper.v01test", app.getPackageName());
        String base = AccountApi.baseAddress(args.getString("interopBaseUrl"));
        assertTrue(base.startsWith("https://127.0.0.1:") || base.startsWith("https://localhost:"));
        String password = args.getString(username + "Password");
        OkHttpClient client = LocalServerInteropTest.testClient(args.getString("tlsCertificate"));
        AccountApi api = new AccountApi(client);
        AccountApi.Login login = api.login(base, username, password);
        Settings settings = new Settings(app);
        assertNull(settings.account());
        Store store = Store.get(app);
        assertTrue("Isolated package must have no pre-existing sessions", store.syncSessions().isEmpty());
        Settings.Credentials credentials = new Settings.Credentials(base, login.token, login.identity, true);
        AccountModel model = AccountModel.get((Application) app.getApplicationContext());
        JobScheduler jobs = app.getSystemService(JobScheduler.class);
        assertNull(jobs.getPendingJob(300));
        assertNull(jobs.getPendingJob(301));
        Store.Session fixture = new Store.Session();
        fixture.startedUtc = 1700000000000L;
        fixture.endedUtc = fixture.startedUtc + 2000;
        fixture.status = "completed";
        fixture.profile = "{}";
        boolean uploaded = false;
        try {
            settings.saveAccount(base, login, true);
            String installation = settings.installationId();
            if (api.resolveDevice(credentials, installation).id == null) {
                api.linkDevice(credentials, installation, null, new JSONObject());
            }
            InstrumentationRegistry.getInstrumentation().runOnMainSync(() -> model.setAutomatic(true));
            waitIdle(model);
            assertTrue(model.automatic());
            assertNotNull(jobs.getPendingJob(301));
            Bundle scheduled = new Bundle();
            scheduled.putString("jobScheduled", "301 present");
            InstrumentationRegistry.getInstrumentation().sendStatus(0, scheduled);
            Store.Event event = new Store.Event();
            event.utc = fixture.startedUtc;
            event.elapsedNanos = 1000000L;
            event.kind = "sample";
            event.json = "{\"synthetic\":1}";
            store.importSession(fixture, List.of(event), false);
            long spontaneousWaitMs = "true".equals(args.getString("extendedJobObservation")) ? 120_000L : 15_000L;
            uploaded = waitForTrip(api, credentials, installation, fixture.uuid, spontaneousWaitMs);
            boolean spontaneous = uploaded;
            Bundle observation = new Bundle();
            observation.putString("jobObservation", "waitMs=" + spontaneousWaitMs + ",uploaded=" + spontaneous
                    + ",pending=" + (jobs.getPendingJob(301) != null)
                    + ",pendingReason=" + jobs.getPendingJobReason(301));
            InstrumentationRegistry.getInstrumentation().sendStatus(0, observation);
            if (!uploaded) {
                try (android.os.ParcelFileDescriptor ignored = InstrumentationRegistry.getInstrumentation()
                        .getUiAutomation().executeShellCommand("cmd jobscheduler run -f ch.chaxiraxi.networkmapper.v01test 301")) {
                    // The command targets only the test package and does not change system settings.
                }
                uploaded = waitForTrip(api, credentials, installation, fixture.uuid, 20000);
            }
            assertTrue("Scheduled job did not upload its synthetic trip", uploaded);
            Bundle evidence = new Bundle();
            evidence.putString("jobTrigger", spontaneous ? "spontaneous" : "targeted-shell-fallback");
            InstrumentationRegistry.getInstrumentation().sendStatus(0, evidence);
        } finally {
            waitIdle(model);
            InstrumentationRegistry.getInstrumentation().runOnMainSync(() -> model.setAutomatic(false));
            waitIdle(model);
            Store.Session local = store.sessionByUuid(fixture.uuid);
            if (local != null) store.deleteSessions(List.of(local.id));
            if (uploaded) LocalDeviceIdentityInteropTest.deleteSyntheticTrip(client, base, username, password, fixture.uuid);
            settings.clearAccount();
            api.logout(credentials);
        }
        assertNull(jobs.getPendingJob(300));
        assertNull(jobs.getPendingJob(301));
    }

    private static void waitIdle(AccountModel model) throws Exception {
        for (int attempt = 0; attempt < 100 && model.busy(); attempt++) Thread.sleep(100);
        assertFalse("Account operation still busy", model.busy());
    }

    private static boolean waitForTrip(AccountApi api, Settings.Credentials credentials, String device,
                                       String uuid, long timeoutMs) throws Exception {
        long deadline = android.os.SystemClock.elapsedRealtime() + timeoutMs;
        while (android.os.SystemClock.elapsedRealtime() < deadline) {
            long cursor = 0;
            for (int page = 0; page < 100; page++) {
                JSONObject result = api.syncPage(credentials, device, cursor);
                JSONArray changes = result.getJSONArray("changes");
                for (int i = 0; i < changes.length(); i++) {
                    JSONObject change = changes.getJSONObject(i);
                    if (uuid.equals(change.optString("uuid")) && !change.optBoolean("deleted")) return true;
                }
                if (!result.getBoolean("hasMore")) break;
                cursor = result.getLong("cursor");
            }
            Thread.sleep(500);
        }
        return false;
    }
}
