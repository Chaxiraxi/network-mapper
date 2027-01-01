package ch.chaxiraxi.networkmapper;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;

final class DeviceResolution {
    final String id;
    final List<Entry> entries;

    DeviceResolution(String id, List<Entry> entries) {
        this.id = id;
        this.entries = List.copyOf(entries);
    }

    Entry find(String id) {
        for (Entry entry : entries) if (entry.id.equals(id)) return entry;
        return null;
    }

    static DeviceResolution parse(JSONObject body) throws AccountApi.BadReply {
        try {
            if (!body.has("deviceId")) throw new AccountApi.BadReply();
            String id = body.isNull("deviceId") ? null : SessionArchiveWriter.canonicalUuid(body.getString("deviceId"));
            JSONArray devices = body.getJSONArray("devices");
            List<Entry> entries = new ArrayList<>();
            Set<String> seen = new HashSet<>();
            for (int i = 0; i < devices.length(); i++) {
                JSONObject item = devices.getJSONObject(i);
                String itemId = SessionArchiveWriter.canonicalUuid(item.getString("id"));
                if (!seen.add(itemId)) throw new AccountApi.BadReply();
                entries.add(new Entry(itemId, item.optString("label", ""), item.optString("manufacturer", ""),
                        item.optString("model", ""), item.optString("systemVersion", ""),
                        optionalTime(item, "firstInstallAtMs"), optionalTime(item, "uptimeMs"),
                        optionalTime(item, "profileObservedAtMs"), optionalTime(item, "firstMeasurementAtMs"),
                        item.optJSONObject("catalog")));
            }
            if (id != null && !seen.contains(id)) throw new AccountApi.BadReply();
            return new DeviceResolution(id, entries);
        } catch (JSONException | IllegalArgumentException invalid) {
            throw new AccountApi.BadReply();
        }
    }

    private static Long optionalTime(JSONObject item, String key) throws JSONException {
        return item.isNull(key) ? null : item.getLong(key);
    }

    static final class Entry {
        final String id, label, manufacturer, model, systemVersion, catalogName, catalogMarket, releaseDate;
        final Long firstInstallAtMs, uptimeMs, profileObservedAtMs, firstMeasurementAtMs;

        Entry(String id, String label, String manufacturer, String model, String systemVersion,
              Long firstInstallAtMs, Long uptimeMs, Long profileObservedAtMs, Long firstMeasurementAtMs,
              JSONObject catalog) {
            this.id = id;
            this.label = label;
            this.manufacturer = manufacturer;
            this.model = model;
            this.systemVersion = systemVersion;
            this.firstInstallAtMs = firstInstallAtMs;
            this.uptimeMs = uptimeMs;
            this.profileObservedAtMs = profileObservedAtMs;
            this.firstMeasurementAtMs = firstMeasurementAtMs;
            this.catalogName = catalog == null ? "" : catalog.optString("name", "");
            this.catalogMarket = catalog == null ? "" : catalog.optString("market", "");
            this.releaseDate = catalog == null ? "" : catalog.optString("releaseDate", "");
        }

        String displayName() {
            return (label.isBlank() ? "Appareil" : label) + " · " + id.substring(0, 8);
        }

        String availability() {
            if (releaseDate.isBlank()) return "Inconnue";
            return (catalogName.isBlank() ? "" : catalogName + " · ") + releaseDate
                    + (catalogMarket.isBlank() ? "" : " (" + catalogMarket + ")");
        }
    }
}
