package ch.chaxiraxi.networkmapper;

import android.content.Context;
import org.mapsforge.core.graphics.Bitmap;
import org.mapsforge.map.rendertheme.ThemeCallback;
import org.mapsforge.map.rendertheme.renderinstruction.RenderInstruction;

/** Recolors the built-in vector theme before rendering. Route overlays bypass this callback. */
final class OfflineMapTheme implements ThemeCallback {
    private final int background;
    private final int text;
    private final int outline;

    OfflineMapTheme(int background, int text, int outline) {
        this.background = background;
        this.text = text;
        this.outline = outline;
    }

    static ThemeCallback callback(Context context, boolean dark) {
        if (!dark) return null;
        return new OfflineMapTheme(context.getColor(R.color.nm_background), context.getColor(R.color.nm_text),
                context.getColor(R.color.nm_outline));
    }

    static String cacheKey(boolean dark) { return dark ? "switzerland-dark-v1" : "switzerland-light-v1"; }

    @Override public Bitmap getBitmap(Bitmap bitmap) {
        // Built-in symbol resources keep their original transparency and attribution.
        return bitmap;
    }

    @Override public int getColor(RenderInstruction instruction, int color) {
        return mapColor(color, instruction == null ? "Background" : instruction.getClass().getSimpleName(),
                background, text, outline);
    }

    static int mapColor(int color, String instruction, int background, int text, int outline) {
        int alpha = color >>> 24;
        if (alpha == 0) return color;
        double luminance = luminance(color);
        int mapped;
        switch (instruction) {
            case "Background":
                mapped = background;
                break;
            case "Caption":
            case "PathText":
                // White/light text halos become dark. Dark glyphs become legible light glyphs.
                mapped = luminance > .62 ? background : blend(text, color, .12);
                break;
            case "Line":
                mapped = luminance < .1 ? blend(outline, text, .3) : blend(background, color, .40);
                break;
            default:
                // Preserve the source hue of water, woodland and urban areas at low brightness.
                mapped = blend(background, color, .12 + (1 - luminance) * .08);
        }
        return (alpha << 24) | (mapped & 0x00ffffff);
    }

    private static int blend(int base, int tint, double ratio) {
        int red = channel(base, tint, 16, ratio);
        int green = channel(base, tint, 8, ratio);
        int blue = channel(base, tint, 0, ratio);
        return 0xff000000 | red << 16 | green << 8 | blue;
    }

    private static int channel(int base, int tint, int shift, double ratio) {
        return (int) Math.round(((base >>> shift) & 255) * (1 - ratio) + ((tint >>> shift) & 255) * ratio);
    }

    private static double luminance(int color) {
        return (.2126 * ((color >>> 16) & 255) + .7152 * ((color >>> 8) & 255) + .0722 * (color & 255)) / 255;
    }
}
