(() => {
  const views = window.MAC_VIEWS, sections=window.MAC_SECTIONS;
  const first={desk:'devices',session:'viewer',host:'sharing',files:'transfer',network:'routes',account:'identity',settings:'defaults'};
  const symbols={desk:'▦',session:'▣',host:'⇡',files:'▱',network:'⌁',account:'◎',settings:'☷'};
  const scene=document.getElementById('scene'), nav=document.getElementById('sections');
  const state={method:'设备 ID', session:'仅观看',sharing:false, wall:false, note:'待手动接收', browserPhase:'尚未邀请',browserGrant:new Set(),room:'已关闭',seats:0,inviteRoute:0,sentNote:false,benchmark:'未测试',files:'待选择文件',fileList:[],device:'工作室 Mac mini',feedback:{}};
  const saved=new Map();
  let route;
  const esc=v=>String(v).replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  const link=(id,label,primary=false)=>'<a class="mac-btn '+(primary?'primary':'')+'" href="#'+id+'">'+label+'</a>';
  const button=(action,label,primary=false)=>'<button type="button" class="mac-btn '+(primary?'primary':'')+'" data-action="'+action+'">'+label+'</button>';
  const row=(id,mark,title,sub,end='↗')=>'<a class="mac-listrow" href="#'+id+'"><span class="mac-icon">'+mark+'</span><span><strong>'+title+'</strong><small>'+sub+'</small></span><span class="mac-end">'+end+'</span></a>';
  const panel=(title,content)=>'<section class="mac-panel"><h2>'+title+'</h2>'+content+'</section>';
  const field=(label,content)=>'<label class="mac-label">'+label+content+'</label>';
  const options=items=>items.map(x=>'<option>'+x+'</option>').join('');
  const select=(label,items)=>field(label,'<select aria-label="'+label+'">'+options(items)+'</select>');
  const input=(label,value,attr='')=>field(label,'<input value="'+value+'" '+attr+'>');
  const hint=(text='')=>'<div role="status" class="mac-status">'+esc(text)+'</div>';
  const buttons=(...s)=>'<div class="mac-actions">'+s.join('')+'</div>';
  function head(item) {
    return '<header class="mac-head"><div class="mac-k">QuietDesk / '+sections[item.section][0]+'</div><h1>'+item.title+'</h1></header>';
  }
  const info=items=>'<dl class="mac-metric">'+items.map(([k,v])=>'<div><dt>'+k+'</dt><dd>'+v+'</dd></div>').join('')+'</dl>';
  const deviceSamples=[
    {name:'工作室 Mac mini',os:'macOS',address:'studio.local',entry:'records'},
    {name:'排版工作站',os:'Windows',address:'192.0.2.18',entry:'records'}
  ];
  function devices() {
    const table='<table class="mac-file mac-devices"><thead><tr><th>设备名称</th><th>操作系统</th><th>连接地址</th><th>记录</th></tr></thead><tbody>'+deviceSamples.map(d=>'<tr><td><a href="#'+d.entry+'">'+d.name+'</a></td><td>'+d.os+'</td><td>'+d.address+'</td><td>已保存</td></tr>').join('')+'</tbody></table>';
    return '<div class="mac-home"><section class="mac-connect-card"><h2>发起连接</h2>'+select('连接方式',['设备 ID','地址连接','粘贴邀请','外部协议'])+'<label class="mac-label">连接目标<input data-home-target placeholder="设备 ID、地址或邀请内容" autocomplete="off"></label>'+button('home-connect','继续连接　→',true)+'</section>'+
      '<section class="mac-recent"><div class="mac-device-drawing" role="img" aria-label="保存的桌面电脑"><i></i><b></b><span></span></div><div class="mac-recent-copy"><div class="mac-k">最近使用的设备</div><h2>工作室 Mac mini</h2><p class="mac-address">studio.local</p>'+buttons(link('connect','连接资料　→'),link('transfer','文件传输　→'))+'</div></section></div>'+
      '<section class="mac-registry"><div class="mac-band-title"><h2>设备目录</h2>'+link('discovery','发现附近设备　→')+'</div>'+table+'</section><nav class="mac-shortcuts" aria-label="工作区操作">'+row('sharing','⇡','共享此 Mac','检查共享与系统权限')+row('viewer','▣','远程桌面','查看演示会话')+row('wall','▦','屏幕墙','逐台核对观看授权')+'</nav>';
  }
  function remoteDocument(){
    return '<div class="mac-document"><div class="mac-documentbar">预览　/　版式校样.pdf</div><div class="mac-documentpage"><small>图稿校对</small><strong>版式校样</strong><div class="mac-proofbars" aria-hidden="true"><i></i><i></i><i></i><i></i></div><span>页面 1 / 1</span></div></div>';
  }
  function connect() {
    const m=state.method;
    const items={
      '设备 ID': input('设备 ID',esc(state.target||'482 710 365'),'id="target" required pattern="[0-9 ]+"')+input('验证码或固定密码','','placeholder="由对方提供" type="password" autocomplete="off"'),
      '地址连接':input('目标主机',esc(state.target||'studio.local'),'id="target" required')+input('端口','5908','type="number" min="1" max="65535"')+input('配对码','','type="password" placeholder="留空时可能需要现场确认"'),
      '粘贴邀请':field('邀请内容','<textarea id="target" rows="3" required placeholder="粘贴 QuietDesk 连接信息">'+esc(state.target||'')+'</textarea>'),
      '外部协议':select('协议',['RDP','VNC','SSH'])+input('目标主机',esc(state.target||'studio.example.invalid'),'id="target" required')+input('端口（可选）','','type="number" min="1" max="65535"')
    };
    return '<div class="mac-grid">'+panel('连接资料','<form id="connect-form">'+field('连接方式','<select id="method">'+['设备 ID','地址连接','粘贴邀请','外部协议'].map(t=>'<option '+(m===t?'selected':'')+'>'+t+'</option>').join('')+'</select>')+items[m]+buttons('<button class="mac-btn primary" type="submit">'+(m==='外部协议'?'预览系统交接':'发起演示请求')+'</button>',link('devices','取消'))+'</form>'+hint(state.feedback.connect)+
      (state.feedback.connect?.includes('现场')?buttons(button('allow-demo','模拟对方批准'),button('deny-demo','模拟对方拒绝')):''))+
      panel('连接前检查',info([['目标身份','等待核对'],['线路','建立连接时确定'],['输入权限','单独批准']])+row('recovery','⌁','连接遇到问题','凭据、主机状态和重试')+row('routes','⌁','测试线路质量','对比直连与中继'))+'</div>';
  }
  function viewer(){
    const hidden=['重连中','组织会话已锁定','已断开'].includes(state.session);
    const buttonsForState=state.session==='已断开'?link('connect','重新连接',true):state.session==='正在控制'?button('release','释放控制',true):hidden?link('recovery','查看恢复步骤',true):button('request-control','申请键鼠控制',true);
    return '<section class="mac-panel"><div class="mac-k">'+esc(state.device)+' &nbsp; / &nbsp; 远端画面样例</div><div class="mac-screen '+(hidden?'hidden-screen':'')+'">'+(hidden?'':remoteDocument())+'<span class="screen-id">'+esc(state.session)+'</span></div>'+buttons(buttonsForState,state.session==='等待主机批准'?button('allow-control','模拟主机批准'):'',link('quality','画质'),link('display','显示器'),link('chat','聊天与截图'),button('disconnect','断开'))+'</section><div class="mac-split mac-lower">'+panel('状态样例',buttons(button('view-only','仅观看'),button('retry','重连中'),button('locked','组织空闲锁定')))+panel('当前通道',info([['输入归属',state.session==='正在控制'?'本机控制':'输入已暂停'],['释放快捷键','⌃ ⌥ Esc']]))+'</div>';
  }
  function sharing(){
    return '<div class="mac-grid">'+panel('本机身份','<div class="mac-key">工作室 MacBook</div><div class="mac-readout">482 710 365</div>'+info([['桌面共享',state.sharing?'已开启（样例）':'已关闭'],['屏幕录制','已生效（样例）'],['辅助功能','等待重新检测']])+buttons(button('share',state.sharing?'停止演示共享':'开启演示共享',true),link('permissions','权限指引')))+panel('访问范围',row('incoming','◎','来访审批','个人、组织、屏幕墙和演示')+row('browser','▣','浏览器邀请','核对可信来源与指纹')+row('trust','⌘','配对码与信任','二维码、旧码和已信任设备')+row('hostfiles','▱','共享文件夹','设置目录范围'))+'</div>';
  }
  function transfer(){
    const files=[['版式校样.pdf','2.4 MB'],['Studio 色板.ase','16 KB']];
    const table=(items,side)=>'<table class="mac-file"><tr><th>文件名称</th><th>大小</th></tr>'+items.map(([name,size])=>'<tr><td><label><input type="checkbox" data-file="'+side+'" value="'+name+'"> '+name+'</label></td><td>'+size+'</td></tr>').join('')+'</table>';
    return '<div class="mac-split">'+panel('本机 · Studio',table(files,'local'))+panel('远端 · Downloads',table([['会话说明.txt','4 KB'],...state.fileList.map(x=>[x,'样例'])],'remote'))+'</div><div class="mac-panel mac-lower"><h2>传输队列</h2>'+buttons(button('send','发送所选项目 →',true),button('receive','← 接收所选项目'),button('cancel-file','取消任务'),link('history','历史与恢复'))+hint(state.files)+'</div>';
  }
  function routes(){
    const ran=state.benchmark==='已有样例结果';
    return '<div class="mac-grid">'+panel('候选线路',select('目标设备',['工作室 Mac mini','排版工作站'])+info([['局域网直连',ran?'UDP · 12 ms':'等待采样'],['工作室中继',ran?'TCP · 38 ms':'等待采样'],['中继 TCP 的 UDP 丢包率','—']])+buttons(button('run-test','运行演示实测',true),button('stop-test','停止'))+hint(state.benchmark))+
    panel('诊断档案',row('traffic','⌁','连接诊断报告','分路径流量与分段画质')+row('lines','◎','账号线路','公共节点和个人线路')+row('proxy','⇄','出站代理','范围、协议和必经策略'))+'</div>';
  }
  function wall(){
    return '<div class="mac-split">'+panel('工作室 Mac mini','<div class="wall-preview" aria-label="已批准的样例画面"><span>预览　/　版式校样.pdf</span></div><p>已现场批准 · 仅观看</p>'+link('viewer','打开会话'))+panel('排版工作站','<div class="wall-preview off">'+(state.wall?'请求已送达':'等待现场同意')+'</div><p>批准前隐藏缩略图。</p>'+button('wall','重新请求'))+'</div>';
  }
  function presentation(){
    const active=state.room==='演示中',full=state.seats>=4;
    return '<div class="mac-grid">'+panel('主持人控制台',select('共享显示器',['主显示器','外接显示器'])+info([['房间状态',state.room],['已批准观看',state.seats+' / 4']])+buttons(active?button('end-room','结束演示'):button('start-room','发起只读演示',true),active&&!full?button('seat','模拟现场批准一名观看者'):''))+
      panel('参与者',active&&state.seats?info(Array.from({length:state.seats},(_,i)=>['演示观看者 '+(i+1),'仅观看']))+button('remove-seat','移出一名参与者'):'<p>尚无已批准的观看者。</p>')+'</div>';
  }
  function qr(){
    const labels=['局域网 · 192.0.2.18','官方 Tailscale · 100.64.0.12','自建网络 · 100.64.0.18'];
    return '<div class="mac-grid">'+panel('选择连接地址',field('线路','<select id="qr-route">'+labels.map((v,i)=>'<option '+(i===state.inviteRoute?'selected':'')+'>'+v+'</option>').join('')+'</select>')+info([['所选地址',labels[state.inviteRoute].split(' · ')[1]],['监听端口','5908']]))+panel('移动设备扫描','<img src="media/sample-qr.png" width="165" height="165" alt="离线说明用二维码"><p>此码只包含 QuietDesk 离线演示说明。</p>')+'</div>';
  }
  function browserHost(){
    const stage=state.browserPhase,live=stage==='已批准观看';
    const permissions=['键鼠持续控制','一次点击','系统声音','切换显示器','文件传输','会话聊天','剪贴板文本'];
    let commands;
    if(stage==='尚未邀请')commands=button('make-browser','创建本次邀请',true);
    else if(stage==='等待配对')commands=buttons(button('pair-browser','模拟浏览器已核对指纹',true),button('end-browser','取消邀请'));
    else if(!live)commands=buttons(button('view-browser','批准观看',true),button('end-browser','拒绝会话'));
    else commands=button('end-browser','结束网页会话');
    return '<div class="mac-grid">'+panel('主机侧邀请',input('可信控制器来源','https://viewer.example.invalid')+info([['主机角色','个人设备'],['邀请有效期','5 分钟'],['状态',stage]])+commands+hint(state.feedback.browser))+
      panel('本次会话授权',live?permissions.map((label,i)=>'<div class="mac-listrow"><span><strong>'+label+'</strong><small>'+(state.browserGrant.has(i)?'本次已允许（样例）':'尚未允许')+'</small></span><span class="mac-end">'+button('grant-'+i,state.browserGrant.has(i)?'撤销':'批准')+'</span></div>').join(''):'<p>浏览器配对并通过本机观看审核后，本机可按请求逐项批准或撤回权限。</p>')+'</div>';
  }
  function notes(){
    const open=state.note==='已手动打开';
    return '<div class="mac-grid">'+panel('收件箱',info([['来源','排版工作站'],['授权','本次普通设备 ID 会话'],['状态',state.note],['最长保留','7 天']])+(open?'<blockquote>校样已放入交付文件夹，请核对最后一页。</blockquote>':'')+buttons(state.note==='待手动接收'?button('open-note','接收留言',true):'',state.note==='待手动接收'?button('withdraw','取消这条留言'):'',open?button('delete-note','删除双方服务器记录'):'',button('reset-note','重置样例'))) +
      panel('发件箱 · 另一场已获授权的会话',state.sentNote?'<p>已投递一条演示留言，等待对方手动接收。</p>'+button('cancel-out','取消发出的留言'):state.feedback.notes==='授权已撤回'?'<p>此样例会话的留言授权已撤回。</p>':field('留言正文','<textarea id="note-draft" rows="4" placeholder="输入本次会话的一条留言"></textarea>')+buttons(button('send-note','投递至此设备',true),button('revoke-note','撤销授权'))+hint(state.feedback.notes))+'</div>';
  }
  function generic(item){
    const renderField=(spec,i)=>{
      const id=route+'-'+i, [name,choices]=spec.split('|');
      let control;
      if(choices) control='<select data-field="'+id+'">'+choices.split(',').map(x=>'<option>'+x+'</option>').join('')+'</select>';
      else if(spec.endsWith('?')) return '<label class="mac-check"><input data-field="'+id+'" type="checkbox">'+spec.slice(0,-1)+'</label>';
      else {const i=spec.indexOf('=');return field(spec.slice(0,i),'<input data-field="'+id+'" value="'+esc(spec.slice(i+1))+'">')}
      return field(name,control);
    };
    const peers=Object.entries(views).filter(([id,o])=>id!==route&&o.section===item.section);
    const related=peers.slice(0,4).map(([id,o])=>row(id,symbols[o.section],o.title,'打开工作面板')).join('');
    const choices=item.actions.map((s,i)=>button('generic-'+i,s.split('|')[0],i===0));
    return '<div class="mac-grid">'+panel('操作面板','<p>'+item.detail+'</p>'+item.fields.map(renderField).join('')+buttons(...choices)+hint(state.feedback[route]))+
      panel(sections[item.section][0],related)+'</div>';
  }
  const custom={devices,connect,viewer,sharing,transfer,routes,wall,notes,presentation,qr,browser:browserHost};
  function draw(){
    route=location.hash.slice(1)||'devices';
    if(!Object.hasOwn(views,route))route='devices';
    const item=views[route],group=item.section;
    nav.innerHTML=Object.entries(sections).map(([k,[t]])=>'<a href="#'+first[k]+'" '+(k===group?'aria-current="page"':'')+'><i>'+symbols[k]+'</i>'+t+'</a>').join('');
    const tabs='<nav class="mac-tabs" aria-label="功能面板">'+Object.entries(views).filter(([,v])=>v.section===group).map(([k,v])=>'<a class="mac-taglink" href="#'+k+'" '+(route===k?'aria-current="page"':'')+'>'+v.title+'</a>').join('')+'</nav>';
    const panelContent=custom[route]?custom[route]():generic(item);
    if(route==='devices') {
      scene.innerHTML=head(item)+panelContent+'<div class="mac-more"><h2>更多设备操作</h2>'+tabs+'</div>';
    } else {
      scene.innerHTML=head(item)+'<div class="mac-workspace">'+tabs+'<div class="mac-content">'+panelContent+'</div></div>';
    }
    scene.querySelectorAll('[data-field]').forEach(el=>{const key=el.dataset.field;if(saved.has(key)){if(el.type==='checkbox')el.checked=saved.get(key);else el.value=saved.get(key)}});
    document.title=item.title+' · macOS · QuietDesk';
  }
  scene.addEventListener('change',e=>{
    const el=e.target;
    if(el.dataset.field)saved.set(el.dataset.field,el.type==='checkbox'?el.checked:el.value);
    if(el.id==='qr-route'){state.inviteRoute=el.selectedIndex;draw()}
    if(el.id==='method'){state.method=el.value;state.target='';state.feedback.connect='';draw()}
  });
  scene.addEventListener('submit',e=>{
    e.preventDefault();
    state.target=scene.querySelector('#target').value.trim();
    if(state.method==='设备 ID'&&!/^\d{9}$/.test(state.target.replaceAll(' ','')))state.feedback.connect='请填写九位设备 ID。';
    else state.feedback.connect=state.method==='外部协议'?'已准备系统客户端交接预览。':'等待共享端现场同意。';
    draw();
  });
  scene.addEventListener('click',e=>{
    const b=e.target.closest('button[data-action]');if(!b)return;
    const a=b.dataset.action;
    if(a.startsWith('generic-'))state.feedback[route]=views[route].actions[Number(a.slice(8))].split('|')[1];
    else if(a.startsWith('grant-')){const i=Number(a.slice(6));if(state.browserGrant.has(i))state.browserGrant.delete(i);else state.browserGrant.add(i)}
    else switch(a){
      case 'start-room':state.room='演示中';state.seats=0;break;
      case 'end-room':state.room='已关闭';state.seats=0;break;
      case 'seat':state.seats++;break;
      case 'remove-seat':state.seats--;break;
      case 'make-browser':state.browserPhase='等待配对';state.feedback.browser='请使用可信控制器核对本次指纹。';break;
      case 'pair-browser':state.browserPhase='等待本机批准观看';state.feedback.browser='已核对演示指纹，等待现场同意。';break;
      case 'view-browser':state.browserPhase='已批准观看';state.feedback.browser='观看已获准；其余本次权限逐项管理。';break;
      case 'end-browser':state.browserPhase='尚未邀请';state.browserGrant.clear();state.feedback.browser='本次邀请和权限已清除。';break;
      case 'home-connect':state.method=scene.querySelector('select').value;state.target=scene.querySelector('[data-home-target]').value.trim();state.feedback.connect='';location.hash='connect';return;
      case 'allow-demo':state.session='仅观看';state.feedback.connect='';location.hash='viewer';return;
      case 'deny-demo':state.feedback.connect='对方已拒绝，本次连接结束。';break;
      case 'release':case 'view-only':state.session='仅观看';break;
      case 'request-control':state.session='等待主机批准';break;
      case 'allow-control':state.session='正在控制';break;
      case 'disconnect':state.session='已断开';break;
      case 'retry':state.session='重连中';break;
      case 'locked':state.session='组织会话已锁定';break;
      case 'share':state.sharing=!state.sharing;break;
      case 'wall':state.wall=true;break;
      case 'run-test':state.benchmark='已有样例结果';break;
      case 'stop-test':state.benchmark='已停止演示采样';break;
      case 'send':case 'receive': {
        const picked=[...scene.querySelectorAll('input[data-file="'+(a==='send'?'local':'remote')+'"]:checked')].map(el=>el.value);
        state.files=picked.length?'演示队列 · '+picked.join('、')+' · 等待接收':'请先在'+(a==='send'?'本机':'远端')+'栏勾选项目。';
        break;
      }
      case 'cancel-file':state.files='任务已取消';break;
      case 'open-note':state.note='已手动打开';break;
      case 'reset-note':state.note='待手动接收';state.sentNote=false;state.feedback.notes='';break;
      case 'delete-note':state.note='双方记录已删除';break;
      case 'cancel-out':case 'revoke-note':state.sentNote=false;state.feedback.notes='授权已撤回';break;
      case 'withdraw':state.note='已撤回';break;
      case 'send-note': {
        const draft=scene.querySelector('#note-draft').value.trim();
        state.sentNote=!!draft&&new TextEncoder().encode(draft).length<=2048;
        state.feedback.notes=state.sentNote?'已投递':draft?'正文超出 2048 字节。':'请先填写留言内容。';
        break;
      }
    }
    draw();
  });
  window.addEventListener('hashchange',()=>{draw();window.scrollTo(0,0)});draw();
})();
