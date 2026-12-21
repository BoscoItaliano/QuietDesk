"use strict";

// Native popovers keep links and POST actions accessible without scripting.
for (const trigger of document.querySelectorAll("[popovertarget]")) {
  const menu = document.getElementById(trigger.getAttribute("popovertarget"));
  const place = () => {
    const box = trigger.getBoundingClientRect();
    const top = box.bottom + 4 + menu.offsetHeight <= innerHeight - 8
      ? box.bottom + 4 : box.top - menu.offsetHeight - 4;
    menu.style.top = Math.max(8, top) + "px";
    menu.style.left = Math.max(8, Math.min(box.left, innerWidth - menu.offsetWidth - 8)) + "px";
    menu.style.margin = "0";
  };
  menu.addEventListener("click", event => {
    if (event.target.closest('a[href^="#"]')) menu.hidePopover();
  });
  menu.addEventListener("beforetoggle", event => {
    if (event.newState === "open") requestAnimationFrame(place);
  });
  menu.addEventListener("toggle", event => {
    const open = event.newState === "open";
    if (open) {
      addEventListener("resize", place);
      addEventListener("scroll", place, true);
    } else {
      removeEventListener("resize", place);
      removeEventListener("scroll", place, true);
      if (document.activeElement === document.body || menu.contains(document.activeElement)) trigger.focus();
    }
  });
  const navigate = event => {
    if (!["ArrowDown", "ArrowUp"].includes(event.key) || !menu.showPopover) return;
    event.preventDefault();
    if (!menu.matches(":popover-open")) menu.showPopover();
    const items = [...menu.querySelectorAll("a[href],button:enabled")];
    const index = items.indexOf(event.target);
    const next = event.key === "ArrowDown" ? index + 1 : (index < 0 ? -1 : index - 1);
    items[(next + items.length) % items.length]?.focus();
  };
  // WebKit does not focus buttons on pointer clicks.
  trigger.addEventListener("click", () => trigger.focus({ preventScroll: true }));
  trigger.addEventListener("keydown", navigate);
  menu.addEventListener("keydown", navigate);
}

const themeMenu = document.getElementById("theme-menu");
if (themeMenu) {
  const choices = themeMenu.querySelectorAll("[data-choice]");
  const markChoice = () => {
    for (const item of choices) {
      item.setAttribute("aria-checked", String(item.dataset.choice === document.documentElement.dataset.theme));
    }
  };
  markChoice();
  for (const item of choices) {
    item.addEventListener("click", () => {
      document.documentElement.dataset.theme = item.dataset.choice;
      markChoice();
      themeMenu.hidePopover();
      try {
        localStorage.setItem("quietdesk.theme", item.dataset.choice);
      } catch {
        // The selection still applies to this page.
      }
    });
  }
}

for (const button of document.querySelectorAll("[data-dismiss]")) {
  button.addEventListener("click", () => button.closest("dialog").close());
}
for (const size of document.querySelectorAll(".pagination select[name=size]")) {
  size.addEventListener("change", () => size.form.requestSubmit());
}

for (const create of document.querySelectorAll("dialog.create-dialog")) {
  const trigger = document.querySelector(`a[href="#${create.id}"]`);
  const first = create.querySelector("input:not([type=hidden])");
  const open = () => {
    trigger.focus();
    create.showModal();
    first.focus();
  };
  trigger.addEventListener("click", event => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    open();
  });
  if (location.hash === trigger.hash) {
    open();
    // Fragment navigation focuses the dialog itself once scripts have run.
    create.addEventListener("focus", () => first.focus(), { once: true });
  }
}

const confirmation = document.getElementById("confirmation");
for (const button of document.querySelectorAll("[data-confirm]")) {
  button.addEventListener("click", event => {
    event.preventDefault();
    const menu = button.closest("[popover]");
    if (menu) {
      menu.hidePopover();
      document.querySelector(`[popovertarget="${menu.id}"]`).focus();
    } else {
      button.focus();
    }
    confirmation.querySelector("p").textContent = button.dataset.confirm;
    const accept = confirmation.querySelector(".dialog-actions button:last-child");
    accept.className = button.matches(".btn-danger, .menu-danger") ? "btn btn-destructive" : "btn btn-primary";
    accept.onclick = () => {
      confirmation.close();
      button.form.requestSubmit(button);
    };
    confirmation.showModal();
  });
}
for (const form of document.querySelectorAll("[data-auto-submit]")) form.requestSubmit();

