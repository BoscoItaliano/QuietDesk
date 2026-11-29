package local.quietdesk.mobile.storage;

import org.json.JSONException;
import org.json.JSONObject;

public final class DeviceRecord {
    public final String id;
    public String name;
    public String address;
    public int port;
    public String remoteDeviceId;
    public boolean tcpOnly;
    public int longestEdge;
    public int framesPerSecond;
    public int megabits;
    public String wolMac;
    public long lastConnectedEpochMs;

    public DeviceRecord(
            String id,
            String name,
            String address,
            int port,
            String remoteDeviceId,
            boolean tcpOnly,
            int longestEdge,
            int framesPerSecond,
            int megabits,
            String wolMac,
            long lastConnectedEpochMs) {
        this.id = id;
        this.name = name;
        this.address = address;
        this.port = port;
        this.remoteDeviceId = remoteDeviceId == null ? "" : remoteDeviceId;
        this.tcpOnly = tcpOnly;
        this.longestEdge = longestEdge > 0 ? longestEdge : 1920;
        this.framesPerSecond = framesPerSecond > 0 ? framesPerSecond : 60;
        this.megabits = megabits > 0 ? megabits : 12;
        this.wolMac = wolMac == null ? "" : wolMac;
        this.lastConnectedEpochMs = lastConnectedEpochMs;
    }

    public String displayTitle() {
        return (name == null || name.trim().isEmpty()) ? address : name;
    }

    public String endpointLabel() {
        return address.contains(":") && !address.startsWith("tailscale:") && !address.startsWith("headscale:")
                ? "[" + address + "]:" + port
                : address + ":" + port;
    }

    public JSONObject toJson() throws JSONException {
        JSONObject obj = new JSONObject();
        obj.put("id", id);
        obj.put("name", name);
        obj.put("address", address);
        obj.put("port", port);
        obj.put("remoteDeviceId", remoteDeviceId);
        obj.put("tcpOnly", tcpOnly);
        obj.put("longestEdge", longestEdge);
        obj.put("framesPerSecond", framesPerSecond);
        obj.put("megabits", megabits);
        obj.put("wolMac", wolMac);
        obj.put("lastConnectedEpochMs", lastConnectedEpochMs);
        return obj;
    }

    public static DeviceRecord fromJson(JSONObject obj) throws JSONException {
        return new DeviceRecord(
                obj.getString("id"),
                obj.optString("name", ""),
                obj.getString("address"),
                obj.optInt("port", 5908),
                obj.optString("remoteDeviceId", ""),
                obj.optBoolean("tcpOnly", false),
                obj.optInt("longestEdge", 1920),
                obj.optInt("framesPerSecond", 60),
                obj.optInt("megabits", 12),
                obj.optString("wolMac", ""),
                obj.optLong("lastConnectedEpochMs", 0L));
    }
}
