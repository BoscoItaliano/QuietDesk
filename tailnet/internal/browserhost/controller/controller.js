"use strict";
const version = "quietdesk-webrtc-1";
const $ = id => document.getElementById(id);
const utf8 = new TextEncoder();
const decode = value => Uint8Array.from(atob(value.replace(/-/g, "+").replace(/_/g, "/")), char => char.charCodeAt(0));
const encode = bytes => btoa(String.fromCharCode(...new Uint8Array(bytes))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
const digest = async bytes => Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256", bytes)),
    byte => byte.toString(16).padStart(2, "0")).join("");
const trustPrefix = "quietdesk.host.";
const video = $("video");
const audio = $("audio");
const viewer = new URLSearchParams(location.search).get("view") === "1";
if (viewer) {
    document.documentElement.dataset.viewer = "";
    document.title = t("viewer_title");
    $("verified").nextElementSibling.textContent = t("viewer_verified");
    $("end").textContent = t("viewer_end");
}
const accountPath = "/api/v1/browser/signal";
let active;
let pairing = false;

function trustKey(invite) {
    return trustPrefix + invite.signal + "|" + (invite.target || invite.fingerprint);
}

function savedFingerprint(invite) {
    try { return localStorage.getItem(trustKey(invite)); }
    catch { return null; }
}

function refreshSavedHosts() {
    const hosts = $("saved-hosts");
    hosts.replaceChildren();
    try {
        for (let i = 0; i < localStorage.length; i++) {
            const key = localStorage.key(i);
            if (!key.startsWith(trustPrefix)) continue;
            hosts.add(new Option(localStorage.getItem(key) + " · " + key.slice(trustPrefix.length), key));
        }
    } catch {
        $("trust-status").textContent = t("trust_unavailable");
    }
    $("forget").disabled = !hosts.length;
}

function updateConnect() {
    $("connect").disabled = !!active || pairing || !$("fingerprint").textContent ||
        !$("verified").checked || (!$("account-ticket").hidden && !/^[A-Za-z0-9_-]{43}$/.test($("account-token").value.trim()));
}

function inviteFromField() {
    const raw = $("invite").value.trim();
    if (raw.length > 4096) throw new ControllerError(t("invite_large"));
    const code = raw.startsWith(location.origin + "/#pair=") ? raw.slice(location.origin.length + 7) : raw;
    const invite = JSON.parse(new TextDecoder().decode(decode(code)));
    const signal = new URL(invite.signal);
    if (invite.version !== version || invite.origin !== location.origin ||
        !/^[a-f0-9]{64}$/.test(invite.fingerprint) ||
        !/^[A-Z2-7]{26}$/.test(invite.ticket) || !/^[A-Z2-7]{26}$/.test(invite.route) ||
        (invite.target !== undefined &&
            (!/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(invite.target) ||
             signal.origin === location.origin || signal.pathname !== accountPath)) ||
        !Number.isSafeInteger(invite.expires) || invite.expires <= Date.now() / 1000 ||
        signal.username || signal.password || signal.hash || signal.search ||
        !(signal.protocol === "https:" || signal.protocol === "http:" && signal.hostname === "127.0.0.1")) {
        throw new ControllerError(t("invite_invalid"));
    }
    return invite;
}

function updateInvite() {
    $("verified").checked = false;
    $("remember").checked = false;
    $("save-trust").hidden = false;
    $("account-ticket").hidden = true;
    $("connect").disabled = true;
    $("fingerprint").textContent = "";
    $("target-line").hidden = true;
    if (!$("invite").value.trim()) {
        $("status").textContent = t("waiting_invite");
        return;
    }
    try {
        const invite = inviteFromField();
        const saved = viewer ? null : savedFingerprint(invite);
        $("account-ticket").hidden = !invite.target;
        $("fingerprint").textContent = invite.fingerprint;
        $("target").textContent = invite.target || invite.fingerprint;
        $("target-line").hidden = viewer && !invite.target;
        const trusted = saved === invite.fingerprint;
        $("verified").checked = trusted;
        $("save-trust").hidden = trusted;
        $("status").textContent = trusted ? t("host_saved") : saved
            ? t("host_changed")
            : t("verify_host");
        updateConnect();
    } catch {
        $("status").textContent = t("invite_invalid");
    }
}

function finish(session, message, sendEnd = false) {
    if (active !== session) return;
    const focused = document.activeElement;
    const restoreFocus = focused === $("end") || focused === $("status") || $("session").contains(focused);
    active = undefined;
    delete document.documentElement.dataset.viewing;
    session.abort.abort();
    for (const feature of textFeatures) clearTextFeature(feature);
    resetFile(session);
    $("display-choice").hidden = true;
    $("displays").replaceChildren();
    $("files").hidden = true;
    $("files").open = false;
    if (session.account) {
        void accountRequest(session.account, {close: true}, undefined, true).catch(() => {});
    }
    if (sendEnd && session.channel.readyState === "open") {
        try { session.channel.send('{"type":"end"}'); } catch {}
    }
    session.peer.close();
    stopAudio();
    audio.srcObject = null;
    $("listen").hidden = true;
    if (document.fullscreenElement === $("viewport")) void document.exitFullscreen().catch(() => {});
    if (video.webkitDisplayingFullscreen) video.webkitExitFullscreen?.();
    clearTimeout(session.expiry);
    clearTimeout(session.decodeDeadline);
    resetInput(session);
    video.srcObject = null;
    video.removeAttribute("tabindex");
    $("session").hidden = true;
    $("invite").disabled = false;
    $("invite").value = "";
    $("pass").value = "";
    $("account-token").value = "";
    $("end").disabled = true;
    $("language").disabled = false;
    updateInvite();
    if (restoreFocus) $("invite").focus();
    $("status").textContent = message;
}