const networkMode = document.querySelector("[data-network-mode]");
const networkFixed = document.querySelector("[data-network-fixed]");
if (networkMode && networkFixed) {
  const syncNetworkFixed = () => {
    const fixed = networkMode.value === "fixed";
    networkFixed.disabled = !fixed;
    networkFixed.required = fixed;
  };
  networkMode.addEventListener("change", syncNetworkFixed);
  syncNetworkFixed();
}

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
      const details = field.closest("details");
      if (details) details.open = true;
      field.focus();
      field.select();
      status.textContent = "已选中文本，请使用系统复制命令。";
    }
  });
}

for (const button of document.querySelectorAll("[data-open-enrollment]")) {
  const dialog = document.getElementById(button.dataset.openEnrollment);
  if (!(dialog instanceof HTMLDialogElement)) continue;
  const proxy = button.form?.elements.namedItem("managementProxy");
  if (proxy) {
    proxy.addEventListener("input", () => {
      button.disabled = proxy.value !== proxy.defaultValue;
      button.textContent = button.disabled ? "请先保存代理" : "生成迁移命令";
    });
  }
  button.addEventListener("click", () => {
    button.focus();
    const form = dialog.querySelector("[data-node-enrollment]");
    const migrate = form.elements.namedItem("migrate");
    if (migrate) {
      form.reset();
      migrate.checked = !!button.dataset.relayId;
      form.elements.namedItem("id").value = button.dataset.relayId || "";
      form.elements.namedItem("name").value = button.dataset.relayName || "";
      form.elements.namedItem("address").value = button.dataset.relayAddress || "";
      migrate.dispatchEvent(new Event("change"));
    }
    dialog.showModal();
  });
}

for (const form of document.querySelectorAll("[data-node-enrollment]")) {
  const dialog = form.closest("dialog");
  dialog.querySelector("[data-close-enrollment]").addEventListener("click", () => dialog.close());
  const migrate = form.elements.namedItem("migrate");
  if (migrate) {
    migrate.addEventListener("change", () => {
      form.querySelector("[data-relay-proxy]").hidden = migrate.checked;
      form.elements.namedItem("managementProxy").disabled = migrate.checked;
      form.querySelector("[data-migration-proxy]").hidden = !migrate.checked;
    });
  }
  let revision = 0;
  const invalidate = () => {
    revision++;
    form.querySelector("[data-enrollment-result]").hidden = true;
    form.querySelector("[data-enrollment-command]").value = "";
    form.querySelector("[data-enrollment-status]").textContent = "";
  };
  form.addEventListener("input", invalidate);
  dialog.addEventListener("close", invalidate);
  form.addEventListener("submit", async event => {
    event.preventDefault();
    const requestRevision = ++revision;
    const button = form.querySelector('button[type="submit"]');
    const status = form.querySelector("[data-enrollment-status]");
    const result = form.querySelector("[data-enrollment-result]");
    const command = form.querySelector("[data-enrollment-command]");
    const fields = new URLSearchParams(new FormData(form));
    const migrating = fields.get("migrate") === "1";
    button.disabled = true;
    result.hidden = true;
    command.value = "";
    status.textContent = "";
    try {
      const reply = await fetch(form.getAttribute("action"), {
        method: "POST",
        body: fields,
        redirect: "error",
      });
      if (!reply.ok) throw new Error("enrollment");
      const data = await reply.json();
      if (requestRevision !== revision) return;
      command.value = data.command;
      result.hidden = false;
      status.textContent = migrating ? "迁移命令已生成。" : "安装命令已生成。";
    } catch {
      if (requestRevision !== revision) return;
      status.textContent = migrating
        ? "无法生成迁移命令。请核对已登记的节点标识、TLS 地址和管理员会话。"
        : "无法生成命令。请检查节点地址、代理格式、管理员会话和 HTTPS 管理地址。";
    } finally {
      button.disabled = false;
    }
  });
}

