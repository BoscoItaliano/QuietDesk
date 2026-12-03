const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const {randomBytes} = require("node:crypto");
const {child, waitFor, lines, freePort, url, decode, scratch, children} = require("./browser-host-checks.cjs");

const root = process.argv[2];
const {chromium, webkit, firefox} = require(path.join(root, "npm/node_modules/playwright"));
const env = {...process.env, RWP59_TURN_PASSWORD: randomBytes(24).toString("hex")};
const accountURL = env.RWP60_ACCOUNT_URL;

async function verify(engine, options, name) {
    const controllerPort = await freePort();
    const controller = url(controllerPort);
    child("QuietDeskTailnet", ["--browser-controller", String(controllerPort)], env).stderr.pipe(process.stderr);
    await waitFor(() => fetch(controller).catch(() => false));
    const relay = child("turn-fixture", ["relay"], env);
    const relayEvents = lines(relay.stderr);
    const address = (await waitFor(() => relayEvents.find(line => line.startsWith("turn ")))).slice(5);
    const turn = `turn:${address}?transport=tcp`;

    const browser = await engine.launch(options);
    console.log("Account browser engine", name, browser.version());
    let page;
    try {
        const context = await browser.newContext({ignoreHTTPSErrors: true, locale: "en-US"});
        const account = await context.newPage();
        page = await context.newPage();
        await page.addInitScript(() => {
            window.testBackgrounded = false;
            window.addEventListener("blur", () => { window.testBackgrounded = true; });
            document.addEventListener("visibilitychange", () => {
                if (document.hidden) window.testBackgrounded = true;
            });
        });
        await page.addInitScript(() => {
            const create = RTCPeerConnection.prototype.createDataChannel;
            RTCPeerConnection.prototype.createDataChannel = function (...args) {
                window.testPeer = this;
                window.testChannel = create.apply(this, args);
                return window.testChannel;
            };
        });
        const verified = page.locator("#verified");
        const hostState = path.join(scratch, "identity");

        async function login() {
            await account.goto(accountURL + "/login");
            await account.fill("input[name=username]", env.RWP60_ACCOUNT_USER);
            await account.fill("input[name=password]", env.RWP60_ACCOUNT_PASSWORD);
            await account.locator('form[action="/login"] button').click();
            await account.waitForURL(accountURL + "/me");
        }

        async function start(manual = false) {
            const host = child("BrowserHostChecks",
                [path.join(root, "QuietDeskTailnet"), hostState, controller, "0", accountURL, turn, "session"], env);
            host.stderr.pipe(process.stderr);
            const events = lines(host.stdout);
            const invite = (await waitFor(() => events.find(line => line.startsWith("pair ")))).slice(5);
            const details = decode(invite);
            await account.goto(accountURL + "/me/browser");
            const target = account.locator(`article:has(input[value="${details.route}"])`);
            assert.equal(await target.locator("a[target=_blank][rel~=noreferrer]").getAttribute("href"), controller);
            await target.locator("button[value=grant]").click();
            const token = await account.locator("#browser-account-ticket").inputValue();
            if (manual) {
                await page.goto(controller);
                await page.fill("#invite", invite);
            } else {
                await page.goto(controller + "/#pair=" + invite);
                await page.waitForFunction(() => location.hash === "");
            }
            await page.fill("#account-token", token);
            await page.locator("#turn").evaluate(element => { element.closest("details").open = true; });
            await page.fill("#turn", turn);
            await page.fill("#user", "fixture");
            await page.fill("#pass", env.RWP59_TURN_PASSWORD);
            return {host, events, details};
        }

        const status = text => page.waitForFunction(expected => document.querySelector("#status").textContent === expected, text);
        async function decoded(session) {
            await page.click("#connect");
            await status("Paired. Waiting for host viewing approval.");
            assert.equal(await page.locator("#video").evaluate(video => video.videoWidth), 0);
            session.host.stdin.write("view\n");
            await status("Viewing.");
            await page.waitForFunction(() => {
                const video = document.querySelector("#video");
                if (video.videoWidth !== 320 || video.readyState < HTMLMediaElement.HAVE_CURRENT_DATA) return false;
                const canvas = document.createElement("canvas");
                canvas.width = 320;
                canvas.height = 180;
                const ctx = canvas.getContext("2d");
                ctx.drawImage(video, 0, 0);
                const [red, green, blue] = ctx.getImageData(160, 90, 1, 1).data;
                return red > 220 && green < 45 && blue < 45;
            });
        }

        await login();
        const first = await start();
        assert(!await verified.isChecked());
        await verified.check();
        await page.check("#remember");
        const hasH264 = await page.evaluate(() => RTCRtpReceiver.getCapabilities?.("video")?.codecs.some(
            codec => codec.mimeType.toLowerCase() === "video/h264"));
        if (name === "Firefox" && hasH264 === false) {
            await page.click("#connect");
            await status("This browser does not offer H.264 for WebRTC. Use a browser with H.264 support.");
            assert.equal(await page.evaluate(() => window.testPeer), undefined);
            assert(await page.locator("#end").isDisabled());
            first.host.stdin.write("stop\n");
            await waitFor(() => first.events.includes("stopped"));
            console.log("Firefox advertised no WebRTC H.264 and was stopped before sending any offer", browser.version());
            return;
        }
        await decoded(first);
        console.log(name, "first account frame decoded");
        assert.equal(await page.locator("#trust-status").textContent(), "Verified host saved.");
        await page.bringToFront();
        const input = (kind, keyCode, grant) => page.evaluate(({kind, keyCode, grant}) => {
            window.testChannel.send(JSON.stringify({type: "input", grant, input: {kind, keyCode}}));
        }, {kind, keyCode, grant});
        const eventCount = () => first.events.filter(line => line.startsWith("event ")).length;
        const video = page.locator("#video");
        first.host.stdin.write("continuous\n");
        await waitFor(() => first.events.includes("control-unavailable"));
        await input("keyDown", 0, "unapproved");
        await video.click();
        await page.keyboard.press("a");
        assert.equal(eventCount(), 0);
        await page.click("#request-control");
        await status("Waiting for host keyboard and mouse approval.");
        // Cancel the pending request. A later local approval must not activate it.
        await waitFor(() => first.events.includes("control-requested"));
        await page.click("#view-only");
        await status("Viewing.");
        await waitFor(() => first.events.includes("control-request-cleared"));
        first.host.stdin.write("continuous\n");
        await waitFor(() => first.events.filter(line => line === "control-unavailable").length === 2);

        await page.click("#request-control");
        await status("Waiting for host keyboard and mouse approval.");
        await waitFor(() => first.events.filter(line => line === "control-requested").length === 2);
        first.host.stdin.write("continuous\n");
        await status("Keyboard and mouse approved.");
        console.log(name, "native continuous control granted");
        await page.selectOption("#zoom", "150");
        await video.evaluate(element => element.scrollIntoView({block: "center", inline: "start"}));
        const box = await video.boundingBox();
        await page.mouse.move(box.x + box.width / 4, box.y + box.height / 4);
        await page.mouse.down();
        await page.mouse.move(box.x + box.width / 3, box.y + box.height / 3, {steps: 8});
        await waitFor(() => first.events.some(line => {
            const [prefix, type, , x, y] = line.split(" ");
            return prefix === "event" && type === "1" && Math.abs(x - 80) < 2 && Math.abs(y - 45) < 2;
        }));
        await waitFor(() => first.events.some(line => line.startsWith("event 6 ")));
        await page.mouse.up();
        await page.mouse.dblclick(box.x + box.width / 3, box.y + box.height / 3);
        await waitFor(() => first.events.some(line => line.startsWith("event 1 ") && line.split(" ")[5] === "2"));
        await page.mouse.wheel(0, 100);
        await waitFor(() => first.events.some(line => line.startsWith("event 22 ")));
        console.log(name, "zoomed pointer, double-click, drag and wheel received");
        await page.keyboard.down("a");
        await waitFor(() => first.events.some(line => line.startsWith("event 10 0 ")));
        await page.evaluate(() => { window.testBackgrounded = false; });
        await account.bringToFront();
        const backgrounded = await page.waitForFunction(() => window.testBackgrounded, null, {timeout: 1500})
            .then(() => true, () => false);
        if (!backgrounded) {
            await page.bringToFront();
            await page.evaluate(() => {
                Object.defineProperty(document, "hidden", {configurable: true, value: true});
                try { document.dispatchEvent(new Event("visibilitychange")); }
                finally { delete document.hidden; }
            });
        }
        await waitFor(() => first.events.some(line => line.startsWith("event 11 0 ")));
        console.log(name, backgrounded ? "tab switch released held key"
            : "simulated document background released held key; automation kept tab active");
        await page.keyboard.up("a");

        await page.bringToFront();
        await video.focus();
        await page.keyboard.down("b");
        await waitFor(() => first.events.some(line => line.startsWith("event 10 11 ")));
        first.host.stdin.write("revoke\n");
        await status("Viewing.");
        await waitFor(() => first.events.some(line => line.startsWith("event 11 11 ")));
        const revoked = eventCount();
        await page.keyboard.up("b");
        await page.keyboard.press("c");
        assert.equal(eventCount(), revoked);

        await page.click("#request-control");
        await waitFor(() => first.events.filter(line => line === "control-requested").length === 3);
        first.host.stdin.write("continuous\n");
        await status("Keyboard and mouse approved.");
        await page.click("#view-only");
        await status("Viewing.");
        assert.equal(await video.getAttribute("tabindex"), "-1");
        assert.equal(eventCount(), revoked);
        await page.reload();
        await waitFor(() => first.events.includes("stopped"));
        assert(!first.events.some(line => line.startsWith("event 10 8 ")));


        const second = await start(true);
        assert.equal(second.details.target, first.details.target);
        assert.equal(second.details.fingerprint, first.details.fingerprint);
        assert.notEqual(second.details.route, first.details.route);
        assert(await verified.isChecked());
        await decoded(second);
        await page.bringToFront();
        await page.click("#request-control");
        await waitFor(() => second.events.includes("control-requested"));
        second.host.stdin.write("continuous\n");
        await status("Keyboard and mouse approved.");
        await video.focus();
        await page.keyboard.down("d");
        await waitFor(() => second.events.some(line => line.startsWith("event 10 2 ")));
        await account.locator('form[action="/logout"]').evaluate(form => form.requestSubmit());
        await account.waitForURL(accountURL + "/login");
        await waitFor(() => second.events.includes("stopped"));
        assert(second.events.some(line => line.startsWith("event 11 2 ")));
        await page.keyboard.up("d");
        await page.waitForFunction(() => document.querySelector("#video").srcObject === null);

        await login();
        fs.unlinkSync(path.join(hostState, "host-identity"));
        const rotated = await start();
        assert.equal(rotated.details.target, first.details.target);
        assert.notEqual(rotated.details.fingerprint, first.details.fingerprint);
        assert(!await verified.isChecked());
        assert(await page.locator("#connect").isDisabled());
        await status("Host identity changed. Compare the new fingerprint with the Mac before pairing.");
        await page.locator("#saved-hosts").evaluate(element => { element.closest("details").open = true; });
        await page.click("#forget");
        assert.equal(await page.locator("#saved-hosts option").count(), 0);
        assert(!await verified.isChecked());
        await account.goto(accountURL + "/me/browser");
        await account.locator('button[value=revoke]').click();
        await waitFor(() => rotated.events.includes("stopped"));
        console.log("Account H.264, consent, zoom/drag, wheel, keyboard, release, revocation and cleanup passed", name, browser.version());
    } catch (error) {
        console.error(await page?.evaluate(() => ({
            status: document.querySelector("#status")?.textContent,
            media: document.querySelector("#media")?.textContent,
            connection: window.testPeer?.connectionState,
            ice: window.testPeer?.iceConnectionState,
            h264: RTCRtpReceiver.getCapabilities("video")?.codecs.some(codec => codec.mimeType.toLowerCase() === "video/h264"),
            focused: document.hasFocus(),
            hidden: document.hidden
        })).catch(() => ({})));
        throw error;
    } finally {
        await browser.close();
    }
}

const variants = {
    chrome: [chromium, {channel: "chrome"}, "Chrome"],
    software: [chromium, {channel: "chrome", args: ["--disable-accelerated-video-decode"]}, "Chrome software decode"],
    webkit: [webkit, {}, "WebKit"],
    firefox: [firefox, {}, "Firefox"]
};
const selected = variants[process.env.RWP61_BROWSER || "chrome"];
verify(...selected).finally(() => {
    for (const process of children) {
        process.stdin.end();
        process.kill();
    }
    fs.rmSync(scratch, {recursive: true, force: true});
}).catch(error => { console.error(error); process.exitCode = 1; });
