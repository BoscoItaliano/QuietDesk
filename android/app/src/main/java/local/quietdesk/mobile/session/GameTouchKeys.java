package local.quietdesk.mobile.session;

import java.util.Arrays;
import java.util.HashSet;
import java.util.Locale;
import java.util.Set;

/** Ordered bindings for up, left, down, right, turn left and turn right. */
final class GameTouchKeys {
    static final String DEFAULT = "W A S D LEFT RIGHT";

    static String[] parse(String text) {
        if (text.length() > 64) return null;
        String[] keys = text.trim().toUpperCase(Locale.ROOT).split("\\s+");
        Set<String> unique = new HashSet<>(Arrays.asList(keys));
        if (keys.length != 6 || unique.size() != keys.length) return null;
        for (String key : keys) {
            if (!key.matches("[A-Z0-9]|UP|LEFT|DOWN|RIGHT|SPACE")) return null;
        }
        return keys;
    }
}
