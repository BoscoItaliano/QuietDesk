"use strict";
const version = "quietdesk-webrtc-1";
const $ = id => document.getElementById(id);
const utf8 = new TextEncoder();
const decode = value => Uint8Array.from(atob(value.replace(/-/g, "+").replace(/_/g, "/")), char => char.charCodeAt(0));
const encode = bytes => btoa(String.fromCharCode(...new Uint8Array(bytes))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
const digest = async bytes => Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256", bytes)),
    byte => byte.toString(16).padStart(2, "0")).join("");
const trustPrefix = "quietdesk.host.";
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
        $("trust-status").textContent = "This browser does not allow persistent host trust.";
    }
    $("forget").disabled = !hosts.length;
}

function updateConnect() {
    $("connect").disabled = !!active || pairing || !$("fingerprint").textContent ||
        !$("verified").checked || (!$("account-ticket").hidden && !/^[A-Za-z0-9_-]{43}$/.test($("account-token").value.trim()));
}

function inviteFromField() {
    const raw = $("invite").value.trim();
    const invite = JSON.parse(new TextDecoder().decode(decode(raw)));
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
        throw new Error("Invitation is invalid, expired, or belongs to another controller origin.");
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
    if (!$("invite").value.trim()) return;
    try {
        const invite = inviteFromField();
        const saved = savedFingerprint(invite);
        $("account-ticket").hidden = !invite.target;
        $("fingerprint").textContent = invite.fingerprint;
        const trusted = saved === invite.fingerprint;
        $("verified").checked = trusted;
        $("save-trust").hidden = trusted;
        $("status").textContent = trusted ? "Saved host. Pair with a fresh invitation." : saved
            ? "Host identity changed. Compare the new fingerprint with the Mac before pairing."
            : "Verify the Mac’s fingerprint before pairing.";
        updateConnect();
    } catch (error) {
        $("status").textContent = error.message;
    }
}

function finish(session, message, sendEnd = false) {
    if (active !== session) return;
    active = undefined;
    session.abort.abort();
    if (session.account?.submitted) {
        void accountRequest(session.account, {close: true}, undefined, true).catch(() => {});
    }
    if (sendEnd && session.channel.readyState === "open") session.channel.send('{"type":"end"}');
    session.peer.close();
    clearTimeout(session.expiry);
    $("video").srcObject = null;
    $("invite").disabled = false;
    $("invite").value = "";
    $("pass").value = "";
    $("account-token").value = "";
    $("end").disabled = true;
    updateInvite();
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
        const stopped = () => { cleanup(); reject(new Error("ICE gathering ended.")); };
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
    if (!accepted.ok) throw new Error("Account signal rejected (" + accepted.status + ").");
    session.account.submitted = true;
    while (!signal.aborted) {
        const response = await accountRequest(session.account, {}, signal);
        if (response.status !== 204) return response;
        await new Promise(resolve => setTimeout(resolve, 1250));
    }
    throw new Error("Session ended.");
}

