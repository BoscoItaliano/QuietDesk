(() => {
  const app=document.querySelector('#web-app');
  const platform=document.body.dataset.workspace;
  const tv=platform==='web-tv';
  const lab=platform==='web-lab';
  const pages=window.WEB_ATLAS[platform];
  const fingerprint='5A:1C:B9:E4:03:81:74:DD:96:20:0B:58:3C:7E:1F:A6:22:8D:11:5B:3E:79:C2:08:01:1D:4F:60:AC:7C:33:F9';
  const state={saved:false,language:'跟随浏览器',control:'仅观看',audio:false,display:'主显示器',zoom:'适应宽度',ended:'本次会话已结束。',grants:new Set(),file:'尚未选择文件',chat:[],msg:'',clip:''};
  const $=sel=>app.querySelector(sel);
  const button=(id,text,primary='')=>'<button type="button" data-cmd="'+id+'" class="'+(primary?'w-primary':'')+'">'+text+'</button>';
  const link=(id,title)=>'<a class="w-link" href="#'+id+'">'+title+' ↗</a>';
  function identity() {
    const bytes=fingerprint.split(':');
    const groups=[];
    for(let i=0;i<bytes.length;i+=4) groups.push('<code>'+bytes.slice(i,i+4).join(':')+'</code>');
    return '<aside class="s-identity"><div class="s-host-glyph" aria-hidden="true"><i></i></div><p class="s-label">受邀主机</p><h2>Studio Mac</h2><p>示例主机指纹 · SHA-256</p><div class="s-fingerprint">'+groups.join('')+'</div><p class="s-muted">与主机邀请中的完整指纹逐组比对。</p></aside>';
  }
  function stage(page) {
    if(page==='waiting'||page==='ended')return '<section class="s-screen s-blank"><i class="s-display-glyph" aria-hidden="true"></i><h2>'+(page==='waiting'?'等待主机同意':'会话已关闭')+'</h2><p>'+(page==='waiting'?'Studio Mac 尚未共享画面。':state.ended)+'</p></section>';
    return '<section class="s-screen s-shared" aria-label="示例共享画面"><div class="s-macos"><b>Studio Mac</b><span>远程画面样例</span></div><div class="s-remote-file" data-zoom="'+state.zoom+'"><header><span>Studio / Design review</span><span>校样</span></header><div><h2>Interface<br>specification.</h2><span class="s-line-study" aria-hidden="true"></span></div><footer><span>版式与网格</span><span>A4 / 01</span></footer></div></section>';
  }
  function shell(page,content) {
    const p=pages.find(p=>p.id===page);
    const title=tv?'大屏观看':lab?'本地测试夹具':'浏览器控制器';
    const shortcut=platform==='web-viewer'?'<a class="w-link" href="web-tv.html">仅观看模式 →</a>':'';
    const states=pages.length>1?'<details class="s-states"><summary>切换演示状态</summary><div>'+pages.map(p=>link(p.id,p.title)).join('')+'</div></details>':'';
    return '<header class="s-toolbar"><span class="w-wordmark">Quiet<span>Desk</span></span><span class="w-product-name">'+title+'</span>'+shortcut+'</header><main class="s-wrap '+(tv?'s-tv':'')+'"><div class="s-title"><div><p class="w-crumb">'+title+' &nbsp; / &nbsp; '+(lab?'隔离环境':'主机会话')+'</p><h1>'+p.title+'</h1></div>'+states+'</div>'+content+'</main>';
  }
  function pair() {
    const form='<form id="s-pairing" class="s-sheet"><header><h2>主机邀请</h2><p>'+(tv?'使用方向键移动焦点，按 OK 确认。':'粘贴主机提供的邀请，再核对右侧指纹。')+'</p></header><label>邀请内容<textarea id="s-invite" rows="2" required spellcheck="false" placeholder="粘贴主机邀请"></textarea></label>'+button('example','载入示例邀请')+'<label>邀请来源<select id="s-origin"><option>主机直接邀请</option><option>账号目录邀请</option></select></label><label id="s-token-wrap" hidden>独立账号票据<input id="s-token" autocomplete="off" placeholder="演示票据"></label><details class="s-turn"><summary>TURN 分配（可选）</summary><label>TURN 地址<input placeholder="turn:relay.example.test"></label><label>用户名<input></label><label>演示密码<input type="password" autocomplete="off"></label></details><label class="w-checkbox"><input id="s-verified" type="checkbox" required> 已核对主机显示的完整指纹</label>'+(!tv?'<label class="w-checkbox"><input id="s-remember" type="checkbox"> 在此控制器记住已验证的主机</label>':'')+'<div class="s-form-foot"><button class="w-primary" type="submit">请求观看 <span>→</span></button>'+(!tv?link('trust','可信主机与语言'):'')+'</div><output id="s-warn" role="status"></output></form>';
    const tvLead=tv?'<div class="s-tv-header"><span><kbd>↑</kbd> <kbd>↓</kbd> 移动</span><span><kbd>OK</kbd> 确认</span><span><kbd>Esc</kbd> 结束观看</span></div>':'';
    return tvLead+'<div class="s-pair">'+form+identity()+'</div>';
  }
  function trust() {
    return '<div class="s-pair"><section class="s-sheet"><h2>可信主机</h2><p>'+(state.saved?'Studio Mac · 本次演示已保存':'当前没有已保存的主机。')+'</p>'+button('forget','忘记所选主机')+'<label>界面语言<select id="s-language">'+['跟随浏览器','简体中文','English'].map(v=>'<option '+(v===state.language?'selected':'')+'>'+v+'</option>').join('')+'</select></label><p>此中文设计稿展示控制器提供的语言选项。</p>'+link('pair','返回邀请')+'</section>'+identity()+'</div>';
  }
  function waiting() {
    return stage('waiting')+'<div class="s-foot"><div><strong>等待观看授权</strong><p>主机可以批准、拒绝或结束此次请求。</p></div><div class="s-buttons">'+button('approve','模拟主机同意','primary')+button('deny','模拟主机拒绝')+button('end','取消请求')+'</div></div>';
  }
  function active() {
    const controls=tv?'':link('controls','控制与显示')+link('collaboration','协作工具');
    return '<div class="s-livebar"><span><i class="w-dot"></i> Studio Mac · '+(tv?'仅观看':state.control)+'</span><span>H.264 / 合成画面</span></div>'+stage('session')+'<div class="s-foot"><div><strong>'+state.display+'</strong><p>'+(tv?'按返回键或 Esc 退出，离开页面会结束观看。':'仅显示当前授权的画面。主机可随时撤回。')+'</p></div><div class="s-buttons">'+controls+button('end','结束观看')+'</div></div>';
  }
  function controls(){
    const displays=state.grants.has('displays'), audio=state.grants.has('audio');
    const displayControl=button('grant-displays',displays?'模拟主机撤回显示器授权':'模拟主机允许切换显示器')+(displays?'<label>共享显示器<select id="s-display"><option>主显示器</option><option>外接显示器</option></select></label>':'');
    const soundControl=button('grant-audio',audio?'模拟主机撤回声音授权':'模拟主机允许共享声音')+(audio?button('audio',state.audio?'停止播放':'播放已共享声音'):'');
    return '<div class="s-tool-grid"><div>'+active()+'</div><div class="s-sheet"><h2>输入授权</h2><output>'+state.control+'</output><div class="s-buttons">'+(state.control==='等待控制授权'?button('allow-control','模拟现场同意')+button('deny-control','模拟现场拒绝'):state.control==='键鼠已授权'?button('view','切回仅观看'):button('request','请求键盘和鼠标','primary'))+'</div><p>聚焦共享画面后发送输入。Tab 或 Esc 离开输入区并释放按键。</p><label>本地缩放<select id="s-zoom"><option>适应宽度</option><option>150%</option><option>200%</option></select></label>'+button('expand','放大会话画布')+'<div class="s-subtools"><h2>显示器与声音</h2>'+displayControl+soundControl+'</div></div></div>';

  }
  function collaboration() {
    const features = [
      ['chat','会话聊天','<ol id="s-chatlog"></ol><label>消息<textarea id="s-msg" maxlength="1024"></textarea></label>'+button('chat','发送消息')],
      ['clipboard','剪贴板文字','<label>发送草稿<textarea id="s-clip" maxlength="4096"></textarea></label>'+button('load-clip','载入示例草稿')+button('send-clip','确认发送文字')+'<label>收到的示例文字<input readonly value="请核对显示器。"></label>'+button('copy-clip','预览复制到本地')],
      ['files','文件传输','<div class="s-file">notes.txt<small>4 KiB · 示例文件</small></div><p id="s-file-status"></p><div class="s-buttons">'+button('send-file','发送示例文件')+button('save-file','预览保存位置')+button('cancel-file','取消传输')+'</div>']
    ];
    return '<p class="s-intro">共享端可以单独批准或撤回以下权限。</p><div class="s-collab">'+features.map(([id,title,body])=>{
      const granted=state.grants.has(id);
      return '<section class="s-sheet"><small>主机授权 · '+(granted?'已允许':'等待授权')+'</small><h2>'+title+'</h2>'+button('grant-'+id,granted?'模拟主机撤回':'模拟主机允许')+(granted?body:'')+'</section>';
    }).join('')+'</div><output id="s-feedback" role="status"></output>'+link('session','返回共享画面');
  }
  function ended(){
    return stage('ended')+'<div class="s-foot"><label>查看结束原因<select id="s-reason">'+['本次会话已结束。','主机拒绝观看。','邀请已过期。','浏览器缺少 H.264 解码能力。','主机已结束会话。','当前浏览器缺少安全配对能力。'].map(x=>'<option '+(state.ended===x?'selected':'')+'>'+x+'</option>').join('')+'</select></label>'+link('pair','重新配对')+'</div>';
  }
  let fixture={phase:'尚未连接',grant:false,clicks:0,live:false,feedback:''};
  function laboratory() {
    const report='<div class="s-fixture-stat"><span>隔离目标计数</span><strong>'+fixture.clicks+'</strong></div>';
    return '<div class="s-pair"><section class="s-fixture"><small>Loopback / H.264</small><div class="s-testframe '+(fixture.live?'is-connected':'')+'"></div>'+report+'</section><section class="s-sheet"><h2>单次点击测试</h2><p>独立回环夹具，使用合成色块和测试计数器。此页演示夹具状态。</p><output>'+fixture.phase+'</output><div class="s-buttons">'+button('lab-connect','连接夹具','primary')+button('lab-grant','模拟主机授权')+button('lab-click','发送测试点击')+button('lab-replay','检查票据重复使用')+button('lab-end','结束')+'</div><output role="status">'+fixture.feedback+'</output></section></div>';
  }
  function setPage(id) {if(location.hash.slice(1)===id) render();else location.hash=id;}
  function clean() {
    Object.assign(state,{control:'仅观看',grants:new Set(),file:'尚未选择文件',msg:'',clip:'',chat:[],audio:false,display:'主显示器',zoom:'适应宽度'});
  }
  function exitSession(reason) {state.ended=reason;clean();setPage('ended');}
  const renderers={pair,trust,waiting,session:active,controls,collaboration,ended,fixture:laboratory};
  function render() {
    const hash=location.hash.slice(1);
    const view=pages.some(p=>p.id===hash)?hash:pages[0].id;
    app.dataset.view=view;
    app.innerHTML=shell(view,renderers[view]());
    if(view==='pair') {
      $('#s-origin').onchange=e=>{const account=e.target.selectedIndex===1;$('#s-token-wrap').hidden=!account;$('#s-token').required=account;};
      $('#s-invite').oninput=()=>{$('#s-verified').checked=false;};
      $('#s-pairing').onsubmit=e=>{e.preventDefault();if($('#s-invite').value.trim()!=='DEMO-INVITE-STUDIO'){ $('#s-warn').textContent='请载入本页的演示邀请。';return;} if(!tv && $('#s-remember').checked)state.saved=true;clean();setPage('waiting');};
    }
    if(view==='trust'){$('#s-language').onchange=e=>state.language=e.target.value;$('[data-cmd="forget"]').disabled=!state.saved;}
    if(view==='controls') {
      $('#s-zoom').value=state.zoom;
      $('#s-zoom').onchange=e=>{state.zoom=e.target.value;render();};
      const display=$('#s-display');
      if(display){display.value=state.display;display.onchange=e=>{state.display=e.target.value;render();};}
    }
    if(view==='collaboration'){
      if($('#s-file-status'))$('#s-file-status').textContent=state.file;
      if($('#s-clip')){$('#s-clip').value=state.clip;$('#s-clip').oninput=e=>state.clip=e.target.value;}
      if($('#s-msg')){
        $('#s-msg').value=state.msg;$('#s-msg').oninput=e=>state.msg=e.target.value;
        for(const msg of state.chat){const li=document.createElement('li');li.textContent=msg;$('#s-chatlog').append(li);}
      }
    }
    if(view==='ended') $('#s-reason').onchange=e=>{state.ended=e.target.value;render();};
    if(lab) {
      $('[data-cmd="lab-connect"]').disabled=fixture.live;
      for(const id of ['lab-grant','lab-click','lab-replay','lab-end']) $('[data-cmd="'+id+'"]').disabled=!fixture.live;
    }
    if(tv && view==='waiting') $('[data-cmd="approve"]').focus();
  }
  app.onclick=e=>{
    const cmd=e.target.closest('[data-cmd]')?.dataset.cmd;
    switch(cmd) {
    case 'example':$('#s-invite').value='DEMO-INVITE-STUDIO';$('#s-verified').checked=!tv && state.saved;$('#s-verified').focus();return;
    case 'forget':state.saved=false;break;
    case 'approve':clean();setPage('session');return;
    case 'deny':exitSession('主机拒绝观看。');return;
    case 'end':exitSession('本次会话已结束。');return;
    case 'request':state.control='等待控制授权';break;
    case 'allow-control':state.control='键鼠已授权';break;
    case 'deny-control':case 'view':state.control='仅观看';break;
    case 'audio':state.audio=!state.audio;break;
    case 'expand':{
      const preview=document.createElement('dialog');preview.className='s-zoom-dialog';
      preview.innerHTML='<form method="dialog"><button type="submit">退出放大画布</button></form>'+stage('session');
      preview.addEventListener('close',()=>preview.remove(),{once:true});app.append(preview);preview.showModal();return;
    }
    case 'grant-chat':case 'grant-clipboard':case 'grant-files':case 'grant-audio':case 'grant-displays':{
      const feature=cmd.slice(6);
      if(state.grants.has(feature)){
        state.grants.delete(feature);
        if(feature==='chat')Object.assign(state,{chat:[],msg:''});
        if(feature==='clipboard')state.clip='';
        if(feature==='files')state.file='尚未选择文件';
        if(feature==='audio')state.audio=false;
      }else state.grants.add(feature);
      break;
    }
    case 'chat':if(!state.msg.trim())return;state.chat.push(state.msg);state.msg='';break;
    case 'load-clip':state.clip='请核对显示器。';break;
    case 'send-clip':$('#s-feedback').textContent=state.clip?'文字发送样例已确认。':'请先填写草稿。';return;
    case 'copy-clip':$('#s-feedback').textContent='已预览复制操作，示例文字可在字段中查看。';return;
    case 'send-file':state.file='发送侧等待接收方确认保存位置。';break;
    case 'save-file':state.file='接收场景 · 示例保存目标 Downloads / notes.txt';break;
    case 'cancel-file':state.file='已取消当前示例传输。';break;
    case 'lab-connect':fixture={phase:'已连接 · 合成视频',live:true,grant:false,clicks:0,feedback:'测试目标正在等待主机授权。'};break;
    case 'lab-grant':fixture.grant=!fixture.clicks;fixture.feedback=fixture.grant?'单次点击已获准。':'当次邀请的点击已经使用。';break;
    case 'lab-click':fixture.feedback=fixture.grant?'已记录一次获准的点击。':'缺少可用的主机授权。';if(fixture.grant){fixture.clicks++;fixture.grant=false;}break;
    case 'lab-replay':fixture.feedback='演示结果 · 已消费票据被拒绝。';break;
    case 'lab-end':fixture.live=false;fixture.grant=false;fixture.phase='已结束';fixture.feedback='合成视频和点击入口已关闭。';break;
    default:return;
    }
    render();
  };
  if(tv) {
    document.addEventListener('keydown',e=>{
      if(e.target.closest('#review-bar'))return;
      if(['Escape','BrowserBack','GoBack'].includes(e.key)&&['waiting','session'].includes(app.dataset.view)){e.preventDefault();exitSession('本次会话已结束。');return;}
      if(e.key==='Enter' && e.target.matches('input[type=checkbox]')){e.preventDefault();if(!e.repeat)e.target.click();return;}
      if(!['ArrowLeft','ArrowRight','ArrowUp','ArrowDown'].includes(e.key))return;
      if(e.target.matches('input:not([type=checkbox]),textarea,select')&&['ArrowLeft','ArrowRight'].includes(e.key))return;
      const nodes=[...app.querySelectorAll('a,button,input,textarea,select,summary')].filter(n=>!n.disabled && n.getClientRects().length);
      const idx=nodes.indexOf(document.activeElement);
      const target=nodes[Math.max(0,Math.min(nodes.length-1,idx+(['ArrowLeft','ArrowUp'].includes(e.key)?-1:1)))];if(target){e.preventDefault();target.focus();}
    });
    document.addEventListener('visibilitychange',()=>{if(document.hidden&&['waiting','session'].includes(app.dataset.view))exitSession('本次会话已结束。');});
  }
  window.addEventListener('hashchange',render);render();
})();
