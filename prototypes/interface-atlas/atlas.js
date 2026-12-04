(() => {
  const platforms=window.ATLAS_PLATFORMS, gallery=document.getElementById('gallery');
  const el=(tag,text,cls)=>{
    const node=document.createElement(tag);
    if(text!==undefined)node.textContent=text;
    if(cls)node.className=cls;
    return node;
  };
  if(gallery){
    const strip=document.getElementById('family');
    function filter(group){
      strip.querySelectorAll('button').forEach(b=>b.setAttribute('aria-pressed',String(b.textContent===group)));
      gallery.replaceChildren();
      for(const [slug,title,family,detail] of platforms){
        if(group!=='全部' && family!==group)continue;
        const card=el('a',undefined,'card');card.href=slug+'.html';
        const image=el('img');image.src=window.ATLAS_PREVIEWS?.[slug]||'media/'+slug+'.webp';image.alt='';image.loading='lazy';image.width=640;image.height=340;
        const preview=el('div',undefined,'card-preview');preview.append(image);
        const body=el('div',undefined,'card-body'),head=el('h3',title);
        head.append(el('span','↗'));body.append(head,el('p',detail));card.append(preview,body);gallery.append(card);
      }
    }
    for(const name of ['全部',...new Set(platforms.map(x=>x[2]))]){
      const b=el('button',name);b.type='button';b.onclick=()=>filter(name);strip.append(b);
    }
    filter('全部');
    return;
  }
  const search=document.getElementById('query'),select=document.getElementById('platform-filter'),matches=document.getElementById('matches');
  select.add(new Option('所有平台',''));
  platforms.forEach(([slug,title])=>select.add(new Option(title,slug)));
  const params=new URLSearchParams(location.search);
  select.value=platforms.some(p=>p[0]===params.get('platform'))?params.get('platform'):'';
  search.value=params.get('q')||'';
  function show(){
    const q=search.value.toLocaleLowerCase().trim();
    matches.replaceChildren();
    const rows=window.DESIGN_MAP.filter(r=>(!select.value||r.platform===select.value)&&[r.title,r.detail,r.source,r.platform].join(' ').toLocaleLowerCase().includes(q));
    document.getElementById('match-count').textContent=rows.length+' 个功能条目';
    for(const [slug,title] of platforms){
      const items=rows.filter(r=>r.platform===slug);
      if(!items.length)continue;
      const group=el('details',undefined,'audit-group');group.open=!!(q||select.value);
      const summary=el('summary',title);summary.append(el('small',String(items.length)));group.append(summary);
      for(const item of items){
        const line=el('div',undefined,'audit-item'),go=el('a',item.title+' ↗'),copy=el('div');
        go.href=slug+'.html#'+encodeURI(item.view);copy.append(el('p',item.detail),el('code',item.source));
        line.append(go,copy);group.append(line);
      }
      matches.append(group);
    }
    if(!rows.length)matches.append(el('p','没有找到匹配的条目。可缩短关键词或切换平台。'));
    const url=new URL(location.href);
    if(select.value)url.searchParams.set('platform',select.value);else url.searchParams.delete('platform');
    if(search.value)url.searchParams.set('q',search.value);else url.searchParams.delete('q');
    try{history.replaceState(null,'',url)}catch{}
  }
  select.addEventListener('change',show);search.addEventListener('input',show);show();
})();
