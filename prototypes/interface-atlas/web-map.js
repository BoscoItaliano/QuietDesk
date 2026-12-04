// Catalog shared by the offline workspaces and their source index.
(function () {
  const web = {};
  const templates = 'server/web/templates/';
  const table = (head, ...rows) => ({head, rows});
  const act = (id, name, result, ...fields) => ({id, name, result, fields});
  const select = (label, ...options) => ({label, options});
  const check = label => ({label, type:'checkbox'});
  const field = (label, type, placeholder) => ({label, type, placeholder});
  const page = (id, title, group, detail, file, data, actions = []) => ({
    id, title, group, detail, source: file.includes('/') ? file : templates + file + '.html', data, actions
  });
  const devices = table(['设备名称','平台','登记状态','账号','版本'],['Studio Mac','macOS','在线','lin','0.7.72'],['Fieldbook','Windows','离线','mei','0.7.71'],['DeskPad','iPadOS','在线','lin','0.7.72'],['Field Mac','macOS','离线','operator','0.7.71']);
  const history = table(['目标','开始时间（UTC）','结果','线路'],['Studio Mac','08:12','正常结束','局域网'],['Fieldbook','07:45','已拒绝','—'],['Pocket 7','07:30','已过期','—']);
  const account = select('角色','普通用户','管理员','超级管理员');
  const password = field('演示密码','password','使用示例值');
  const code = field('动态验证码','text','输入演示码');
  const approval = select('待批准的新设备','Pocket 7');
  const deviceActions = [
    act('rename','更改设备名称','已更新示例设备名称。',select('设备','Studio Mac','Fieldbook'),'新名称'),
    act('remove','移除并下线','已查看移除结果。此设备需要重新登记。',select('设备','Studio Mac','Fieldbook'))
  ];
  web['web-admin'] = [
    page('overview','运行总览','工作区','查看登记设备、在线心跳、当日登录与 ID 会话，跟进公共网络、中继和数据清理状态。','personal',null),
    page('accounts','平台账号','账号与设备','在可管理范围内查找账号，配置角色、设备额度和线路权限。','admin',
      table(['用户名','角色','状态','设备'],['lin','普通用户','正常','2'],['mei','普通用户','待验证','1'],['operator','管理员','正常','1']),[
      act('create','创建账号','示例账号已创建。','用户名','显示名称',field('邮箱','email','person@example.test'),password,account),
      act('permissions','编辑角色与权限','所选角色、设备上限及线路权限已预览。','用户名',account,field('设备上限','number','3'),check('使用公共网络'),check('配置个人线路'),check('发起 ID 连接'),check('接受 ID 连接')),
      act('quota','平台中继配额','已应用示例限速和日配额。','用户名',field('限速（Kbps，可选）','number','2048'),field('UTC 日流量（字节，可选）','number','104857600')),
      act('reset','重置密码并登出设备','示例密码已重置，须重新登录。','用户名',password),
      act('lifecycle','管理账号状态','已预览所选账号状态变更。','用户名',select('状态操作','停用账号','启用账号','解除暂停','删除账号'))
    ]),
    page('account-usage','账号中继流水','账号与设备','lin 的近 30 日已上报用量。UTC 日界划分 TCP、UDP 字节数和累计转接秒。','admin',
      table(['日期（UTC）','TCP 字节','UDP 字节','累计转接秒'],['12-03','104857600','29360128','729'],['12-02','7864320','2097152','210']),
      [act('quota','设置账号覆盖额度','演示生效额度已更新。留空继承平台默认值，0 表示不限。',field('限速（kbps，可选）','number'),field('每日字节（可选）','number'))]),
    page('devices','终端设备','账号与设备','按账号、平台、版本和在线状态定位登记的设备。','personal',devices,[
      act('filter','筛选登记设备','已按平台、账号与在线状态查看示例终端。',select('平台','所有平台','macOS','Windows','iPadOS','Android'),select('状态','所有状态','在线','离线'),'账号（可选）','版本（可选）'),deviceActions[1]]),
    page('networks','公共网络','基础设施','接入 Headscale，查看容量、健康和临时互通授权。仅超级管理员可管理实例。','admin',
      table(['公共实例','控制平面','分配状态','健康'],['East / 01','east.example.test','接受分配','正常'],['West / 02','west.example.test','暂停分配','待自检']),[
      act('node','接入或编辑 Headscale','已发起示例自检，等待实例返回健康状态。','实例名称',field('控制地址','url','https://east.example.test'),field('管理地址（可选）','url','https://admin.example.test'),field('管理 API Key','password','示例值'),'凭据失效时间（可选）',field('账号容量','number','100'),field('节点容量','number','200'),select('隔离方式','独立账号规则','autogroup:self'),field('活跃授权上限','number','10'),check('启用实例'),check('允许临时互通授权'),check('确认覆盖现有策略')),
      act('schedule','节点调度','已预览节点分配规则。',select('模式','自动选择','固定节点'),select('指定节点','East / 01','West / 02'),check('允许客户端覆盖')),
      act('lifecycle','实例维护','所选操作已在演示实例预览，清理和删除须满足服务端条件。',select('实例','East / 01','West / 02'),select('操作','自检','停止分配','恢复分配','清理','删除'))
    ]),
    page('migrations','跨实例迁移','基础设施','选择来源与目标实例，查看进行中的迁移、批量记录或回滚。','network_migrations',
      table(['账号或批次','来源','目标','进度'],['mei','West / 02','East / 01','等待迁移']),[
      act('move','安排迁移','已预览迁移队列。',select('来源实例','West / 02'),select('目标实例','East / 01'),select('范围','单个账号','来源实例所有账号'),'用户名（单账号时填写）'),
      act('rollback','回滚迁移','已预览回滚请求。','迁移账号')
    ]),
    page('relays','平台中继','基础设施','管理 TLS 中继、证书指纹、用量上报凭据及票据公钥。变更操作仅限超级管理员。','phase2',
      table(['节点','地址','区域','探测'],['Relay East','relay.example.test:443','华东','健康'],['Relay West','west.example.test:443','华西','尚未探测']),[
      act('edit','新增或编辑中继','探测已排队，尚待返回。','节点名称','地址与端口','所在地区','TLS 证书 SHA-256（可选）',check('启用节点')),
      act('probe','维护节点','已预览节点维护动作。',select('目标','Relay East','Relay West'),select('操作','自检','停用','启用','删除')),
      act('keys','用量密钥与票据公钥','示例用量密钥仅此页显示，演示用公钥参数可在此核对。',select('材料','生成用量密钥','查看票据公钥','查看启动参数'))
    ]),
    page('traffic','流量用量','基础设施','按 UTC 日期核算已上报的平台中继和公共 DERP 双向转发量，局域网和 P2P 直连不计入。','traffic',
      table(['账号','平台中继','公共 DERP','合计'],['lin','128 MiB','32 MiB','160 MiB'],['mei','未上报','18 MiB','18 MiB']),[
      act('period','统计范围','已展示该查询的统计口径。未上报的分项保留为空。',select('分组','账号','节点'),select('区间','今天（UTC）','近 7 天','近 30 天'),'账号或节点（可选）')
    ]),
    page('sessions','ID 会话记录','账号与设备','按设备、账号、时段及结果检查 ID 会话。仍活跃的授权可由管理员结束。','phase2',history,[
      act('filter','组合筛选','已预览会话查询条件。','账号（可选）','设备（可选）',field('开始（可选）','date'),field('结束（可选）','date'),select('结果','全部','正常结束','已拒绝','已过期')),
      act('end','结束活跃会话','示例会话授权已结束。','活跃会话编号')]),
    page('invites','注册邀请码','账号与设备','按用途、可用次数和有效期签发注册邀请码。','admin',
      table(['备注','使用次数','有效期','状态'],['现场团队','1 / 4','24 小时','可用']),[
      act('issue','创建邀请码','演示码 DEMO-INVITE，仅用于此稿。',field('使用次数','number','1'),field('有效小时','number','24'),'备注（可选）')]),
    page('settings','注册与服务策略','治理','管理账号准入、客户端版本、邮件、两步验证、限流及数据留存。仅超级管理员可修改。','admin',null,[
      act('login','认证与注册','已预览身份策略，开放注册或邀请注册需要可用邮件服务。',select('强制两步验证','不强制','仅管理员','所有账号'),select('注册方式','管理员创建','凭邀请码注册','开放注册'),field('服务基地址','url','https://desk.example.test')),
      act('mail','邮件服务','已预览 SMTP 连接配置。',select('动作','保存服务','移除服务'),'SMTP 主机',field('端口','number','465'),'发件地址','用户名（可选）',field('密码（可选）','password'),check('使用隐式 TLS')),
      act('baseline','服务与版本基线','已预览服务准入及速率参数。',field('证书有效天数','number'),field('在线心跳窗口（秒）','number'),field('审计保留期（天）','number'),'各平台最低版本',field('PoW 难度','number'),'端点限流次数与窗口'),
      act('connection','ID 连接与临时协助','已预览连接门槛，临时协助需要 ID 连接与平台中继。',check('允许 ID 连接'),check('开放一次性临时协助'),field('账号频率上限','number'),field('目标频率上限','number'),field('并发上限','number'),field('失败阈值','number'),field('暂停秒数','number')),
      act('baseline-id','最低安全策略','已预览 ID 验证码与固定密码基线。',select('验证码形态','6 位数字','6 位字母数字','8 位字母数字'),field('固定密码最短长度','number'),check('允许手动更新验证码'),check('允许固定密码')),
      act('routing','线路与中继策略','已预览平台限速、日配额与个人线路可用范围。',field('平台中继限速（Kbps）','number'),field('UTC 日配额（字节）','number'),check('开放个人线路'),'个人线路允许的地址范围（可选）')]),
    page('retention','数据留存','治理','会话记录、通知和过期令牌独立计时，记录清理结果按最近任务显示。','retention',null,[
      act('edit','调整保留期','已预览下一轮清理的保留策略。',field('连接记录（天，0 跟随审计）','number'),field('事件（1–168 小时）','number'),field('失效令牌（1–720 小时）','number'))]),
    page('abuse','举报与封禁','治理','处理举报，审查验证失败目标、自动暂停与当前封禁。','abuse',
      table(['对象','类型','原因','处置'],['DEMO-17','举报','疑似骚扰','待处理'],['Pocket 7','设备','连续认证失败','待复核']),[
      act('report','审理举报','已预览该举报的处置记录。','举报编号',select('处置','标记已处理','忽略','封禁设备','封禁账号')),
      act('ban','账号或设备封禁','已预览对象的封禁状态。',select('对象','账号','设备'),'标识符',select('动作','封禁','解除封禁','解除自动暂停'),'原因','到期时间（可选）'),
      act('lists','维护黑名单','已预览黑名单条目。',select('种类','IP 或网段','邮箱域名'),select('操作','加入','移除'),'IP、网段或域名','原因'),
      act('rules','滥用防护策略','已预览验证与举报限制。',check('注册请求工作量证明'),check('登录请求工作量证明'),check('找回密码工作量证明'),check('设备码工作量证明'),field('账号举报限制','number'))]),
    page('audit','管理审计','治理','筛选管理和认证事件，检查操作者、结果、目标及关联标识。','admin',
      table(['时间（UTC）','操作','操作者','结果'],['08:42','更新节点','operator','已记录'],['08:13','账号登录','lin','成功']),[
      act('filters','审计条件','已预览审计查询条件。','操作（可选）','操作者（可选）','目标账号（可选）','设备（可选）','IP（可选）'),act('csv','预览 CSV','示例导出包含当前查询范围的事件。')]),
    page('upgrade','服务升级','治理','比对本地版本与远端镜像摘要，查看守护容器、执行结果和回滚状态。','upgrade',
      table(['组件','当前状态','最近结果'],['账号服务','运行中','演示快照'],['更新守护容器','未接入','升级不可用']),[
      act('registry','检查远端镜像','示例检查完成。镜像检查与实际升级分别进行。'),act('daemon','查看软升级条件','检查守护进程、镜像摘要及升级执行阶段。',select('演示状态','守护容器未接入','执行中','健康失败并回滚')),act('apply','预览软升级确认','守护容器可用且存在新摘要时，管理员可确认更新；镜像替换后仍需等待健康检查。',select('运行条件','守护容器未接入','已检测到新摘要并接入守护容器'),check('已核对目标镜像与回滚条件')),act('cmd','查看命令行部署入口','请在实际部署页核对发行镜像摘要和 compose 配置。')])
  ];
  const email = field('演示邮箱','email','lin@example.test');
  const lineKinds = select('线路','个人 Headscale','官方 Tailscale');
  web['web-portal'] = [
    page('overview','我的工作台','个人空间','查看名下设备与在线状态，检查公共网络和已上报的平台中继用量。','personal',null),
    page('devices','我的设备','个人空间','检查已登记设备和待批准的新设备，核对平台、型号与来源后决定是否允许登录。','personal',
      table(['名称','平台','状态'],['Studio Mac','macOS','在线'],['DeskPad','iPadOS','离线'],['Pocket 7','Android','待批准']),[
      act('approve','复核新设备登录','已预览本次准入决定。',approval,select('决定','批准登录','拒绝登录')),...deviceActions]),
    page('enroll','登记新设备','个人空间','生成一次性登录链接，或查询设备上的八位短码后单独确认。','personal',null,[
      act('link','生成登录链接与二维码','一次性链接样例 DEMO-LINK。此稿不生成可用凭据。'),act('lookup','查询设备码','示例来源 192.0.2.7 · Android · Pocket 7。请继续核对登录。','设备码（XXXX-XXXX）'),act('confirm','确认设备码登录','已预览登记决定。',select('查询到的设备','Pocket 7 · Android · 192.0.2.7'),select('决定','确认登录','拒绝'))]),
    page('browser','浏览器设备目录','个人空间','账号目录签发或撤销短时票据。在可信控制器上另行核对主机邀请和完整指纹。','browser_host',
      table(['目标','控制器来源','凭据'],['Studio Mac','controller.example.test','未签发']),[
      act('ticket','签发浏览器票据','仅此页显示演示票据 DEMO-BROWSER。须另行取得主机邀请并在可信控制器核对设备。'),
      act('revoke','撤销已签发票据','该示例票据已撤销。'),act('locale','显示语言','已预览目录可用语言。',select('语言','浏览器语言','简体中文','English'))]),
    page('history','连接记录','个人空间','查看作为主控与被控参与的 ID 会话时间和处理结果。','phase2',history,[
      act('filter','筛选历史会话','已预览查询范围。','设备（可选）',field('起始日期（可选）','date'),field('截止日期（可选）','date'),select('结果','全部','正常结束','已拒绝','已过期'))]),
    page('lines','个人组网','连接线路','配置 Headscale 或 Tailscale。可用性受账号策略和凭据到期时间约束。','personal_lines',
      table(['线路','接入方式','凭据','状态'],['研究室','Headscale · 仅同步地址','无需配置','可用'],['移动设备','Tailscale · 共享密钥','已到期','不可用']),[
      act('address','仅同步地址','线路资料已预览，设备需自行登录组网。',lineKinds,'线路名称','Headscale HTTPS 地址（Headscale 时填写）'),
      act('shared','共享密钥接入','已预览预授权密钥接入。',lineKinds,'线路名称','Headscale 控制地址（Headscale 时填写）',field('可复用预授权密钥','password'),field('凭据到期时间 UTC','datetime-local')),
      act('managed-hs','托管 Headscale 签发','已预览管理凭据托管与授权。','线路名称',field('控制地址','url','https://mesh.example.test'),'Headscale 用户名',field('API Key','password'),check('同意账号服务托管管理凭据')),
      act('managed-ts','托管 Tailscale 签发','已预览 OAuth 客户端授权与标签。','线路名称','OAuth 客户端 ID',field('OAuth 客户端密钥','password'),'OAuth 授权标签',check('同意托管管理凭据')),
      act('manage','维护个人线路','已预览所选线路的状态。',select('线路','研究室','移动设备'),select('操作','重新启用','停用','删除'))]),
    page('relays','自托管中继','连接线路','保存节点地址、访问密钥及可选的证书指纹。','personal_relays',
      table(['名称','地址','凭据'],['工作室中继','studio.example.test:443','已配置']),[
      act('edit','配置中继','已预览中继配置。','名称','地址与端口',field('访问密钥','password'),'证书 SHA-256（可选）'),act('remove','删除节点','已预览删除自托管节点。',select('节点','工作室中继'))]),
    page('security','账号安全','身份','密码、两步验证、设备审批、通行密钥和网页登录会话在此管理。','personal',
      table(['浏览器','来源 IP','活动时间','会话'],['Chrome','192.0.2.8','08:20 UTC','当前会话'],['Safari','192.0.2.9','昨天','其他会话']),[
      act('password','更改登录密码','演示密码变更后需要重新登录。',field('当前演示密码','password'),field('新演示密码','password')),
      act('totp','设置两步验证','开启后查看一次性恢复码。管理员强制策略生效时，关闭操作不可用。',select('操作','绑定验证器并确认','关闭两步验证'),code),
      act('access','新设备准入偏好','已预览准入与提醒偏好。',check('有其他有效设备时先批准新设备'),check('向已验证邮箱发送提醒')),
      act('passkey','登记或撤销通行密钥','已预览登记条件。须先开启两步验证，且浏览器支持 WebAuthn。',select('操作','登记','撤销'),'密钥名称',code),
      act('sessions','退出网页会话','已预览会话撤销范围。',select('范围','此浏览器','其他指定浏览器','全部网页会话'))]),
    page('signin','登录与账号恢复','身份','支持密码与动态码登录，按注册策略开放邮箱验证和自助恢复。','auth',null,[
      act('login','密码登录','登录流样例已完成。','用户名或已验证邮箱',password,'动态验证码或恢复码（可选）'),
      act('register','注册账号','示例注册已进入邮箱验证步骤。','用户名','显示名称（可选）',email,password,'邀请码（邀请注册时填写）'),
      act('verify','验证邮箱','已预览邮箱验证结果。',email,'六位邮箱验证码'),
      act('forgot','找回密码','已预览验证码发送结果。',email),act('reset','重置密码','已预览重置结果。',email,'邮箱验证码',password),
      act('link','打开一次性登录链接','已预览短时链接的确认与过期。',select('链接状态','待确认','已过期','已使用')),
      act('challenge','登录验证状态','根据演示条件查看验证进度或失败后重新尝试。',select('条件','需要浏览器验证','验证失败','服务强制绑定 TOTP')),act('setup','首次服务初始化','已预览超级管理员和首个公共网络初始化。',field('对外 HTTPS 地址','url','https://desk.example.test'),'超级管理员用户名',password,'初始 Headscale 控制地址（可选）','初始管理地址（可选）',field('API Key（可选）','password'))]),
    page('public-sso','企业登录','身份','选择组织配置的身份提供方，完成外部转向或本地目录验证后再核对账号。','oidc',null,[
      act('provider','选择身份提供方','按所选提供方预览身份验证下一步。',select('身份提供方','OIDC 提供方','SAML 提供方','LDAP 目录')),
      act('directory','目录账号登录','示例账号已提交，等待目录回复。','目录用户名',field('演示目录口令','password')),
      act('confirm','确认企业登录','样例已核对企业身份；若身份源未完成 MFA，仍须输入动态码或恢复码。','动态码或恢复码（身份源已完成 MFA 时可选）')]),
    page('enterprise','企业身份','身份','按服务配置提供 OIDC、SAML 或 LDAP。完成身份核对后，可以关联或解除企业账号。','oidc',null,[
      act('start','企业登录','已预览所选身份提供方的下一步。',select('身份来源','OIDC 转发','SAML 转发','LDAP 目录登录')),
      act('ldap','目录凭据验证','已预览目录身份确认。','目录用户名',field('目录演示密码','password')),
      act('confirm','关联或确认身份','已预览企业身份和本地账号的配对确认。',password,'动态验证码（可选）'),
      act('unlink','解除企业关联','解除后会退出由该身份方式建立的网页会话。',select('企业身份','North Studio · 演示提供方'))])
  ];
  const machine = select('组织设备','Studio Mac','Fieldbook');
  const group = select('设备组','设计室','测试室');
  const ticket = select('工单','QD-08 · 显示器连接','QD-11 · 远程协助');
  const staff = select('技术员','lin','mei');
  const utc = label => field(label,'datetime-local');
  web['web-org'] = [
    page('helpdesk','服务台','服务工作','跟进开放工单，查看责任人、解决期限和累计协助时长。','helpdesk',
      table(['问题摘要','技术员','期限','状态'],['QD-08 · 显示器连接','lin','10:00','进行中'],['QD-11 · 远程协助','待分配','11:30','进行中'],['QD-04 · 显示缩放','mei','昨天','已关闭']),[
      act('create','新建工单','示例工单已进入待分配队列。','问题摘要',field('解决时限（分钟）','number','60')),
      act('filter','按日期和时区查看','已预览指定日的工单。',field('创建日期','date'),'IANA 时区')]),
    page('ticket','工单详情','服务工作','打开工单后按参与者角色处理归属、临时协助、关联事件和评价。','helpdesk',
      table(['协助邀请','会话','处理状态'],['INV-DEMO','—','等待受助人确认']),[
      act('claim','领取工单','示例工单已由技术员领取。',ticket),act('transfer','分配或转派','旧邀请已撤销，受助人须重新提交邀请。',ticket,staff),
      act('assist','关联临时协助','邀请码已关联。技术员须通过客户端加入，受助设备仍须现场确认。','设备生成的演示邀请码'),
      act('lifecycle','更新工单状态','已预览工单处理状态。',ticket,select('动作','关闭','取消并撤销协助授权','重开')),
      act('rating','评价已关闭工单','示例工单已记录评价。',select('满意度','5 · 很满意','4 · 满意','3 · 一般','2 · 不满意','1 · 很不满意'))]),
    page('booking','排班与预约','服务工作','用班次时区安排工单、认领设备席位并查看已确认的工时。','booking',
      table(['工作时段','设备','并发席位','预约状态'],['09:00–12:00','Studio Mac','2','等待认领'],['14:00–16:00','Fieldbook','1','已认领']),[
      act('shift','新增或编辑班次','示例班次已预览。',machine,'班次时区','开始时间（含 UTC 偏移）','结束时间（含 UTC 偏移）',field('并发席位（1–100）','number','2')),
      act('book','预约或重新安排','已预览预约时段。',ticket,'目标班次','开始时间（含偏移）','结束时间（含偏移）'),
      act('seat','管理预约席位','已预览席位状态。认领后仍须通过服务台现场确认。',ticket,select('操作','认领席位','释放席位','取消预约')),
      act('report','查看使用报表','按已确认服务台会话累加工时，设备占用按认领时段统计。',field('日期','date'),'显示时区')]),
    page('directory','组织与设备组','成员与资产','创建或加入组织，管理组织名称、设备归属和组间移动。','organizations',
      table(['设备组','设备','成员'],['设计室','Studio Mac','lin'],['测试室','Fieldbook','mei']),[
      act('org','创建、加入或重命名组织','已预览组织成员入口。',select('操作','创建组织','加入组织','修改组织名称'),'名称或组织邀请码'),
      act('groups','维护设备组','删除组后成员设备回到未分组。',select('操作','新建','重命名','删除'),group,'组名（可选）'),
      act('machines','调整设备归属','已预览受影响设备的组织与分组。',machine,select('操作','加入自己的设备','移到指定组','设为未分组','移出组织'),group)]),
    page('members','成员与邀请','成员与资产','管理角色、组织归属、一次性成员邀请与设备入组凭据。','organizations',
      table(['成员','角色','负责设备'],['lin','所有者','Studio Mac'],['mei','技术员','Fieldbook']),[
      act('roles','管理成员身份','移交所有权后，原所有者成为管理员。离开组织会移除其加入的设备。',staff,select('操作','设为管理员','设为成员','移交所有权','移除成员','退出组织')),
      act('invite','签发或撤销成员邀请','成员邀请码 24 小时有效，可由一个账号使用。',select('操作','签发邀请码','撤销邀请码')),
      act('deploy','设备入组邀请','演示入组凭据仅在签发页展示。',select('操作','签发','撤销'),group,'设备持有成员 ID',field('使用次数','number','1'),field('有效分钟','number','30'))]),
    page('health','资产与健康','成员与资产','按设备授权采集资产、磁盘状态和在线告警，区分尚未采集、陈旧与采集失败。','organization_health',
      table(['受管设备','数据卷可用','采样状态','告警'],['Studio Mac','9%','有效','空间不足'],['Fieldbook','—','未采集','未知']),[
      act('report','管理设备上报','停用将清除该设备的资产与健康数据。',machine,select('操作','启用上报','停用并删除数据','预览设备 CSV')),
      act('quiet','静默告警','已预览设备通知设置。磁盘 ≤10% 告警，≥15% 恢复。',machine,select('动作','静默一小时','结束静默'))]),
    page('updates','Windows 受管更新','成员与资产','核对发行包、指纹、时间窗口与试点，按端点回执决定下一批放行。','organization-updates',
      table(['设备','批次','端点状态','结果'],['Fieldbook','试点','在线','待预检']),[
      act('approve','批准更新计划','预检与安装由端点执行，须在窗口内确认。',group,'目标设备','试点设备','文件版本','SHA-256','Authenticode 发行证书指纹',utc('开始（UTC）'),utc('结束（UTC）'),check('已核对恢复要求与发行来源')),
      act('rollout','管理更新批次','本样例试点仍待预检，放行下一批的条件尚未满足。',select('检查内容','检查下一批放行条件','查看停止计划的影响'))]),
    page('access','委派与审批','访问与审计','将技术员、登记设备、来源网段和有效时段绑定，审批一次桌面访问。','organization_access',
      table(['设备','申请者','复核','期限'],['Studio Mac','mei','待复核','09:30 UTC']),[
      act('delegate','建立或撤销技术员委派','示例委派受设备、时间及来源范围约束。',select('操作','建立','撤销'),group,'技术员账号 ID','登记设备 UUID','允许的 CIDR',utc('开始（可选）'),utc('截止（最长 30 天）')),
      act('request','申请桌面访问','待复核。批准后仍须从登记设备与允许网段连接，并取得被控端确认。','有效委派 ID',machine,field('有效分钟（1–60）','number','15')),
      act('decision','审批或撤销申请','已预览一次连接审批的状态。',select('操作','批准一次','拒绝','撤销已批准申请'))]),
    page('policy','受管桌面策略','访问与审计','核对目标和观看设备后验证桌面连接。兼容的 macOS 受管主机支持数据规则和空闲锁定。','organization_access',null,[
      act('verify','连接或空闲恢复验证','示例验证五分钟内有效，仅可签发一次授权。',machine,'观看设备 UUID','恢复时的会话 ID（可选）','恢复时的挑战 ID（可选）',select('验证方式','TOTP','已启用通行密钥'),'动态验证码（TOTP 时填写）'),
      act('rules','桌面数据规则','已预览策略。兼容主机在规则变更时结束受影响会话。',check('每次连接前再次验证'),field('空闲锁定（0 或 15–60 秒）','number','30'),check('允许通行密钥'),check('阻止观看端发文件'),check('阻止主机发文件'),check('阻止观看端发文字或图片'),check('阻止主机发文字或图片'),check('禁止会话录制授权'),code),
      act('host','管理强制条件访问','兼容主机启用后仅接受经审批、现场确认的团队桌面连接。',select('组织设备范围','含不兼容设备','所有受管主机均报告相应能力'),select('动作','启用条件访问','停用条件访问'))]),
    page('activity','组织审计与通知','访问与审计','按时间查看授权事件，管理导出令牌、来访、上下线及磁盘邮件通知。','organization_activity',
      table(['编号','事件','操作者','结果'],['A-101','领取授权','lin','成功'],['A-100','设备上线','Studio Mac','已记录']),[
      act('export','筛选或预览审计 CSV','已预览此页事件。',field('开始 Unix 秒','number'),field('截止 Unix 秒（不含）','number')),
      act('mail','邮件通知','通知送达当前账号的已验证邮箱。',select('偏好','订阅','关闭')),
      act('token','管理审计令牌','本地会话按范围签发，企业关联会话不可签发。密钥仅首次显示。',select('动作','签发','撤销'),select('范围','读取审计','导出 CSV'),field('有效期（1–24 小时）','number','1'))]),
    page('hooks','出站订阅','访问与审计','创建 HTTPS 订阅、轮换签名密钥，检查失败和已投递的事件。','organization_webhooks',
      table(['事件','尝试次数','HTTP','处理状态'],['A-101','1','200','已投递'],['A-100','5','503','死信']),[
      act('create','创建订阅','示例签名密钥仅首次显示。',field('HTTPS 接收地址','url','https://hooks.example.test'),select('事件范围','授权审计（SIEM）','服务台建单信号')),
      act('manage','管理签名与投递','可检查死信，具备条件的投递可请求重放。',select('操作','轮换签名密钥','撤销订阅','仅查看死信','重放已投递或死信事件'))]),
    page('archive','事件归档','访问与审计','按双方同意归档“授权已领取”事件。最长保留 30 天，归档内容为审计摘录。','organization_archive',
      table(['审计号','控制端','被控端','状态'],['A-101','已同意','待确认','等待双方同意']),[
      act('consent','归档同意','此样例仍需另一位参与者同意。撤回将清除归档与工单引用。',select('决定','同意此事件','拒绝','撤回同意')),
      act('excerpt','查阅和关联已归档摘录','仅能关联同一组织、由双方处理的开放工单。',select('操作','确认摘录并关联','取消工单关联','删除归档'),ticket)]),
    page('integrations','外部集成','访问与审计','审核外部设备的协助请求并管理短时、限定范围的集成令牌。','organization_integrations',
      table(['设备','原因','当前状态'],['Studio Mac','连接排查','待人工确认']),[
      act('request','处理协助请求','批准表示同意继续沟通。屏幕协助仍需独立邀请和现场确认。',select('处置','批准继续沟通','拒绝','撤销批准')),
      act('key','签发或撤销设备令牌','示例令牌限所选设备和范围，密钥仅显示一次。',select('动作','签发','撤销'),machine,field('有效分钟（1–60）','number','15'),check('查询在线状态'),check('提交协助请求'),check('查询请求状态'),check('撤销请求'))])
  ];
  const controller = 'tailnet/internal/browserhost/controller/';
  const mediaPage = (id, title, detail, source = controller+'controller.js') => page(id,title,'会话',detail,source,null);
  web['web-viewer'] = [
    mediaPage('pair','验证主机邀请','核对完整 SHA-256 指纹。账号路由另需独立目录票据，TURN 分配可选。',controller+'index.html'),
    mediaPage('trust','已保存主机与语言','控制器可记住已验证身份，指纹变化须重新核对；支持跟随浏览器、中英文。',controller+'index.html'),
    mediaPage('waiting','等待主机确认','主机现场批准观看前隐藏视频。拒绝、失效或能力缺失均需显示具体原因。'),
    mediaPage('session','浏览器桌面','已授权样例会话。画面与共享声音、键鼠、协作能力各自协商。'),
    mediaPage('controls','键鼠、显示器与声音','请求持续控制、切回仅观看，缩放或切换共享显示器。焦点离开时释放输入。'),
    mediaPage('collaboration','聊天、文字与文件','协作获单独授权后可发送消息、预览剪贴板草稿、选择文件及保存位置或取消。'),
    mediaPage('ended','结束与失效','查看主机拒绝、主机结束、解码不可用或邀请过期结果，并返回配对。')
  ];
  web['web-tv'] = [
    mediaPage('pair','电视与 ChromeOS 仅观看','输入邀请，核对完整主机指纹，按方向键移动焦点、确认键选择。'),
    mediaPage('waiting','等待现场同意','直至主机批准才展示画面。'),
    mediaPage('session','大屏观看','显示共享画面和目标；返回键、切换到后台或断开时结束会话。'),
    mediaPage('ended','退出观看','区分正常结束、主机拒绝、浏览器缺少视频或安全能力。')
  ];
  web['web-lab'] = [
    mediaPage('fixture','本地浏览器实验','独立回环 WebRTC 夹具，仅演示 H.264 色块、单次票据、一次获准的点击和结束。','prototypes/browser-control/page.html')
  ];
  window.WEB_ATLAS = web;
  const entries = [];
  for (const [platform, pages] of Object.entries(web)) {
    for (const item of pages) {
      entries.push({platform,view:item.id,title:item.title,detail:item.detail,source:item.source});
      for (const op of item.actions) entries.push({platform,view:item.id+'--'+op.id,title:op.name,detail:op.result,source:(item.id==='signin' && op.id==='link')?'server/internal/web/auth.go':item.source});
    }
  }
  window.DESIGN_MAP = (window.DESIGN_MAP || []).concat(entries);
})();