function gather(peer, abort) {
    if (peer.iceGatheringState === "complete") return Promise.resolve();
    return new Promise((resolve, reject) => {
        const cleanup = () => {
            clearTimeout(timer);
            peer.removeEventListener("icegatheringstatechange", changed);
            abort.removeEventListener("abort", stopped);
        };
        const changed = () => {
            if (peer.iceGatheringState !== "complete") return;
            cleanup();
            resolve();
        };
        const stopped = () => { cleanup(); reject(new ControllerError(t("ice_ended"))); };
        const timer = setTimeout(stopped, 12000);
        peer.addEventListener("icegatheringstatechange", changed);
        abort.addEventListener("abort", stopped, {once: true});
    });
}

function accountRequest(account, input, signal, keepalive = false) {
    return fetch(account.endpoint, {
        method: "POST", headers: {"Content-Type": "text/plain"},
        body: JSON.stringify({route: account.route, token: account.token, ...input}),
        credentials: "omit", redirect: "error", signal, keepalive
    });
}

async function exchangeAccountOffer(session, offer) {
    const signal = session.abort.signal;
    const accepted = await accountRequest(session.account, {offer}, signal);
    if (!accepted.ok) throw new ControllerError(t("signal_rejected", accepted.status));
    while (!signal.aborted) {
        const response = await accountRequest(session.account, {}, signal);
        if (response.status !== 204) return response;
        await new Promise(resolve => setTimeout(resolve, 1250));
    }
    throw new ControllerError(t("session_ended"));
}

