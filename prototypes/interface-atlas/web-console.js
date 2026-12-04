(() => {
  const app = document.querySelector('#web-app');
  const platform = document.body.dataset.workspace;
  const pages = window.WEB_ATLAS[platform];
  const spaces = {
    'web-admin':['平台管理','超级管理员'],
    'web-portal':['个人门户','lin · 个人账号'],
    'web-org':['组织服务台','North Studio · 组织']
  };
  const [name,role] = spaces[platform];
  const esc = str => String(str ?? '').replace(/[&<>"']/g,ch=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch]));
  const groups = Array.from(new Set(pages.map(p=>p.group)));
  const receipts = new Map();
  const filters = new Map();
  const rows = new Map(pages.filter(p=>p.data).map(p=>[p.id,p.data.rows.map(r=>[...r])]));
  const toolLink = (id,label) => '<a class="w-link" href="#'+id+'">'+label+' <span aria-hidden="true">→</span></a>';
  function navigation(p) {
    const all = groups.map(group=>{
      const selected = group===p.group;
      return '<details class="w-navsection" '+(selected?'open':'')+'><summary>'+group+'</summary><div>'+pages.filter(item=>item.group===group).map(item=>'<a href="#'+item.id+'" '+(item.id===p.id?'aria-current="page"':'')+'>'+item.title+'</a>').join('')+'</div></details>';
    }).join('');
    return '<aside class="w-nav" id="product-nav" aria-label="'+name+'导航"><div class="w-nav-title">'+name+'</div>'+all+'</aside>';
  }
  function productBar() {
    const cross = platform==='web-portal'?'<a href="web-org.html">组织服务台</a>':'<a href="web-portal.html">个人门户</a>';
    return '<header class="w-productbar"><button class="w-menu" aria-controls="product-nav" aria-expanded="false" aria-label="显示功能导航">☰</button><a class="w-wordmark" href="#'+pages[0].id+'">Quiet<span>Desk</span></a><span class="w-product-name">'+name+'</span><div class="w-account-menu">'+cross+'<details><summary>'+role+' <span aria-hidden="true">⌄</span></summary><a href="web-portal.html#signin">退出登录</a></details></div></header>';
  }
  const metric=(label,value,foot)=>'<div><dt>'+label+'</dt><dd>'+value+'</dd><span>'+foot+'</span></div>';
  function tableHTML(title,head,body,links=false,actions='') {
    return '<section class="w-records"><header><h2>'+title+'</h2>'+actions+'</header><div class="w-tabletools"><label class="w-search"><span aria-hidden="true"></span><input type="search" aria-label="筛选'+title+'" placeholder="搜索当前记录"></label></div><div class="w-tablewrap" tabindex="0" aria-label="'+title+'"><table><thead><tr>'+head.map(h=>'<th scope="col">'+esc(h)+'</th>').join('')+'</tr></thead><tbody>'+body.map(row=>'<tr>'+row.map((value,i)=>'<td>'+(i===0&&links?'<a href="#ticket">'+esc(value)+'</a>':esc(value))+'</td>').join('')+'</tr>').join('')+'</tbody></table></div><p class="w-empty" '+(body.length?'hidden':'')+'>没有符合条件的记录。</p></section>';
  }
  function operations(p) {
    if (!p.actions.length) return '';
    return '<section class="w-actions"><h2>操作</h2><div>'+p.actions.map(op=>'<a href="#'+p.id+'--'+op.id+'">'+esc(op.name)+' <span aria-hidden="true">→</span></a>').join('')+'</div></section>';
  }
  function topology() {
    return '<section class="w-topology"><header><h2>节点关系</h2><p>账号控制面与两类网络服务</p></header><div class="w-lines"><a class="w-parent" href="#accounts"><i aria-hidden="true"></i><b>QuietDesk</b><small>账号服务</small></a><div class="w-branches"><a href="#networks"><i aria-hidden="true"></i><b>Headscale</b><small>公共网络</small></a><a href="#relays"><i aria-hidden="true"></i><b>TLS Relay</b><small>平台中继</small></a></div></div></section>';
  }
  let resourceTab='networks',ticketTab='全部';
  function adminHome() {
    const data=pages.find(p=>p.id===resourceTab);
    return '<dl class="w-metrics">'+metric('登记设备','4','所有账号')+metric('在线设备','2','最近心跳')+metric('今日登录','6','UTC 当日')+metric('今日 ID 会话','3','其中 1 次失败')+'</dl><div class="w-workgrid"><div class="w-object-panel"><div class="w-tabs" aria-label="资源类型">'+[['networks','公共网络'],['relays','平台中继'],['devices','终端设备']].map(([id,t])=>'<button type="button" data-resource="'+id+'" aria-pressed="'+(id===resourceTab)+'">'+t+'</button>').join('')+'</div>'+tableHTML(data.title,data.data.head,rows.get(data.id),false,toolLink(data.id,'管理'+data.title))+'</div>'+topology()+'</div>';
  }
  function personalHome() {
    const deviceRows=rows.get('devices'),registered=deviceRows.filter(r=>!['待批准','已拒绝'].includes(r[2]));
    const pending=deviceRows.filter(r=>r[2]==='待批准');
    return '<div class="w-portal-grid"><section class="w-device-list"><header><h2>我的设备</h2>'+toolLink('devices','设备管理')+'</header>'+registered.map(r=>'<a class="w-device" href="#devices"><i aria-hidden="true" class="'+(r[1]==='macOS'?'w-desktop-icon':'w-tablet-icon')+'"></i><div><strong>'+esc(r[0])+'</strong><small>'+esc(r[1])+'</small></div><span class="w-status"><i class="'+(r[2]==='在线'?'online':'')+'"></i>'+esc(r[2])+'</span><span class="w-arrow">→</span></a>').join('')+'</section><section class="w-pending"><small>登录审批</small><h2>'+pending.length+' 个待确认请求</h2><p>'+ (pending.length?'核对 '+esc(pending[0][0])+' 的设备信息与来源。':'当前没有等待审批的设备。')+'</p>'+toolLink(pending.length?'devices--approve':'devices',pending.length?'复核新设备':'查看设备')+'</section></div><div class="w-resource-links">'+[['browser','浏览器设备目录','核对可信浏览器与短时票据。'],['lines','个人线路','查看组网方式与线路状态。'],['security','账号安全','管理验证方式和账号访问。']].map(([id,t,desc])=>'<a href="#'+id+'"><h2>'+t+'</h2><p>'+desc+'</p><span>→</span></a>').join('')+'</div>';
  }
  function orgHome(p) {
    const queue=rows.get('helpdesk');
    const chosen=queue.filter(r=>ticketTab==='全部'||(ticketTab==='待分配'?r[1]==='待分配':r[3]===ticketTab));
    const shifts=rows.get('booking');
    return '<div class="w-org-grid"><div><div class="w-tabs" aria-label="工单范围">'+['全部','进行中','待分配','已关闭'].map(t=>'<button type="button" data-ticket="'+t+'" aria-pressed="'+(ticketTab===t)+'">'+t+'</button>').join('')+'</div>'+tableHTML('工单队列',p.data.head,chosen,true,toolLink('helpdesk--filter','日期与时区'))+'</div><section class="w-shifts"><header><h2>班次与席位</h2><p>按设备查看可预约时段</p></header>'+shifts.map(s=>'<a href="#booking"><small>'+s[1]+'</small><strong>'+s[0]+'</strong><span>'+s[2]+' 个席位 · '+s[3]+'</span></a>').join('')+toolLink('booking','打开排班')+'</section></div>';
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
    const front=isLogin?'<form id="public-login" class="s-sheet"><h2>进入个人空间</h2><label>用户名或已验证邮箱<input autocomplete="off" required placeholder="lin（演示）"></label><label>演示密码<input autocomplete="off" type="password" required></label><label>动态码或恢复码（可选）<input autocomplete="off"></label><button class="w-primary">登录演示账号</button><a class="w-link" href="#public-sso">使用企业身份 →</a></form>':'<section class="s-sheet"><h2>企业身份提供方</h2><p>目录登录与浏览器转向由组织配置决定。</p>'+toolLink('public-sso--provider','选择提供方')+toolLink('signin','返回密码登录')+'</section>';
    const receipt=receipts.get(p.id);
    app.innerHTML='<main class="s-wrap"><header class="s-toolbar"><a href="#signin" class="w-wordmark">Quiet<span>Desk</span></a><span>账号服务</span></header><div class="w-login-grid"><div><p class="w-crumb">账号服务 &nbsp; / &nbsp; 身份验证</p><h1>'+p.title+'</h1><p>'+p.detail+'</p></div>'+front+'</div>'+(receipt?'<aside class="w-receipt" role="status"><b>'+esc(receipt[0])+'</b><span>'+esc(receipt[1])+'</span></aside>':'')+operations(p)+'</main>';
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
    const home=p===pages[0];
    const pageAction=home?({'web-admin':['accounts--create','创建账号'],'web-portal':['enroll','登记新设备'],'web-org':['helpdesk--create','新建工单']})[platform]:null;
    const head='<header class="w-pagehead"><div><p class="w-crumb">'+name+' &nbsp; / &nbsp; '+p.group+'</p><h1>'+p.title+'</h1><p>'+p.detail+'</p></div>'+(pageAction?'<a class="w-primary" href="#'+pageAction[0]+'">'+pageAction[1]+' <span>＋</span></a>':'')+'</header>';
    const body=home?(platform==='web-admin'?adminHome():platform==='web-org'?orgHome(p):personalHome()):(p.data?tableHTML(p.title,p.data.head,filters.get(p.id)||rows.get(p.id)):'')+operations(p);
    app.innerHTML=productBar()+'<div class="w-shell">'+navigation(p)+'<main class="w-main">'+head+(receipt?'<aside role="status" class="w-receipt"><b>'+esc(receipt[0])+'</b><span>'+esc(receipt[1])+'</span></aside>':'')+body+
      (p.id==='accounts'?'<p>'+toolLink('account-usage','查看 lin 的中继用量流水')+'</p>':'')+
      (p.id==='browser'?'<p>'+localLinkExternal('web-viewer.html','打开可信控制器')+'</p>':'')+'</main></div>';
    const menu=app.querySelector('.w-menu');
    app.classList.remove('nav-open');
    menu.onclick=()=>{const shown=app.classList.toggle('nav-open');menu.setAttribute('aria-expanded',String(shown));};
    app.querySelectorAll('[data-resource]').forEach(btn=>btn.onclick=()=>{resourceTab=btn.dataset.resource;render();app.querySelector('[data-resource="'+resourceTab+'"]').focus();});
    app.querySelectorAll('[data-ticket]').forEach(btn=>btn.onclick=()=>{ticketTab=btn.dataset.ticket;render();app.querySelector('[data-ticket="'+ticketTab+'"]').focus();});
    app.querySelectorAll('.w-search input').forEach(f=>f.oninput=()=>{const block=f.closest('.w-records');const tr=Array.from(block.querySelectorAll('tbody tr'));tr.forEach(row=>row.hidden=!row.textContent.toLowerCase().includes(f.value.toLowerCase()));block.querySelector('.w-empty').hidden=tr.some(row=>!row.hidden);});
    if(op) formDialog(p,op);
  }
  function localLinkExternal(href,title){return '<a class="w-link" href="'+href+'">'+title+' ↗</a>';}
  window.addEventListener('hashchange',render);
  render();
})();
