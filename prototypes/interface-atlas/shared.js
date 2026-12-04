(() => {
  const themes = {studio:'纸本工作室', grid:'蓝图控制台', night:'夜间工作台'};
  const query = new URLSearchParams(location.search);
  let theme = query.get('style');
  if (!Object.hasOwn(themes, theme)) {
    try { theme = localStorage.getItem('quietdesk-atlas-style'); } catch {}
  }
  const apply = value => {
    document.documentElement.dataset.theme = Object.hasOwn(themes, value) ? value : 'studio';
    document.querySelectorAll('[data-style-choice]').forEach(el => el.setAttribute('aria-pressed', String(el.dataset.styleChoice === document.documentElement.dataset.theme)));
    document.querySelectorAll('.qa-theme').forEach(el => { el.value = document.documentElement.dataset.theme; });
  };
  const choose = value => {
    apply(value);
    try { localStorage.setItem('quietdesk-atlas-style', value); } catch {}
    const url = new URL(location.href);
    url.searchParams.set('style', value);
    try { history.replaceState(null, '', url); } catch {}
  };
  const bar = document.getElementById('review-bar');
  if (bar) {
    const page = location.pathname.split('/').pop().replace('.html','');
    const platform = bar.dataset.platform;
    bar.innerHTML = '<a class="qa-home" href="index.html"><i class="qa-mark" aria-hidden="true"></i>设计总览</a><span class="qa-platform"></span><div class="qa-tools"><span class="qa-sample">离线演示 · 合成数据</span><a class="qa-index" href="coverage.html">功能索引</a><select class="qa-theme" aria-label="切换视觉风格"></select></div>';
    bar.querySelector('.qa-platform').textContent = platform;
    bar.querySelector('.qa-index').href = 'coverage.html?platform='+encodeURIComponent(page);
    const select = bar.querySelector('select');
    Object.entries(themes).forEach(([key, name]) => select.add(new Option(name,key)));
    select.addEventListener('change', () => choose(select.value));
  }
  apply(theme);
  document.addEventListener('click', event => {
    const choice = event.target.closest('[data-style-choice]');
    if (choice) choose(choice.dataset.styleChoice);
    const link = event.target.closest('a[href]');
    if (!link) return;
    const url = new URL(link.href);
    if (url.pathname !== location.pathname && url.pathname.endsWith('.html') && !link.getAttribute('href').startsWith('http')) {
      url.searchParams.set('style',document.documentElement.dataset.theme);
      link.href=url.href;
    }
  }, true);
})();
