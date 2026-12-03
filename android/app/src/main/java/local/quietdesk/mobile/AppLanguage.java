package local.quietdesk.mobile;

import android.app.LocaleManager;
import android.content.Context;
import android.content.res.Configuration;
import android.os.Build;
import android.os.LocaleList;

public final class AppLanguage {
    private static final String PREFERENCES = "app_language";

    private AppLanguage() {}

    public static String choice(Context context) {
        if (Build.VERSION.SDK_INT >= 33) {
            return context.getSystemService(LocaleManager.class).getApplicationLocales().toLanguageTags();
        }
        return context.getSharedPreferences(PREFERENCES, Context.MODE_PRIVATE).getString("tag", "");
    }

    static void set(Context context, String tag) {
        if (Build.VERSION.SDK_INT >= 33) {
            context.getSystemService(LocaleManager.class).setApplicationLocales(LocaleList.forLanguageTags(tag));
        } else {
            context.getSharedPreferences(PREFERENCES, Context.MODE_PRIVATE).edit().putString("tag", tag).apply();
        }
    }

    public static Context wrap(Context base) {
        if (Build.VERSION.SDK_INT >= 33) return base;
        String tag = choice(base);
        if (tag.isEmpty()) return base;
        Configuration configuration = new Configuration();
        configuration.setLocales(LocaleList.forLanguageTags(tag));
        return base.createConfigurationContext(configuration);
    }
}
