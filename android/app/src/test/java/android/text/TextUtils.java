package android.text;

// Test-only: media3's Format and TrackGroup call this, and android.jar's stub throws in JVM tests.
public class TextUtils {
    public static boolean isEmpty(CharSequence s) {
        return s == null || s.length() == 0;
    }
}
