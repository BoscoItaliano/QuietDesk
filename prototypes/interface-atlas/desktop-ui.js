(() => {
  const platform = document.body.dataset.desktop;
  const linux = platform === 'linux';
  const assist = platform === 'windows-assist';
  const platformName = linux ? 'Linux' : assist ? 'Windows 临时协助' : 'Windows';
  const pages = window.DESKTOP_DESIGNS.filter(page => page.platform === platform);
  const byId = new Map(pages.map(page => [page.view,page]));
  const groups = [...new Set(pages.map(page => page.group))];
  const emblems = ['▦','▤','◉','⇄','⚙'];
  const root = document.getElementById('desk-root');
  let current, expanded, menu = false;
  const drafts = new Map(), feedback = new Map();
  const devices = [
    {name:'剪辑工作站',address:'192.0.2.18',route:'局域网直连',state:'已保存',folder:'设计组'},
    {name:'设计笔记本',address:'100.64.0.12',route:'Tailscale',state:'账号设备',folder:'个人空间'},
    {name:'会议室显示器',address:'192.0.2.31',route:'局域网直连',state:'已保存',folder:'演示空间'}
  ];
  let selected = 0, paused = false, released = false, fixtureShare = false;
  // Only field values reinserted into markup can come from the reviewer.
  function esc(value) {
    return String(value ?? '').replace(/[&<>"']/g, char => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[char]));
  }
  function link(view,label,extra='') { return '<a class="d-btn '+extra+'" href="#'+view+'">'+label+'</a>'; }
  function tiles(items) {
    return '<div class="d-tiles">'+items.map(([view,label,sub]) => '<a class="d-tile" href="#'+view+'"><span class="d-index">'+label+' ↗</span><div><b>'+byId.get(view).title+'</b><small>'+sub+'</small></div></a>').join('')+'</div>';
  }
  function heading(kicker,title,detail='',action='') {
    return '<header class="d-head"><div><p class="d-tag">'+kicker+'</p><h1 tabindex="-1">'+esc(title)+'</h1>'+(detail?'<p>'+esc(detail)+'</p>':'')+'</div>'+action+'</header>';
  }
  function navigation() {
    return '<aside class="d-rail"><div class="d-rail-inner"><div class="d-logo"><i class="d-mark" aria-hidden="true"></i>QuietDesk</div><nav aria-label="功能导航">'+groups.map((group,index) => {
      const open = group === expanded;
      const items = pages.filter(page => page.group === group);
      return '<button class="d-navgroup '+(group === current.group?'selected':'')+'" type="button" data-group="'+index+'" aria-expanded="'+open+'"><i class="d-nicon" aria-hidden="true">'+emblems[index]+'</i>'+group+'<b aria-hidden="true">'+(open?'−':'+')+'</b></button>'+(open?'<div class="d-subnav">'+items.map(page => '<a '+(page===current?'class="current" aria-current="page" ':'')+'href="#'+page.view+'">'+page.title+'</a>').join('')+'</div>':'');
    }).join('')+'</nav><div class="d-platform">'+(assist?'QuietDeskAssist.exe':linux?'QuietDesk / GNU Linux':'QuietDesk / Windows')+'</div></div></aside>';
  }
  function upperbar() {
    return '<div class="d-topline"><button class="d-drawer" type="button" data-cmd="menu" aria-expanded="'+menu+'">☰ 功能</button><strong>'+platformName+'</strong><span aria-hidden="true">/</span><span>'+current.group+'</span><span class="d-identity"><i class="d-avatar">'+(linux?'LN':assist?'AS':'WS')+'</i><span>'+(assist?'本地协助面板':linux?'本地桌面':'设计工作室')+'</span></span></div>';
  }
  function records() {
    return devices.map((device,index) => '<a href="#detail" class="d-record" data-device="'+index+'"><i class="d-device" aria-hidden="true"></i><span><strong>'+esc(device.name)+'</strong><small>'+esc(device.address)+' · '+device.route+'</small></span><span class="d-state"><i class="d-dot '+(index===2?'idle':'')+'"></i>'+device.state+'</span><span class="d-go" aria-hidden="true">›</span></a>').join('');
  }
  function localMachine(label) {
    return '<div class="d-machine"><i class="d-device" aria-hidden="true"></i>'+label+'</div>';
  }
  function windowsHome() {
    return heading('WINDOWS / WORKSPACE','设备工作台','从这台电脑发起连接，或管理访问本机的请求。',link('connect','＋ 新建连接','primary'))+
      '<div class="d-homegrid"><article class="d-hero"><canvas data-landscape aria-hidden="true"></canvas><div class="d-hero-inner"><span class="d-overline">最近的连接记录</span><div><h2>'+esc(devices[0]?.name || '暂无连接记录')+'</h2><div class="d-extra">'+esc(devices[0]?.address || '—')+' · 局域网直连</div>'+link(devices.length?'detail':'connect',devices.length?'查看设备　↗':'新建连接　↗')+'</div></div></article>'+
      '<article class="d-sidecard"><div><span class="d-overline">LOCAL HOST</span><h2>本机共享</h2><p class="d-meta">'+(fixtureShare?'共享监听已开启，等待来访。':'共享已关闭。开启后可接收设备的配对请求。')+'</p></div>'+localMachine('Windows · 本机')+link('host','管理共享　→')+'</article></div>'+
      '<div class="d-secthead"><h2>设备记录 <small class="d-count">'+devices.length+'</small></h2><input class="d-search" type="search" placeholder="搜索设备或地址" aria-label="搜索设备或地址" id="d-search"></div><div class="d-list" id="d-records">'+records()+'<div class="d-empty" hidden>没有匹配的设备记录。</div></div>'+
      '<div class="d-secthead"><h2>工作区工具</h2></div>'+tiles([['directory','DIRECTORY','设备资料、标签与团队空间'],['files','TRANSFER','浏览目录、分发与续传'],['network','NETWORK','账号线路与自托管网络']]);
  }
  function linuxHome() {
    return heading('LINUX / DESKTOP','Linux 工作台','查看远端桌面，或在这台 Linux 电脑上批准现场共享。')+
      '<div class="d-homegrid"><div class="d-terminal"><div class="d-terminal-top"><span>●　quietdesk</span><span>LOCAL TERMINAL</span></div><div><code><span class="d-prompt">❯</span> quietdesk view</code><code>1　地址及配对码</code><code>2　配对邀请</code><code>3　同账号设备</code></div>'+link('connect','选择连接方式　→')+'</div>'+
      '<article class="d-sidecard"><div><span class="d-overline">GTK / SHARING</span><h2>共享此桌面</h2><p class="d-meta">在本机批准来访，选择允许观看的屏幕或窗口。</p></div>'+localMachine('Wayland / X11')+link('share','打开共享面板　↗','primary')+'</article></div>'+
      '<div class="d-secthead"><h2>桌面工具</h2></div>'+tiles([['account','ACCOUNT','服务器、登录与设备批准'],['probe','LAN','认证主机并读取桌面尺寸'],['viewer-tools','VIEWER','显示缩放、音频与剪贴板']])+
      '<div class="d-secthead"><h2>共享后端</h2></div><div class="d-list">'+lines([['portal','Wayland / PipeWire','由系统选择单个来源，每次连接重新确认。'],['x11','X11 / XTEST','登录桌面的主根屏幕；控制需要 XTEST。']])+'</div>';
  }
  function assistHome() {
    return heading('WINDOWS / TEMPORARY ASSISTANCE','临时协助','与技术员核对邀请，在自己的电脑上选择共享范围。')+
      '<div class="d-invite"><div class="d-ident"><div class="d-seal" aria-hidden="true">Qd</div><div><p class="d-overline">QUIETDESK ASSIST</p><h2>现场协助</h2></div></div><div class="d-invite-form"><h2>领取邀请</h2><div class="d-fields"><label class="d-field">HTTPS 账号服务器<input id="assist-origin" type="text" value="https://support.example"></label><label class="d-field">技术员提供的协助码<input id="assist-code" type="text" value="DEMO-CODE"></label></div><div class="d-btngroup"><button class="d-btn primary" data-cmd="claim">核对邀请　→</button>'+link('claim','生成协助码')+'</div><p class="d-feedback" id="d-feedback" role="status"></p></div></div>'+
      '<div class="d-secthead"><h2>协助入口</h2></div>'+tiles([['registration','LOCAL APP','领取邀请前核对并登记本机应用'],['brand','BRANDED PACKAGE','查看绑定服务与协助范围'],['sdk','HOST SDK','宿主打开面板与查询状态']]);
  }
  function lines(items) {
    return items.map(([id,title,sub]) => '<a class="d-line" href="#'+id+'"><i class="d-device" aria-hidden="true"></i><span><strong>'+title+'</strong><small>'+sub+'</small></span><span class="d-state">↗</span></a>').join('');
  }
  function session() {
    const host = devices[selected]?.name || '剪辑工作站';
    const controls = linux ?
      [['viewer-tools','显示与声音'],['viewer-tools','剪贴板'],['microphone','麦克风'],['retry','断线状态']] :
      [['display','显示器与画质'],['input','键鼠与手柄'],['media','音频与剪贴板'],['collaborate','会话工具'],['screenshot','截图'],['reconnect','重连']];
    return heading(linux?'LINUX / SDL VIEWER':'WINDOWS / LIVE SESSION',linux?'远程查看器':host,'已批准会话的示例画面。')+
      '<div class="d-scene"><canvas data-landscape aria-hidden="true"></canvas><span class="d-canvasbar">●　'+(linux?'Wayland / SDL':'显示器 1')+'　·　1920 × 1080</span><div class="d-remote-window"><header>▣　'+esc(host)+' / 演示桌面</header><p>工作区预览</p><small>QuietDesk · Synthetic frame</small></div></div><div class="d-controls">'+
      controls.map(([id,label])=>link(id,label)).join('')+'<button class="d-btn" data-cmd="release">'+(released?'预览重新聚焦':'释放输入')+'</button>'+(!linux?'<button class="d-btn" data-cmd="pause">'+(paused?'预览返回前台':'预览窗口闲置')+'</button>':'')+
      '<button class="d-btn" data-cmd="disconnect">断开…</button></div><p class="d-feedback" role="status" id="d-feedback">'+esc(feedback.get('session') || '演示会话已建立 · '+(linux?'音频关闭，主机允许控制时可转发聚焦输入。':'仅显示样例渲染帧。'))+'</p>';
  }
  function value(field,index) {
    const key = current.view+':'+index;
    if (drafts.has(key)) return drafts.get(key);
    if (linux && current.view==='consent' && index===1) return (drafts.get('share:0') || '').includes('KDE') ? 'KDE Wayland · 仅观看' : (drafts.get('share:0') || '').startsWith('X11') ? 'X11 · 支持 XTEST' : field.options[0];
    if (current.view==='detail' && devices[selected] && index < 2) return index===0?devices[selected].name:devices[selected].address;
    return field.options ? field.options[0] : field.type==='checkbox' ? field.checked : field.sample;
  }
  function fields() {
    if (current.view==='records') {
      const rows=devices.filter(device=>device.state==='已保存');
      current.fields[0].options=rows.map(device=>device.name+' · '+device.address);
    }
    return current.fields.map((field,index) => {
      const val = value(field,index), id = 'd-field-'+index;
      if (field.type==='checkbox') return '<label data-row="'+index+'" for="'+id+'" class="d-field d-check"><input id="'+id+'" data-field="'+index+'" type="checkbox" '+(val?'checked':'')+'>'+field.label+'</label>';
      const html = field.options?'<select id="'+id+'" data-field="'+index+'">'+field.options.map(option=>'<option '+(option===val?'selected':'')+'>'+esc(option)+'</option>').join('')+'</select>':
        '<input id="'+id+'" data-field="'+index+'" autocomplete="off" type="'+(field.type==='password'?'password':'text')+'" '+(field.type==='readonly'?'readonly':'')+' value="'+esc(val)+'">';
      return '<label data-row="'+index+'" for="'+id+'" class="d-field">'+field.label+html+'</label>';
    }).join('');
  }
  const terminalSamples = {
    'cli-help':'quietdesk --help',
    'machine-cli':'QuietDeskMachine.exe status',
    account:'quietdesk account login design-team',
    probe:'quietdesk lan probe 192.0.2.18 9999',
    connect:'quietdesk view',
    share:'quietdesk share',
    microphone:'quietdesk view --microphone-source 42'
  };
  const formHeadings = {
    connect:'连接参数',account:'身份验证',files:'远端文件',history:'恢复任务',mapping:'映射目标',notes:'留言收件箱',
    'host-approval':'核对来访',pairing:'授权资料',host:'本机监听',claim:'邀请资料',confirm:'已验证的邀请资料',
    permissions:'当前会话权限',screenshot:'保存位置与许可',install:'安装选项',display:'显示与画质',
    distribute:'分发范围',diagnostics:'匿名报告',updates:'安装策略',reconnect:'重试队列',retry:'重连状态',
    consent:'来访设备',portal:'系统来源',input:'会话输入',media:'传输选项',window:'共享来源'
  };
  function contextPanel() {
    const view=current.view;
    if (['files','history','distribute'].includes(view)) {
      const history=view==='history';
      return '<div class="d-file-preview"><div class="d-file-path">剪辑工作站　/　'+(history?'传输记录':'共享目录')+'</div>'+
        [['布局标注.pdf','2.4 MB',history?'中断 · 待复核':'PDF 文档'],['交付说明.txt','4 KB',history?'已完成':'文本文档']].map(row=>'<div class="d-file-row">'+row.map(t=>'<span>'+t+'</span>').join('')+'</div>').join('')+'</div>';
    }
    if (['network','relay','mapping','proxy','wake'].includes(view)) {
      const hop = ({network:'账号线路',relay:'中继节点',mapping:'已授权的映射',proxy:'按范围应用代理',wake:'同站点代理'})[view];
      return '<div class="d-topology" aria-label="示例线路"><span>本机</span><i></i><span>'+hop+'</span><i></i><span>目标设备</span></div>';
    }
    if (['portal','window','display'].includes(view)) {
      const fieldIndex=0;
      const field=current.fields[fieldIndex], val=value(field,fieldIndex);
      return '<div class="d-source-grid">'+field.options.map((option,index)=>'<button type="button" class="d-source-tile" data-source="'+index+'" aria-pressed="'+(val===option)+'"><i class="d-mini-window" aria-hidden="true"></i><span><strong>'+option+'</strong><small>'+ (view==='window'?'此来源仅观看':view==='portal'?'系统来源示例':'显示器预览')+'</small></span></button>').join('')+'</div>';
    }
    if (view==='pairing'||view==='account-devices') return '<div class="d-context"><img class="d-qrcode" src="desktop-qr.png" alt="仅含离线设计样例文字的二维码"><div><strong>'+ (view==='pairing'?'连接二维码':'登录链接二维码')+'</strong><p>此码仅含演示文字，扫码可核对示意用途。</p></div></div>';
    if (view==='host-approval'||view==='host-id') return '<div class="d-context"><div><p>'+ (view==='host-id'?'本机设备 ID':'首次连接 · 两端核对数字')+'</p><div class="d-context-code">'+(view==='host-id'?'381 250 716':'274 816')+'</div></div></div>';
    if (['confirm','consent','live'].includes(view)) return '<div class="d-context"><i class="d-avatar">'+(assist?'林':'GN')+'</i><div><strong>'+ (assist?'北岸工作室 · 林 / 服务台':'来自 192.0.2.40 的查看端')+'</strong><p>'+ (view==='live'?'本机可以随时结束协助。':'核对请求来源后，在本机选择授权范围。')+'</p></div></div>';
    return '';
  }
  function feature() {
    const f=current;
    const more = f.routes.length ? f.routes : [{view:pages[0].view,label:'返回工作区'}];
    const sample = (linux || f.view==='machine-cli') && terminalSamples[f.view] ? '<div class="d-terminal slim"><div class="d-terminal-top"><span>'+ (linux?'quietdesk':'Windows Terminal')+'</span><span>命令入口 · 示例</span></div><code id="d-command"><span class="d-prompt">❯</span> '+terminalSamples[f.view]+'</code></div>':'';
    return heading(platformName.toUpperCase()+' / '+f.group, f.title, f.detail)+sample+contextPanel()+
      '<div class="d-feature"><section class="d-sheet"><h2>'+esc(formHeadings[f.view] || f.title)+'</h2><div class="d-fields">'+fields()+'</div>'+
      '<div class="d-btngroup">'+f.actions.map((action,index)=>'<button type="button" data-action="'+index+'" class="d-btn '+(index===0?'primary':'')+'">'+action.label+'</button>').join('')+'</div>'+
      '<p class="d-feedback" role="status" id="d-feedback">'+esc(feedback.get(f.view) || '')+'</p></section>'+
      '<aside class="d-insight"><h2>相关入口</h2><div class="d-btngroup">'+more.map(r=>link(r.view,r.label+'　›')).join('')+'</div></aside></div>';
  }
  function adjustControls() {
    function show(index, visible) {
      const el = root.querySelector('[data-row="'+index+'"]');
      if (el) el.style.display = visible ? '' : 'none';
    }
    function disable(index, disabled) {
      const button = root.querySelector('[data-action="'+index+'"]');
      if (button) button.disabled=disabled;
    }
    const values = current.fields.map((field,index)=>value(field,index));
    if (linux && current.view==='connect') {
      const mode = values[0];
      show(1,mode==='地址与配对码'); show(2,mode==='地址与配对码'); show(3,mode!=='账号设备 UUID'); show(4,mode==='账号设备 UUID');
    }
    if (current.view==='records') {disable(0,!values[0]);disable(1,!values[0]);}
    if (linux && current.view==='consent') disable(1,values[1].startsWith('KDE'));
    if (linux && current.view==='portal') {
      const mode=document.getElementById('d-field-1');
      const backend=drafts.get('consent:1') || drafts.get('share:0') || '';
      const kde=backend.includes('KDE');
      mode.options[1].disabled = kde || values[0]?.startsWith('窗口');
      if (mode.options[1].disabled) { mode.value=mode.options[0].value; drafts.set('portal:1',mode.value); }
    }
    if (linux && current.view==='account') {
      show(1,values[0]==='account server'); show(2,values[0]==='account server'); show(3,values[0]==='account login');
      document.getElementById('d-command').textContent='❯ quietdesk '+values[0]+(values[0]==='account login'?' '+values[3]:values[0]==='account server'?' '+values[1]:'');
    }
    if (!linux && current.view==='external') show(3,values[0]==='SSH');
    if (current.view==='relay') for (const index of [1,2,3]) show(index,values[0]==='手动输入');
    if (current.view==='proxy') for (const index of [2,3,4,5]) show(index,values[1]!=='使用原有线路');
    if (assist && current.view==='live') {disable(3,values[0]!=='观看整个屏幕');disable(4,values[0]!=='已允许键鼠');}
    if (current.view==='install') {for (const index of [3,4,5,6]) show(index,values[0]==='普通版');disable(0,!values[2]);}
    if (linux && current.view==='cli-help') document.getElementById('d-command').textContent='❯ quietdesk '+values[1];
    if (linux && current.view==='share') document.getElementById('d-command').textContent='❯ quietdesk share'+(values[2]?' --session-microphone':'')+(values[3]?' '+values[3]+':'+values[1]:'');
    if (current.view==='machine-cli') {
      const command=values[0];
      const args={
        provision:[1,2,6],prove:[2,3],'wake-enable':[2,4],update:values[7]==='inspect'?[5,7]:[5,7,8,9,10,11]
      }[command] || [];
      for (let index=1;index<values.length;index++) show(index,args.includes(index));
      const text = args.filter(i=>i!==7 || values[i]==='inspect').map(i=>values[i]).filter(Boolean);
      document.getElementById('d-command').textContent='❯ QuietDeskMachine.exe '+[command,...text].join(' ');
    }
    if (['portal','window','display'].includes(current.view)) root.querySelectorAll('[data-source]').forEach(button=>button.setAttribute('aria-pressed',String(Number(button.dataset.source)===current.fields[0].options.indexOf(values[0]))));
    if (current.view==='screenshot') disable(0,values[1]!=='授权且有新画面');
    if (current.view==='account' && !linux) { show(1,values[4]==='账号密码');show(2,values[4]==='账号密码');show(3,values[4]==='账号密码'); }
    if (current.view==='notes') {
      const incoming=values[0].startsWith('待打开'); show(1,!incoming); disable(0,!incoming);disable(1,incoming);
    }
  }
  let drawing;
  function render(focus = false) {
    current = byId.get(location.hash.slice(1)) || pages[0];
    expanded = current.group;
    const view = current===pages[0] ? (linux?linuxHome():assist?assistHome():windowsHome()) :
      current.view==='session' ? session() : feature();
    root.innerHTML='<div class="d-window '+(menu?'menu-open':'')+'">'+navigation()+'<div class="d-body">'+upperbar()+'<main class="d-content '+(assist?'d-assist':'')+'">'+view+'</main></div></div>';
    document.title=current.title+' · '+platformName+' · QuietDesk';
    adjustControls();
    if (drawing) drawing.disconnect();
    const canvas=root.querySelector('canvas');
    if (canvas) {drawing = new ResizeObserver(()=>landscape(canvas));drawing.observe(canvas);landscape(canvas);}
    if (focus) root.querySelector('h1').focus({preventScroll:true});
  }
  function landscape(canvas) {
    const r=canvas.getBoundingClientRect(), dpr=Math.min(devicePixelRatio || 1,2);
    canvas.width=Math.max(1,Math.round(r.width*dpr)); canvas.height=Math.max(1,Math.round(r.height*dpr));
    const ctx=canvas.getContext('2d'); if(!ctx) return;
    ctx.scale(dpr,dpr);
    const w=r.width,h=r.height,g=ctx.createLinearGradient(0,h,w,0);
    g.addColorStop(0,'#172920');g.addColorStop(.53,'#2b483b');g.addColorStop(1,'#71876d');
    ctx.fillStyle=g;ctx.fillRect(0,0,w,h);
    // A synthetic contour field represents the sample desktop wallpaper.
    for(let n=0;n<89;n++) {
      const t=n/88;ctx.beginPath();
      for(let k=0;k<=115;k++) {
        const x=k/115;const y=.59 + .25*Math.sin(x*8.5+t*1.8)+.26*Math.cos(x*5.3-t*2)-t*.47+.15*Math.sin(t*3+x*4);
        if(k===0)ctx.moveTo(x*w,y*h);else ctx.lineTo(x*w,y*h);
      }
      ctx.strokeStyle='rgba(205,224,174,'+(.13+.55*Math.pow(Math.sin(t*Math.PI),1.7))+')';
      ctx.lineWidth=.65+(n%11===0?.45:0);ctx.stroke();
    }
  }
  function notice(message) {
    feedback.set(current.view,message);
    const output = document.getElementById('d-feedback');
    if (output) output.textContent=message;
  }
  root.addEventListener('input', event => {
    const el=event.target;
    if (el.id==='d-search') {
      const needle=el.value.trim().toLowerCase(); let matches=0;
      root.querySelectorAll('[data-device]').forEach(row => { const show=row.textContent.toLowerCase().includes(needle);row.style.display=show?'':'none';if(show)matches++; });
      root.querySelector('.d-empty').hidden=matches>0;
    }
    if (el.hasAttribute('data-field')) {
      drafts.set(current.view+':'+el.dataset.field, el.type==='checkbox'?el.checked:el.value);
      adjustControls();
    }
  });
  root.addEventListener('click',event => {
    const target=event.target.closest('button,a'); if(!target) return;
    if (target.hasAttribute('data-source')) {
      const select = root.querySelector('#d-field-0');select.selectedIndex=Number(target.dataset.source); select.dispatchEvent(new Event('input',{bubbles:true}));
    }
    if (target.closest('.d-hero') && target.getAttribute('href')==='#detail') target.dataset.device='0';
    if (target.hasAttribute('data-device')) {
      selected=Number(target.dataset.device); byId.get('detail').fields.forEach((field,index)=>drafts.delete('detail:'+index));
    }
    if (target.dataset.group!==undefined) {
      const group=groups[Number(target.dataset.group)]; expanded=expanded===group?'':group;
      root.querySelector('.d-rail').outerHTML=navigation();
    }
    const cmd=target.dataset.cmd;
    if(cmd==='menu'){menu=!menu;root.querySelector('.d-window').classList.toggle('menu-open',menu);target.setAttribute('aria-expanded',String(menu));}
    if(cmd==='claim') {
      const origin=document.getElementById('assist-origin').value.trim(), code=document.getElementById('assist-code').value.trim();
      if(!origin.startsWith('https://') || !code) return notice('请填写 HTTPS 服务地址和技术员提供的协助码。');
      drafts.set('claim:0',origin);drafts.set('claim:1',code);location.hash='claim';
    }
    if(cmd==='release'){released=!released;notice(released?'本地输入已释放。':'示例画面已重新聚焦。');render();}
    if(cmd==='pause'){paused=!paused;notice(paused?'示例观看窗口闲置后自动暂停画面。':'示例观看窗口已回到前台，恢复传输。');render();}
    if(cmd==='disconnect'){
      notice('结束此示例会话并停止重连？');
      document.getElementById('d-feedback').insertAdjacentHTML('beforeend','　<button class="d-btn" data-cmd="end">结束</button> <button class="d-btn" data-cmd="cancel-end">取消</button>');
    }
    if(cmd==='cancel-end')notice('已取消断开，示例会话继续。');
    if(cmd==='end'){paused=false;released=false;feedback.delete('session');location.hash=pages[0].view;}
    if(target.dataset.action!==undefined) {
      const index=Number(target.dataset.action), action=current.actions[index];
      let result=action.result;
      if (current.view==='cli-help') {
        const cli=value(current.fields[0],0)==='仅 CLI 包';
        const cmd=value(current.fields[1],1);
        result=cmd==='--version'?'示例输出：QuietDesk 0.7.3 (25)。':cmd==='--help'?'可用命令：--version、lan probe、account server / login / status / logout'+(cli?'。':'、view、share。'):cli?'此构建仅包含 CLI。请安装桌面包。':'此桌面包包含 '+cmd+' 图形入口。';
      }
      if(current.view==='machine-cli' && index===0) {
        const cmd=value(current.fields[0],0);
        result=cmd==='status'?'示例状态：已登记本机，等待所有者确认。':cmd==='deployment-status'?'没有本地部署结果可读取。':cmd==='update'?'示例更新请求已送入控制槽位，等待匹配回执。':'已提交示例操作，用 status 查询处理结果。';
      }
      if(current.view==='setup-recovery') {
        const position=current.fields[0].options.indexOf(value(current.fields[0],0));
        result=[action.result,'等待当前受管安装或卸载结束后再重试。','无法确认同名服务或目录属于本产品，请管理员检查。','先用签名的受管安装包恢复，再重试卸载。','安装文件已保留，请管理员解决服务冲突后重试。'][position];
      }
      if(current.view==='desktop-state') {
        const state=value(current.fields[1],1);
        result=state.startsWith('活动')?'当前用户桌面已开启示例共享；键鼠仍需会话授权。':state==='受保护的桌面'?'输入桌面不可观察。请在本机处理系统提示，回到普通桌面后重新连接。':state+' · 原示例连接已结束。恢复活动会话后重新连接。';
      }
      if(current.view==='host' && !linux) fixtureShare=index===0;
      if(assist && current.view==='live' && (index===3 || index===4)){
        const setting=index===3?'已允许键鼠':'观看整个屏幕';
        drafts.set('live:0',setting);root.querySelector('#d-field-0').value=setting;
        adjustControls();
      }
      if(assist && current.view==='window' && index===2){drafts.set('live:0','仅观看一个窗口');location.hash='live';return;}
      if(current.view==='detail' && index===0 && devices[selected]) {
        devices[selected].name=value(current.fields[0],0);devices[selected].address=value(current.fields[1],1);
      }
      if(current.view==='detail' && index===1) {location.hash='records';return;}
      if(current.view==='records' && index===1) {
        if(drafts.get('remove-confirmed')!==value(current.fields[0],0)){notice('请先核对所选记录和配对码。');return;}
        const name=value(current.fields[0],0).split(' · ')[0];const at=devices.findIndex(d=>d.name===name);
        if(at>=0)devices.splice(at,1); drafts.delete('remove-confirmed');drafts.delete('records:0');render();
      }
      if(current.view==='records' && index===0)drafts.set('remove-confirmed',value(current.fields[0],0));
      if(current.view==='confirm' && index===0) {
        const scope=value(current.fields[2],2);drafts.set('live:0',scope==='观看整个屏幕'?'观看整个屏幕':'仅观看一个窗口');
        location.hash=scope==='共享一个窗口'?'window':'live';return;
      }
      if(current.view==='account' && linux && index===0) {
        const command=value(current.fields[0],0);
        result=command==='account login'?result:command==='account server'?'已读取演示服务地址。自签证书需与管理员核对指纹。':command==='account logout'?'演示账号已退出。':'示例账号阶段：未登录。';
      }
      if(current.view==='screenshot' && index===0) result='PNG 目标为 '+value(current.fields[0],0)+'。等待选择位置和再次核对授权。';
      notice(result);
    }
  });
  window.addEventListener('hashchange',()=>{menu=false;render(true);window.scrollTo(0,0);});
  render();
})();
