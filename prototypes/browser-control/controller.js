"use strict";

const get = id => document.getElementById(id);
const status = get("status");
const video = get("video");
let peer;
let channel;

function close() {
  get("click").disabled = get("end").disabled = get("replay").disabled = true;
  peer?.close();
  get("connection").textContent = "closed";
  video.srcObject = null;
}

async function connect() {
  get("connect").disabled = true;
  const invite = await (await fetch("/invite")).json();
  peer = new RTCPeerConnection({
    iceTransportPolicy: "relay",
    iceServers: [{ urls: invite.turnURL, username: invite.turnUser, credential: invite.turnPassword }],
  });
  peer.onconnectionstatechange = () => {
    const state = peer.connectionState;
    get("connection").textContent = state;
    if (state === "failed") {
      status.textContent = "secure-transport-failed";
      close();
    }
  };
  peer.addTransceiver("video", { direction: "recvonly" });
  peer.ontrack = ({ streams }) => { video.srcObject = streams[0]; };
  channel = peer.createDataChannel("rwp59");
  let ticket = invite.ticket;
  delete invite.ticket;
  channel.onopen = () => channel.send("ticket:" + ticket);
  channel.onmessage = ({ data }) => {
    status.textContent = data;
    if (data === "viewing") {
      get("click").disabled = get("end").disabled = get("replay").disabled = false;
      get("replay").onclick = () => {
        channel.send("ticket:" + ticket);
        ticket = undefined;
        get("replay").disabled = true;
      };
    }
    if (data === "ended" || data === "ticket-rejected") close();
  };
  channel.onclose = () => {
    ticket = undefined;
    close();
  };
  await peer.setLocalDescription(await peer.createOffer());
  if (peer.iceGatheringState !== "complete") {
    await new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(Error("ice-gather-timeout")), 8000);
      peer.onicegatheringstatechange = () => {
        if (peer.iceGatheringState === "complete") {
          clearTimeout(timer);
          resolve();
        }
      };
    });
  }
  const response = await fetch("/offer", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify(peer.localDescription),
  });
  if (!response.ok) throw Error("offer-rejected-" + response.status);
  const answer = await response.json();
  const pins = answer.sdp.split(/\r?\n/).filter(line => line.startsWith("a=fingerprint:"));
  const expected = "a=fingerprint:sha-256 " + invite.fingerprint.toUpperCase();
  if (!pins.length || pins.some(line => line !== expected)) throw Error("identity-mismatch");
  await peer.setRemoteDescription(answer);
}

get("connect").onclick = () => connect().catch(error => {
  status.textContent = error.message;
  close();
});
get("click").onclick = event => {
  if (event.isTrusted) channel.send("rwp59-fixture-click");
};
get("end").onclick = () => channel.send("end");
