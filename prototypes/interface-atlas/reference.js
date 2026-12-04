(() => {
  const examples = {
    macos:['设备工作台','在连接表单中输入目标，在设备目录中选择机器；主操作与资料分别占据明确的区域。'],
    iphone:['随身连接','连接目标和设备入口采用适合拇指操作的间距。进入会话后，观看和输入授权各自显示。'],
    'web-admin':['平台管理','管理员通过对象列表、状态和筛选定位工作项，再进入相应管理表单。']
  };
  const bar=document.getElementById('sample-tabs');
  bar.addEventListener('click',event=>{
    const tab=event.target.closest('button');
    if(!tab)return;
    const key=tab.dataset.sample, [title,description]=examples[key];
    bar.querySelectorAll('button').forEach(b=>b.setAttribute('aria-pressed',String(b===tab)));
    const image=document.getElementById('sample-image');
    image.src=window.ATLAS_PREVIEWS?.[key] || 'media/'+key+'.webp';
    image.alt=tab.textContent+'交互稿缩略图';
    document.getElementById('sample-heading').textContent=title;
    document.getElementById('sample-copy').textContent=description;
    document.getElementById('sample-go').href=key+'.html';
  });
})();
