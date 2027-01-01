package ch.chaxiraxi.networkmapper;

import android.app.job.JobInfo;
import android.app.job.JobParameters;
import android.app.job.JobScheduler;
import android.app.job.JobService;
import android.content.ComponentName;
import android.content.Context;

public final class SyncJob extends JobService {
    private static final int PERIODIC = 300;
    private static final int SOON = 301;
    private volatile JobParameters active;

    static void configure(Context context, boolean enabled) {
        configure(context, enabled, true);
    }

    static void configure(Context context, boolean enabled, boolean soon) {
        JobScheduler jobs = context.getSystemService(JobScheduler.class);
        if (!enabled) {
            jobs.cancel(PERIODIC);
            jobs.cancel(SOON);
        } else {
            if (jobs.getPendingJob(PERIODIC) == null) {
                jobs.schedule(job(context, PERIODIC).setPeriodic(15 * 60_000L).build());
            }
            if (soon) scheduleSoon(context);
        }
    }

    static void scheduleSoon(Context context) {
        JobScheduler jobs = context.getSystemService(JobScheduler.class);
        if (jobs.getPendingJob(SOON) == null) {
            jobs.schedule(job(context, SOON).setMinimumLatency(5000L).build());
        }
    }

    private static JobInfo.Builder job(Context context, int id) {
        return new JobInfo.Builder(id, new ComponentName(context, SyncJob.class))
                .setPersisted(true).setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY);
    }

    @Override public boolean onStartJob(JobParameters params) {
        if (active != null) return false;
        AccountModel model = AccountModel.get(getApplication());
        if (!model.automatic()) return false;
        active = params;
        boolean started = model.autoSync(() -> active != params, retry -> {
            if (active != params) return;
            active = null;
            jobFinished(params, retry);
        });
        if (!started) active = null;
        return started;
    }

    @Override public boolean onStopJob(JobParameters params) {
        if (active == params) active = null;
        return AccountModel.get(getApplication()).automatic();
    }
}