const upgradeRoot = document.querySelector("[data-upgrade-root]");
if (upgradeRoot && upgradeRoot.dataset.busy === "true") {
  const initialVersion = upgradeRoot.dataset.localVersion || "";
  const initialDigest = upgradeRoot.dataset.runningDigest || "";
  const banner = upgradeRoot.querySelector("[data-upgrade-banner]");
  const heading = upgradeRoot.querySelector("[data-upgrade-heading]");
  const message = upgradeRoot.querySelector("[data-upgrade-message]");
  const badge = upgradeRoot.querySelector("[data-upgrade-badge]");
  const stepOrder = ["pulling", "recreating", "verifying", "done"];
  let sawRestartGap = false;

  const setActiveStep = state => {
    const idx = stepOrder.indexOf(state === "rolling_back" ? "verifying" : state);
    for (const item of upgradeRoot.querySelectorAll("[data-step]")) {
      const itemIdx = stepOrder.indexOf(item.dataset.step);
      item.classList.remove("is-current", "is-done");
      if (idx >= 0 && itemIdx < idx) item.classList.add("is-done");
      else if (idx >= 0 && itemIdx === idx) item.classList.add("is-current");
    }
  };

  const pollUpgrade = async () => {
    try {
      const res = await fetch("/admin/upgrade/status", {
        headers: {"Accept": "application/json"},
        cache: "no-store"
      });
      if (!res.ok) throw new Error("unavailable");
      const snap = await res.json();
      if (banner) banner.hidden = false;
      const daemon = snap.daemon || {};
      if (snap.daemonBusy) {
        if (heading) heading.textContent = "正在执行容器软升级";
        if (message && daemon.message) message.textContent = daemon.message;
        if (badge) {
          const labels = {pulling: "拉取镜像", recreating: "切换容器", verifying: "健康检查", rolling_back: "自动回滚"};
          badge.textContent = labels[daemon.state] || "升级中";
        }
        setActiveStep(daemon.state || "pulling");
        window.setTimeout(pollUpgrade, 1500);
        return;
      }
      const switched = sawRestartGap ||
        (snap.localVersion && snap.localVersion !== initialVersion) ||
        (snap.runningDigest && snap.runningDigest !== initialDigest) ||
        daemon.lastResult === "succeeded" ||
        daemon.lastResult === "rolled_back" ||
        daemon.lastResult === "failed";
      if (switched) {
        const ok = daemon.lastResult === "succeeded" ||
          (snap.localVersion && snap.localVersion !== initialVersion) ||
          (snap.runningDigest && snap.runningDigest !== initialDigest);
        if (ok) {
          setActiveStep("done");
          window.location.assign("/admin/upgrade?upgraded=1");
        } else {
          window.location.assign("/admin/upgrade");
        }
        return;
      }
    } catch {
      sawRestartGap = true;
      if (banner) banner.hidden = false;
      if (heading) heading.textContent = "正在平滑重启并验证新容器";
      if (message) message.textContent = "服务容器正在切换并进行健康检查，待新实例就绪后将自动恢复页面…";
      if (badge) badge.textContent = "实例切换中";
      setActiveStep("verifying");
    }
    window.setTimeout(pollUpgrade, 1500);
  };

  window.setTimeout(pollUpgrade, 1200);
}