async function pair() {
    if (active || pairing || $("connect").disabled) return;
    pairing = true;
    updateConnect();
    $("invite").disabled = true;
    let session;
    try {
        const invite = inviteFromField();
        const account = invite.target ? {
            endpoint: invite.signal, route: invite.route, token: $("account-token").value.trim()
        } : undefined;
        const remember = $("remember").checked;
        const turn = $("turn").value.trim();
        const iceServers = turn ? [{urls: turn, username: $("user").value, credential: $("pass").value}] : [];
        const certificate = await RTCPeerConnection.generateCertificate({
            name: "ECDSA", namedCurve: "P-256", expires: Math.max(1, invite.expires * 1000 - Date.now())
        });
        const peer = new RTCPeerConnection({certificates: [certificate], iceServers, iceTransportPolicy: turn ? "relay" : "all"});
        session = {peer, account, abort: new AbortController(), channel: peer.createDataChannel(version), control: ""};
        active = session;
        $("invite").disabled = true;
        $("invite").value = "";
        $("account-token").value = "";
        $("pass").value = "";
        $("end").disabled = false;
        $("status").textContent = "Pairing…";
        session.expiry = setTimeout(() => finish(session, "Session expired."), invite.expires * 1000 - Date.now());
        session.channel.onclose = () => finish(session, "Host ended the session.");
        session.channel.onmessage = ({data}) => {
            if (data === "ended") {
                finish(session, "Session ended.");
                return;
            }
            if (data.startsWith("control:")) {
                session.control = data.slice("control:".length);
                $("status").textContent = "One click approved on the shared screen.";
                return;
            }
            const status = {
                waiting: "Paired. Waiting for host viewing approval.",
                viewing: "Viewing.",
                "control-used": "Viewing."
            }[data];
            if (status) {
                session.control = "";
                $("status").textContent = status;
            }
        };
        peer.onconnectionstatechange = () => {
            if (["failed", "disconnected"].includes(peer.connectionState)) finish(session, "WebRTC connection ended.");
        };
        peer.addTransceiver("video", {direction: "recvonly"});
        peer.ontrack = ({track}) => { $("video").srcObject = new MediaStream([track]); };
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
        if (!response.ok) throw new Error("Host rejected the offer (" + response.status + ").");
        const reader = response.body.getReader();
        const chunks = [];
        let bytes = 0;
        for (;;) {
            const {done, value} = await reader.read();
            if (done) break;
            bytes += value.length;
            if (bytes > 128 * 1024) throw new Error("Signaling response too large.");
            chunks.push(value);
        }
        const {statement, signature} = JSON.parse(await new Blob(chunks).text());
        const signed = decode(statement);
        const proof = JSON.parse(new TextDecoder().decode(signed));
        const spki = decode(proof.key);
        if (await digest(spki) !== invite.fingerprint ||
            !Object.entries(binding).every(([field, value]) => proof[field] === value)) {
            throw new Error("Host identity or session binding did not match.");
        }
        const key = await crypto.subtle.importKey("spki", spki, {name: "ECDSA", namedCurve: "P-256"}, false, ["verify"]);
        if (!(await crypto.subtle.verify({name: "ECDSA", hash: "SHA-256"}, key, decode(signature), signed))) {
            throw new Error("Host identity signature is invalid.");
        }
        await peer.setRemoteDescription({type: "answer", sdp: proof.answer});
        if (remember && active === session) {
            try {
                localStorage.setItem(trustKey(invite), invite.fingerprint);
                refreshSavedHosts();
                $("trust-status").textContent = "Verified host saved.";
            } catch {
                $("trust-status").textContent = "The host was verified for this session. Saving was unavailable.";
            }
        }
    } catch (error) {
        if (session) finish(session, session.account && error instanceof TypeError
            ? "Account signal unavailable or revoked." : error.message);
        else {
            $("invite").disabled = false;
            updateInvite();
            $("status").textContent = error.message;
        }
    } finally {
        pairing = false;
        updateConnect();
    }
}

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
    $("trust-status").textContent = "Host trust removed.";
    if (!active && !pairing) updateInvite();
};
refreshSavedHosts();
$("connect").onclick = pair;
$("end").onclick = () => {
    if (!active) return;
    const session = active;
    if (session.channel.readyState !== "open") {
        finish(session, "Session ended.");
        return;
    }
    session.control = "";
    $("video").srcObject = null;
    $("end").disabled = true;
    session.channel.send('{"type":"end"}');
    setTimeout(() => finish(session, "Session ended."), 1500);
};
window.addEventListener("pagehide", () => { if (active) finish(active, "Session ended.", true); });
$("video").onclick = event => {
    if (!event.isTrusted || !active?.control || !$("video").videoWidth) return;
    const rect = $("video").getBoundingClientRect();
    const grant = active.control;
    active.control = "";
    active.channel.send(JSON.stringify({type: "click", grant, x: (event.clientX - rect.left) / rect.width,
        y: (event.clientY - rect.top) / rect.height}));
};
function readInvitationFragment() {
    if (!location.hash.startsWith("#pair=")) return;
    const code = location.hash.slice(6);
    history.replaceState(null, "", location.pathname);
    if (active || pairing) return;
    $("invite").value = code;
    $("account-token").value = "";
    updateInvite();
}

window.addEventListener("hashchange", readInvitationFragment);
readInvitationFragment();
