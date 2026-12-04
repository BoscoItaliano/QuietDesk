(() => {
  'use strict';
  const root = document.getElementById('mobile-atlas');
  const platform = document.body.dataset.client;
  const android = platform.startsWith('android');
  const tablet = platform === 'ipad' || platform === 'android-tablet';
  const client = {iphone:'iPhone',ipad:'iPad',android:'Android 手机','android-tablet':'Android 平板'}[platform];
  document.body.classList.toggle('m-android', android);
  document.body.classList.toggle('m-tablet', tablet);
  const pages = window.DESIGN_MAP.filter(x => x.platform === platform);
  const byView = Object.fromEntries(pages.map(x => [x.view,x]));
  const state = {
    deviceFilter:'已保存', search:'', device:'Studio Mac', removed:false, tabletRole:android?'local':'remote', homeMethod:'设备 ID', targetID:'318 406 725', approval:'waiting', viewer:false,
    assist:'idle', share:'idle', host:'idle', hostViewer:false, camera:'idle', chat:false, messages:[], record:'idle', notes:'allowed',
    noteText:'', seenNote:false, filePath:false, fileJob:'', mode:'屏幕触控', scope:'账号控制面', proxy:{},
    path:'局域网直连', book:'conflict', mapping:'idle', folderFile:'', scan:'idle', wake:'idle', group:'设计工作室',
    login:'signed', confirmDevice:false, access:false, mouse:false, voice:false, sampleSettings:{}, detail:''
  };
  const names = {设备:'device',会话:'desktop',账号:'user',协助:'assist',设置:'sliders'};
  const groupLanding = {设备:'home',会话:'session',账号:'account',协助:'assist',设置:'settings'};
  const paths = {
    device:'<rect x="2" y="4" width="20" height="13" rx="2"/><path d="M8 21h8m-4-4v4"/>',
    desktop:'<rect x="2" y="4" width="20" height="14" rx="2"/><path d="M6 21h12M5 8h4"/>',
    scan:'<path d="M3 9V4h5m8 0h5v5M3 15v5h5m8 0h5v-5M5 12h14"/>',
    id:'<path d="M9 3 6 21m12-18-3 18M4 9h16M3 15h16"/>',
    plus:'<path d="M12 4v16M4 12h16"/>',
    user:'<circle cx="12" cy="7" r="4"/><path d="M4 21v-3a8 7 0 0116 0v3"/>',
    assist:'<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="4"/><path d="m5.5 5.5 3.7 3.7m5.6 5.6 3.7 3.7m0-13-3.7 3.7m-5.6 5.6-3.7 3.7"/>',
    sliders:'<path d="M3 6h4m4 0h10M3 17h10m4 0h4"/><circle cx="9" cy="6" r="2"/><circle cx="15" cy="17" r="2"/>',
    share:'<rect x="5" y="2" width="14" height="20" rx="3"/><path d="M9 11l3-3 3 3m-3-3v7"/>',
    folder:'<path d="M2 6h7l2 2h11v11H2z"/>', arrow:'<path d="M4 12h15m-6-6 6 6-6 6"/>',
    link:'<path d="m9 15 6-6m-5-2 3-3a4 4 0 015 6l-3 3M9 11l-3 3a4 4 0 005 6l3-3"/>',
    globe:'<circle cx="12" cy="12" r="9"/><ellipse cx="12" cy="12" rx="4" ry="9"/><path d="M3 12h18"/>',
    lock:'<rect x="5" y="10" width="14" height="11" rx="2"/><path d="M8 10V7a4 4 0 018 0v3"/>',
    keyboard:'<rect x="2" y="5" width="20" height="14" rx="2"/><path d="M6 9h1m3 0h1m3 0h1m3 0h1M6 12h1m3 0h1m3 0h1m-6 4h7"/>',
    camera:'<path d="M3 7h4l2-3h6l2 3h4v13H3z"/><circle cx="12" cy="13" r="4"/>',
    message:'<path d="M3 3h18v14H9l-5 4v-4H3z"/><path d="M7 8h10m-10 4h7"/>'
  };
  const esc = value => String(value).replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  const icon = name => '<span class="m-glyph" aria-hidden="true"><svg viewBox="0 0 24 24">'+(paths[name] || paths.arrow)+'</svg></span>';
  const brand = '<span class="m-wordmark">Quiet<strong>Desk</strong></span>';
  const link = (id,title,primary=false) => '<a class="'+(primary?'m-primary':'m-button')+'" href="#'+id+'">'+title+'</a>';
  const btn = (label,action,primary=false,disabled=false) => '<button type="button" class="'+(primary?'m-primary':'m-button')+'" data-act="'+action+'" '+(disabled?'disabled':'')+'>'+esc(label)+'</button>';
  const buttons = (...items) => '<div class="m-actions">'+items.join('')+'</div>';
  const section = (label,id='',more='更多') => '<div class="m-section-title"><h3>'+label+'</h3>'+(id?'<a href="#'+id+'">'+more+' ↗</a>':'')+'</div>';
  const row = (id,title,desc='',symbol='arrow') => '<a class="m-oneline" href="#'+id+'">'+icon(symbol)+'<span><strong>'+esc(title)+'</strong><small>'+esc(desc)+'</small></span><span class="m-arrow" aria-hidden="true">›</span></a>';
  const info = text => '<div class="m-info">'+text+'</div>';
  const kv = (k,v) => '<div class="m-keyvalue"><b>'+k+'</b><span>'+v+'</span></div>';
  const help = t => '<p class="m-help">'+t+'</p>';
  const wrap = (...fields) => '<div class="m-form">'+fields.join('')+'</div>';
  const field = (label,id,placeholder='',type='text',value='') => '<label class="m-field">'+label+'<input id="'+id+'" type="'+type+'" value="'+esc(value)+'" placeholder="'+esc(placeholder)+'" autocomplete="off"></label>';
  const select = (label,id,options) => '<label class="m-field">'+label+'<select id="'+id+'">'+options.map(t=>'<option>'+esc(t)+'</option>').join('')+'</select></label>';
  const toggle = (label,id,defaultValue=false) => '<label class="m-switch">'+label+'<input data-toggle="'+id+'" type="checkbox" '+((state.sampleSettings[id] ?? defaultValue)?'checked':'')+'></label>';
  const code = t => '<span class="m-code">'+esc(t)+'</span>';
  const navrow = (id,desc,ic) => row(id,byView[id].title,desc || '',ic);
  const rows = ids => ids.map(id=>navrow(id,'',names[byView[id].group])).join('');
  const choices = (values,selected,action) => '<div class="m-tabs">'+values.map((v,i)=>'<button type="button" data-act="'+action+'-'+i+'" aria-pressed="'+(v===selected)+'">'+esc(v)+'</button>').join('')+'</div>';
  const catalog = [
    {name:'Studio Mac',os:'macOS',address:'studio.local',type:'desktop',group:'设计工作室'},
    {name:'剪辑工作站',os:'Windows',address:'edit.local',type:'device',group:'后期制作'},
    {name:'实验室电脑',os:'Linux',address:'lab.local',type:'desktop',group:'测试'}
  ];
  const deviceNames = catalog.map(d=>d.name);
  const screenOf = () => byView[location.hash.slice(1)] || byView.home;
  const selectedDevice = () => catalog.find(d=>d.name===state.device) || {name:state.device,os:'已保存设备',address:'studio.local',type:'device',group:'本机记录'};
  const remote = (viewOnly=state.viewer) => '<div class="m-remote" aria-label="远程画面示例"><div class="m-remotebar"><strong>访达</strong><span>工作室 / 项目资料</span></div><div class="m-finder"><header>项目资料</header><div class="m-findercontent"><small>个人收藏<br>工作室<br>文稿</small><div><p>'+icon('folder')+' 装配说明.pdf</p><p>'+icon('folder')+' 工位参考图.png</p></div></div></div><span class="m-remote-mode">'+ (viewOnly?'仅观看':'已授权控制 · 示例')+'</span></div>';
  const deviceRow = (name,desc) => '<a class="m-oneline" href="#device" data-device="'+esc(name)+'">'+icon('device')+'<span><strong>'+esc(name)+'</strong><small>'+esc(desc)+'</small></span><span class="m-arrow">→</span></a>';
  const picker = id => '<select aria-label="选择设计场景" id="'+id+'">'+Object.keys(names).map(g=>'<optgroup label="'+g+'">'+pages.filter(p=>p.group===g).map(p=>'<option value="'+p.view+'" '+(p.view===screenOf().view?'selected':'')+'>'+p.title+'</option>').join('')+'</optgroup>').join('')+'</select>';
  function schematic(device,local=false){
    const shape=local?'phone':device.os==='macOS'?'mini':device.os==='Windows'?'tower':'screen';
    return '<figure class="m-schematic '+shape+'" aria-label="'+esc(device.name)+' 设备类型示意"><div class="m-dots"></div><span class="m-hardware">'+
      '<i class="m-hardware-screen"></i><i class="m-hardware-rear"></i><i class="m-hardware-base"></i></span>'+
      '<figcaption>'+esc(device.os)+'</figcaption></figure>';
  }
  function savedRows(){
    return catalog.filter(d=>d.name!==state.removed).map(d=>deviceRow(d.name,d.os+' · '+d.address)).join('');
  }
  function connectPanel(){
    const local=android&&state.homeMethod==='共享本机';
    const methods=android?['设备 ID','地址','共享本机']:['设备 ID','地址'];
    let form;
    if(local){
      form=kv('屏幕采集',state.host==='active'?'本次共享中':'等待系统确认')+
        kv('辅助功能输入',state.access?'服务已连接（示例）':'服务未连接')+buttons(link('host','管理本机共享',true));
    }else if(state.homeMethod==='地址'){
      form=field('目标主机','home-address','IP 地址或主机名','text',selectedDevice().address)+buttons(btn('填写配对信息','home-address',true),link('scan','扫描邀请'));
    }else{
      form='<label class="m-field">远端设备 ID<input id="home-id" type="text" inputmode="numeric" autocomplete="off" value="'+esc(state.targetID)+'"></label>'+buttons(btn('填写验证信息','home-id',true),link('scan','扫描邀请'));
    }
    return '<section class="m-connect">'+section('新建连接')+choices(methods,state.homeMethod,'home-method')+'<div class="m-connect-body">'+form+'</div></section>';
  }
  function compactHome(){
    return '<div class="m-homegrid"><div>'+connectPanel()+
      '<section class="m-own">'+section(android?'本机访问':'本机广播')+(android?row('host',state.host==='active'?'正在屏幕共享':'共享此 Android','系统录屏与键鼠权限','share'):row('share','共享 iPhone 屏幕','ReplayKit · 现场同意后仅观看','share'))+'</section></div>'+
      '<section class="m-records">'+section('已保存设备','devices','设备目录')+savedRows()+section('其他连接方式')+
      row('assist','临时协助','使用一次性协助码','assist')+'</section></div>';
  }
  function hardwareRecord(){
    const d=selectedDevice();
    return '<section class="m-record-overview"><div class="m-record-title"><p>'+esc(d.group)+'</p><h2>'+esc(d.name)+'</h2><span>'+esc(d.os)+' · 已保存</span></div>'+schematic(d)+'</section>'+
      '<div class="m-detail-grid"><div>'+section('连接资料')+kv('主机地址',esc(d.address))+kv('端口','5908')+kv('资料来源','本机记录')+'</div><div>'+section('操作')+
      buttons(btn('请求连接','pair',true),link('manual','编辑记录'),btn('发送局域网唤醒','wol'),btn('移除记录','remove-device'))+'</div></div>';
  }
  function libraryPane(){
    const listing=catalog.filter(d=>d.name!==state.removed);
    const local=android?'<div class="m-directory-title"><h2>主机</h2>'+icon('share')+'</div><button type="button" class="m-directory-item" data-role="local" aria-pressed="'+(state.tabletRole==='local')+'">'+icon('share')+'<span><strong>这台平板</strong><small>Android · 本机共享</small></span></button>':'';
    return '<aside class="m-directory">'+local+'<div class="m-directory-title"><h2>已保存设备</h2>'+icon('device')+'</div>'+listing.map(d=>'<button type="button" class="m-directory-item" data-choose="'+esc(d.name)+'" aria-pressed="'+(state.tabletRole==='remote'&&d.name===state.device)+'">'+icon(d.type)+'<span><strong>'+esc(d.name)+'</strong><small>'+d.os+' · '+esc(d.group)+'</small></span></button>').join('')+
      '<div class="m-directory-links">'+row('devices','查找设备','搜索附近与账号设备','globe')+row('id-connect','通过设备 ID 连接','','id')+row('scan','扫描邀请','','scan')+'</div></aside>';
  }
  function tabletHome(){
    if(android && state.tabletRole==='local'){
      const device={os:'Android',name:'本机平板'};
      return '<div class="m-tablet-dir">'+libraryPane()+'<div class="m-directory-detail"><section class="m-record-overview"><div class="m-record-title"><p>本机主机</p><h2>屏幕共享</h2><span>'+(state.host==='active'?'本次共享进行中':'当前共享已关闭')+'</span></div>'+schematic(device,true)+'</section><div class="m-detail-grid"><div>'+section('系统授权')+kv('屏幕采集',state.host==='active'?'本次已确认':'待系统录屏确认')+kv('无障碍输入',state.access?'服务已连接（样例）':'未连接')+'</div><div>'+section('本机操作')+buttons(btn(state.host==='active'?'停止本次共享':'请求系统录屏',state.host==='active'?'host-stop':'host-prompt',true),link('host','共享设置'),link('visitors','来访与名单'))+'</div></div><div class="m-own">'+row('id-connect','作为控制端连接远端','使用设备 ID 请求连接','id')+'</div></div></div>';
    }
    return '<div class="m-tablet-dir">'+libraryPane()+'<div class="m-directory-detail">'+hardwareRecord()+
      '<section class="m-own">'+(android?row('host','共享这台 Android 平板','系统录屏与无障碍输入授权','share'):row('share','共享这台 iPad 的屏幕','ReplayKit · 仅观看','share'))+'</section></div></div>';
  }
  function home(){return tablet?tabletHome():compactHome();}
  function devices(){
    let list = state.deviceFilter==='附近'?['Studio Mac']:state.deviceFilter==='账号'?['Studio Mac','剪辑工作站']:deviceNames;
    if(state.removed) list=list.filter(x=>x!==state.removed);
    list = list.filter(x=>x.toLowerCase().includes(state.search.toLowerCase()));
    return '<label class="m-field">查找设备<input class="m-search" id="search-dev" placeholder="设备名称或地址" value="'+esc(state.search)+'"></label>'+choices(['已保存','附近','账号'],state.deviceFilter,'filter')+'<div id="mobile-devices">'+(list.map(n=>deviceRow(n,state.deviceFilter==='附近'?'Bonjour / LAN · 可发现':state.deviceFilter==='账号'?'本账号 · 示例设备':'本机保存的连接资料')).join('')||info('没有匹配的设备。'))+'</div>'+buttons(link('manual','新建设备'),link('book','地址簿'));
  }
  const content = {
    home,devices,
    device:()=>hardwareRecord()+help('网络唤醒需要已记录的网卡信息。设备上线后可请求连接。'),
    'id-connect':()=>wrap(field('设备 ID','device-id','9 位数字','text',state.targetID),field('验证码或固定密码','id-secret','同账号可留空','password'))+info(state.login==='signed'?'示例账号已登录。本账号设备可直接请求，其他账号按对端策略验证。':'请先登录账号，再通过设备 ID 发起请求。')+buttons(btn('请求连接','id-request',true,state.login!=='signed'),link('login','账号登录')),
    manual:()=>wrap(field('设备备注','manual-name','例如工作室','text',state.device),field('主机地址','manual-host','IP 地址或主机名','text',state.homeAddress||selectedDevice().address),field('端口','manual-port','5908','number','5908'),field('配对码','manual-code','可选','password'),select('连接方式','manual-method',['直连','自动','自建中继']))+buttons(btn('保存并请求连接','manual-request',true),link('scan','从邀请填入')),
    scan:()=>'<div class="m-scan">'+icon('scan')+'<small>离线取景框示意</small></div>'+buttons(btn('预览识别邀请','scan-demo',true),btn('查看相机拒绝状态','scan-deny'))+(state.scan==='denied'?info('相机权限未开启。可粘贴邀请或手动填写连接。'):'')+wrap(field('邀请链接或内容','invite','请使用演示邀请'))+buttons(btn('预览邀请内容','parse-invite'),link('manual','手动填写')),
    approval:()=>state.approval==='denied'?info('对方已拒绝本次请求。')+buttons(btn('重新请求','pair',true),link('home','返回')):state.approval==='compare'?section('双方核对校验号')+code('483 · 261')+help('与对方屏幕显示的数字核对，确认匹配后继续。')+buttons(btn('校验号一致','match',true),btn('不一致，取消','cancel-pair')):section('等待对方确认')+kv('目标',esc(state.device))+kv('当前状态','请求已发出 · 示例')+buttons(btn('预览对端允许','compare',true),btn('预览对端拒绝','deny-pair'),btn('取消请求','cancel-pair')),
    session:()=>'<div class="m-session-columns"><div>'+remote()+buttons(btn(state.viewer?'恢复已授权控制':'切换为仅观看','view-mode'),btn('旋转预览','rotate'),btn('结束会话','end-session'))+'</div><div>'+section('会话工具')+rows(['input','display','grants','clipboard','chat','capture','collab','privacy','route'])+'</div></div>',
    input:()=>info(state.viewer?'当前为仅观看，输入工具已停用。':'控制示例已获键鼠授权。')+'<fieldset class="m-input-set" '+(state.viewer?'disabled':'')+'>'+choices(['屏幕触控','鼠标指针'],state.mode,'input-mode')+toggle(state.mode==='屏幕触控'?'显示虚拟鼠标':'显示鼠标按键','mouse')+section('电脑键盘')+'<div class="m-keytiles">'+['Esc','Tab','Ctrl','Alt','Shift','⌘ / Win','F1','↵'].map(k=>'<button data-key="'+k+'" '+(state.viewer?'disabled':'')+'>'+k+'</button>').join('')+'</div>'+wrap(field('远端输入法','remote-text','演示文字'))+buttons(btn('预览输入','send-ime',false,state.viewer))+section('游戏触屏键位')+wrap(field('按键配置','game-keys','W A S D','text','W A S D'))+buttons(btn('应用键位样式','keys-save',false,state.viewer),btn('恢复默认','keys-default'))+'</fieldset>',
    display:()=>wrap(select('远端显示器','display-monitor',['内建显示器','工作台外接屏']),select('最长边','edge',['1920 px','1280 px','2560 px','3840 px','原分辨率']),select('帧率','fps',['30 帧','60 帧']),select('画质','quality',['高清 · 8 Mbps','流畅 · 4 Mbps','超清 · 15 Mbps','原画 · 30 Mbps','自定义码率']),field('自定义码率 (Mbps)','mbps','8','number'),select('编码','codec',['H.264','HEVC']))+toggle('HEVC 4:4:4 真彩（能力可用时）','truecolor')+buttons(btn('预览画面设置','quality',true))+help('本页演示支持动态画质的主机；实际可选项取决于编解码协商。'),
    grants:()=>['观看画面|已允许','键鼠控制|'+(state.viewer?'本机仅观看':'已允许'),'发送／接收剪贴板|按方向协商','发送／接收文件|按方向协商','系统摘要|对端授权后可取','会话聊天|'+(state.chat?'示例双方已允许':'待双方同意'),'本地录制|需单独同意','电源操作|由主机策略决定'].map(x=>kv(...x.split('|'))).join('')+buttons(link('chat','查看聊天'),link('capture','查看录制')),
    privacy:()=>section('被控端效果')+toggle('被控端静音','mute')+toggle('隐私黑屏','black')+toggle('断开后自动锁屏','lock')+toggle('调暗内建显示器','dim')+section('远端操作')+wrap(select('系统动作','system-action',['上一空间','下一空间','调度中心／窗口总览','切换输入源','显示桌面','锁屏','重启','关机']))+buttons(btn('查看操作确认','power',false,state.viewer),btn('请求系统摘要','summary'))+section('安全输入')+wrap(field('远端密码','remote-secret','请勿输入真实密码','password'))+buttons(btn('预览键入密码','secure',false,state.viewer),btn('预览锁屏解锁请求','unlock',false,state.viewer)),
    chat:()=>info(state.chat?'示例双方已同意会话聊天。':'会话聊天需要双方明确同意。')+(state.chat?state.messages.map(m=>info(esc(m))).join('')+wrap(field('消息','chat-text','输入演示消息'))+buttons(btn('发送','chat-send',true),btn('撤销同意','chat-revoke')):buttons(btn('预览双方同意','chat-allow',true))),
    capture:()=>section('本机截图')+kv('示例主机','macOS · 当前显示器')+info((android?'':'iOS 17.4 及以上。')+'需有效截图与观看授权、匹配的新画面并手动选择保存位置。')+buttons(btn('预览保存位置','shot'))+section('本地 H.264 录制')+kv('录制状态',({idle:'未开始',pending:'等待对端同意',active:'正在录制 · 示例',done:'已停止 · 可导出',denied:'请求已拒绝'})[state.record])+buttons(...(state.record==='pending'?[btn('预览同意','record-on',true),btn('预览拒绝','record-deny'),btn('取消请求','record-cancel')]:state.record==='active'?[btn('停止录制','record-stop',true)]:[btn('申请录制','record-request',true),...(state.record==='done'?[btn('导出录制片段','export')]:[])])),
    collab:()=>remote()+section('同一画面上的批注')+toggle('启用画笔','ink')+buttons(btn('清除我的标注','ink-clear'))+section('音频')+toggle('接收对方语音','listen')+toggle('播放远端系统声音','systemaudio')+buttons(btn('试听按住说话状态','talk'))+help('对方需允许对应方向的音频。授权麦克风后需重新按住说话。'),
    clipboard:()=>wrap(field('发送到远端的文字','clip-text','输入演示文字'))+buttons(btn('发送文字','clip-send'),btn('预览发送本机剪贴板','clip-preview'),btn('拉取远端剪贴板','clip-pull'))+section('传输文件')+buttons(btn('选择演示文件','pick-send'),...(!android?[btn('从相册选择图片','pick-photo')]:[]),btn('预览接收请求','offer'))+info('主机分别决定两个传输方向。收到文件后选择接收或拒绝，再选择保存位置。'),
    route:()=>kv('目标',esc(state.device))+kv('当前示例路径',state.path)+kv('视频','H.264 · 1920 × 1080')+kv('往返时延','24 ms · 示例测量')+buttons(btn('预览网络中断','network-drop'),link('display','调整画质'))
  };
  Object.assign(content,{
    account:()=>info(state.login==='signed'?'林舟 · studio.example（演示账号）':'当前未登录')+buttons(link('login',state.login==='signed'?'服务器与登录方式':'登录账号',true))+(state.login==='signed'?section('账号空间')+rows(['book','team','wake','files','notes','assist','lines'])+section('账号设备')+deviceRow('Studio Mac','本账号 · 在线示例')+buttons(btn('重命名账号设备','account-rename'),btn('移除账号设备','account-remove'),btn('确认其他设备登录','enroll'),btn('网页管理入口','web'),btn('退出登录','logout')):''),
    login:()=>wrap(field('服务器','origin','https://studio.example','text','https://studio.example'),field('账号','account-name','演示账号'),field('密码','login-password','请勿输入真实密码','password'),field('两步验证码或恢复码','otp','仅在账号启用时填写'))+buttons(btn('查看服务器指纹','pin',true),btn('使用设备码','device-code'),btn('扫码登录预览','enroll'),btn('清除服务器配置','clear-server'))+help('新服务器或证书变化时先核对指纹，再决定是否信任。'),
    book:()=>wrap(field('设备备注','alias','工作间','text',state.device),field('分组','group','设计工作室','text',state.group),field('标签','tags','例如 视频、工作室'))+toggle('置顶此设备','pin-device')+buttons(btn('保存资料','book-save',true),btn('新建分组','group-new'))+(state.book==='conflict'?section('待处理的同步冲突')+kv('本机草稿','Studio Mac · 设计工作室')+kv('服务器资料','Studio Mac · 剪辑组')+buttons(btn('采用服务器','book-server'),btn('覆盖服务器','book-local'),btn('合并我的修改','book-save')):info('本页示例资料已更新。')),
    team:()=>wrap(select('团队空间','team-space',['设计工作室','测试团队']))+section('获准访问的设备')+deviceRow('Studio Mac','查看团队授权范围')+buttons(btn('确认本机加入团队','team-join'))+info('目录随组织授权刷新，移出组织后回到账号设备列表。'),
    wake:()=>kv('待唤醒设备','剪辑工作站 · 离线')+wrap(select('目标站点','wake-site',['工作室','未分配']),select('同站点代发代理','wake-agent',['已授权的 Mac 代理','未选择']),field('目标网卡 MAC','wake-mac','示例网卡地址'))+buttons(btn('保存站点／登记','wake-register'))+section('唤醒任务')+info(state.wake==='waiting'?'请求已提交，等待代理执行；待目标上线。':state.wake==='cancelled'?'已取消等待。':'尚未发起唤醒。')+buttons(btn(state.wake==='waiting'?'取消等待':'请求唤醒',state.wake==='waiting'?'wake-cancel':'wake-request',true),btn('刷新任务','wake-refresh')),
    files:()=>kv('示例目标',esc(state.device))+kv('当前位置',state.filePath?'/共享目录/工作室':'可访问的目录')+section('浏览文件')+(state.filePath?buttons(btn('↑ 上一级','files-parent'))+kv('装配说明.pdf','248 KB · 示例')+buttons(btn('下载示例文件','files-down'),btn('上传示例文件','files-up')):buttons(btn('打开「工作室」','files-open',true)))+(state.fileJob?info(state.fileJob)+buttons(btn('取消传输','files-cancel'),btn('预览完成后导出','files-export')):'')+help('目录和上传按钮取决于实际会话与授权根目录。'),
    notes:()=>info('接收方在普通设备 ID 会话中单独授权，成功结束后可向指定设备投递一条留言。最多保留 7 天。')+kv('目标设备','Studio Mac · 318 406 725')+
      (state.notes==='allowed'?wrap(field('留言内容','note','输入本次会话的演示留言'))+buttons(btn('投递到此设备','note-send',true),btn('撤销授权','note-revoke')):state.notes==='pending'?kv('状态','等待指定设备手动打开')+buttons(btn('预览接收方手动打开','note-open',true),btn('取消留言','note-revoke')):state.notes==='read'?info(esc(state.noteText))+buttons(btn('删除双方服务器记录','note-revoke')):info('此会话留言已撤销或记录已删除。')),
    assist:()=>section('协助他人')+wrap(field('一次性协助码','assist-code','16 位协助码'))+buttons(btn('领取示例邀请','assist-claim',true),btn('生成示例邀请','assist-create'))+
      (state.assist==='waiting'?info('等待受助方在现场确认范围。')+code('DEMO 72AJ 8KPM XY48')+buttons(btn('预览允许观看','assist-view'),btn('预览已获键鼠控制','assist-control'),btn('取消邀请','assist-end')):['view','control'].includes(state.assist)?remote(state.assist==='view')+info(state.assist==='view'?'技术员仅观看。输入能力取决于受助设备与现场授权。':'已获受助方现场键鼠授权。')+buttons(...(state.assist==='control'?[btn('预览远程键盘','assist-key')]:[]),btn('结束临时协助','assist-end')):'')+section('请求协助')+(android?buttons(btn('共享本机屏幕 · 现场确认','personal-assist')):navrow('share','ReplayKit · 仅观看','share'))+navrow('camera','使用后置镜头协作','camera'),
    share:()=>section('通过系统广播共享屏幕')+kv('接收方','技术员 · 林舟')+kv('共享范围','本机屏幕 · 仅观看')+
      (state.share==='idle'?wrap(field('协助码','share-code','输入或扫描技术员的协助码'))+buttons(btn('预览收到邀请','share-invite',true),btn('生成协助码','share-create')):state.share==='invite'?info('确认技术员身份后，授权本次仅观看。')+buttons(btn('同意仅观看','share-arm',true),btn('拒绝','share-stop')):state.share==='armed'?info('已同意邀请。下一步需要在系统广播面板亲自确认。')+buttons(btn('预览系统广播面板','share-panel',true),btn('结束共享','share-stop')):info('示例广播进行中。可从控制中心或系统录屏指示停止。')+buttons(btn('结束广播','share-stop',true))),
    host:()=>kv('共享服务',state.host==='active'?'屏幕共享中 · 示例':'未共享')+kv('远端控制',state.access?'已连接无障碍服务 · 模拟':'无障碍服务未连接')+buttons(btn(state.host==='active'?'停止屏幕共享':'请求系统录屏',state.host==='active'?'host-stop':'host-prompt',true),btn('检查控制权限','accessibility'))+toggle('下次共享时允许播放捕获的系统声音','host-audio')+section('来访与连接')+navrow('host-policy','验证码、固定密码与受信设备','lock')+navrow('visitors','黑白名单和访问历史','user')+
      (state.host==='active' && !state.hostViewer?section('等待访问者')+buttons(btn('预览普通 ID 访问者已获准','host-visitor')):state.hostViewer?section('普通 ID 会话 · 示例')+buttons(btn('断开访问者','host-disconnect'),btn('允许本次系统摘要','host-summary'),btn('处理录制请求','host-record'),btn('单独授权会后留言','host-note'),link('chat','会话聊天')):'')+buttons(btn('预览离线邀请与配对码','host-invite')),
    'host-policy':()=>code('318 406 725')+kv('验证码','••••••')+buttons(btn('显示示例验证码','show-code'),btn('刷新验证码','rotate-code'))+
      wrap(select('谁可连接','host-policy',['验证后仍需本机确认','其他人凭 ID ＋ 验证码','仅同账号','全部禁止']),select('验证方式','host-verify',['仅临时验证码','仅固定密码','两者皆可']),select('验证码形态','host-style',['6 位数字','6 位字母数字','8 位字母数字']),select('验证码更新','host-rotate',['手动','每次会话后','每小时','每 12 小时','每天']),field('更新固定密码','fixed','由账号策略决定','password'))+toggle('允许本账号直接连接','account-direct')+toggle('每次仍需本机确认','account-confirm')+buttons(btn('预览保存策略','host-policy-save'),btn('管理受信设备','trust'),btn('管理传统配对','legacy'),link('visitors','名单与来访')),
    visitors:()=>wrap(select('名单模式','list-mode',['关闭','黑名单','白名单']),select('条目类型','list-kind',['设备 ID','账号 ID']),field('身份','visitor-id','输入示例 ID'))+buttons(btn('添加示例条目','visitor-add'))+section('最近来访')+kv('工作室终端','待确认 · 示例')+buttons(btn('查看来访详情','visitor-review'),btn('预览举报原因','visitor-report')),
    camera:()=>wrap(select('后置镜头','lens',['后置广角 · 示例']))+(state.camera==='idle'?info('已收到技术员邀请。确认后才开始共享后置摄像头。')+buttons(btn('同意并预览摄像共享','camera-start',true),btn('拒绝邀请','camera-deny')):'<div class="m-camera-art"><b>'+ (state.camera==='frozen'?'已冻结 · 标注平面':'实时画面示意')+'</b></div>'+buttons(btn(state.camera==='frozen'?'恢复实时画面':'冻结画面供标注','camera-freeze'),btn('结束摄像协助','camera-stop'))+toggle('允许双向语音','camvoice')+buttons(btn('预览按住说话','talk'))),
    settings:()=>section('网络')+rows(['lines','tailnet','relay','proxy','mapping'])+section('应用')+navrow('account','服务器与账号','user')+wrap(select('界面语言','language',['跟随系统','简体中文','English']))+rows(['diagnostic','update']),
    lines:()=>kv('当前策略','公共网络 · 示例')+wrap(select('公共节点模式','line-mode',['自动（双端择优）','固定节点']),select('固定公共节点','line-node',['公共节点 A','公共节点 B']))+buttons(btn('应用模式','line-apply'),btn('恢复服务默认','line-default'),btn('预览管理员锁定','line-lock'))+section('个人线路')+kv('工作室线路','等待网页登录')+buttons(btn('预览网页登录','line-login'),btn('关闭到期提醒','notice-hide')),
    tailnet:()=>section('官方 Tailscale')+toggle('启用官方节点','tail-official')+buttons(btn('预览网页登录','tail-login'),btn('退出官方节点','tail-off'))+section('自建 Headscale')+wrap(field('控制面地址','tail-url','https://headscale.example'))+toggle('启用自建节点','tail-custom')+buttons(btn('保存并预览登录','tail-login'))+section('组网设备')+navrow('manual','工作室节点 · 填入组网地址','globe'),
    relay:()=>wrap(field('节点名称','relay-name','工作室中继'),field('TLS 地址','relay-url','tls://relay.example:443'),field('接入密钥','relay-key','仅作界面演示','password'),select('UDP 直连打洞','relay-udp',['自动','关闭']),field('证书／SHA-256 指纹','relay-pin','核对后保存'))+buttons(btn('探测证书预览','pin-relay'),btn('测速验活','relay-test'),btn('保存节点','relay-save',true),btn('删除节点','relay-delete'))+info('域名节点可使用系统根证书。自签节点需核对叶证书。'),
    proxy:()=>choices(['账号控制面','应用中继','设备直连'],state.scope,'proxy-scope')+wrap(select('线路','proxy-type',['使用原有线路','必经 HTTP CONNECT','必经 SOCKS5']),field('代理主机','proxy-host','proxy.example'),field('端口','proxy-port','1080','number'),field('代理用户名（可选）','proxy-user',''),field('代理密码（可选）','proxy-secret','','password'))+info(state.proxy[state.scope]||'此范围可独立配置。启用强制代理后，失败将阻止本范围连接。')+buttons(btn('保存当前范围','proxy-save',true)),
    mapping:()=>wrap(select('远端设备','map-device',['Studio Mac']),field('本地端口','local-port','0 表示自动分配','number','0'),field('远端目标','remote-host','127.0.0.1','text','127.0.0.1'),field('远端端口','remote-port','示例服务端口','number','8080'))+
      kv('规则状态',({idle:'未启动',waiting:'等待对端确认',ready:'127.0.0.1:51420 · 示例',denied:'对端已拒绝'})[state.mapping])+buttons(...(state.mapping==='waiting'?[btn('预览对端批准','map-approve',true),btn('预览拒绝','map-deny'),btn('取消','map-stop')]:state.mapping==='ready'?[btn('停止映射','map-stop')]:[btn('请求启动','map-request',true),btn('删除示例规则','map-remove')])),
    diagnostic:()=>section('脱敏报告预览')+kv('客户端',client)+kv('采集状态','离线示例')+kv('路径事件','网络切换 · 超时')+kv('会话标识','已脱敏')+buttons(btn('预览导出报告','export',true),btn('取消导出','cancel-export')),
    update:()=>kv('当前客户端',client)+kv('更新源','签名更新清单')+toggle('空闲时每日检查','update-auto')+buttons(btn('预览检查更新','update-check',true))+info(android?'Android 更新可查看包信息，确认后进入系统安装流程。':'iOS 更新可查看签名清单和最低系统要求，并跳转下载 IPA。安装由用户完成。')
  });
  const heading = {home:platform==='android-tablet'?'设备工作区':tablet?'设备目录':android?'连接与共享':'连接设备',devices:'设备目录',device:'设备资料',session:'远程桌面'};
  function navItem(id,label,symbol,current){
    return '<a href="#'+id+'" '+(current?'aria-current="page"':'')+'>'+icon(symbol)+'<span>'+label+'</span></a>';
  }
  function render() {
    const p=screenOf(), v=p.view;
    const navItems=[['home','设备','device','设备'],['session','会话','desktop','会话'],['assist','协助','assist','协助'],['account','账号','user','账号'],['settings','设置','sliders','设置']];
    const nav=navItems.map(([id,label,symbol,group])=>navItem(id,label,symbol,p.group===group)).join('');
    const parent = groupLanding[p.group]===v?'home':groupLanding[p.group];
    const title=heading[v]||p.title;
    const headerAction=v==='home'?link('manual','添加设备'):v==='session'?link('grants','会话授权'):'';
    root.innerHTML='<header class="m-apphead"><a href="#home" aria-label="QuietDesk 移动工作区">'+brand+'</a><span class="m-platform">'+client+'</span><nav class="m-topnav" aria-label="工作区导航">'+nav+'</nav><button type="button" class="m-all-scenes" data-act="all-scenes" aria-label="选择任意设计场景">'+icon('sliders')+'<span>功能目录</span></button></header>'+
      '<article id="'+v+'" class="m-screen '+(v==='home'?'is-home':'')+'"><header class="m-pagehead"><div class="m-heading-copy">'+
      (v==='home'?'<span class="m-path">个人工作空间</span>':'<a class="m-back" href="#'+parent+'">← '+(heading[parent]||byView[parent].title)+'</a>')+
      '<h1>'+title+'</h1></div>'+headerAction+'</header>'+
      '<div id="mobile-content">'+content[v]()+'</div><div class="m-live" role="status" aria-live="polite"></div></article>'+
      '<nav class="m-dock" aria-label="应用导航">'+nav+'</nav>'+
      '<dialog id="mobile-dialog" class="m-dialog"><div class="m-dialog-head"><span>'+client+'</span><button type="button" class="m-close" data-act="close-dialog" aria-label="关闭弹窗">×</button></div><div id="mobile-dialog-body"></div></dialog>';
    document.title=title+' · '+client+' · QuietDesk';
  }
  const el=id=>document.getElementById(id);
  const input=id=>el(id)?.value.trim()||'';
  const message=text=>{root.querySelector('.m-live').textContent=text;};
  const set=(key,value,text)=>{state[key]=value;render();if(text) message(text);};
  const go=id=>{if(location.hash==='#'+id) render();else location.hash=id;};
  function dialog(title,body,actions){
    const d=el('mobile-dialog');
    el('mobile-dialog-body').innerHTML='<h3>'+esc(title)+'</h3>'+body+buttons(...actions);
    if(!d.open) d.showModal();
  }
  const close=()=>el('mobile-dialog').close();
  const explain=(title,body)=>dialog(title,info(body),[btn('完成','close-dialog',true)]);
  const confirm=(title,body,action,label='确认')=>dialog(title,info(body),[btn(label,action,true),btn('取消','close-dialog')]);
  function loginDialog(){
    dialog('服务器证书核对',kv('服务器',esc(input('origin')||'studio.example'))+code('SHA-256 · 示例 78C4…9ADE')+help('本页演示人工核对后的操作。'),[btn('核对后模拟登录','login-ok',true),btn('取消','close-dialog')]);
  }
  const actions = {
    'home-id':()=>{state.targetID=input('home-id');go('id-connect');},
    'home-address':()=>{state.homeAddress=input('home-address');go('manual');},
    'all-scenes':()=>dialog('选择设计场景',picker('dialog-scenes'),[btn('打开场景','choose-scene',true)]),
    'choose-scene':()=>{const id=input('dialog-scenes');close();go(id);},
    'close-dialog':close,
    pair:()=>{state.approval='waiting';go('approval');},
    compare:()=>set('approval','compare'), 'deny-pair':()=>set('approval','denied'),
    'cancel-pair':()=>go('devices'),match:()=>{state.viewer=false;go('session');},
    'id-request':()=>{if(!/^\d{9}$/.test(input('device-id').replace(/\s/g,''))) return message('请输入九位设备 ID。');state.device='ID '+input('device-id');actions.pair();},
    'manual-request':()=>{const port=Number(input('manual-port'));if(!input('manual-host') || !(port>0 && port<=65535)) return message('请填写主机和有效端口。');state.device=input('manual-name')||input('manual-host');actions.pair();},
    'scan-demo':()=>dialog('识别到设备邀请',kv('设备','Studio Mac')+kv('主机','studio.local:5908'),[link('manual','检查连接信息',true),btn('取消','close-dialog')]),
    'parse-invite':()=>input('invite')?actions['scan-demo']():message('请先填写演示邀请，或选择预览识别邀请。'),
    'scan-deny':()=>set('scan','denied'),wol:()=>message('已演示发送唤醒请求，等待目标上线。'),
    'remove-device':()=>confirm('从已保存设备移除？','此演示只移除当前设计稿中的连接记录。','device-removed','移除记录'),
    'device-removed':()=>{state.removed=state.device;state.device=catalog.find(d=>d.name!==state.removed).name;go('devices');},
    'view-mode':()=>set('viewer',!state.viewer),
    rotate:()=>{const node=root.querySelector('.m-remote');node.classList.toggle('wide-preview');node.style.aspectRatio=node.classList.contains('wide-preview')?'3 / 2':'16 / 9';message('已切换画面比例示意。');},
    'end-session':()=>confirm('结束与此设备的连接？','结束后回到设备列表。','ended','结束会话'),ended:()=>go('devices'),
    'send-ime':()=>message(input('remote-text')?'已预览输入。':'请先填写演示文字。'),'keys-save':()=>message('已应用预览键位。'),
    'keys-default':()=>{el('game-keys').value='W A S D';message('已恢复演示键位。');},
    quality:()=>message(input('display-monitor')+' · '+input('edge')+' · '+input('fps')+' · '+input('codec')+' 预览'),
    power:()=>confirm('确认「'+input('system-action')+'」？','系统操作需对端能力与授权。重启或关机会中断会话。','power-ok','确认预览'),
    'power-ok':()=>{close();message('已结束系统操作预览。');},
    summary:()=>explain('系统摘要','仅显示主机授权的字段。示例：macOS · Apple 芯片 · 16 GB。'),
    secure:()=>{el('remote-secret').value='';message('已结束安全输入预览并清空输入框。');},unlock:()=>{el('remote-secret').value='';message('已预览解锁请求，等待对端结果。');},
    'chat-allow':()=>set('chat',true),'chat-revoke':()=>{state.messages=[];set('chat',false);},
    'chat-send':()=>{const t=input('chat-text');if(!t)return message('请输入演示消息。');state.messages.push(t);render();},
    shot:()=>dialog('选择截图位置',kv('目标文件夹','设计稿中的示例目录')+help('取消选择会放弃此次截图。'),[btn('使用示例目录','file-export-done',true),btn('取消','close-dialog')]),
    'record-request':()=>set('record','pending'),'record-on':()=>set('record','active'),'record-deny':()=>set('record','denied'),'record-cancel':()=>set('record','idle'),'record-stop':()=>set('record','done'),
    export:()=>dialog('预览导出位置',kv('目录','本机 / 工作室（示例）'),[btn('确认示例目录','file-export-done',true),btn('取消','close-dialog')]),
    'file-export-done':()=>{close();message('已预览导出至指定目录。');},'cancel-export':()=>message('已取消导出。'),
    'ink-clear':()=>message('当前示例画面中的个人标注已清除。'),talk:()=>explain('按住说话','示例状态：准备 → 按住并发送 → 松开结束。实际语音需要双端授权。'),
    'clip-send':()=>message(input('clip-text')?'已预览向获准方向发送文字。':'请输入演示文字。'),
    'clip-preview':()=>explain('发送剪贴板','发送操作需要手动触发。本页仅显示合成的文字与图片类型。'),
    'clip-pull':()=>dialog('收到远端剪贴板示例',info('工作室来访时间 · 14:30（合成文字）'),[btn('预览写入本机','clip-write'),btn('取消','close-dialog')]),
    'clip-write':()=>{close();message('已预览手动写入剪贴板。');},'pick-photo':()=>confirm('将相册图片作为文件发送？','本次示例选择「工作台.png」，等待对方接受。','offer-ok','预览发送'),
    'pick-send':()=>confirm('发送装配说明.pdf？','单项 · 248 KB（合成样例），等待远端接收。','offer-ok','发送请求'),
    offer:()=>dialog('对方发送了文件',kv('装配说明.pdf','248 KB · 示例'),[btn('接收并选择目录','offer-accept',true),btn('拒绝','close-dialog')]),
    'offer-accept':()=>actions.export(),'offer-ok':()=>{close();message('示例请求已发出，等待对端接受。');},
    'network-drop':()=>dialog('与主机的连接已中断',info('网络切换后正在等待可用线路。可重试或返回。'),[btn('重试连接','pair',true),link('devices','返回设备')]),
    pin:loginDialog,'login-ok':()=>{state.login='signed';go('account');},
    logout:()=>confirm('退出当前账号？','账号设备、线路与会后留言需重新登录。','signed-out','退出'),
    'signed-out':()=>set('login','out'),
    'device-code':()=>dialog('等待确认设备码',code('W7QD · LM2P')+help('在已登录设备或服务网页核对此设备码。'),[btn('预览已确认','login-ok',true),btn('取消登录','close-dialog')]),
    enroll:()=>dialog('确认新设备登录',kv('设备','Studio Tablet（示例）')+kv('服务器','studio.example'),[btn('同意本次登录','enroll-ok',true),btn('拒绝','close-dialog')]),
    'enroll-ok':()=>{close();message('已预览本次设备登录确认。');},
    'clear-server':()=>{el('origin').value='';message('已清除表单中的示例服务器。');},
    'account-rename':()=>dialog('重命名设备',wrap(field('设备名称','new-device','演示名称','text',state.device)),[btn('保存','account-name-save',true)]),
    'account-name-save':()=>{state.device=input('new-device')||state.device;close();message('设备名称已更新为 '+state.device);},
    'account-remove':()=>confirm('移除此账号设备？','账号中的设备记录需要再次注册。','account-remove-ok','移除示例'),
    'account-remove-ok':()=>{close();message('已预览移除账号设备。');},web:()=>explain('网页管理','实际客户端将打开绑定服务器的管理页面。'),
    'book-save':()=>{state.group=input('group')||state.group;set('book','synced');},'book-server':()=>{state.group='剪辑组';set('book','synced');},'book-local':()=>set('book','synced'),
    'group-new':()=>dialog('新建分组',wrap(field('分组名称','new-group','项目组')),[btn('保存分组','group-save',true)]),
    'group-save':()=>{const value=input('new-group');if(!value)return;state.group=value;render();message('已加入示例分组 '+value);},
    'team-join':()=>confirm('将本机加入此团队？','团队管理员可在所属组织的设备目录中查看已登记设备。','team-ok','确认加入'),
    'team-ok':()=>{close();message('已预览本机团队登记。');},
    'wake-register':()=>confirm('保存目标站点？','变更站点会撤销受影响的登记及请求。','wake-saved'), 'wake-saved':()=>{close();message('已预览站点登记。');},
    'wake-cancel':()=>set('wake','cancelled'),'wake-request':()=>set('wake','waiting'),'wake-refresh':()=>message('已刷新示例任务状态。'),
    'files-open':()=>set('filePath',true),'files-parent':()=>{state.fileJob='';set('filePath',false);},
    'files-down':()=>set('fileJob','示例下载等待中 · 装配说明.pdf'),'files-up':()=>set('fileJob','示例上传等待中 · 装配说明.pdf'),
    'files-export':()=>{state.fileJob='';render();actions.export();},'files-cancel':()=>set('fileJob','','任务已取消。'),
    'note-send':()=>{const t=input('note');if(!t || new TextEncoder().encode(t).length>2048)return message('请填写 1 至 2048 字节的文字。');state.noteText=t;set('notes','pending');},
    'note-open':()=>set('notes','read'),'note-revoke':()=>{state.noteText='';set('notes','revoked');},
    'assist-claim':()=>{if(!input('assist-code'))return message('请先输入演示协助码，或生成邀请。');set('assist','waiting');},
    'assist-create':()=>set('assist','waiting'),'assist-view':()=>{state.viewer=true;set('assist','view');},'assist-control':()=>{state.viewer=false;set('assist','control');},'assist-key':()=>explain('远程键盘','示例键入仅在本次已获现场许可的协助中可用。'),'assist-end':()=>set('assist','idle'),
    'personal-assist':()=>dialog('个人协助授权',info('为本次个人协助选择范围。控制还需要已连接的无障碍服务。'),[btn('仅观看','personal-view',true),btn('允许本次控制','personal-control',false,!state.access),btn('取消','close-dialog')]),
    'personal-view':()=>{state.personalScope='仅观看';actions['personal-projection']();},'personal-control':()=>{state.personalScope='本次控制';actions['personal-projection']();},
    'personal-projection':()=>dialog('个人协助 · 系统录屏确认',kv('范围',state.personalScope)+info('在系统确认后才开始共享。'),[btn('预览系统批准','personal-live',true),btn('取消','close-dialog')]),
    'personal-live':()=>dialog('个人共享进行中',kv('共享范围',state.personalScope)+help('从本机或通知栏结束本次投屏。'),[btn('结束个人共享','close-dialog',true)]),
    'share-invite':()=>set('share','invite'),'share-create':()=>{set('share','invite');message('已生成示例码 DEMO 72AJ 8KPM XY48。');},'share-arm':()=>set('share','armed'),'share-stop':()=>set('share','idle'),
    'share-panel':()=>dialog('系统广播面板示意',info('选择 QuietDesk 广播扩展。广播期间切换应用，屏幕也会共享。'),[btn('模拟开始广播','share-live',true),btn('取消','close-dialog')]),
    'share-live':()=>set('share','live'),
    'host-prompt':()=>dialog('系统录屏选择示意',info('Android 会要求用户确认本次录屏范围，并在共享时显示常驻通知。'),[btn('模拟授予本次录屏','host-live',true),btn('取消','close-dialog')]),
    'host-live':()=>{state.hostViewer=false;set('host','active');},'host-stop':()=>{state.hostViewer=false;set('host','idle');},'host-visitor':()=>set('hostViewer',true),'host-disconnect':()=>set('hostViewer',false),
    accessibility:()=>dialog('检查远端控制权限',kv('允许远端控制','需用户开启')+kv('无障碍服务',state.access?'已连接 · 示例':'尚未连接')+help('系统设置已勾选时，仍需服务实际连接后才能控制。'),[btn('预览服务已连接','access-on'),btn('预览服务失效','access-off'),btn('关闭','close-dialog')]),
    'access-on':()=>set('access',true),'access-off':()=>set('access',false),
    'host-summary':()=>explain('授权系统摘要','仅对当前示例会话授权读取受支持的摘要字段。'),
    'host-record':()=>confirm('是否允许对方录制？','授权限定在当前会话。','host-record-ok','允许本次'),
    'host-record-ok':()=>{close();message('已预览本次录制授权。');},'host-note':()=>explain('授权一条会后留言','只在本次普通 ID 会话成功结束后生效，接收方可撤销。'),
    'host-invite':()=>explain('连接地址与邀请','示例地址 192.0.2.12:5908。配对码可手动显示、轮换，也可出示离线二维码。'),
    'host-policy-save':()=>message('已预览示例策略。管理员约束仍决定可选项。'),
    'show-code':()=>explain('示例临时验证码','273 640 · 仅用于查看隐藏／显示状态。'),
    'rotate-code':()=>message('已预览验证码刷新。旧示例验证码失效。'),
    trust:()=>confirm('撤销受信设备？','撤销后此设备需要重新获得许可，使用该凭据的会话会断开。','trust-ok','撤销示例'),
    'trust-ok':()=>{close();message('已预览撤销授权。');},legacy:()=>explain('传统设备授权','可查看设备名称及身份，并撤销已配对设备的信任。'),
    'visitor-add':()=>message(input('visitor-id')?'已预览添加名单条目。':'请先输入演示身份。'),
    'visitor-review':()=>explain('来访详情','工作室终端 · 待确认。可查看访问时间、身份与结果，或从记录中加入名单。'),
    'visitor-report':()=>dialog('举报来访',wrap(select('原因','report-reason',['异常来访','其他']))+help('实际提交前需要再次确认。'),[btn('结束举报预览','close-dialog',true)]),
    'camera-start':()=>set('camera','live'),'camera-freeze':()=>set('camera',state.camera==='frozen'?'live':'frozen'),'camera-stop':()=>set('camera','idle'),'camera-deny':()=>message('已拒绝邀请，摄像头保持关闭。'),
    'line-apply':()=>message('公共节点模式预览：'+input('line-mode')),'line-default':()=>{el('line-mode').selectedIndex=0;message('已恢复服务默认示意。');},
    'line-lock':()=>{el('line-mode').disabled=true;el('line-node').disabled=true;message('管理员已锁定模式。重新进入此场景可恢复示例。');},
    'line-login':()=>explain('线路网页登录','示例线路在等待网页授权，可取消等待或待账号线路刷新。'),
    'notice-hide':()=>message('此演示到期提醒已关闭。'),
    'tail-login':()=>explain('等待组网授权','实际客户端会打开节点登录页面，返回后刷新登录状态。'),
    'tail-off':()=>message('已预览退出官方节点。'),
    'pin-relay':()=>explain('核对节点证书','示例指纹 78:C4:…:9A:DE。请与管理员提供的节点证书核对。'),
    'relay-test':()=>message('测速示例：握手 36 ms。'),'relay-save':()=>message('已预览节点保存。'),
    'relay-delete':()=>confirm('删除此节点？','使用此节点的策略需要重新选择中继。','relay-gone','删除'),
    'relay-gone':()=>{close();message('已预览删除节点。');},
    'proxy-save':()=>{const type=input('proxy-type');if(type!=='使用原有线路' && (!input('proxy-host')||!input('proxy-port')))return message('强制代理需要主机和端口。');state.proxy[state.scope]=type;render();message('已保存该范围的示例线路。');},
    'map-request':()=>set('mapping','waiting'),'map-approve':()=>set('mapping','ready'),'map-deny':()=>set('mapping','denied'),'map-stop':()=>set('mapping','idle'),'map-remove':()=>set('mapping','idle','已预览删除映射。'),
    'update-check':()=>dialog('更新清单预览',kv('签名状态','示例已验证')+kv('目标包',android?'Android APK':'iOS IPA')+help('也可能出现清单签名不符、系统版本过低或网络失败。'),[btn('预览版本不兼容','update-fail'),btn('查看发布信息','update-release'),btn('跳过此版','close-dialog')]),
    'update-fail':()=>explain('系统版本不兼容','当前设备未达到此示例版本的最低系统要求。'),
    'update-release':()=>explain('发布信息','实际客户端核对版本与签名后展示发布说明，以及该平台相应的下载或安装入口。')
  };
  root.addEventListener('click',event=>{
    const target=event.target.closest('[data-act],[data-device],[data-key],[data-choose],[data-role]');
    if(!target)return;
    if(target.dataset.role){set('tabletRole',target.dataset.role);return;}
    if(target.dataset.choose){state.tabletRole='remote';set('device',target.dataset.choose);return;}
    if(target.dataset.device){state.device=target.dataset.device;if(screenOf().view==='device')render();return;}
    if(target.dataset.key){message('演示按键 '+target.dataset.key);return;}
    const act=target.dataset.act;
    if(act.startsWith('home-method-')) return set('homeMethod',target.textContent);
    if(act.startsWith('filter-')) return set('deviceFilter',['已保存','附近','账号'][Number(act.slice(-1))]);
    if(act.startsWith('input-mode-')) return set('mode',['屏幕触控','鼠标指针'][Number(act.slice(-1))]);
    if(act.startsWith('proxy-scope-')) return set('scope',['账号控制面','应用中继','设备直连'][Number(act.slice(-1))]);
    actions[act]();
  });
  root.addEventListener('input',event=>{
    if(event.target.id==='search-dev'){
      state.search=event.target.value;
      const tmp=document.createElement('div');tmp.innerHTML=devices();
      el('mobile-devices').innerHTML=tmp.querySelector('#mobile-devices').innerHTML;
    }
  });
  root.addEventListener('change',event=>{
    if(event.target.dataset.toggle) state.sampleSettings[event.target.dataset.toggle]=event.target.checked;
  });
  window.addEventListener('hashchange',render);
  render();
})();