// Keep navigation available inline if scripting is disabled.
const shell = document.querySelector(".console-shell");
if (shell) {
  const toggle = shell.querySelector("[data-rail-toggle]");
  const stage = shell.querySelector(".workspace-stage");
  const rail = shell.querySelector(".rail");
  const compact = matchMedia("(width < 1024px)");
  const key = "quietdesk.railCollapsed";
  let collapsed = document.documentElement.classList.contains("collapsed");
  const update = (open = false) => {
    const modal = compact.matches && open;
    stage.inert = modal;
    shell.classList.toggle("rail-open", modal);
    document.documentElement.classList.toggle("collapsed", collapsed);
    toggle.setAttribute("aria-expanded", String(compact.matches ? modal : !collapsed));
    if (modal) rail.querySelector(".rail-close").focus();
  };
  update();
  compact.addEventListener("change", () => update());
  toggle.addEventListener("click", () => {
    if (compact.matches) return update(true);
    collapsed = !collapsed;
    try { localStorage.setItem(key, collapsed ? "1" : "0"); } catch {}
    update();
  });
  const closeRail = () => {
    update();
    toggle.focus();
  };
  for (const close of shell.querySelectorAll("[data-rail-close]")) close.addEventListener("click", closeRail);
  rail.addEventListener("keydown", event => {
    if (event.key === "Escape" && !event.isComposing && compact.matches &&
        !rail.querySelector(":popover-open")) closeRail();
  });

  const commands = document.getElementById("commands");
  if (commands) {
    const trigger = shell.querySelector(".search-trigger");
    const input = commands.querySelector("input");
    const results = commands.querySelector("nav");
    for (const link of rail.querySelectorAll(".nav-group a")) results.append(link.cloneNode(true));
    const filter = () => {
      const term = input.value.trim().toLowerCase();
      for (const link of results.children) link.hidden = !link.textContent.toLowerCase().includes(term);
      commands.querySelector("p").hidden = !!results.querySelector("a:not([hidden])");
    };
    const open = () => {
      input.value = "";
      filter();
      trigger.focus();
      commands.showModal();
    };
    if (/Mac|iPhone|iPad/.test(navigator.platform)) trigger.querySelector("kbd").textContent = "⌘ K";
    trigger.addEventListener("click", open);
    input.addEventListener("input", filter);
    input.addEventListener("keydown", event => {
      if (event.key === "Escape" && !event.isComposing) {
        event.preventDefault();
        commands.close();
      }
      if (event.key === "Enter" && !event.isComposing) results.querySelector("a:not([hidden])")?.click();
    });
    document.addEventListener("keydown", event => {
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k" && !event.isComposing &&
          !stage.inert && !document.querySelector("dialog[open]")) {
        event.preventDefault();
        open();
      }
    });
  }
}

// Reuse the rendered column names on narrow screens. No JS keeps a scrollable table.
for (const table of document.querySelectorAll(".record-panel table, .session-log table")) {
  const headers = table.tHead?.rows[0]?.cells;
  if (!headers || !table.tBodies.length) continue;
  for (const row of table.tBodies[0].rows) {
    let column = 0;
    for (const cell of row.cells) {
      if (cell.colSpan === 1 && headers[column]) cell.dataset.column = headers[column].textContent.trim();
      column += cell.colSpan;
    }
  }
  table.classList.add("responsive-table");
}

for (const panel of document.querySelectorAll("[data-relay-log]")) {
  const output = panel.querySelector("pre");
  let timer = 0;
  const stamp = at => new Date(at * 1000).toLocaleTimeString([], {hour12: false});
  const poll = async () => {
    timer = 0;
    if (!panel.open) return;
    try {
      const reply = await fetch(panel.dataset.relayLog, {headers: {"Accept": "application/json"}, cache: "no-store"});
      if (!reply.ok) throw new Error("unavailable");
      const events = (await reply.json()).events || [];
      const pinned = output.scrollTop + output.clientHeight >= output.scrollHeight - 4;
      output.textContent = events.length
        ? events.map(event => stamp(event.at) + "  " + event.text).join("\n")
        : "管理端启动以来还没有这个节点的更新记录，等待下一次心跳…";
      if (pinned) output.scrollTop = output.scrollHeight;
    } catch {
      output.textContent = "暂时读不到日志，正在重试…";
    }
    if (panel.open) timer = window.setTimeout(poll, 2000);
  };
  panel.addEventListener("toggle", () => { if (panel.open && !timer) poll(); });
  if (panel.open) poll();
}
