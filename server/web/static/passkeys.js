"use strict";

for (const form of document.querySelectorAll("form[data-passkey]")) {
  const create = form.dataset.passkey === "create";
  const button = form.querySelector("[data-passkey-start]");
  const status = form.querySelector("[data-passkey-status]");
  const parseOptions = create
    ? window.PublicKeyCredential?.parseCreationOptionsFromJSON
    : window.PublicKeyCredential?.parseRequestOptionsFromJSON;
  if (!window.isSecureContext || !parseOptions || !window.PublicKeyCredential.prototype.toJSON) {
    status.textContent = "此浏览器当前无法使用通行密钥。";
    if (create) {
      form.hidden = false;
      button.disabled = true;
    }
    continue;
  }

  form.hidden = false;
  button.hidden = false;
  // The TOTP submit button is named "action", which shadows form.action.
  const endpoint = new URL(form.getAttribute("action") || window.location.href, document.baseURI);
  (create ? form : button).addEventListener(create ? "submit" : "click", async (event) => {
    event.preventDefault();
    const fields = create ? ["passkeyLabel", "totp"] : ["targetMachine", "viewerDevice", "idleGrant", "idleChallenge"];
    const data = new URLSearchParams({ csrf: form.elements.csrf.value });
    for (const name of fields) {
      const input = form.elements.namedItem(name);
      if (!input) continue;
      if (!input.reportValidity()) return;
      data.set(name, input.value);
    }
    const post = async (action) => {
      data.set("action", action);
      const response = await fetch(endpoint, { method: "POST", body: data, redirect: "error" });
      const result = await response.json();
      if (!response.ok) throw new Error(result.error);
      return result;
    };
    button.disabled = true;
    status.textContent = "正在等待通行密钥验证…";
    let challenge;
    try {
      challenge = await post("passkey-start");
      data.set("challengeID", challenge.id);
      data.delete("totp");
      if (create) form.elements.totp.value = "";
      let credential;
      try {
        const publicKey = parseOptions.call(window.PublicKeyCredential, challenge.options.publicKey);
        credential = await navigator.credentials[create ? "create" : "get"]({ publicKey });
        if (!credential) throw new Error();
      } catch {
        await post("passkey-cancel").catch(() => {});
        status.textContent = create
          ? "登记已取消或验证器不可用。重试时请使用新的动态验证码。"
          : "验证已取消或验证器不可用。你可以重试或使用动态验证码。";
        return;
      }
      data.set("credential", JSON.stringify(credential.toJSON()));
      await post("passkey-finish");
      const next = new URL(endpoint);
      if (!create) next.searchParams.set("saved", data.get("idleGrant") ? "idle-verified" : "1");
      window.location.assign(next);
    } catch (error) {
      status.textContent = error instanceof TypeError || error instanceof SyntaxError
        ? "通行密钥操作未完成，请刷新页面后重试。"
        : error.message;
    } finally {
      button.disabled = false;
    }
  });
}
