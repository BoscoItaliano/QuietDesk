"use strict";

const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { randomBytes } = require("node:crypto");
const { createInterface } = require("node:readline");
const { setTimeout: delay } = require("node:timers/promises");
const { chromium, webkit } = require("playwright");

const [binary, frame] = process.argv.slice(2);
assert(binary && frame, "usage: node check.cjs FIXTURE H264_FILE");

async function until(check, label, seconds = 12) {
  const deadline = Date.now() + seconds * 1000;
  while (Date.now() < deadline) {
    const result = await check();
    if (result) return result;
    await delay(50);
  }
  throw Error("timed out: " + label);
}

function start(args, password) {
  const child = spawn(binary, args, {
    env: { ...process.env, RWP59_TURN_PASSWORD: password },
    stdio: ["pipe", "ignore", "pipe"],
  });
  const lines = [];
  createInterface({ input: child.stderr }).on("line", line => lines.push(line));
  return {
    lines,
    command: text => child.stdin.write(text + "\n"),
    wait: prefix => until(() => lines.find(line => line.startsWith(prefix)), prefix),
    close: () => child.kill(),
  };
}

async function check(browser, mode) {
  const password = randomBytes(24).toString("base64url");
  const relay = start(["relay"], password);
  let host;
  let context;
  let page;
  try {
    const address = (await relay.wait("turn ")).slice(5);
    host = start(["host", address, frame, mode], password);
    const origin = (await host.wait("host http://")).slice(5);
    context = await browser.newContext();
    page = await context.newPage();
    page.on("pageerror", error => console.error("fixture page error:", error.message));
    await page.goto(origin);
    const status = goal => until(async () => await page.locator("#status").textContent() === goal, goal);
    const closed = () => until(async () => await page.locator("#connection").textContent() === "closed", "browser closed");
    const offerRequest = page.waitForRequest(request => request.url() === origin + "/offer", { timeout: 12000 });
    await page.locator("#connect").click();
    const offer = (await offerRequest).postData();

    if (mode === "happy") {
      await status("viewing");
      const pixel = await until(() => page.evaluate(() => {
        const video = document.getElementById("video");
        if (video.readyState < HTMLMediaElement.HAVE_CURRENT_DATA || video.videoWidth !== 320 || video.videoHeight !== 180) return;
        const canvas = document.createElement("canvas");
        canvas.width = video.videoWidth;
        canvas.height = video.videoHeight;
        const context = canvas.getContext("2d");
        context.drawImage(video, 0, 0);
        return Array.from(context.getImageData(160, 90, 1, 1).data);
      }), "decoded 320x180 frame");
      assert(pixel[0] > 220 && pixel[1] < 30 && pixel[2] < 30 && pixel[3] === 255, String(pixel));
      const stats = await page.evaluate(async () => {
        const stats = await peer.getStats();
        const transport = [...stats.values()].find(row => row.type === "transport" && row.selectedCandidatePairId);
        const pair = transport && stats.get(transport.selectedCandidatePairId);
        const inbound = [...stats.values()].find(row => row.type === "inbound-rtp" && row.codecId);
        return {
          local: pair && stats.get(pair.localCandidateId)?.candidateType,
          remote: pair && stats.get(pair.remoteCandidateId)?.candidateType,
          codec: inbound && stats.get(inbound.codecId)?.mimeType,
          dtls: transport?.dtlsState,
          srtp: transport?.srtpCipher,
        };
      });
      assert.equal(stats.local, "relay");
      assert.equal(stats.remote, "relay");
      assert.equal(stats.codec.toLowerCase(), "video/h264");
      assert.equal(stats.dtls, "connected");
      assert.match(stats.srtp, /^(SRTP_)?AEAD_AES_128_GCM$/);

      await page.locator("#replay").click();
      await status("ticket-used");
      await page.locator("#click").click();
      await status("control-required");
      host.command("permit");
      await status("control-permitted");
      const scriptedSend = await page.locator("#click").evaluate(button => {
        const send = channel.send;
        let called = false;
        channel.send = () => { called = true; };
        try {
          button.click();
        } finally {
          channel.send = send;
        }
        return called;
      });
      assert.equal(scriptedSend, false);
      await page.locator("#click").click();
      await status("clicked");
      host.command("revoke");
      await status("revoked");
      await page.locator("#click").click();
      await status("control-revoked");
      await page.locator("#end").click();
      await status("ended");
      await closed();
      assert.equal(await host.wait("host ended"), "host ended clicks=1");
      await host.wait("host peer=closed");
      const replay = await page.evaluate(async body => (await fetch("/offer", {
        method: "POST", headers: { "Content-Type": "application/json" }, body,
      })).status, offer);
      assert.equal(replay, 410);
      assert.equal(await page.locator("#video").evaluate(video => video.srcObject), null);
      console.log("frame 320x180 RGBA=%s browserStats=%j replayHTTP=%d", pixel.join(","), stats, replay);
    } else {
      await status({
        "identity-sdp": "identity-mismatch",
        "identity-dtls": "secure-transport-failed",
        "wrong-ticket": "ticket-rejected",
      }[mode]);
      await closed();
      assert.equal(await page.locator("#video").evaluate(video => video.videoWidth), 0);
      assert(!host.lines.some(line => line.startsWith("host viewing")));
    }

    relay.command("inspect");
    const audit = await relay.wait("relay dtls_application=");
    const [, dtls, rtp, marker] = audit.match(/dtls_application=(\d+) rtp_header=(\d+) clear_click_marker=(\w+)/);
    assert.equal(marker, "false");
    assert.equal(Number(rtp) > 0, mode === "happy");
    if (mode === "happy" || mode === "wrong-ticket") assert(Number(dtls) > 0);
    // Exclude the listen addresses and keep the evidence free of session credentials.
    console.log(mode + " PASS\n" + host.lines.filter(line => !line.startsWith("host http")).join("\n") + "\n" + audit);
  } catch (error) {
    console.error(mode + " FAILED", host?.lines, relay.lines, await page?.locator("#status").textContent({ timeout: 1000 }).catch(() => undefined));
    throw error;
  } finally {
    await context?.close();
    host?.close();
    relay.close();
  }
}

(async () => {
  for (const [engine, launch] of [
    ["Chromium (Google Chrome)", () => chromium.launch({ channel: "chrome" })],
    ["Playwright WebKit", () => webkit.launch()],
  ]) {
    const browser = await launch();
    try {
      console.log(engine + " " + browser.version());
      for (const mode of ["happy", "identity-sdp", "identity-dtls", "wrong-ticket"]) {
        await check(browser, mode);
      }
    } finally {
      await browser.close();
    }
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
