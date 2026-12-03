const assert = require("node:assert/strict");
const {spawn} = require("node:child_process");
const {randomBytes} = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const readline = require("node:readline");

const root = process.argv[2];
const {chromium, webkit} = require(path.join(root, "npm/node_modules/playwright"));
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
const loopback = "127.0.0.1";
const scratch = fs.mkdtempSync(path.join(root, "run-"));
const children = new Set();

function child(name, args, env) {
    const process = spawn(path.isAbsolute(name) ? name : path.join(root, name), args, {env});
    children.add(process);
    process.once("exit", () => children.delete(process));
    return process;
}
async function waitFor(fn, timeout = 12000) {
    const deadline = Date.now() + timeout;
    while (Date.now() < deadline) {
        const result = await fn();
        if (result) return result;
        await delay(30);
    }
    throw new Error("Timed out waiting for host check");
}
function lines(stream) {
    const seen = [];
    readline.createInterface({input: stream}).on("line", line => seen.push(line));
    return seen;
}
async function listen(handler) {
    const server = http.createServer(handler);
    await new Promise(resolve => server.listen(0, loopback, resolve));
    return server;
}
async function freePort() {
    const server = await listen();
    const port = server.address().port;
    await new Promise(resolve => server.close(resolve));
    return port;
}
const url = port => `http://${loopback}:${port}`;
const decode = value => JSON.parse(Buffer.from(value, "base64url"));
const encode = value => Buffer.from(JSON.stringify(value)).toString("base64url");

async function checkCollaboration(page, host, events) {
    await page.locator("#clipboard").waitFor({state: "hidden"});
    await page.locator("#chat").waitFor({state: "hidden"});
    host.stdin.write("approve-text\n");
    await page.locator("#chat summary").click();
    await page.waitForFunction(() => document.querySelector("#chat-received").textContent === "Mac: Fixture host chat");
    await page.fill("#chat-draft", "Fixture browser chat");
    await page.click("#chat-send");
    await waitFor(() => events.includes("text chat Fixture browser chat"));
    await page.locator("#clipboard summary").click();
    const clipboardApi = await page.locator("#clipboard-read").isVisible();
    if (clipboardApi) {
        await page.click("#clipboard-read");
        await page.waitForFunction(() => document.querySelector("#clipboard-status").textContent.includes("was denied"));
    } else {
        assert.match(await page.locator("#clipboard-status").textContent(), /manually/);
    }
    await page.fill("#clipboard-draft", "Fixture manual text");
    await page.click("#clipboard-send");
    await waitFor(() => events.includes("text clipboard Fixture manual text"));
    host.stdin.write("revoke-text\n");
    await page.locator("#clipboard").waitFor({state: "hidden"});
    await page.locator("#chat").waitFor({state: "hidden"});
    assert.equal(await page.inputValue("#clipboard-draft"), "");
    await page.evaluate(() => {
        window.fixtureClipboardMessage.collaboration.text = "Fixture stale clipboard text";
        window.fixtureChannel.send(JSON.stringify(window.fixtureClipboardMessage));
    });
    await delay(200);
    assert(!events.includes("text clipboard Fixture stale clipboard text"));
    console.log(`Chat and clipboard approval, ${clipboardApi ? "denied clipboard read" : "missing clipboard API"}, manual send and revocation passed`);
}

async function checkDisplays(page, host, events) {
    await page.locator("#display-choice").waitFor({state: "hidden"});
    host.stdin.write("approve-displays\n");
    await page.locator("#display-choice").waitFor({state: "visible"});
    const displays = page.locator("#displays");
    assert.equal(await displays.inputValue(), "100");
    await displays.selectOption("200");
    await page.click("#switch-display");
    await waitFor(() => events.includes("display-selected 200"));
    await page.waitForFunction(() => !document.querySelector("#displays").disabled);
    assert.equal(await displays.inputValue(), "200");
    host.stdin.write("revoke-displays\n");
    await page.locator("#display-choice").waitFor({state: "hidden"});
    console.log("Approved display options, selection and revocation passed with synthetic sources");
}