async function pair() {
    if (active || pairing || $("connect").disabled) return;
    pairing = true;
    updateConnect();
    $("invite").disabled = true;
    let session;
    try {
        const invite = inviteFromField();
        if (viewer && (!window.crypto?.subtle || !window.RTCPeerConnection?.generateCertificate)) {
            throw new ControllerError(t("viewer_web_unavailable"));
        }
        const codecs = window.RTCRtpReceiver?.getCapabilities?.("video")?.codecs;
        if (codecs && !codecs.some(codec => codec.mimeType.toLowerCase() === "video/h264")) {
            throw new ControllerError(t("unsupported_video"));
        }
        const account = invite.target ? {
            endpoint: invite.signal, route: invite.route, token: $("account-token").value.trim()
        } : undefined;
        const remember = !viewer && $("remember").checked;
        const turn = $("turn").value.trim();
        const iceServers = turn ? [{urls: turn, username: $("user").value, credential: $("pass").value}] : [];
        const certificate = await RTCPeerConnection.generateCertificate({
            name: "ECDSA", namedCurve: "P-256", expires: Math.max(1, invite.expires * 1000 - Date.now())
        });
        const peer = new RTCPeerConnection({certificates: [certificate], iceServers, iceTransportPolicy: turn ? "relay" : "all"});
        session = {peer, account, abort: new AbortController(), channel: peer.createDataChannel(version),
            collaborationGrants: new Map(), control: "", keys: new Set(), buttons: new Set()};
        active = session;
        $("invite").disabled = true;
        $("invite").value = "";
        $("account-token").value = "";
        $("pass").value = "";
        $("end").disabled = false;
        if (viewer) {
            document.documentElement.dataset.viewing = "";
            $("viewer-target").textContent = invite.target || invite.fingerprint;
            $("end").focus();
        }
        $("language").disabled = true;
        $("status").textContent = t("pairing");
        $("session").hidden = false;
        updateSession(session);
        session.expiry = setTimeout(() => finish(session, t("session_expired")), invite.expires * 1000 - Date.now());
        session.channel.onclose = () => finish(session, t(session.awaitingView ? "view_not_approved" : "host_ended"));
        session.channel.onmessage = ({data}) => {
            if (active !== session || typeof data !== "string") return;
            if (data === "ended") {
                finish(session, t("session_ended"));
                return;
            }
            if (session.ending) return;
            if (viewer && !["waiting", "viewing"].includes(data)) return;
            if (data.startsWith("collaboration:")) {
                receiveCollaboration(session, data);
                return;
            }
            if (data === "collaboration-available") {
                session.supportsCollaboration = true;
            } else if (data === "continuous-available") {
                session.supportsControl = true;
            } else if (data.startsWith("continuous:")) {
                if (!session.request || session.releasing) return;
                session.grant = data.slice("continuous:".length);
                $("status").textContent = t("control_approved");
            } else if (data.startsWith("control:")) {
                if (session.request) return;
                session.control = data.slice("control:".length);
                $("status").textContent = t("click_approved");
            } else if (data === "viewing" || data === "control-used") {
                if (!session.viewing && !frameReady()) {
                    session.decodeDeadline = setTimeout(() => {
                        if (!frameReady()) {
                            session.decodeDelayed = true;
                            updateSession(session);
                        }
                    }, 12000);
                }
                session.viewing = true;
                session.awaitingView = false;
                if (session.supportsCollaboration && !session.collaborationStarted) {
                    session.collaborationStarted = true;
                    if (!sendCollaboration(session, {action: "hello", features: collaborationFeatures, receiveFiles: canSaveFiles})) return;
                }
                session.control = "";
                if (data === "viewing") {
                    resetInput(session);
                    session.grant = session.request = undefined;
                    session.releasing = false;
                }
                if (!session.request) $("status").textContent = t("viewing");
            } else if (data === "waiting") {
                session.awaitingView = !session.viewing;
                $("status").textContent = t("waiting_view_approval");
            }
            const returnFocus = document.activeElement === $("view-only") && !session.request;
            updateSession(session);
            if (returnFocus) $("request-control").focus();
        };
        peer.onconnectionstatechange = () => {
            if (["failed", "disconnected"].includes(peer.connectionState)) {
                finish(session, t(session.awaitingView ? "view_not_approved" : "webrtc_ended"));
            }
        };
        peer.addTransceiver("video", {direction: "recvonly"});
        if (!viewer && invite.audio === true && window.RTCRtpReceiver?.getCapabilities?.("audio")?.codecs?.some(codec => codec.mimeType.toLowerCase() === "audio/opus")) {
            peer.addTransceiver("audio", {direction: "recvonly"});
        }
        peer.ontrack = ({track}) => {
            if (active !== session) return;
            if (track.kind === "audio") {
                audio.srcObject = new MediaStream([track]);
                updateSession(session);
                return;
            }
            video.srcObject = new MediaStream([track]);
            void video.play().catch(() => {});
        };
        await peer.setLocalDescription(await peer.createOffer());
        await gather(peer, session.abort.signal);
        const sdp = peer.localDescription.sdp;
        const binding = {
            version, origin: location.origin, signal: invite.signal, route: invite.route,
            expires: invite.expires, offer: await digest(utf8.encode(sdp))
        };
        const ticket = await crypto.subtle.importKey("raw", utf8.encode(invite.ticket),
            {name: "HMAC", hash: "SHA-256"}, false, ["sign"]);
        const mac = encode(await crypto.subtle.sign("HMAC", ticket, utf8.encode(Object.values(binding).join("\n"))));
        const endpoint = invite.signal.replace(/\/$/, "") + "/offer/" + invite.route;
        const response = account ? await exchangeAccountOffer(session, {sdp, mac}) : await fetch(endpoint, {
            method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify({sdp, mac}),
            credentials: "omit", redirect: "error", signal: session.abort.signal
        });
        if (!response.ok) throw new ControllerError(t("offer_rejected", response.status));
        const reader = response.body.getReader();
        const chunks = [];
        let bytes = 0;
        for (;;) {
            const {done, value} = await reader.read();
            if (done) break;
            bytes += value.length;
            if (bytes > 128 * 1024) throw new ControllerError(t("signal_large"));
            chunks.push(value);
        }
        const {statement, signature} = JSON.parse(await new Blob(chunks).text());
        const signed = decode(statement);
        const proof = JSON.parse(new TextDecoder().decode(signed));
        const spki = decode(proof.key);
        if (await digest(spki) !== invite.fingerprint ||
            !Object.entries(binding).every(([field, value]) => proof[field] === value)) {
            throw new ControllerError(t("identity_mismatch"));
        }
        const key = await crypto.subtle.importKey("spki", spki, {name: "ECDSA", namedCurve: "P-256"}, false, ["verify"]);
        if (!(await crypto.subtle.verify({name: "ECDSA", hash: "SHA-256"}, key, decode(signature), signed))) {
            throw new ControllerError(t("signature_invalid"));
        }
        await peer.setRemoteDescription({type: "answer", sdp: proof.answer});
        if (remember && active === session) {
            try {
                localStorage.setItem(trustKey(invite), invite.fingerprint);
                refreshSavedHosts();
                $("trust-status").textContent = t("verified_saved");
            } catch {
                $("trust-status").textContent = t("verified_unsaved");
            }
        }
    } catch (error) {
        const message = error instanceof ControllerError ? error.message : t("connection_failed");
        if (session) finish(session, session.account && error instanceof TypeError
            ? t("account_unavailable") : message);
        else {
            $("invite").disabled = false;
            updateInvite();
            $("status").textContent = message;
        }
    } finally {
        pairing = false;
        updateConnect();
        if (viewer && !session) $("connect").focus();
    }
}

