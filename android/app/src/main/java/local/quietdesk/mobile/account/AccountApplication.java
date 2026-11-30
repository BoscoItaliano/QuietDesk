package local.quietdesk.mobile.account;

import android.app.Application;

public final class AccountApplication extends Application {
    @Override public void onCreate() {
        super.onCreate();
        AccountManager.get(this);
    }

    @Override public void onTerminate() {
        AccountManager.get(this).stop();
        super.onTerminate();
    }
}
