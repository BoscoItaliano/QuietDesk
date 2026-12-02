const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const {randomBytes} = require("node:crypto");
const {child, waitFor, lines, freePort, url, decode, scratch, children} = require("./browser-host-checks.cjs");

const root = process.argv[2];
const {chromium} = require(path.join(root, "npm/node_modules/playwright"));
const env = {...process.env, RWP59_TURN_PASSWORD: randomBytes(24).toString("hex")};
const accountURL = env.RWP60_ACCOUNT_URL;

async function verify() {
    const controllerPort = await freePort();
    const controller = url(controllerPort);
    child("QuietDeskTailnet", ["--browser-controller", String(controllerPort)], env).stderr.pipe(process.stderr);
    await waitFor(() => fetch(controller).catch(() => false));
    const relay = child("turn-fixture", ["relay"], env);
    const relayEvents = lines(relay.stderr);
    const address = (await waitFor(() => relayEvents.find(line => line.startsWith("turn ")))).slice(5);
    const turn = `turn:${address}?transport=tcp`;

    const browser = await chromium.launch({channel: "chromium"});
    try {
        const context = await browser.newContext();
        const account = await context.newPage();
        const page = await context.newPage();
        const verified = page.locator("#verified");
        const hostState = path.join(scratch, "identity");

        async function login() {
            await account.goto(accountURL + "/login");
            await account.fill("input[name=username]", env.RWP60_ACCOUNT_USER);
            await account.fill("input[name=password]", env.RWP60_ACCOUNT_PASSWORD);
            await account.locator('form[action="/login"] button').click();
            await account.waitForURL(accountURL + "/me");
        }

        async function start() {
            const host = child("BrowserHostChecks",
                [path.join(root, "QuietDeskTailnet"), hostState, controller, "0", accountURL, turn, "session"], env);
            host.stderr.pipe(process.stderr);
            const events = lines(host.stdout);
            const invite = (await waitFor(() => events.find(line => line.startsWith("pair ")))).slice(5);
            const details = decode(invite);
            await account.goto(accountURL + "/me/browser");
            await account.locator(`form:has(input[value="${details.route}"]) button[value=grant]`).click();
            const token = await account.locator("#browser-account-ticket").inputValue();
            await page.goto(controller + "/#pair=" + invite);
            await page.waitForFunction(() => location.hash === "");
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
        await decoded(first);
        assert.equal(await page.locator("#trust-status").textContent(), "Verified host saved.");
        await page.reload();
        await waitFor(() => first.events.includes("stopped"));

        const second = await start();
        assert.equal(second.details.target, first.details.target);
        assert.equal(second.details.fingerprint, first.details.fingerprint);
        assert.notEqual(second.details.route, first.details.route);
        assert(await verified.isChecked());
        await decoded(second);
        await account.locator('form[action="/logout"]').evaluate(form => form.requestSubmit());
        await account.waitForURL(accountURL + "/login");
        await waitFor(() => second.events.includes("stopped"));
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
        console.log("Account browser flow and native H.264 frame passed in Chrome", browser.version());
    } finally {
        await browser.close();
    }
}

verify().finally(() => {
    for (const process of children) {
        process.stdin.end();
        process.kill();
    }
    fs.rmSync(scratch, {recursive: true, force: true});
}).catch(error => { console.error(error); process.exitCode = 1; });