$("language").addEventListener("change", () => {
    refreshSavedHosts();
    updateInvite();
});
$("invite").addEventListener("input", () => {
    $("account-token").value = "";
    updateInvite();
});
$("verified").onchange = updateConnect;
$("account-token").oninput = updateConnect;
$("forget").onclick = () => {
    const key = $("saved-hosts").value;
    if (!key) return;
    localStorage.removeItem(key);
    refreshSavedHosts();
    $("trust-status").textContent = t("trust_removed");
    if (!active && !pairing) updateInvite();
};
if (!viewer) refreshSavedHosts();
$("connect").onclick = pair;
$("end").onclick = endSession;
function endSession() {
    const session = active;
    if (!session || session.ending) return;
    if (!send(session, {type: "end"})) {
        finish(session, t("session_ended"));
        return;
    }
    session.ending = true;
    if (document.activeElement === $("end")) $("status").focus();
    resetInput(session);
    video.srcObject = null;
    $("end").disabled = true;
    $("session").hidden = true;
    setTimeout(() => finish(session, t("session_ended")), 1500);
}
if (viewer) {
    document.addEventListener("keydown", event => {
        if (event.defaultPrevented || event.isComposing || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
        if (active && (event.key === "Escape" || event.key === "BrowserBack" || event.key === "GoBack")) {
            event.preventDefault();
            endSession();
            return;
        }

        const focused = document.activeElement;
        if (event.key === "Enter" && focused === $("verified")) {
            event.preventDefault();
            if (!event.repeat) focused.click();
            return;
        }
        const editing = focused.matches("textarea, input:not([type=checkbox])");
        const step = event.key === "ArrowUp" || (!editing && event.key === "ArrowLeft") ? -1
            : event.key === "ArrowDown" || (!editing && event.key === "ArrowRight") ? 1 : 0;
        if (!step) return;
        const controls = Array.from(document.querySelectorAll("[data-viewer-focus]"))
            .filter(node => !node.disabled && node.getClientRects().length &&
                (node.matches("summary") || !node.closest("details:not([open])")));
        if (!controls.length) return;
        const index = controls.indexOf(focused);
        const next = index < 0 ? (step > 0 ? 0 : controls.length - 1) : index + step;
        event.preventDefault();
        controls[next]?.focus();
    });
}

window.addEventListener("pagehide", () => { if (active) finish(active, t("session_ended"), true); });

function frameReady() {
    return video.videoWidth > 0 && video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA;
}

function updateSession(session) {
    const mediaStatus = frameReady() ? t("video_ready") : session.decodeDelayed
        ? t("video_failed")
        : session.viewing ? t("video_waiting") : t("approval_waiting");
    const canListen = !!session.collaborationGrants.get("audio") && !!audio.srcObject;
    $("listen").hidden = !canListen;
    const audioStatus = canListen ? (audio.paused ? t("audio_ready") : t("audio_playing"))
        : session.collaborationGrants.has("audio") ? t("audio_waiting") : t("audio_unavailable");
    const media = viewer ? mediaStatus : t("media_status", mediaStatus, audioStatus);
    if ($("media").textContent !== media) $("media").textContent = media;
    $("request-control").hidden = !session.supportsControl || !!session.request;
    $("request-control").disabled = !session.viewing || !frameReady();
    $("view-only").hidden = !session.request;
    $("view-only").disabled = !!session.releasing;
    $("input-help").hidden = !session.grant;
    video.tabIndex = session.grant ? 0 : -1;
    $("fullscreen").hidden = viewer || !(document.fullscreenEnabled || video.webkitSupportsFullscreen);
    $("fullscreen").disabled = !session.viewing || !frameReady();
}

function send(session, message) {
    if (session.channel.readyState !== "open") return false;
    try {
        if (session.channel.bufferedAmount <= 16 * 1024) {
            session.channel.send(JSON.stringify(message));
            return true;
        }
    } catch {}
    finish(session, t("input_ended"));
    return false;
}

const textFeatures = ["chat", "clipboard"];
const collaborationFeatures = [...textFeatures, "files", "displays", "audio"];

function sendCollaboration(session, collaboration) {
    return send(session, {type: "collaboration", collaboration});
}

function textLimit(feature) { return feature === "chat" ? 1024 : 4096; }

function appendChat(label, text) {
    const log = $("chat-received");
    if (log.childElementCount === 20) log.firstElementChild.remove();
    const message = document.createElement("li");
    message.textContent = label + text;
    log.append(message);
}

function clearTextFeature(feature) {
    $(feature).hidden = true;
    $(feature).open = false;
    $(feature + "-draft").value = "";
    if (feature === "chat") $("chat-received").textContent = "";
    else {
        $("clipboard-received").value = "";
        $("clipboard-status").textContent = t("clipboard_manual");
    }
}

function receiveCollaboration(session, data) {
    if (!session.collaborationStarted || data.length > 32 * 1024) return;
    let message;
    try { message = JSON.parse(data.slice("collaboration:".length)); } catch { return; }
    if (!message || !collaborationFeatures.includes(message.feature)) return;
    const {feature, action, grant, text} = message;
    if (action === "available" && !session.collaborationGrants.has(feature)) {
        session.collaborationGrants.set(feature, "");
        if (feature === "audio") updateSession(session);
    } else if (action === "permission" && session.collaborationGrants.has(feature)) {
        if (feature === "files") {
            resetFile(session);
            $("files").open = false;
        } else if (feature === "audio") {
            stopAudio();
        } else if (feature === "displays") {
            $("display-choice").hidden = true;
            $("displays").replaceChildren();
        } else {
            clearTextFeature(feature);
        }
        session.collaborationGrants.set(feature, grant || "");
        if (feature === "audio") updateSession(session);
        else if (feature !== "displays") $(feature).hidden = !grant;
    } else if (feature === "files" && grant && session.collaborationGrants.get(feature) === grant) {
        void receiveFile(session, message);
    } else if (feature === "displays" && action === "options" && grant &&
        session.collaborationGrants.get(feature) === grant) {
        try {
            const {displays, selected} = JSON.parse(text);
            if (!Array.isArray(displays) || displays.length < 2 || displays.length > 16 ||
                !displays.every(item => typeof item.name === "string" && /^\d{1,10}$/.test(item.id))) return;
            $("displays").replaceChildren(...displays.map(display => new Option(display.name, display.id)));
            session.sharedDisplay = selected;
            $("displays").value = selected;
            $("displays").disabled = false;
            $("switch-display").disabled = true;
            $("display-choice").hidden = false;
        } catch {}
    } else if (action === "text" && grant && session.collaborationGrants.get(feature) === grant &&
        typeof text === "string" && utf8.encode(text).length <= textLimit(feature)) {
        if (feature === "chat") appendChat(t("chat_mac"), text);
        else $("clipboard-received").value = text;
    }
}

for (const feature of textFeatures) {
    $(feature + "-send").onclick = event => {
        const session = active;
        const grant = session?.collaborationGrants.get(feature);
        const draft = $(feature + "-draft");
        if (!event.isTrusted || document.hidden || !grant || !draft.value || utf8.encode(draft.value).length > textLimit(feature)) return;
        if (sendCollaboration(session, {feature, action: "text", grant, text: draft.value})) {
            if (feature === "chat") appendChat(t("chat_you"), draft.value);
            draft.value = "";
        }
    };
}
$("clipboard-read").hidden = typeof navigator.clipboard?.readText !== "function";
$("clipboard-copy").hidden = typeof navigator.clipboard?.writeText !== "function";
$("clipboard-read").onclick = async event => {
    const session = active;
    const grant = session?.collaborationGrants.get("clipboard");
    if (!event.isTrusted || document.hidden || !grant) return;
    const current = () => active === session && !document.hidden && session.collaborationGrants.get("clipboard") === grant;
    try {
        const text = await navigator.clipboard.readText();
        if (!current()) return;
        if (utf8.encode(text).length > 4096) {
            $("clipboard-status").textContent = t("clipboard_large");
            return;
        }
        $("clipboard-draft").value = text;
        $("clipboard-status").textContent = t("clipboard_review");
    } catch {
        if (current()) $("clipboard-status").textContent = t("clipboard_read_denied");
    }
};
$("clipboard-copy").onclick = async event => {
    const session = active;
    const grant = session?.collaborationGrants.get("clipboard");
    const text = $("clipboard-received").value;
    if (!event.isTrusted || document.hidden || !grant || !text) return;
    try { await navigator.clipboard.writeText(text); }
    catch {
        if (active === session && session.collaborationGrants.get("clipboard") === grant) {
            $("clipboard-status").textContent = t("clipboard_copy_denied");
        }
    }
};

const fileChunkBytes = 12 * 1024;
const fileSizeLimit = 1024 ** 3;
const canSaveFiles = typeof window.showSaveFilePicker === "function";
const fileInput = $("file-source");

function setFileStatus(session, status = "") {
    const transfer = session.fileTransfer;
    $("file-status").textContent = status;
    $("file-source").disabled = $("file-send").disabled = !!transfer;
    $("file-save").hidden = !transfer || !!transfer.source || !!transfer.sink || transfer.pending;
    $("file-cancel").hidden = !transfer || !!transfer.committing;
}

function resetFile(session, status = "", notify = false) {
    const transfer = session.fileTransfer;
    session.fileTransfer = undefined;
    if (transfer) {
        if (notify) fileMessage(session, transfer, "cancel");
        void transfer.sink?.abort().catch(() => {});
    }
    fileInput.value = "";
    setFileStatus(session, status);
}

function fileMessage(session, transfer, action, details = {}) {
    return sendCollaboration(session, {feature: "files", action, grant: transfer.grant, id: transfer.id, ...details});
}

function currentFile(session, transfer) {
    return active === session && session.fileTransfer === transfer && !document.hidden &&
        session.collaborationGrants.get("files") === transfer.grant;
}

$("file-send").onclick = event => {
    const session = active;
    const grant = session?.collaborationGrants.get("files");
    if (!event.isTrusted || document.hidden || !grant || session.fileTransfer) return;
    const source = fileInput.files[0];
    if (!source || source.size > fileSizeLimit || utf8.encode(source.name).length > 255 || /[\u0000-\u001f\u007f-\u009f/\\:]/u.test(source.name)) {
        setFileStatus(session, t("file_invalid"));
        return;
    }
    const transfer = {id: crypto.randomUUID(), grant, source, size: source.size, offset: 0};
    session.fileTransfer = transfer;
    fileInput.value = "";
    setFileStatus(session, t("file_wait", source.name));
    fileMessage(session, transfer, "offer", {text: source.name, size: source.size});
};

$("file-save").onclick = async event => {
    const session = active;
    const transfer = session?.fileTransfer;
    if (!event.isTrusted || !transfer || !currentFile(session, transfer) || transfer.pending || transfer.sink) return;
    transfer.pending = true;
    setFileStatus(session, t("file_choose_save", transfer.name));
    try {
        const handle = await window.showSaveFilePicker({suggestedName: transfer.name});
        if (!currentFile(session, transfer)) return;
        const sink = await handle.createWritable();
        if (!currentFile(session, transfer)) {
            await sink.abort();
            return;
        }
        transfer.sink = sink;
        transfer.pending = false;
        setFileStatus(session, t("file_receive", transfer.name));
        fileMessage(session, transfer, "accept");
    } catch {
        if (currentFile(session, transfer)) resetFile(session, t("file_save_denied"), true);
    }
};

$("file-cancel").onclick = event => {
    if (event.isTrusted && active?.fileTransfer && !active.fileTransfer.committing) resetFile(active, t("file_canceled"), true);
};

async function receiveFile(session, message) {
    const {id, grant, action, text, size, offset, bytes} = message;
    const transfer = session.fileTransfer;
    if (action === "offer") {
        if (!canSaveFiles || transfer || document.hidden || typeof text !== "string" ||
            !text || !Number.isSafeInteger(size) || size < 0 || size > fileSizeLimit) {
            fileMessage(session, {id, grant}, "cancel");
            return;
        }
        session.fileTransfer = {id, grant, name: text, size, offset: 0};
        setFileStatus(session, t("file_offer", text, size.toLocaleString(controllerLanguage())));
        return;
    }
    if (!transfer || id !== transfer.id) return;
    if (action === "cancel") {
        resetFile(session, t("file_remote_canceled"));
        return;
    }
    if (!currentFile(session, transfer) || transfer.pending) {
        resetFile(session, t("file_interrupted"), true);
        return;
    }
    transfer.pending = true;
    try {
        if (transfer.source && ((action === "accept" && !transfer.started) ||
            (action === "ack" && transfer.started && !transfer.finishing && offset === transfer.offset))) {
            transfer.started = true;
            if (transfer.offset === transfer.size) {
                transfer.finishing = true;
                fileMessage(session, transfer, "finish");
            } else {
                const start = transfer.offset;
                const data = await transfer.source.slice(start, start + fileChunkBytes).arrayBuffer();
                if (!currentFile(session, transfer)) return;
                transfer.offset += data.byteLength;
                setFileStatus(session, t("file_sending", transfer.source.name, transfer.offset.toLocaleString(controllerLanguage())));
                fileMessage(session, transfer, "chunk", {offset: start, bytes: btoa(String.fromCharCode(...new Uint8Array(data)))});
            }
        } else if (action === "chunk" && transfer.sink && offset === transfer.offset) {
            const data = decode(bytes);
            if (!data.length || data.length > fileChunkBytes || data.length > transfer.size - transfer.offset) {
                throw new Error("Invalid chunk");
            }
            await transfer.sink.write(data);
            if (!currentFile(session, transfer)) return;
            transfer.offset += data.length;
            setFileStatus(session, t("file_receiving", transfer.name, transfer.offset.toLocaleString(controllerLanguage())));
            fileMessage(session, transfer, "ack", {offset: transfer.offset});
        } else if (action === "finish" && transfer.sink && transfer.offset === transfer.size) {
            transfer.committing = true;
            setFileStatus(session, t("file_saving", transfer.name));
            await transfer.sink.close();
            transfer.sink = undefined;
            if (active !== session || session.fileTransfer !== transfer) return;
            fileMessage(session, transfer, "complete");
            resetFile(session, t("file_saved", transfer.name));
        } else if (action === "complete" && transfer.finishing) {
            resetFile(session, t("file_remote_saved", transfer.source.name));
        } else {
            throw new Error("Invalid transfer state");
        }
    } catch {
        if (currentFile(session, transfer)) resetFile(session, t("file_failed"), true);
    } finally {
        transfer.pending = false;
    }
}

function interruptFiles() {
    if (active?.fileTransfer && !active.fileTransfer.committing) resetFile(active, t("file_interrupted"), true);
    fileInput.value = "";
}
if (screen.orientation) screen.orientation.addEventListener("change", interruptFiles);
else window.addEventListener("orientationchange", interruptFiles);
document.addEventListener("visibilitychange", () => { if (document.hidden) interruptFiles(); });

$("request-control").onclick = () => {
    const session = active;
    if (!session || $("request-control").disabled || session.request) return;
    const request = crypto.randomUUID();
    if (!send(session, {type: "request-control", request})) return;
    session.request = request;
    session.control = "";
    $("status").textContent = t("control_pending");
    updateSession(session);
    $("view-only").focus();
};
$("view-only").onclick = () => {
    const session = active;
    if (!session?.request || session.releasing) return;
    if (!send(session, {type: "view-only", request: session.request})) return;
    resetInput(session);
    session.grant = undefined;
    session.releasing = true;
    $("status").textContent = t("control_releasing");
    updateSession(session);
};
function stopAudio() {
    audio.muted = true;
    audio.pause();
    $("listen").textContent = t("play_sound");
}
$("listen").onclick = async event => {
    const session = active;
    const grant = session?.collaborationGrants.get("audio");
    if (!event.isTrusted || document.hidden || !grant || !audio.srcObject) return;
    if (!audio.paused) stopAudio();
    else {
        audio.muted = false;
        try {
            await audio.play();
            if (active === session && session.collaborationGrants.get("audio") === grant && !document.hidden && !audio.paused) {
                $("listen").textContent = t("mute_sound");
            }
        } catch {
            if (active === session && session.collaborationGrants.get("audio") === grant) {
                stopAudio();
                $("status").textContent = t("sound_denied");
            }
        }
    }
    if (active === session) updateSession(session);
};
document.addEventListener("visibilitychange", () => {
    if (!document.hidden || !active) return;
    if (viewer) finish(active, t("session_ended"), true);
    else {
        stopAudio();
        updateSession(active);
    }
});

$("fullscreen").onclick = async event => {
    if (!event.isTrusted || $("fullscreen").disabled || document.hidden) return;
    leaveScreen();
    try {
        if (document.fullscreenElement === $("viewport")) await document.exitFullscreen();
        else if (document.fullscreenEnabled) await $("viewport").requestFullscreen();
        else video.webkitEnterFullscreen();
    } catch {
        $("status").textContent = t("fullscreen_denied");
    }
};
function syncFullscreen() {
    leaveScreen();
    $("fullscreen").textContent = document.fullscreenElement === $("viewport") ? t("exit_fullscreen") : t("enter_fullscreen");
}
document.addEventListener("fullscreenchange", syncFullscreen);
video.addEventListener("webkitbeginfullscreen", syncFullscreen);
video.addEventListener("webkitendfullscreen", syncFullscreen);

$("displays").onchange = event => {
    $("switch-display").disabled = event.target.value === active?.sharedDisplay;
};
$("switch-display").onclick = event => {
    const session = active;
    const grant = session?.collaborationGrants.get("displays");
    const select = $("displays");
    if (!event.isTrusted || document.hidden || !grant || event.target.disabled) return;
    leaveScreen();
    if (sendCollaboration(session, {feature: "displays", action: "select", grant, text: select.value})) {
        select.disabled = true;
        event.target.disabled = true;
    }
};
$("zoom").onchange = event => { video.dataset.zoom = event.target.value; };
for (const event of ["loadeddata", "resize", "emptied"]) {
    video.addEventListener(event, () => { if (active && !active.ending) updateSession(active); });
}
video.ondragstart = event => event.preventDefault();
video.oncontextmenu = event => { if (active?.grant) event.preventDefault(); };

function point(event, clamp = false) {
    const rect = video.getBoundingClientRect();
    if (!rect.width || !rect.height || !frameReady()) return null;
    const scale = Math.min(rect.width / video.videoWidth, rect.height / video.videoHeight);
    const width = video.videoWidth * scale;
    const height = video.videoHeight * scale;
    const x = (event.clientX - rect.left - (rect.width - width) / 2) / width;
    const y = (event.clientY - rect.top - (rect.height - height) / 2) / height;
    if (!clamp && (x < 0 || x > 1 || y < 0 || y > 1)) return null;
    return {x: Math.min(1, Math.max(0, x)), y: Math.min(1, Math.max(0, y))};
}

video.onclick = event => {
    const session = active;
    if (!event.isTrusted || !session?.control || event.button !== 0) return;
    const location = point(event);
    if (!location) return;
    const grant = session.control;
    session.control = "";
    send(session, {type: "click", grant, ...location});
};

const keyCodes = {
    KeyA: 0, KeyS: 1, KeyD: 2, KeyF: 3, KeyH: 4, KeyG: 5, KeyZ: 6, KeyX: 7, KeyC: 8, KeyV: 9,
    KeyB: 11, KeyQ: 12, KeyW: 13, KeyE: 14, KeyR: 15, KeyY: 16, KeyT: 17, Digit1: 18, Digit2: 19,
    Digit3: 20, Digit4: 21, Digit6: 22, Digit5: 23, Equal: 24, Digit9: 25, Digit7: 26, Minus: 27,
    Digit8: 28, Digit0: 29, BracketRight: 30, KeyO: 31, KeyU: 32, BracketLeft: 33, KeyI: 34,
    KeyP: 35, Enter: 36, KeyL: 37, KeyJ: 38, Quote: 39, KeyK: 40, Semicolon: 41, Backslash: 42,
    Comma: 43, Slash: 44, KeyN: 45, KeyM: 46, Period: 47, Space: 49, Backquote: 50, Backspace: 51,
    MetaRight: 54, MetaLeft: 55, ShiftLeft: 56, AltLeft: 58, ControlLeft: 59, ShiftRight: 60,
    AltRight: 61, ControlRight: 62, NumpadDecimal: 65, NumpadMultiply: 67, NumpadAdd: 69,
    NumpadDivide: 75, NumpadEnter: 76, NumpadSubtract: 78, NumpadEqual: 81, Numpad0: 82,
    Numpad1: 83, Numpad2: 84, Numpad3: 85, Numpad4: 86, Numpad5: 87, Numpad6: 88, Numpad7: 89,
    Numpad8: 91, Numpad9: 92, F5: 96, F6: 97, F7: 98, F3: 99, F8: 100, F9: 101, F11: 103,
    F10: 109, F12: 111, Home: 115, PageUp: 116, Delete: 117, F4: 118, End: 119, F2: 120,
    PageDown: 121, F1: 122, ArrowLeft: 123, ArrowRight: 124, ArrowDown: 125, ArrowUp: 126
};
const modifiers = {
    ShiftLeft: 0x20002, ShiftRight: 0x20004, ControlLeft: 0x40001, ControlRight: 0x42000,
    AltLeft: 0x80020, AltRight: 0x80040, MetaLeft: 0x100008, MetaRight: 0x100010
};
const flags = session => Array.from(session.keys).reduce((mask, key) => mask | (modifiers[key] || 0), 0);
function sendInput(session, input) {
    return send(session, {type: "input", grant: session.grant, input: {...input, flags: flags(session)}});
}

function resetInput(session) {
    cancelAnimationFrame(session.motion);
    session.motion = 0;
    session.keys.clear();
    session.buttons.clear();
    const pointer = session.pointer;
    session.pointer = undefined;
    if (pointer !== undefined && video.hasPointerCapture(pointer)) video.releasePointerCapture(pointer);
}

function releaseInput() {
    const session = active;
    if (!session?.grant || (!session.keys.size && !session.buttons.size && !session.motion)) return;
    resetInput(session);
    send(session, {type: "release", grant: session.grant});
}

video.onblur = releaseInput;
function leaveScreen() {
    releaseInput();
    video.blur();
}
window.addEventListener("blur", leaveScreen);
document.addEventListener("visibilitychange", () => { if (document.hidden) leaveScreen(); });
video.addEventListener("compositionstart", releaseInput);
function inputSession(event) {
    if (event.isTrusted && active?.grant && !document.hidden && document.activeElement === video) return active;
}
const browserShortcuts = new Set(["KeyL", "KeyN", "KeyR", "KeyT", "KeyW"]);

function keyEvent(event) {
    const session = inputSession(event);
    if (!session) return;
    if (event.code === "Escape") {
        if (!document.fullscreenElement) event.preventDefault();
        $("view-only").focus();
        return;
    }
    if (event.code === "F5" || event.code === "F11" ||
        ((event.metaKey || event.ctrlKey) && browserShortcuts.has(event.code))) {
        leaveScreen();
        return;
    }
    if (event.isComposing || event.keyCode === 229 || !Object.hasOwn(keyCodes, event.code)) return;
    event.preventDefault();
    const down = event.type === "keydown";
    if (down) session.keys.add(event.code);
    else if (!session.keys.delete(event.code)) return;
    sendInput(session, {kind: modifiers[event.code] ? "flags" : down ? "keyDown" : "keyUp",
        keyCode: keyCodes[event.code], isRepeat: event.repeat});
}
video.onkeydown = video.onkeyup = keyEvent;

const buttons = [0, 2, 1];
function mouseButton(event, down) {
    const session = inputSession(event);
    const button = buttons[event.button];
    if (!session || button === undefined) return;
    const location = point(event, !down);
    if (!location || (!down && !session.buttons.has(button))) return;
    cancelAnimationFrame(session.motion);
    session.motion = 0;
    if (down) session.buttons.add(button);
    else session.buttons.delete(button);
    const clicks = Math.max(1, Math.min(3, event.detail));
    sendInput(session, {kind: down ? "down" : "up", button, clicks, ...location});
}
video.onpointerdown = event => {
    if (!event.isTrusted || !active?.grant || event.pointerType !== "mouse") return;
    video.focus({preventScroll: true});
    active.pointer = event.pointerId;
    video.setPointerCapture(event.pointerId);
};
// Mouse events also report individual button changes when multiple buttons share a pointer.
video.onmousedown = event => mouseButton(event, true);
window.addEventListener("mouseup", event => mouseButton(event, false));
video.onpointercancel = releaseInput;
video.onlostpointercapture = () => {
    if (active?.buttons.size) releaseInput();
};
video.onpointermove = event => {
    const session = inputSession(event);
    if (!session || event.pointerType !== "mouse") return;
    const location = point(event, !!session.buttons.size);
    if (!location) return;
    session.location = location;
    if (session.motion) return;
    session.motion = requestAnimationFrame(() => {
        session.motion = 0;
        const button = session.buttons.values().next().value;
        sendInput(session, {kind: button === undefined ? "move" : "drag", button, ...session.location});
    });
};
video.addEventListener("wheel", event => {
    const session = inputSession(event);
    if (!session || event.ctrlKey) return;
    const location = point(event);
    if (!location) return;
    event.preventDefault();
    const scale = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? video.clientHeight : 1;
    const pixels = delta => Math.max(-3000, Math.min(3000, -delta * scale));
    sendInput(session, {kind: "scroll", ...location, deltaX: pixels(event.deltaX), deltaY: pixels(event.deltaY)});
}, {passive: false});

function readInvitationFragment() {
    if (!location.hash.startsWith("#pair=")) return;
    const code = location.hash.slice(6);
    history.replaceState(null, "", location.pathname + location.search);
    if (active || pairing) return;
    $("invite").value = code;
    $("account-token").value = "";
    updateInvite();
}

window.addEventListener("hashchange", readInvitationFragment);
readInvitationFragment();
if (viewer) {
    const firstControl = !$("fingerprint").textContent ? "invite"
        : $("account-ticket").hidden ? "verified" : "account-token";
    $(firstControl).focus();
}
