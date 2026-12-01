"use strict";

for (const button of document.querySelectorAll("[data-confirm]")) {
  button.addEventListener("click", event => {
    if (!window.confirm(button.dataset.confirm)) event.preventDefault();
  });
}
for (const form of document.querySelectorAll("[data-auto-submit]")) form.requestSubmit();

const decode = text => Uint8Array.from(atob(text.replace(/-/g, "+").replace(/_/g, "/")), c => c.charCodeAt(0));
const encode = bytes => btoa(String.fromCharCode(...bytes)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");

function matches(digest, bits) {
  let byte = 0;
  while (bits >= 8) {
    if (digest[byte++] !== 0) return false;
    bits -= 8;
  }
  return bits === 0 || ((digest[byte] >>> (8 - bits)) === 0);
}

async function solve(challenge) {
  const salt = decode(challenge.salt);
  const input = new Uint8Array(salt.length + 8);
  input.set(salt);
  const nonce = new DataView(input.buffer, salt.length, 8);
  const expires = challenge.expiresAt ? challenge.expiresAt * 1000 : Date.now() + 115000;
  for (let counter = 0n; Date.now() < expires; counter++) {
    nonce.setBigUint64(0, counter);
    const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", input));
    if (matches(hash, challenge.bits)) return encode(input.subarray(salt.length));
  }
  throw new Error("challenge expired");
}

async function getChallenge(form) {
  if (form.dataset.proofId) {
    return {id: form.dataset.proofId, salt: form.dataset.proofSalt, bits: Number(form.dataset.proofBits)};
  }
  const response = await fetch("/api/v1/pow/challenge", {
    method: "POST",
    headers: {"Content-Type": "application/json"},
    body: JSON.stringify({purpose: form.dataset.pow})
  });
  if (!response.ok) throw new Error("challenge unavailable");
  return response.json();
}

for (const form of document.querySelectorAll("[data-pow]")) {
  let working = false;
  form.addEventListener("submit", async event => {
    const answer = form.elements.namedItem("pow-nonce");
    if (answer.value) return;
    event.preventDefault();
    if (working) return;
    working = true;
    const status = form.querySelector("[data-proof-status]");
    status.textContent = "正在计算验证，请稍候…";
    try {
      const challenge = await getChallenge(form);
      answer.value = await solve(challenge);
      form.elements.namedItem("pow-id").value = challenge.id;
      form.requestSubmit(event.submitter);
    } catch {
      status.textContent = "验证暂不可用，请刷新页面后重试。";
    } finally {
      working = false;
    }
  });
}

for (const button of document.querySelectorAll("[data-copy]")) {
  button.addEventListener("click", async () => {
    const field = document.getElementById(button.dataset.copy);
    const status = button.nextElementSibling;
    const copyable = field instanceof HTMLTextAreaElement || (field instanceof HTMLInputElement && field.readOnly);
    if (!copyable || !status) return;
    try {
      await navigator.clipboard.writeText(field.value);
      status.textContent = "已复制";
    } catch {
      field.focus();
      field.select();
      status.textContent = "已选中文本，请使用系统复制命令。";
    }
  });
}
