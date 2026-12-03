package ch.chaxiraxi.networkmapper;

import org.junit.Test;
import static org.junit.Assert.*;

public class OfflineMapThemeTest {
    private static final int BACKGROUND = 0xff14221e;
    private static final int TEXT = 0xffe2ece7;
    private static final int OUTLINE = 0xff52635b;

    private int color(int source, String instruction) {
        return OfflineMapTheme.mapColor(source, instruction, BACKGROUND, TEXT, OUTLINE);
    }

    @Test public void themesUseSeparateTileCaches() {
        assertNotEquals(OfflineMapTheme.cacheKey(false), OfflineMapTheme.cacheKey(true));
    }

    @Test public void landAndWaterBecomeDarkWhileWaterKeepsBlueHue() {
        int land = color(0xfff8f8f8, "Area");
        int water = color(0xff9ac9e8, "Area");
        assertTrue(luminance(land) < .3);
        assertTrue(luminance(water) < .3);
        assertTrue((water & 255) > ((water >>> 16) & 255));
        assertNotEquals(land, water);
    }

    @Test public void labelsContrastAgainstTheirDarkHalos() {
        int glyph = color(0xff111111, "Caption");
        int halo = color(0xffffffff, "Caption");
        assertEquals(BACKGROUND, halo);
        assertTrue(luminance(glyph) > .7);
        assertTrue((luminance(glyph) + .05) / (luminance(halo) + .05) > 4.5);
    }

    @Test public void themePreservesTransparencyAndUsesAppBackground() {
        assertEquals(0x00123456, color(0x00123456, "Area"));
        assertEquals(0x65, color(0x65abcdef, "Line") >>> 24);
        assertEquals(BACKGROUND, color(0xffffffff, "Background"));
    }

    @Test public void roadsRemainBrighterThanLand() {
        assertTrue(luminance(color(0xfff8f8f8, "Line")) > luminance(color(0xfff8f8f8, "Area")));
    }

    private static double luminance(int color) {
        return (.2126 * ((color >>> 16) & 255) + .7152 * ((color >>> 8) & 255) + .0722 * (color & 255)) / 255;
    }
}
