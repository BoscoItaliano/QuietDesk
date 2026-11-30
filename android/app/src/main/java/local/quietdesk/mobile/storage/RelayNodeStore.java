package local.quietdesk.mobile.storage;

import android.content.Context;
import android.net.InetAddresses;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import local.quietdesk.mobile.account.AccountManager;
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
        public final String accountRelayID;

        public RelayNode(
                String endpoint,
                String name,
                String pinnedCertBase64,
                String fingerprint,
                String peerAssist) {
            this(endpoint, name, pinnedCertBase64, fingerprint, peerAssist, "");
        }

        private RelayNode(String endpoint, String name, String pinnedCertBase64, String fingerprint,
                          String peerAssist, String accountRelayID) {
            this.endpoint = endpoint == null ? "" : endpoint.trim();
            this.name = name == null ? "" : name.trim();
            this.pinnedCertBase64 = pinnedCertBase64 == null ? "" : pinnedCertBase64.trim();
            this.fingerprint = fingerprint == null ? "" : fingerprint.trim();
            this.peerAssist = (peerAssist == null || peerAssist.isEmpty()) ? "automatic" : peerAssist;
            this.accountRelayID = accountRelayID;
        }

        public String displayTitle() {
            String title = name.isEmpty() ? endpoint : (name + " (" + endpoint + ")");
            return accountRelayID.isEmpty() ? title : title + " · 来自账号";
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

    public static final class Resolved {
        public final RelayNode node;
        public final String accessKey;

        private Resolved(RelayNode node, String accessKey) {
            this.node = node;
            this.accessKey = accessKey;
        }

        public void addViewerCredentials(JSONObject config) throws JSONException {
            config.put("relayAccessKey", accessKey);
            if (node == null) return;
            config.put("relayPeerAssist", node.peerAssist);
            if (!node.pinnedCertBase64.isEmpty()) config.put("relayPinnedCert", node.pinnedCertBase64);
            if (!node.accountRelayID.isEmpty() && !node.fingerprint.isEmpty()) {
                config.put("relayCertSHA256", node.fingerprint);
            }
        }
    }

    private final Context app;
    private final File storageFile;
    private final SecureCredentialStore secrets;
    private final List<RelayNode> nodes = new ArrayList<>();

    public RelayNodeStore(Context context, SecureCredentialStore secrets) {
        this.app = context.getApplicationContext();
        this.storageFile = new File(app.getFilesDir(), "relay_nodes.json");
        this.secrets = secrets;
        load();
    }

    public synchronized List<RelayNode> list() {
        List<RelayNode> result = new ArrayList<>(nodes);
        Set<String> manual = new HashSet<>();
        for (RelayNode node : nodes) manual.add(comparableEndpoint(node.endpoint));
        for (Resolved entry : accountNodes()) {
            if (!manual.contains(comparableEndpoint(entry.node.endpoint))) result.add(entry.node);
        }
        return result;
    }

    public synchronized RelayNode find(String endpoint) {
        if (endpoint == null || endpoint.isEmpty()) return null;
        RelayNode manual = manualNode(endpoint);
        if (manual != null) return manual;
        Resolved synced = accountNode(endpoint);
        return synced == null ? null : synced.node;
    }

    public synchronized List<Resolved> resolvedNodes() {
        List<Resolved> result = new ArrayList<>();
        Set<String> manual = new HashSet<>();
        for (RelayNode node : nodes) {
            manual.add(comparableEndpoint(node.endpoint));
            String key = secrets.loadRelayAccessKey(accountKey(node.endpoint));
            if (key != null && !key.isEmpty()) result.add(new Resolved(node, key));
        }
        for (Resolved entry : accountNodes()) {
            if (!manual.contains(comparableEndpoint(entry.node.endpoint))) result.add(entry);
        }
        return result;
    }

    public synchronized Resolved resolve(String endpoint, String requiredAccountRelayID) {
        RelayNode manual = manualNode(endpoint);
        Resolved synced = accountNode(endpoint);
        if (requiredAccountRelayID != null && !requiredAccountRelayID.isEmpty()
                && (synced == null || !requiredAccountRelayID.equals(synced.node.accountRelayID))) {
            return null;
        }
        if (manual == null && synced != null) return synced;
        String key = secrets.loadRelayAccessKey(accountKey(manual == null ? normalizeEndpoint(endpoint) : manual.endpoint));
        return key == null || key.isEmpty() ? null : new Resolved(manual, key);
    }

    public String loadAccessKey(String endpoint) {
        Resolved found = resolve(endpoint, "");
        return found == null ? null : found.accessKey;
    }

    private RelayNode manualNode(String endpoint) {
        String normalized = comparableEndpoint(endpoint);
        for (RelayNode node : nodes) {
            if (normalized.equals(comparableEndpoint(node.endpoint))) return node;
        }
        return null;
    }

    private Resolved accountNode(String endpoint) {
        String normalized = comparableEndpoint(endpoint);
        for (Resolved entry : accountNodes()) {
            if (normalized.equals(comparableEndpoint(entry.node.endpoint))) return entry;
        }
        return null;
    }

    private List<Resolved> accountNodes() {
        JSONObject state = AccountManager.get(app).state();
        JSONObject server = state.optJSONObject("server");
        JSONObject account = state.optJSONObject("account");
        JSONArray rows = state.optJSONArray("relayConfigs");
        if (!"loggedIn".equals(state.optString("phase")) || server == null || account == null || rows == null
                || server.optString("url").isEmpty() || account.optString("id").isEmpty() || rows.length() > 8) {
            return List.of();
        }
        String scope = accountKey(server.optString("url") + (char) 0 + account.optString("id").toLowerCase(Locale.ROOT));
        List<Resolved> result = new ArrayList<>();
        Set<String> seen = new HashSet<>();
        for (int i = 0; i < rows.length(); i++) {
            JSONObject row = rows.optJSONObject(i);
            if (row == null) continue;
            String id = row.optString("id");
            String supplied = row.optString("address");
            String endpoint = relayURI(supplied);
            String access = row.optString("accessKey");
            String pin = row.isNull("certSHA256") ? "" : row.optString("certSHA256");
            if (!id.matches("rc_[A-Za-z0-9_-]{22}") || !supplied.startsWith("tls://")
                    || endpoint == null || !access.matches("[0-9a-f]{64}")
                    || (!pin.isEmpty() && !pin.matches("[0-9a-f]{64}")) || !seen.add(endpoint)) {
                continue;
            }
            RelayNode node = new RelayNode(endpoint, row.optString("name"), "", pin, "automatic", scope + "/" + id);
            result.add(new Resolved(node, access));
        }
        return result;
    }

    private static String comparableEndpoint(String raw) {
        String canonical = relayURI(raw);
        return canonical != null ? canonical : normalizeEndpoint(raw).toLowerCase(Locale.ROOT);
    }

    private static String relayURI(String raw) {
        try {
            URI uri = URI.create(normalizeEndpoint(raw));
            String authority = uri.getRawAuthority();
            if (!"tls".equals(uri.getScheme()) || authority == null || authority.isEmpty() || authority.contains("%")
                    || authority.contains("@") || uri.getRawQuery() != null || uri.getRawFragment() != null
                    || !uri.getPath().isEmpty()) return null;
            String host;
            String portText;
            if (authority.startsWith("[")) {
                int close = authority.indexOf(']');
                if (close < 0 || !authority.substring(1, close).contains(":")) return null;
                String numeric = InetAddresses.parseNumericAddress(authority.substring(1, close)).getHostAddress();
                host = numeric.contains(":") ? "[" + numeric + "]" : numeric;
                if (close + 1 < authority.length() && authority.charAt(close + 1) != ':') return null;
                portText = authority.substring(close + 1);
            } else {
                int colon = authority.indexOf(':');
                host = colon < 0 ? authority : authority.substring(0, colon);
                portText = colon < 0 ? "" : authority.substring(colon);
                String domain = host.endsWith(".") ? host.substring(0, host.length() - 1) : host;
                if (domain.isEmpty() || domain.startsWith(".") || domain.endsWith(".") || domain.contains("..")
                        || !host.codePoints().allMatch(c -> c == '.' || c == '-' || c == '_' || Character.isLetterOrDigit(c))) {
                    return null;
                }
            }
            if (!portText.isEmpty() && !portText.matches(":[0-9]{1,5}")) return null;
            int port = portText.isEmpty() ? 443 : Integer.parseInt(portText.substring(1));
            if (port < 1 || port > 65535) return null;
            return "tls://" + host.toLowerCase(Locale.ROOT) + ":" + port;
        } catch (IllegalArgumentException err) {
            return null;
        }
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
