/* Screen references use the current repository's UI owners. */
(() => {
  const ios = 'ios/QuietDeskMobile/';
  const android = 'android/app/src/main/java/local/quietdesk/mobile/';
  const connection = 'MobileConnectionViews', session = 'MobileOperationsPanel', main = 'MainActivity', activity = 'session/SessionActivity';
  const account = 'MobileAccountViews', accountActivity = 'account/AccountActivity';
  const host = 'host/HostSharingActivity';
  const screens = [
    ['home','连接工作台','设备','常用设备、扫码邀请、账号 ID 与手动连接入口。',connection,main],
    ['devices','设备列表','设备','搜索已保存、附近与账号设备，区分可发现、离线与本机记录。',connection,main],
    ['device','连接资料','设备','已保存记录的编辑、删除、局域网唤醒及重新连接。',connection,main],
    ['id-connect','设备 ID','设备','登录账号后输入九位设备 ID，跨账号需验证码或固定密码。',connection,main],
    ['manual','手动连接','设备','设备名称、主机、端口、配对码与直连／中继策略。',connection,main],
    ['scan','扫码与邀请','设备','扫描邀请、手动粘贴、导入预览；摄像头拒绝时可改用手动。','MobileQRScannerView','qr/QrScannerActivity'],
    ['approval','连接确认','会话','等待对方批准、核对双方校验号，以及取消、拒绝与重试。','MobileSessionView',activity],
    ['session','远程桌面','会话','查看画面、触控／指针输入、收起工具、旋转、断开。','MobileSessionView',activity],
    ['input','输入与键位','会话','电脑键盘、输入法、修饰键、虚拟鼠标与游戏触屏键位。','MobileComputerKeyboard',activity],
    ['display','画面与显示器','会话','目标显示屏、分辨率、编码、帧率与画质预设或自定义码率。',session,activity],
    ['privacy','安全与系统','会话','有能力和授权才显示锁屏、解锁、显示效果、电源与桌面快捷操作。',session,activity],
    ['grants','会话授权','会话','按远端协商结果分别显示观看、输入、文件、录制和其他权限。',session,activity],
    ['chat','会话聊天','会话','双端同意后才能收发当前会话内的消息。',session,'session/SessionChatPanel'],
    ['capture','截图与录制','会话','单次截图、目录选择、本机录制请求、同意／拒绝与录制停止。','MobileSessionView','session/RemoteScreenshot'],
    ['collab','标注与语音','会话','授权的画笔、清除标注、接收语音或按住说话。','MobileCollaborationSurface','session/CollaborationSurface'],
    ['clipboard','剪贴板与文件','会话','按方向授权的文字／文件发送、接收确认与保存。','MobileSessionClipboardPage',activity],
    ['route','连接详情','会话','检查当前路径、协商画面和延迟；断线、失败与重试。',session,activity],
    ['account','我的账号','账号','服务器、登录及设备列表，重命名／移除、确认设备码、网页管理。',account,accountActivity],
    ['login','登录与服务器','账号','服务器指纹、密码与两步验证、设备码、扫码确认及取消。',account,accountActivity],
    ['book','地址簿','账号','分组、备注、标签、置顶、待同步及冲突处理。','/Sources/QuietDeskCore/AccountAddressBookViews.swift','account/DeviceDirectory'],
    ['team','团队目录','账号','选组织、按授权查看设备；确认将本机加入所选组织。','/Sources/QuietDeskCore/AccountTeamDirectory.swift','account/TeamDirectory'],
    ['wake','站点唤醒','账号','目标站点、代发代理与网卡登记，发起、查询或取消唤醒任务。','/Sources/QuietDeskCore/AccountWakeView.swift','account/SiteWake'],
    ['files','账号文件','账号','浏览获准目录、返回上级、上传、下载、取消及导出。','MobileAccountFilesSheet','files/AccountFilesActivity'],
    ['notes','会后留言','账号','成功结束普通 ID 会话并单独授权后，一条留言等待指定设备手动打开。','MobileSessionNotesView','account/SessionNotesActivity'],
    ['assist','临时协助','协助','领取或生成一次协助邀请、等待现场应答；技术员观看或获准控制。','MobileAssistanceView','session/AssistanceActivity'],
    ['share','共享本机屏幕','协助','临时邀请；现场确认、系统广播选择器、广播中与结束，仅观看。','MobileBroadcastShare',null],
    ['host','本机共享','协助','本机同意系统录屏、前台通知、共享音频、无障碍输入、断开访问者。',null,host],
    ['host-policy','本机访问策略','协助','ID 验证方式、验证码轮换、固定密码、受信设备及传统连接授权。',null,host],
    ['visitors','名单与来访','协助','黑白名单模式、来访审批结果、添加身份、拉黑／举报。',null,'host/HostIDListsDialog'],
    ['camera','现场摄像','协助','后置镜头单独授权、冻结画面标注、双向语音与停止共享。','FieldCameraPreview','session/FieldCameraActivity'],
    ['settings','设置','设置','账号、语言、网络、更新与匿名诊断出口。',connection,main],
    ['lines','账号线路','设置','自动／固定公共节点、服务端锁定、个人线路登录与到期提醒。','MobileAccountLinesSheet','account/AccountLinesDialog'],
    ['tailnet','Tailscale / Headscale','设置','官方／自建节点分别启停、登录、退出，选择在线节点填入连接。','MobileTailnetSettingsSheet','NetworkTunnelDialogs'],
    ['relay','自建中继','设置','节点地址、接入密钥、证书指纹、打洞策略、测速及管理。','MobileRelaySettingsSheet',main],
    ['proxy','出站代理','设置','账号、应用中继与设备直连三个范围；HTTP CONNECT / SOCKS5、认证与强制路由。','MobileOutboundProxySettings','storage/OutboundProxySettings'],
    ['mapping','TCP 端口映射','设置','本地回环端口、远端目标、等待对端批准、启停和删除规则。','MobilePortMappingSheet','NetworkTunnelDialogs'],
    ['diagnostic','匿名诊断','设置','预览脱敏报告并明确导出，支持重试及取消。',connection,'DiagnosticReport'],
    ['update','版本与更新','设置','检查签名更新清单、查看发布说明与升级状态；平台安装方式不同。','MobileUpdateSheet','update/AndroidUpdater']
  ];
  const entries = [];
  for (const platform of ['iphone','ipad','android','android-tablet']) {
    const apple = platform === 'iphone' || platform === 'ipad';
    for (const [view,title,group,detail,swift,java] of screens) {
      const file = apple ? swift : java;
      if (file) entries.push({platform,view,title,group,detail,source:file.startsWith('/') ? file.slice(1) : (apple ? ios + file + '.swift' : android + file + '.java')});
    }
  }
  window.DESIGN_MAP = (window.DESIGN_MAP || []).concat(entries);
})();
