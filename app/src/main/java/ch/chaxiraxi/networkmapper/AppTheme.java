package ch.chaxiraxi.networkmapper;

import android.content.Context;
import android.content.res.Configuration;
import androidx.appcompat.app.AppCompatDelegate;

/** Application-wide preference. Android resources select the matching palette. */
public final class AppTheme {
    private AppTheme() {}
    public static String mode(Context context) { return new Settings(context).themeMode(); }
    public static void setMode(Context context, String mode) {
        new Settings(context).saveThemeMode(mode);
        applySaved(context);
    }
    public static void applySaved(Context context) {
        String mode = mode(context);
        int nightMode = AppCompatDelegate.MODE_NIGHT_FOLLOW_SYSTEM;
        if ("light".equals(mode)) nightMode = AppCompatDelegate.MODE_NIGHT_NO;
        if ("dark".equals(mode)) nightMode = AppCompatDelegate.MODE_NIGHT_YES;
        AppCompatDelegate.setDefaultNightMode(nightMode);
    }
    public static boolean isDark(Context context) {
        return (context.getResources().getConfiguration().uiMode & Configuration.UI_MODE_NIGHT_MASK)
                == Configuration.UI_MODE_NIGHT_YES;
    }
}
