package local.quietdesk.mobile.storage;

import android.content.Context;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Persists configured self-hosted Relay Nodes (`relay_nodes.json`) while keeping 256-bit
 * access keys encrypted in `SecureCredentialStore` (AndroidKeyStore AES-GCM).
 */
public final class RelayNodeStore {
    public static final class RelayNode {
        public final String endpoint;
        public final String name;
        public final String pinnedCertBase64;
        public final String fingerprint;
        public final String peerAssist; // "automatic", "on", "off"

        public RelayNode(
                String endpoint,
                String name,
                String pinnedCertBase64,
                String fingerprint,
                String peerAssist) {
            this.endpoint = endpoint == null ? "" : endpoint.trim();
            this.name = name == null ? "" : name.trim();
            this.pinnedCertBase64 = pinnedCertBase64 == null ? "" : pinnedCertBase64.trim();
            this.fingerprint = fingerprint == null ? "" : fingerprint.trim();
            this.peerAssist = (peerAssist == null || peerAssist.isEmpty()) ? "automatic" : peerAssist;
        }

        public String displayTitle() {
            return name.isEmpty() ? endpoint : (name + " (" + endpoint + ")");
        }

        public JSONObject toJson() throws JSONException {
            JSONObject obj = new JSONObject();
            obj.put("endpoint", endpoint);
            obj.put("name", name);
            obj.put("pinnedCertBase64", pinnedCertBase64);
            obj.put("fingerprint", fingerprint);
            obj.put("peerAssist", peerAssist);
            return obj;
        }

        public static RelayNode fromJson(JSONObject obj) throws JSONException {
            return new RelayNode(
                    obj.getString("endpoint"),
                    obj.optString("name", ""),
                    obj.optString("pinnedCertBase64", ""),
                    obj.optString("fingerprint", ""),
                    obj.optString("peerAssist", "automatic"));
        }
    }

    private final File storageFile;
    private final SecureCredentialStore secrets;
    private final List<RelayNode> nodes = new ArrayList<>();

    public RelayNodeStore(Context context, SecureCredentialStore secrets) {
        Context app = context.getApplicationContext();
        this.storageFile = new File(app.getFilesDir(), "relay_nodes.json");
        this.secrets = secrets;
        load();
    }

    public synchronized List<RelayNode> list() {
        return new ArrayList<>(nodes);
    }

    public synchronized RelayNode find(String endpoint) {
        if (endpoint == null) return null;
        String normalized = normalizeEndpoint(endpoint);
        for (RelayNode n : nodes) {
            if (n.endpoint.equalsIgnoreCase(normalized)) {
                return n;
            }
        }
        return null;
    }

    public String loadAccessKey(String endpoint) {
        return secrets.loadRelayAccessKey(accountKey(normalizeEndpoint(endpoint)));
    }

    public synchronized RelayNode upsert(
            String rawEndpoint,
            String name,
            String accessKeyHex,
            String pinnedCertBase64,
            String fingerprint,
            String peerAssist) throws Exception {
        String normalized = normalizeEndpoint(rawEndpoint);
        if (normalized.isEmpty()) {
            throw new IllegalArgumentException("请填写有效的中继地址（如 tls://IP:端口）");
        }
        secrets.saveRelayAccessKey(accountKey(normalized), accessKeyHex);
        RelayNode updated = new RelayNode(normalized, name, pinnedCertBase64, fingerprint, peerAssist);
        int idx = -1;
        for (int i = 0; i < nodes.size(); i++) {
            if (nodes.get(i).endpoint.equalsIgnoreCase(normalized)) {
                idx = i;
                break;
            }
        }
        if (idx >= 0) {
            nodes.set(idx, updated);
        } else {
            nodes.add(updated);
        }
        persistLocked();
        return updated;
    }

    public synchronized void remove(String endpoint) {
        String normalized = normalizeEndpoint(endpoint);
        nodes.removeIf(n -> n.endpoint.equalsIgnoreCase(normalized));
        secrets.deleteRelayAccessKey(accountKey(normalized));
        persistLocked();
    }

    public static String normalizeEndpoint(String raw) {
        if (raw == null) return "";
        String t = raw.trim();
        if (t.isEmpty()) return "";
        if (!t.contains("://")) {
            t = "tls://" + t;
        }
        return t;
    }

    private static String accountKey(String endpoint) {
        try {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            byte[] digest = md.digest(endpoint.getBytes(StandardCharsets.UTF_8));
            StringBuilder sb = new StringBuilder();
            for (byte b : digest) {
                sb.append(String.format("%02x", b));
            }
            return sb.toString();
        } catch (Exception e) {
            return Integer.toHexString(endpoint.hashCode());
        }
    }

    private synchronized void load() {
        nodes.clear();
        if (!storageFile.exists()) return;
        try (FileInputStream in = new FileInputStream(storageFile);
             ByteArrayOutputStream out = new ByteArrayOutputStream()) {
            byte[] buf = new byte[4096];
            int n;
            while ((n = in.read(buf)) > 0) {
                out.write(buf, 0, n);
            }
            JSONObject root = new JSONObject(new String(out.toByteArray(), StandardCharsets.UTF_8));
            JSONArray arr = root.optJSONArray("nodes");
            if (arr != null) {
                for (int i = 0; i < arr.length(); i++) {
                    JSONObject item = arr.optJSONObject(i);
                    if (item != null) {
                        nodes.add(RelayNode.fromJson(item));
                    }
                }
            }
        } catch (Exception ignored) {
        }
    }

    private void persistLocked() {
        try {
            JSONObject root = new JSONObject();
            JSONArray arr = new JSONArray();
            for (RelayNode n : nodes) {
                arr.put(n.toJson());
            }
            root.put("nodes", arr);
            byte[] bytes = root.toString().getBytes(StandardCharsets.UTF_8);
            try (FileOutputStream fos = new FileOutputStream(storageFile)) {
                fos.write(bytes);
                fos.getFD().sync();
            }
        } catch (Exception ignored) {
        }
    }
}
