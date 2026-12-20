// Establish the layout before the browser paints the document.
document.documentElement.classList.add("js");
document.documentElement.dataset.theme = "light";
try {
  const theme = localStorage.getItem("quietdesk.theme");
  if (theme === "dark" || theme === "system") document.documentElement.dataset.theme = theme;
} catch {
  // Keep the light default when storage is blocked.
}
try {
  if (localStorage.getItem("quietdesk.railCollapsed") === "1") {
    document.documentElement.classList.add("collapsed");
  }
} catch {
  // Storage is optional. The expanded sidebar is the default.
}

// Browsers can delay :target until deferred scripts finish. Resolve the URL
// as soon as the markup is parsed, without waiting for console.js.
function selectSection() {
  const nav = document.querySelector("[data-tabs]");
  if (!nav) return;
  const target = document.getElementById(location.hash.slice(1));
  const panel = target?.closest("[data-tab-panel]") || document.querySelector('[data-tab-panel="default"]');
  for (const item of document.querySelectorAll("[data-tab-panel]")) item.hidden = item !== panel;
  for (const link of nav.querySelectorAll("a")) {
    if (link.hash.slice(1) === panel?.id) link.setAttribute("aria-current", "location");
    else link.removeAttribute("aria-current");
  }
  if (!target || !panel?.contains(target)) return;
  for (let parent = target.parentElement; parent; parent = parent.parentElement) {
    if (parent instanceof HTMLDetailsElement) parent.open = true;
  }
  if (target !== panel) target.scrollIntoView();
}

document.addEventListener("readystatechange", selectSection, { once: true });
addEventListener("hashchange", selectSection);
