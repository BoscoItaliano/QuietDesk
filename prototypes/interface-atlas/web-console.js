(() => {
  const app = document.querySelector('#web-app');
  const platform = document.body.dataset.workspace;
  const pages = window.WEB_ATLAS[platform];
  const spaces = {
    'web-admin':['平台管理','Infrastructure','运行总览','超级管理员'],
    'web-portal':['个人门户','Personal workspace','我的工作台','lin · 个人账号'],
    'web-org':['组织服务台','Service desk','服务台','North Studio · 组织']
  };
  const [name,english,,role] = spaces[platform];
  const esc = str => String(str ?? '').replace(/[&<>"']/g,ch=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch]));
  const groups = Array.from(new Set(pages.map(p=>p.group)));
  const receipts = new Map();
  const filters = new Map();
  const rows = new Map(pages.filter(p=>p.data).map(p=>[p.id,p.data.rows.map(r=>[...r])]));
  const localLink = (id,label) => '<a href="#'+id+'" class="w-link">'+label+' <span aria-hidden="true">↗</span></a>';
  const mainTools = {
    'web-admin':[['networks','公共网络'],['relays','平台中继'],['devices','登记设备'],['traffic','流量用量']],
    'web-portal':[['enroll','登记新设备'],['browser','浏览器设备目录'],['security','账号安全'],['lines','个人线路']],
    'web-org':[['ticket','查看工单'],['booking','排班与预约'],['access','委派与审批'],['integrations','外部集成']]
  };
  const symbols = {'工作区':'◉','基础设施':'⌘','账号与设备':'◫','治理':'≡','个人空间':'◫','连接线路':'⌁','身份':'◉','服务工作':'◫','成员与资产':'◇','访问与审计':'≡'};
  function navbar(current) {
    return '<aside class="w-nav"><header class="w-brand"><i class="qa-mark" aria-hidden="true"></i><div>QuietDesk<small>'+name+'</small></div></header><nav aria-label="工作区功能">'+groups.map(group=>'<div class="w-navgroup"><b>'+group+'</b>'+pages.filter(p=>p.group===group).map(p=>'<a href="#'+p.id+'" '+(current.id===p.id?'aria-current="page"':'')+'><i aria-hidden="true">'+symbols[group]+'</i>'+p.title+'</a>').join('')+'</div>').join('')+'</nav><footer><span class="w-avatar">'+(platform==='web-portal'?'L':'Q')+'</span>'+role+'</footer></aside>';
  }
  function diagram() {
    return '<div class="w-diagram" aria-label="账号服务与 Headscale、中继的逻辑关系示意"><div class="w-gridplane"></div><div class="w-path path-1"></div><div class="w-path path-2"></div><a class="diagram-node node-a" href="#accounts"><i>Q</i><span>账号服务</span><small>CONTROL PLANE</small></a><a class="diagram-node node-b" href="#networks"><i>⌘</i><span>Headscale</span><small>PUBLIC NETWORK</small></a><a class="diagram-node node-c" href="#relays"><i>↔</i><span>TLS 中继</span><small>RELAY NODE</small></a></div>';
  }
  function stats(items) {
    return '<dl class="w-stats">'+items.map(([label,value])=>'<div><dt>'+label+'</dt><dd>'+value+'</dd></div>').join('')+'</dl>';
  }
  function hero(p) {
    if (p.id==='overview' && platform==='web-admin') {
      return '<section class="w-topology"><div class="w-hero-title"><div><small>NETWORK TOPOLOGY</small><h2>网络拓扑</h2></div>'+localLink('networks','管理实例')+'</div>'+diagram()+'<div class="w-caption"><span class="w-tick">●</span> 控制平面与转发节点的逻辑关系 <span>示例部署</span></div></section>'+
        stats([['登记设备','04'],['在线设备','02'],['今日登录','06'],['今日 ID 会话 / 失败','03 / 01']])+
        tableHTML('健康与维护',['资源','范围','最近检查','处理情况'],[['公共网络','East / 01','08:40 UTC','健康'],['平台中继','Relay West','—','待自检'],['数据清理','账号服务','08:00 UTC','已完成'],['平台中继用量','UTC 今日','节点已上报','128 MiB']]);
    }
    if (p.id==='overview') {
      return '<section class="w-feature"><div><small>MY DEVICES</small><h2>Studio Mac</h2><p><i class="w-dot"></i> 名下设备 · macOS</p>'+localLink('devices','管理我的设备')+'</div><div class="w-device-art" aria-hidden="true"><div class="w-monitor"><div></div></div><div class="w-handset"></div></div></section>'+
        stats([['名下设备','02'],['当前在线','01'],['平台中继 · UTC 今日','128 MiB']])+
        tableHTML('我的连接资源',['资源','归属','当前情况'],[['公共网络','East / 01','可用'],['个人组网','研究室','凭据已配置'],['浏览器入口','Studio Mac','等待签发票据']]);
    }
    if (p.id==='helpdesk') {
      return '<section class="w-feature w-dispatch"><div><small>NORTH STUDIO</small><h2>今日待跟进</h2><p>显示器连接 · 解决期限 10:00</p>'+localLink('ticket','打开工单 QD-08')+'</div><div class="w-dispatch-art" aria-hidden="true"><div>QD / 08</div><div>10:00</div><span>●</span></div></section>';
    }
    return '';
  }
  function tableHTML(title,head,body,links) {
    return '<section class="w-records"><header><h2>'+title+'</h2><label class="w-search"><span aria-hidden="true">⌕</span><input type="search" aria-label="筛选当前示例记录" placeholder="筛选当前记录"></label></header><div class="w-tablewrap"><table><thead><tr>'+head.map(h=>'<th scope="col">'+esc(h)+'</th>').join('')+'</tr></thead><tbody>'+body.map(row=>'<tr>'+row.map((value,i)=>'<td>'+(i===0 && links ? '<a href="#ticket">'+esc(value)+'</a>' : esc(value))+'</td>').join('')+'</tr>').join('')+'</tbody></table></div><p class="w-empty" hidden>没有符合条件的示例记录。</p></section>';
  }
  function operations(p) {
    if (!p.actions.length) return '';
    return '<section class="w-actions"><h2>可用操作</h2><div>'+p.actions.map(op=>'<a href="#'+p.id+'--'+op.id+'"><span>'+esc(op.name)+'</span><i aria-hidden="true">↗</i></a>').join('')+'</div></section>';
  }
  function inputHTML(f,i) {
    if (typeof f==='string') f={label:f};
    const label=esc(f.label);
    const required=!(f.label.includes('可选')||f.label.includes('时填写'));
    if(f.type==='checkbox') return '<label class="w-checkbox"><input name="f'+i+'" type="checkbox"> '+label+'</label>';
    if(f.options) return '<label>'+label+'<select name="f'+i+'">'+f.options.map(x=>'<option>'+esc(x)+'</option>').join('')+'</select></label>';
    return '<label>'+label+'<input name="f'+i+'" type="'+(f.type||'text')+'" autocomplete="off" placeholder="'+esc(f.placeholder||'')+'" '+(required?'required':'')+'></label>';
  }
  function formDialog(p,op) {
    const dlg = document.createElement('dialog');
    dlg.className='w-dialog';
    dlg.innerHTML='<form><div class="w-sheet-head"><small>'+p.title+' / 合成示例</small><button type="button" data-close aria-label="关闭">×</button></div><h2>'+op.name+'</h2><p>'+p.detail+'</p><div class="w-fields">'+op.fields.map((f,i)=>inputHTML(p.id==='devices' && ['rename','remove'].includes(op.id) && i===0 ? {label:'设备',options:rows.get(p.id).filter(r=>r[2]!=='待批准' && r[2]!=='已拒绝').map(r=>r[0])} : f,i)).join('')+'</div><footer><button type="button" data-close>取消</button><button class="w-primary" type="submit">预览结果</button></footer></form>';
    document.body.append(dlg);
    const close = () => {location.hash=p.id;};
    dlg.oncancel = e => {e.preventDefault();close();};
    dlg.querySelectorAll('[data-close]').forEach(b=>b.onclick=close);
    dlg.querySelector('form').onsubmit = e => {
      e.preventDefault();
      const vals=new FormData(e.currentTarget);
      let result=op.result;
      const v=i=>String(vals.get('f'+i)||'');
      const r=rows.get(p.id);
      if (p.id==='accounts' && op.id==='create') r.push([v(0),v(4),'正常','0']);
      if (p.id==='helpdesk' && op.id==='create') r.push([v(0),'待分配',v(1)+' 分钟','进行中']);
      if (p.id==='devices' && op.id==='rename') {const row=r.find(x=>x[0]===v(0));if(row) row[0]=v(1);}
      if (p.id==='devices' && op.id==='remove') {rows.set(p.id,r.filter(row=>row[0]!==v(0)));filters.delete(p.id);}
      if (p.id==='devices' && op.id==='approve') {const row=r.find(x=>x[0]===v(0));if(row) row[2]=v(1)==='批准登录'?'已批准':'已拒绝';}
      if (p.id==='devices' && op.id==='filter') filters.set(p.id,r.filter(row=>(v(0)==='所有平台'||row[1]===v(0)) && (v(1)==='所有状态'||row[2]===v(1)) && (!v(2)||row[3]===v(2)) && (!v(3)||row[4]===v(3))));
      if (p.id==='ticket' && ['transfer','claim','lifecycle'].includes(op.id)) {
        const chosen=rows.get('helpdesk').find(row=>row[0]===v(0));
        if(chosen && op.id==='claim') chosen[1]='当前技术员';
        if(chosen && op.id==='transfer') chosen[1]=v(1);
        if(chosen && op.id==='lifecycle') chosen[3]=v(1)==='重开'?'进行中':v(1)==='关闭'?'已关闭':'已取消';
      }
      if (p.id==='upgrade' && op.id==='daemon') result=v(0)==='守护容器未接入'?'样例守护容器离线，无法软升级。':v(0)==='执行中'?'示例正在等待新容器通过健康检查。':'健康检查失败，样例已切回原镜像。';
      if (p.id==='upgrade' && op.id==='apply') result=v(0)==='守护容器未接入'?'当前条件缺少守护容器。':vals.has('f1')?'已进入升级预览，等待健康检查。':'请先核对镜像及回滚条件。';
      if(p.id==='policy' && op.id==='host') result=v(1)==='停用条件访问'?'样例已停用强制条件访问。':v(0)==='含不兼容设备'?'启用被阻止。请先检查不支持此策略的受管设备。':'样例已启用强制条件访问。桌面访问需要审批与现场确认。';
      if(p.id==='signin' && op.id==='challenge') result=v(0)==='验证失败'?'演示验证失败。可重新提交登录表单。':v(0)==='服务强制绑定 TOTP'?'此账号仅可进入两步验证设置，完成绑定后方可继续。':'浏览器正在完成演示验证，请等待结果。';
      if(p.id==='public-sso' && op.id==='provider') result=v(0)==='LDAP 目录'?'此方式在目录账号表单输入演示凭据。':'将转向已配置的演示身份提供方，返回后确认本地身份。';
      if(p.id==='account-usage' && op.id==='quota') result='生效限速 '+(v(0)===''?'继承平台默认':v(0)==='0'?'不限':v(0)+' kbps')+'。生效日上限 '+(v(1)===''?'继承平台默认':v(1)==='0'?'不限':v(1)+' 字节')+'。';
      if (p.id==='audit' && op.id==='csv') result=[p.data.head,...r].map(row=>row.join(',')).join('\n');
      receipts.set(p.id,[op.name,result]);close();
    };
    dlg.showModal();
  }
  function publicScreen(p,op) {
    const isLogin=p.id==='signin';
    const front=isLogin?'<form id="public-login" class="s-sheet"><h2>进入个人空间</h2><label>用户名或已验证邮箱<input autocomplete="off" required placeholder="lin（演示）"></label><label>演示密码<input autocomplete="off" type="password" required></label><label>动态码或恢复码（可选）<input autocomplete="off"></label><button class="w-primary">登录演示账号</button><a class="w-link" href="#public-sso">使用企业身份 →</a></form>':'<section class="s-sheet"><h2>企业身份提供方</h2><p>目录登录与浏览器转向由组织配置决定。</p>'+localLink('public-sso--provider','选择提供方')+localLink('signin','返回密码登录')+'</section>';
    const receipt=receipts.get(p.id);
    app.innerHTML='<main class="s-wrap"><header class="s-toolbar"><div class="s-brand"><i class="qa-mark" aria-hidden="true"></i>QuietDesk<span>账号服务</span></div></header><div class="s-title"><h1>'+p.title+'</h1></div><div class="s-pair"><section class="s-identity"><small>ACCOUNT ACCESS</small><div class="s-identity-shape" aria-hidden="true"><i></i><b></b></div><h2>'+ (isLogin?'欢迎登录 QuietDesk':'连接组织身份')+'</h2><p>'+p.detail+'</p></section>'+front+'</div>'+(receipt?'<aside class="w-receipt" role="status"><b>'+esc(receipt[0])+'</b><span>'+esc(receipt[1])+'</span></aside>':'')+operations(p)+'</main>';
    const form=app.querySelector('#public-login');
    if(form)form.onsubmit=e=>{e.preventDefault();location.hash='overview';};
    if(op)formDialog(p,op);
  }
  function render() {
    document.querySelector('.w-dialog')?.remove();
    const [view,opId]=location.hash.slice(1).split('--');
    const p=pages.find(x=>x.id===view)||pages[0];
    const op=p.actions.find(x=>x.id===opId);
    if(platform==='web-portal' && ['signin','public-sso'].includes(p.id)){publicScreen(p,op);return;}
    const receipt=receipts.get(p.id);
    const nextWorkspace=platform==='web-portal'?'<a class="w-cross" href="web-org.html">进入组织服务台 ↗</a>':'<a class="w-cross" href="web-portal.html">个人门户 ↗</a>';
    const cross='<div class="w-context">'+nextWorkspace+'<a href="web-portal.html#signin">退出登录</a></div>';
    app.innerHTML='<div class="w-shell">'+navbar(p)+'<main class="w-main"><div class="w-bread"><button class="w-menu" aria-expanded="false">☰ 功能</button><span>'+name+'　/　'+p.group+'</span>'+cross+'</div><div class="w-head"><div><small>'+english.toUpperCase()+'</small><h1>'+p.title+'</h1><p>'+p.detail+'</p></div></div>'+
      (receipt?'<aside role="status" class="w-receipt"><b>演示回执 · '+esc(receipt[0])+'</b><span>'+esc(receipt[1])+'</span></aside>':'')+hero(p)+
      (p.data?tableHTML(p.id==='helpdesk'?'工单队列':'示例记录',p.data.head,filters.get(p.id)||rows.get(p.id),p.id==='helpdesk'):'')+operations(p)+
      (p.id==='accounts'?'<p>'+localLink('account-usage','查看 lin 的中继用量流水')+'</p>':'')+
      (p.id==='browser'?'<p>'+localLinkExternal('web-viewer.html','打开可信控制器设计稿')+'</p>':'')+
      ((p.id==='overview'||p.id==='helpdesk')?'<div class="w-shortcuts">'+mainTools[platform].map(([id,t])=>localLink(id,t)).join('')+'</div>':'')+
      '</main></div>';
    const menu=app.querySelector('.w-menu');
    menu.onclick=()=>{const shown=app.classList.toggle('nav-open');menu.setAttribute('aria-expanded',String(shown));};
    app.classList.remove('nav-open');
    app.querySelectorAll('.w-search input').forEach(f=>f.oninput=()=>{const block=f.closest('.w-records');const tr=Array.from(block.querySelectorAll('tbody tr'));tr.forEach(row=>row.hidden=!row.textContent.toLowerCase().includes(f.value.toLowerCase()));block.querySelector('.w-empty').hidden=tr.some(row=>!row.hidden);});
    if(op) formDialog(p,op);
  }
  function localLinkExternal(href,title){return '<a class="w-link" href="'+href+'">'+title+' ↗</a>';}
  window.addEventListener('hashchange',render);
  render();
})();
