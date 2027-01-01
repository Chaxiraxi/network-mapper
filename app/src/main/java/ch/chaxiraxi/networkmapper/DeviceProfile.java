package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.SystemClock;

import org.json.JSONException;
import org.json.JSONObject;

final class DeviceProfile {
    static JSONObject read(Context context) throws JSONException {
        Object installed = JSONObject.NULL;
        try {
            long firstInstall = context.getPackageManager().getPackageInfo(context.getPackageName(), 0).firstInstallTime;
            if (firstInstall > 0) installed = firstInstall;
        } catch (PackageManager.NameNotFoundException ignored) {
            // Package installation metadata is optional.
        }
        return new JSONObject().put("manufacturer", known(Build.MANUFACTURER))
                .put("model", known(Build.MODEL)).put("systemVersion", known(Build.VERSION.RELEASE))
                .put("firstInstallAtMs", installed).put("uptimeMs", SystemClock.elapsedRealtime())
                .put("profileObservedAtMs", System.currentTimeMillis());
    }

    private static String known(String value) {
        return value == null || value.equalsIgnoreCase("unknown") ? "" : value;
    }

    private DeviceProfile() { }
}