async function checkFiles(page, host, events) {
    await page.locator("#files").waitFor({state: "hidden"});
    host.stdin.write("approve-files\n");
    await page.locator("#files summary").click();
    const source = {name: "fixture-upload.bin", mimeType: "application/octet-stream", buffer: Buffer.alloc(32000, 0x52)};
    const offer = async () => {
        await page.locator("#file-source").setInputFiles(source);
        await page.click("#file-send");
        await waitFor(() => events.some(line => line.includes("fixture-upload.bin")));
    };
    await page.evaluate(() => { window.holdFileChunk = true; });
    await offer();
    host.stdin.write("accept-file\n");
    await page.waitForFunction(() => document.querySelector("#file-status").textContent.includes("bytes"));
    await page.click("#file-cancel");
    await page.waitForFunction(() => document.querySelector("#file-status").textContent === "Transfer canceled.");
    await waitFor(() => events.some(line => line === "file-status 对方取消了文件传输"));
    host.stdin.write("inspect-file\n");
    await waitFor(() => events.includes("file-contents false 0 true"));

    const startInterruptibleTransfer = async () => {
        const before = events.filter(line => line.startsWith("file-status 网页请求发送")).length;
        await offer();
        await waitFor(() => events.filter(line => line.startsWith("file-status 网页请求发送")).length > before);
        host.stdin.write("accept-file\n");
        await page.waitForFunction(() => document.querySelector("#file-status").textContent.startsWith("Sending"));
    };
    const confirmInterruption = async () => {
        await page.waitForFunction(() => document.querySelector("#file-status").textContent === "Transfer interrupted.", null, {polling: 60});
        await page.locator("#file-cancel").waitFor({state: "hidden"});
    };
    await startInterruptibleTransfer();
    const otherTab = await page.context().newPage();
    await otherTab.bringToFront();
    const observedBackground = await page.evaluate(() => document.hidden);
    if (!observedBackground) {
        await page.evaluate(() => {
            Object.defineProperty(document, "hidden", {configurable: true, value: true});
            document.dispatchEvent(new Event("visibilitychange"));
        });
    }
    await confirmInterruption();
    await otherTab.close();
    await page.bringToFront();
    if (!observedBackground) await page.evaluate(() => { delete document.hidden; });
    console.log(observedBackground ? "Background tab interrupted the transfer" : "Fixture visibility change interrupted the transfer");

    if (page.context().browser().browserType().name() === "chromium") {
        const cdp = await page.context().newCDPSession(page);
        await cdp.send("Emulation.setDeviceMetricsOverride", {width: 390, height: 844, deviceScaleFactor: 1, mobile: true,
            screenOrientation: {type: "portraitPrimary", angle: 0}});
        await page.waitForFunction(() => screen.orientation.type === "portrait-primary");
        await startInterruptibleTransfer();
        await cdp.send("Emulation.setDeviceMetricsOverride", {width: 844, height: 390, deviceScaleFactor: 1, mobile: true,
            screenOrientation: {type: "landscapePrimary", angle: 90}});
        await confirmInterruption();
        await cdp.send("Emulation.setDeviceMetricsOverride", {width: 390, height: 844, deviceScaleFactor: 1, mobile: true,
            screenOrientation: {type: "portraitPrimary", angle: 0}});
        await page.waitForFunction(() => screen.orientation.type === "portrait-primary");
        await cdp.send("Emulation.clearDeviceMetricsOverride");
        await cdp.detach();
        console.log("Chromium mobile orientation emulation interrupted the transfer");
    }
    await page.evaluate(() => { window.holdFileChunk = false; });
    const offered = events.filter(line => line.startsWith("file-status 网页请求发送")).length;
    await offer();
    await waitFor(() => events.filter(line => line.startsWith("file-status 网页请求发送")).length > offered);
    host.stdin.write("accept-file\n");
    await page.waitForFunction(() => document.querySelector("#file-status").textContent === "The Mac saved fixture-upload.bin");
    host.stdin.write("inspect-file\n");
    await waitFor(() => events.includes("file-contents true 32000 true"));

    if (events.includes("files-browser-save true")) {
        host.stdin.write("offer-file\n");
        await page.locator("#file-save").waitFor({state: "visible"});
        await page.evaluate(() => {
            const {grant, id} = window.fixtureFileOffer;
            window.fixtureChannel.send(JSON.stringify({
                type: "collaboration", collaboration: {feature: "files", action: "ack", grant, id, offset: 0}
            }));
        });
        await page.waitForFunction(() => document.querySelector("#file-status").textContent === "The Mac canceled the transfer.");
        assert.equal(await page.evaluate(() => window.fixtureFileChunks), 0);
        host.stdin.write("offer-file\n");
        await page.locator("#file-save").click();
        await page.waitForFunction(() => document.querySelector("#file-status").textContent === "Saved fixture-offer.bin");
        const saved = await page.evaluate(async () => {
            const dir = await navigator.storage.getDirectory();
            const handle = await dir.getFileHandle("fixture-offer.bin");
            const file = await handle.getFile();
            return [file.size, new Uint8Array(await file.arrayBuffer()).every(byte => byte === 0x6a)];
        });
        assert.deepEqual(saved, [40000, true]);
    }
    console.log("File offer, receiver selection, chunk cancellation, retry and byte verification passed.");
}

