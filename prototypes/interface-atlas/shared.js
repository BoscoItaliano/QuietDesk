(() => {
  const bar = document.getElementById('review-bar');
  if (!bar) return;
  const page = location.pathname.split('/').pop().replace(/\.html$/, '');
  bar.innerHTML = '<a class="qa-home" href="index.html">设计总览</a><span class="qa-platform"></span><div class="qa-tools"><span class="qa-sample">离线样例</span><a class="qa-reference" href="reference.html">设计对照</a><a class="qa-index" href="coverage.html">功能索引</a></div>';
  bar.querySelector('.qa-platform').textContent = bar.dataset.platform;
  if (page === 'coverage') bar.querySelector('.qa-index').remove();
  else if (page === 'reference') bar.querySelector('.qa-reference').remove();
  else bar.querySelector('.qa-index').href = 'coverage.html?platform=' + encodeURIComponent(page);
})();
