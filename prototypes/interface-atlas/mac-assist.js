(() => {
  const mount=document.getElementById('guest'), views=window.MAC_GUEST;
  let control=false, reason='共享已经停止。', registered=false, viewOnly=false, permission=false;
  const action=(target,label,primary=false)=>'<a class="mac-btn '+(primary?'primary':'')+'" href="#'+target+'">'+label+'</a>';
  const button=(id,label,primary=false)=>'<button type="button" class="mac-btn '+(primary?'primary':'')+'" data-act="'+id+'">'+label+'</button>';
  const group=(...items)=>'<div class="mac-actions">'+items.join('')+'</div>';
  const select=(id,label,options,selected=0)=>'<label class="mac-label">'+label+'<select id="'+id+'">'+options.map((o,i)=>'<option '+(selected===i?'selected':'')+'>'+o+'</option>').join('')+'</select></label>';
  const input=(name,placeholder)=>'<label class="mac-label">'+name+'<input placeholder="'+placeholder+'" autocomplete="off"></label>';
  function draw(){
    const id=Object.hasOwn(views,location.hash.slice(1))?location.hash.slice(1):'invite',v=views[id];
    const content={
      invite:select('profile','程序配置（样例）',['普通协助','品牌配置 · 仅观看'],viewOnly?1:0)+(viewOnly?'':input('账号服务器','https://account.example.invalid'))+input('协助码（领取时填写）','输入对方提供的协助码')+group(button('generate','生成演示协助码',true),button('claim','领取邀请'))+'<p role="status" id="guest-status"></p>'+group(action('application','登记本机 App…'),action('sdk','宿主调用预览')),
      waiting:'<div class="mac-readout">QD · DEMO · 42</div><p>请通过可信渠道把演示协助码提供给技术员。</p>'+group(action('consent','模拟技术员已领取',true),button('expire','预览过期'),button('stop','结束协助')),
      consent:'<dl class="mac-metric"><div><dt>服务提供者</dt><dd>工作室支持（演示）</dd></div><div><dt>技术员</dt><dd>林沐（演示）</dd></div></dl>'+select('perm','屏幕录制权限场景',['等待系统授权','已生效（样例）'],permission?1:0)+group(action('window','选择一个窗口…',true),permission?action('desktop','同意观看主屏幕'):'<button class="mac-btn" disabled>主屏幕 · 待屏幕录制权限</button>',button('deny','拒绝邀请'))+group(action('application','登记的 App 与选窗')),
      window:'<div class="wall-preview" aria-label="选定窗口的样例缩略图"><span>预览　/　排版参考.pdf</span></div><p>选中窗口 · 排版参考.pdf</p>'+group(action('single','确认此演示窗口',true),button('cancel-picker','取消选择')),
      application:'<p>系统要求 macOS 15.2 或更高版本。</p>'+select('app','选择要登记的本机应用',['预览（样例）'])+'<p>'+ (registered?'本次已登记预览，仍须确认具体窗口。':'尚未登记。')+'</p>'+group(button('register',registered?'移除登记':'登记此演示应用'),registered?action('window','打开并核对窗口',true):'',action('invite','返回')),
      desktop:'<p class="mac-key">'+(control?'已允许键鼠控制（样例）':'当前仅观看主显示器')+'</p>'+(viewOnly?'<p>品牌配置仅允许观看。</p>':select('input-perm','辅助功能场景',['等待系统授权','已生效（样例）'],permission?1:0))+group(viewOnly?'':permission?button('toggle',control?'撤回键鼠控制':'允许本次键鼠控制'):'<button class="mac-btn" disabled>等待辅助功能权限</button>',button('stop','结束并退出')),
      single:'<div class="mac-status">固定窗口 · 仅观看</div>'+group(button('close-window','模拟窗口关闭'),button('stop','结束并退出')),
      ended:'<div class="mac-status">'+reason+'</div>'+group(action('invite','返回演示起点',true)),
      sdk:'<dl class="mac-metric"><div><dt>接口</dt><dd>Host SDK v1</dd></div><div><dt>可见状态</dt><dd>ready</dd></div></dl>'+group(action('invite','显示本地面板',true),button('stop','结束本实例'))
    };
    const stage=['invite','waiting','application','sdk'].includes(id)?0:['consent','window'].includes(id)?1:2;
    document.querySelectorAll('#guest-stages li').forEach((step,i)=>{if(i===stage)step.setAttribute('aria-current','step');else step.removeAttribute('aria-current')});
    mount.innerHTML='<div class="mac-k">步骤 '+(stage+1)+' / 3</div><h1>'+v[0]+'</h1><p>'+v[2]+'</p>'+content[id];
  }
  mount.addEventListener('change',e=>{if(e.target.id==='profile')viewOnly=!!e.target.selectedIndex;else if(['perm','input-perm'].includes(e.target.id)){permission=!!e.target.selectedIndex;if(!permission)control=false}draw()});
  mount.addEventListener('click',e=>{
    const key=e.target.closest('[data-act]')?.dataset.act;if(!key)return;
    if(key==='generate'||key==='claim'){
      const inputs=[...mount.querySelectorAll('input')];
      if(!viewOnly&&!inputs[0].value.trim()||key==='claim'&&!inputs.at(-1).value.trim()){mount.querySelector('#guest-status').textContent='请填写服务器或所需协助码，也可选择预设服务器的品牌样例。';return}
      location.hash=key==='generate'?'waiting':'consent';return;
    }
    if(key==='register'){registered=!registered;draw();return}
    if(key==='toggle'){control=!control;draw();return}
    reason=({deny:'已拒绝该邀请。',expire:'协助码已过期。','cancel-picker':'窗口选择已取消。','close-window':'共享窗口已关闭。',stop:'本次协助已结束。'})[key];
    control=false;registered=false;location.hash='ended';
  });
  window.addEventListener('hashchange',()=>{if(location.hash==='#desktop'){permission=false;control=false}draw()});draw();
})();