async function checkAudio(page, host) {
    const packets = () => page.evaluate(async () => {
        const stats = await window.checkPeer.getStats();
        return [...stats.values()].find(report => report.type === "inbound-rtp" && report.kind === "audio")?.packetsReceived || 0;
    });
    await page.locator("#listen").waitFor({state: "hidden"});
    assert.equal(await packets(), 0);
    host.stdin.write("approve-audio\n");
    await page.locator("#listen").click();
    await page.waitForFunction(() => document.querySelector("#listen").textContent === "Mute shared sound");
    await waitFor(async () => await packets() > 0);
    host.stdin.write("revoke-audio\n");
    await page.locator("#listen").waitFor({state: "hidden"});
    assert.equal(await page.locator("#audio").evaluate(audio => audio.paused && audio.muted), true);
    await delay(500);
    const stopped = await packets();
    await delay(600);
    assert.equal(await packets(), stopped);
    console.log("Opus negotiation, opt-in playback and revoked RTP verified with silence.");
}

async function check(browser, hostOrigin, env, turn, mode, expectedPin) {
    const upstream = await freePort();
    let body, signed, pair, host, requestPath;
    const proxy = await listen(async (req, res) => {
        try {
            let payload = "";
            for await (const chunk of req) payload += chunk;
            assert(!pair || !payload.includes(pair.ticket));
            const forward = async (input, origin) => fetch(url(upstream) + req.url, {
                method: req.method,
                headers: {
                    "Content-Type": "application/json", Origin: origin,
                    "Access-Control-Request-Method": "POST"
                },
                body: req.method === "POST" ? input : undefined
            });
            if (req.method === "POST") {
                body = payload;
                requestPath = req.url;
                const edited = JSON.parse(payload);
                edited.sdp += "\r\n";
                assert.equal((await forward(JSON.stringify(edited), hostOrigin)).status, 403);
                assert.equal((await forward(payload, "https://untrusted.example")).status, 403);
            }
            const reply = await forward(payload, req.headers.origin);
            for (const [key, value] of reply.headers) res.setHeader(key, value);
            res.statusCode = reply.status;
            let output = await reply.text();
            if (req.method === "POST" && reply.ok) {
                const envelope = JSON.parse(output);
                signed = decode(envelope.statement);
                if (mode === "tamper") {
                    signed.answer += "\r\n";
                    envelope.statement = encode(signed);
                    output = JSON.stringify(envelope);
                    res.removeHeader("content-length");
                }
            }
            res.end(output);
        } catch (error) {
            res.statusCode = 502;
            res.end(error.message);
        }
    });

    const viewer = mode.startsWith("viewer");
    const localized = mode === "localized" || mode === "declined-zh";
    const context = await browser.newContext({
        locale: localized ? "zh-CN" : "en-US",
        ...(viewer && {viewport: {width: 1920, height: 1080}, hasTouch: mode === "viewer-touch"})
    });
    const page = await context.newPage();
    try {
        await page.addInitScript(({useClipboard, viewer}) => {
            Object.defineProperty(navigator, "clipboard", {
                value: useClipboard ? {readText: () => Promise.reject(new DOMException("Fixture denial", "NotAllowedError"))} : undefined
            });
            const send = RTCDataChannel.prototype.send;
            RTCDataChannel.prototype.send = function (data) {
                if (typeof data === "string") {
                    const payload = JSON.parse(data);
                    const message = payload.collaboration;
                    if (message?.feature === "clipboard" && message.action === "text") window.fixtureClipboardMessage = payload;
                    if (window.holdFileChunk && message?.feature === "files" && message.action === "chunk" && message.offset > 0) return;
                }
                return send.call(this, data);
            };
            if (typeof window.showSaveFilePicker === "function") {
                window.showSaveFilePicker = async ({suggestedName}) => {
                    const dir = await navigator.storage.getDirectory();
                    return dir.getFileHandle(suggestedName, {create: true});
                };
            }
            const NativePeer = window.RTCPeerConnection;
            window.RTCPeerConnection = class extends NativePeer {
                constructor(config) {
                    super(config);
                    window.checkPeer = this;
                }
                createDataChannel(...args) {
                    const channel = super.createDataChannel(...args);
                    window.fixtureChannel = channel;
                    if (viewer) {
                        window.fixtureSentTypes = [];
                        const sendMessage = channel.send.bind(channel);
                        channel.send = data => {
                            window.fixtureSentTypes.push(JSON.parse(data).type);
                            return sendMessage(data);
                        };
                    }
                    window.fixtureFileChunks = 0;
                    channel.addEventListener("message", ({data}) => {
                        if (typeof data !== "string" || !data.startsWith("collaboration:")) return;
                        const message = JSON.parse(data.slice("collaboration:".length));
                        if (message.feature !== "files") return;
                        if (message.action === "offer") window.fixtureFileOffer = message;
                        if (message.action === "chunk") window.fixtureFileChunks++;
                    });
                    return channel;
                }
            };
        }, {useClipboard: browser.browserType().name() === "chromium", viewer});
        const signal = url(proxy.address().port);
        fs.rmSync(path.join(scratch, "identity", "fixture-received.bin"), {force: true});
        const helper = mode === "legacy-host" ? env.RWP62_LEGACY_HELPER : path.join(root, "QuietDeskTailnet");
        host = child("BrowserHostChecks",
            [helper, path.join(scratch, "identity"), hostOrigin, String(upstream), signal, turn, mode], env);
        const events = lines(host.stdout);
        host.stderr.pipe(process.stderr);
        const invite = (await waitFor(() => events.find(line => line.startsWith("pair ")))).slice(5);
        pair = decode(invite);
        if (mode === "wrong-pin") assert.notEqual(pair.fingerprint, expectedPin);
        else if (expectedPin) assert.equal(pair.fingerprint, expectedPin);
        const code = mode === "wrong-pin" ? encode({...pair, fingerprint: expectedPin}) : invite;
        if (mode === "viewer-codec") {
            await page.addInitScript(() => {
                RTCRtpReceiver.getCapabilities = () => ({codecs: [{mimeType: "video/VP8"}]});
            });
        }
        await page.goto(hostOrigin + (viewer ? "/?view=1" : "/") + "#pair=" + code);
        assert.equal(new URL(page.url()).hash, "");
        if (localized) {
            assert.equal(await page.locator("html").getAttribute("lang"), "zh-CN");
            await page.selectOption("#language", "en");
            assert.equal(await page.getByRole("button", {name: "Connect", exact: true}).count(), 1);
            await page.selectOption("#language", "system");
            assert.equal(await page.getByRole("button", {name: "连接", exact: true}).count(), 1);
        }
        const turnSummary = page.locator('summary[data-text="turn"]');
        const focused = () => page.evaluate(() => document.activeElement.id);
        if (viewer) {
            assert.equal(new URL(page.url()).search, "?view=1");
            assert.equal(await focused(), "verified");
            assert(await page.locator("#connect").isDisabled());
            await page.keyboard.press("Enter");
            assert(await page.locator("#verified").isChecked());
            await page.keyboard.press("ArrowDown");
            assert(await turnSummary.evaluate(node => node === document.activeElement));
            await page.keyboard.press("ArrowDown");
            assert.equal(await focused(), "connect");
            await page.keyboard.press("ArrowUp");
            await page.keyboard.press("Enter");
            await page.keyboard.press("ArrowRight");
            assert.equal(await focused(), "turn");
        } else {
            await page.locator("#turn").evaluate(element => { element.closest("details").open = true; });
        }
        await page.fill("#turn", turn);
        await page.fill("#user", "fixture");
        await page.fill("#pass", env.RWP59_TURN_PASSWORD);
        if (viewer) {
            await page.keyboard.press("ArrowDown");
            assert.equal(await focused(), "connect");
            await page.keyboard.press("Enter");
        } else {
            await page.check("#verified");
            await page.click("#connect");
        }
        const status = (en, zh) => page.waitForFunction(
            expected => document.querySelector("#status").textContent === expected, localized ? zh : en);
        if (mode === "viewer-codec") {
            await status("This browser does not offer H.264 for WebRTC. Use a browser with H.264 support.");
            assert.equal(await page.evaluate(() => window.checkPeer), undefined);
            assert.equal(body, undefined);
            console.log(mode, "H.264 capability rejection before signaling passed");
            return;
        }
        if (mode === "tamper" || mode === "wrong-pin") {
            await status(mode === "tamper" ? "Host identity signature is invalid." : "Host identity or session binding did not match.");
            assert.equal(await page.evaluate(() => document.querySelector("#video").srcObject), null);
            return;
        }

        await status("Paired. Waiting for host viewing approval.", "已配对。正在等待主机批准查看。");
        if (mode.startsWith("declined-")) {
            host.stdin.write("stop\n");
            await status("The connection ended before the host approved viewing.", "主机批准查看前，连接已结束。");
            assert.equal(await page.locator("#video").evaluate(video => video.srcObject), null);
            assert(await page.locator("#end").isDisabled());
            console.log(mode, "viewing refusal passed");
            return;
        }
        assert.equal(await page.locator("#video").evaluate(video => video.videoWidth), 0);
        const replay = await fetch(url(upstream) + requestPath, {
            method: "POST", headers: {Origin: hostOrigin, "Content-Type": "application/json"}, body
        });
        assert.equal(replay.status, 410);

        host.stdin.write("view\n");
        await status("Viewing.", "正在仅查看。");
        const presented = await page.waitForFunction(() => {
            const video = document.querySelector("#video");
            if (video.videoWidth !== 320 || video.readyState < HTMLMediaElement.HAVE_CURRENT_DATA) return false;
            const canvas = document.createElement("canvas");
            canvas.width = 320;
            canvas.height = 180;
            const context = canvas.getContext("2d");
            context.drawImage(video, 0, 0);
            const pixel = Array.from(context.getImageData(160, 90, 1, 1).data);
            return pixel[0] > 220 && pixel[1] < 45 && pixel[2] < 45 ? pixel : false;
        }, null, {polling: 100, timeout: 12000});
        const decoded = await page.evaluate(async pixel => {
            const stats = await window.checkPeer.getStats();
            const transport = [...stats.values()].find(report => report.type === "transport" && report.selectedCandidatePairId);
            const pair = stats.get(transport.selectedCandidatePairId);
            return {
                pixel, local: stats.get(pair.localCandidateId).candidateType, remote: stats.get(pair.remoteCandidateId).candidateType,
                srtp: transport.srtpCipher
            };
        }, await presented.jsonValue());
        assert.equal(decoded.local, "relay");
        assert.equal(decoded.remote, "relay");
        assert.match(decoded.srtp, /AEAD_AES_128_GCM/);

        if (mode === "viewer-reload") {
            await page.reload();
            await waitFor(() => events.includes("stopped"));
            assert.equal(await page.locator("#end").isVisible(), false);
            assert.equal(new URL(page.url()).search, "?view=1");
            assert.equal(await focused(), "invite");
            console.log(mode, "reload cleared the invitation and ended the host session");
            return;
        }
        if (viewer) {
            assert.equal(await focused(), "end");
            assert.equal(await page.locator("#end").evaluate(button => getComputedStyle(button).outlineWidth), "4px");
            assert.equal(await page.locator("#request-control, #chat, #clipboard, #files, #listen, #fullscreen").filter({visible: true}).count(), 0);
            host.stdin.write("control\n");
            await page.locator("#video").click({position: {x: 100, y: 100}});
            await page.keyboard.press("ArrowDown");
            assert.equal(await page.evaluate(() => document.activeElement.id), "end");
            if (mode === "viewer-touch") await page.locator("#end").tap();
            else await page.keyboard.press(mode === "viewer-back" ? "Escape" : "Enter");
            await status("Session ended.");
            await waitFor(() => events.includes("stopped"));
            assert.equal(await page.evaluate(() => document.activeElement.id), "invite");
            assert.equal(await page.evaluate(() => window.checkPeer.connectionState), "closed");
            assert(!events.some(line => line.startsWith("click ")));
            assert.deepEqual(await page.evaluate(() => window.fixtureSentTypes), ["end"]);
            console.log(mode, "viewing and cleanup passed", decoded);
            return;
        }
        if (mode === "refresh") {
            await page.reload();
            await waitFor(() => events.includes("stopped"), 16000);
        } else {
            if (!localized && !mode.startsWith("legacy-")) {
                await checkCollaboration(page, host, events);
                await checkFiles(page, host, events);
                if (browser.browserType().name() === "chromium") {
                    await checkDisplays(page, host, events);
                    await page.waitForFunction(() => document.querySelector("#media").textContent.includes("Audio · waiting for host approval"));
                }
                if (!(await page.locator("#media").textContent()).includes("Audio · unavailable")) await checkAudio(page, host);
                if (await page.evaluate(() => document.fullscreenEnabled)) {
                    await page.click("#fullscreen");
                    await page.waitForFunction(() => document.fullscreenElement?.id === "viewport");
                    const locations = await page.locator("#video").evaluate(video => {
                        const rect = video.getBoundingClientRect();
                        const scale = Math.min(rect.width / video.videoWidth, rect.height / video.videoHeight);
                        const hasBars = rect.width - video.videoWidth * scale > 4 || rect.height - video.videoHeight * scale > 4;
                        return {
                            center: point({clientX: rect.left + rect.width / 2, clientY: rect.top + rect.height / 2}),
                            bar: hasBars ? point({clientX: rect.left + 1, clientY: rect.top + 1}) : null
                        };
                    });
                    assert(Math.abs(locations.center.x - 0.5) < 0.01 && Math.abs(locations.center.y - 0.5) < 0.01);
                    assert.equal(locations.bar, null);
                    await page.click("#fullscreen");
                    await page.waitForFunction(() => !document.fullscreenElement);
                    console.log("Full screen entered and exited through the session button");
                }
            }
            const click = () => page.locator("#video").click({position: {x: 100, y: 100}});
            await click();
            host.stdin.write("control\n");
            await status("One click approved on the shared screen.", "已获准在共享屏幕上点击一次。");
            host.stdin.write("revoke\n");
            await status("Viewing.", "正在仅查看。");
            await click();
            assert.equal(events.filter(line => line.startsWith("click ")).length, 0);
            host.stdin.write("control\n");
            await status("One click approved on the shared screen.", "已获准在共享屏幕上点击一次。");
            await click();
            await status("Viewing.", "正在仅查看。");
            await waitFor(() => events.find(line => line.startsWith("click ")));
            await click();
            if (localized) {
                await page.setViewportSize({width: 320, height: 480});
                await page.emulateMedia({forcedColors: "active"});
                await page.locator("#input-help").evaluate(node => {
                    node.hidden = false;
                    node.textContent = "［" + node.textContent.repeat(3) + "］";
                });
                await page.locator("#end").evaluate(button => {
                    button.textContent = "［" + button.textContent.repeat(12) + "］";
                    document.documentElement.style.fontSize = "200%";
                });
                const end = page.getByRole("button", {name: /结束会话/});
                await end.focus();
                await page.keyboard.press("Shift+Tab");
                await page.keyboard.press("Tab");
                assert.deepEqual(await end.evaluate(button => ({
                    focused: document.activeElement === button,
                    fitsHeight: button.scrollHeight <= button.clientHeight,
                    fitsWidth: button.getBoundingClientRect().right <= window.innerWidth,
                    focusOutline: getComputedStyle(button).outlineStyle !== "none"
                })), {focused: true, fitsHeight: true, fitsWidth: true, focusOutline: true});
                await page.keyboard.press("Enter");
            } else {
                await page.click("#end");
            }
            await status("Session ended.", "会话已结束。");
            if (localized) assert.equal(await page.locator("#invite").evaluate(node => node === document.activeElement), true);
            await waitFor(() => events.includes("stopped"));
            assert.equal(events.filter(line => line.startsWith("click ")).length, 1);
        }
        console.log(mode, decoded);
        return {pin: pair.fingerprint, dtls: signed.answer.match(/^a=fingerprint:.*$/m)?.[0]};
    } catch (error) {
        console.error(await page.evaluate(async () => {
            const video = document.querySelector("#video");
            const stats = await window.checkPeer?.getStats();
            const inbound = stats && [...stats.values()].find(report => report.type === "inbound-rtp" && report.kind === "video");
            return {status: document.querySelector("#status").textContent, media: document.querySelector("#media").textContent,
                width: video.videoWidth, ready: video.readyState, paused: video.paused,
                packets: inbound?.packetsReceived, frames: inbound?.framesDecoded};
        }).catch(() => ({})));
        throw error;
    } finally {
        host?.stdin.end();
        await context.close();
        proxy.closeAllConnections();
        proxy.close();
    }
}

module.exports = {child, waitFor, lines, freePort, url, decode, scratch, children};

if (require.main === module) (async () => {
    try {
        const port = await freePort();
        const origin = url(port);
        child("QuietDeskTailnet", ["--browser-controller", String(port)], process.env).stderr.pipe(process.stderr);
        await waitFor(() => fetch(origin).catch(() => false));
        const env = {...process.env, RWP59_TURN_PASSWORD: randomBytes(24).toString("hex")};
        const relay = child("turn-fixture", ["relay"], env);
        const ready = lines(relay.stderr);
        const address = (await waitFor(() => ready.find(line => line.startsWith("turn ")))).slice(5);
        const turn = `turn:${address}?transport=tcp`;
        for (const [name, engine, options] of [["Chrome", chromium, {channel: "chrome"}], ["WebKit", webkit, {}]]) {
            if (process.env.RWP62_TEST_ENGINE && process.env.RWP62_TEST_ENGINE !== name) continue;
            const browser = await engine.launch(options);
            try {
                if (name === "Chrome" && env.RWP92_VIEWER_CHECKS) {
                    for (const mode of ["viewer", "viewer-back", "viewer-touch", "viewer-reload", "viewer-codec"]) {
                        await check(browser, origin, env, turn, mode);
                    }
                }
                const first = await check(browser, origin, env, turn, "session");
                const second = await check(browser, origin, env, turn, "refresh", first.pin);
                assert(first.dtls && second.dtls && first.dtls !== second.dtls);
                await check(browser, origin, env, turn, "tamper", first.pin);
                if (name === "Chrome" && env.RWP68_LOCALE_CHECKS) {
                    await check(browser, origin, env, turn, "localized", first.pin);
                    await check(browser, origin, env, turn, "declined-en", first.pin);
                    await check(browser, origin, env, turn, "declined-zh", first.pin);
                }
                fs.unlinkSync(path.join(scratch, "identity", "host-identity"));
                await check(browser, origin, env, turn, "wrong-pin", first.pin);
                if (name === "Chrome" && env.RWP62_LEGACY_HELPER) {
                    await check(browser, origin, env, turn, "legacy-host");
                    const legacyOrigin = url(await freePort());
                    child(env.RWP62_LEGACY_HELPER, ["--browser-controller", new URL(legacyOrigin).port], env);
                    await waitFor(() => fetch(legacyOrigin).catch(() => false));
                    await check(browser, legacyOrigin, env, turn, "legacy-controller");
                }
                console.log(name, browser.version(), "passed");
            } finally {
                await browser.close();
            }
        }
        relay.stdin.write("inspect\n");
        const audit = await waitFor(() => ready.find(line => line.startsWith("relay dtls_application=")));
        assert.match(audit, /dtls_application=[1-9]\d* rtp_header=[1-9]\d*/);
        console.log(audit.split(" clear_click_marker=")[0]);
    } finally {
        for (const child of children) child.kill();
        fs.rmSync(scratch, {recursive: true, force: true});
    }
})().catch(error => { console.error(error); process.exitCode = 1; });
