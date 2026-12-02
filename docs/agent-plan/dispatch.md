# 工作包派工表

[先读总方案](README.md) · [验收约定](acceptance.md) · [竞品追踪表](coverage.md)

编号保持既有 01–69 的主题。此表记录本方案重新梳理的技术前置，按前置领取。字母用于查找领域；后面的领域可以提前开工。相同源码入口同时有人修改时依总方案约定预约写入窗口。“待领取”表示尚未指派；仓库中有相关基础的项目要先查差额。

## A　接入、无人值守与画质

| 任务卡 | 负责方向 | 技术前置 | 状态 |
| --- | --- | --- | --- |
| [RWP-01　能力注册与双核心协商](cards/RWP-01.md) | 协议 | 可直接开始 | 已验收双核心与新旧互通，物理网络组合待验 |
| [RWP-02　Swift 应用会话扩展入口](cards/RWP-02.md) | Apple | RWP-01 | 已验收双会话、实时撤权、旧端重连与 iPad 模拟器旋转 |
| [RWP-03　实机台账与用户主动导出诊断](cards/RWP-03.md) | 质量 | 可直接开始 | 四端已接入，移动模拟器已验，物理机基线待验 |
| [RWP-04　用户设备与受管主机身份关联](cards/RWP-04.md) | 服务端 | 可直接开始 | 服务端与 Go 内核已验收 |
| [RWP-05　可选的 Windows 受管安装与服务生命周期](cards/RWP-05.md) | Windows | RWP-03 | 受管包与权限边界已验，原生 Windows 生命周期待验 |
| [RWP-06　锁屏、登录及重启后的会话恢复](cards/RWP-06.md) | Windows | RWP-01、RWP-05 | 源端状态隔离已合并；Windows VM 状态机已验，真实 UAC/用户切换待验 |
| [RWP-07　机器身份、可见性和撤销](cards/RWP-07.md) | Windows | RWP-04、RWP-06 | 机器登记、撤销和租约已合入；SCM/SID/DPAPI 重启等本机行为待验 |
| [RWP-08　服务更新、回滚和卸载](cards/RWP-08.md) | Windows | RWP-07 | 已合入，双架构编译、升级回退和首次安装中断恢复已测；真实 UAC/SCM 待验 |
| [RWP-09　隐私屏、静音、结束锁屏和本地控制](cards/RWP-09.md) | Windows | RWP-01、RWP-05 | 开发中，Windows 会话效果及本机恢复 |
| [RWP-10　Rust 主控画质协商](cards/RWP-10.md) | 协议 | RWP-01 | 画质协商已验；物理高刷待验 |
| [RWP-11　Windows HEVC 与高刷新率](cards/RWP-11.md) | 媒体 | RWP-10 | HEVC 双端接入与回退已合并；仍限 60 fps，暂无高刷实机 |
| [RWP-12　Windows 主控工具与线路入口补差](cards/RWP-12.md) | Windows | RWP-01 | 工具已合并；Win11 ARM64 隔离 VM 及 x64 模拟执行已验 |
| [RWP-13　macOS 被控连接生命周期拆分](cards/RWP-13.md) | Apple | RWP-02 | 入站生命周期与双窗隔离已验，真实采集与 TCC 待验 |
| [RWP-14　macOS 重启后可达性与登录态交接](cards/RWP-14.md) | Apple | RWP-04、RWP-13 | 机器心跳及登录后交接已合并，真实双架构系统批准待验 |
| [RWP-15　Android 传统配对、组网发布与画质补差](cards/RWP-15.md) | 移动 | RWP-10 | 传统配对与组网发布已合并；厂商物理机待验 |
| [RWP-16　Authenticode、macOS 公证与交付身份](cards/RWP-16.md) | 发行 | RWP-03 | 自愿启用的签名与公证流程已合并；正式发布身份及公证待验 |
| [RWP-17　桌面可接入性与发行验收](cards/RWP-17.md) | 质量 | RWP-05、RWP-06、RWP-07、RWP-08、RWP-09、RWP-11、RWP-12、RWP-14、RWP-15、RWP-16 | 待领取 |

## B　日常协助与设备目录

| 任务卡 | 负责方向 | 技术前置 | 状态 |
| --- | --- | --- | --- |
| [RWP-18　会话权限、聊天、录制告知和预设协议](cards/RWP-18.md) | 协议 | RWP-01 | 双核心权限与工具契约已验收 |
| [RWP-19　macOS 会话工具与本地录制](cards/RWP-19.md) | Apple | RWP-02、RWP-18 | Mac 会话工具、iOS↔Mac 回环与本地录制已合入；真实权限/电源操作待验 |
| [RWP-20　Windows 会话工具与本地录制](cards/RWP-20.md) | Windows | RWP-12、RWP-18 | 已合入，双架构编译、录制分段与撤权回执已验；Windows 原生 UI 待验 |
| [RWP-21　iOS/iPadOS 会话工具](cards/RWP-21.md) | 移动 | RWP-02、RWP-18 | iOS/iPadOS 模拟器已验，导出目标与物理机等场景待验 |
| [RWP-22　Android 会话工具](cards/RWP-22.md) | 移动 | RWP-15、RWP-18 | Android 分支和双模拟器验收已交回，正在与 RWP-20 合并 Rust 会话核心 |
| [RWP-23　跨网唤醒请求、同网代理与回执](cards/RWP-23.md) | 服务端 | RWP-04 | 服务端与隔离网络代发已验，真实网卡唤醒待验 |
| [RWP-24　个人地址簿同步与冲突](cards/RWP-24.md) | 服务端 | RWP-04 | 服务端、内核与冲突处理已验收 |
| [RWP-25　Apple 设备列表、同步与唤醒](cards/RWP-25.md) | Apple | RWP-23、RWP-24 | 已合入，Apple 目录、离线冲突和唤醒阶段通过专项，真实设备唤醒待验 |
| [RWP-26　Windows 与 Android 设备列表](cards/RWP-26.md) | 移动 | RWP-23、RWP-24 | 已合入，Windows/Android 目录与唤醒桥接通过专项，真实网卡待验 |
| [RWP-27　一次性临时协助邀请](cards/RWP-27.md) | 服务端 | 可直接开始 | 已验收服务端与内核，原生交互归 28 |
| [RWP-28　临时协助精简包与主控入口](cards/RWP-28.md) | 桌面 | RWP-27、RWP-18 | Windows/Mac 求助、Mac 及移动主控均已合并；完整 iOS UI 与物理跨端待验 |
| [RWP-29　日常协助里程碑联调](cards/RWP-29.md) | 质量 | RWP-19、RWP-20、RWP-21、RWP-22、RWP-25、RWP-26、RWP-28 | 待领取 |

## C　多人、多屏与会话工具

| 任务卡 | 负责方向 | 技术前置 | 状态 |
| --- | --- | --- | --- |
| [RWP-30　macOS 多会话与控制权](cards/RWP-30.md) | Apple | RWP-13、RWP-18 | 开发中，Mac 多观看者及控制权交接 |
| [RWP-31　Windows 多会话调度](cards/RWP-31.md) | Windows | RWP-18、RWP-07 | 待领取 |
| [RWP-32　同一主机多屏同时分窗](cards/RWP-32.md) | 桌面 | RWP-30、RWP-31 | 待领取 |
| [RWP-33　标注、反向语音与精细输入契约](cards/RWP-33.md) | 协议 | RWP-18 | 待领取 |
| [RWP-34　Mac 标注、通话与数位笔](cards/RWP-34.md) | Apple | RWP-02、RWP-30、RWP-33 | 待领取 |
| [RWP-35　Win32 标注、通话、压感与触摸](cards/RWP-35.md) | Windows | RWP-31、RWP-33 | 待领取 |
| [RWP-36　iPad Pencil、移动标注与对讲](cards/RWP-36.md) | 移动 | RWP-02、RWP-33 | 待领取 |
| [RWP-37　Android 标注、手写笔、触控与语音](cards/RWP-37.md) | 移动 | RWP-15、RWP-33 | 待领取 |
| [RWP-38　授权的交互式终端](cards/RWP-38.md) | 桌面 | RWP-18 | 待领取 |
| [RWP-39　HTTP CONNECT、SOCKS5 与线路诊断](cards/RWP-39.md) | 网络 | RWP-03 | 待领取 |
| [RWP-40　看远端摄像头与 PDF 打印](cards/RWP-40.md) | 桌面 | RWP-18、RWP-33 | 待领取 |
| [RWP-41　协作与会话工具联调](cards/RWP-41.md) | 质量 | RWP-32、RWP-34、RWP-35、RWP-36、RWP-37、RWP-38、RWP-39、RWP-40 | 待领取 |

## D　显示、编解码与游戏

| 任务卡 | 负责方向 | 技术前置 | 状态 |
| --- | --- | --- | --- |
| [RWP-42　远端显示模式匹配与无头可行性](cards/RWP-42.md) | 媒体 | RWP-01、RWP-03 | 待领取 |
| [RWP-43　虚拟显示器与扩展屏](cards/RWP-43.md) | 媒体 | RWP-42、RWP-16 | 待领取 |
| [RWP-44　AV1 分平台编解码](cards/RWP-44.md) | 媒体 | RWP-10、RWP-03 | 待领取 |
| [RWP-45　10-bit HDR 与跨平台色彩](cards/RWP-45.md) | 媒体 | RWP-10、RWP-03 | 待领取 |
| [RWP-46　手柄映射、多人和反馈](cards/RWP-46.md) | 外设 | RWP-33、RWP-16 | 待领取 |

## E　组织与受管设备

| 任务卡 | 负责方向 | 技术前置 | 状态 |
| --- | --- | --- | --- |
| [RWP-47　组织、成员、角色和设备分组](cards/RWP-47.md) | 服务端 | RWP-04 | 已合入，迁移、两组织隔离、移交、删号与并发通过专项 |
| [RWP-48　按主体、资源与动作授权](cards/RWP-48.md) | 服务端 | RWP-47 | 开发中，组织资源授权与在途撤销 |
| [RWP-49　四端团队目录与共享地址簿](cards/RWP-49.md) | 桌面 | RWP-24、RWP-48 | 待领取 |
| [RWP-50　版本化策略、权限配置档与水印](cards/RWP-50.md) | 服务端 | RWP-18、RWP-48 | 待领取 |
| [RWP-51　审计导出、通知和管理 API](cards/RWP-51.md) | 服务端 | RWP-48、RWP-50 | 待领取 |
| [RWP-52　企业 OIDC 登录](cards/RWP-52.md) | 服务端 | RWP-47 | 待领取 |
| [RWP-53　批量部署与设备入组](cards/RWP-53.md) | 发行 | RWP-16、RWP-47、RWP-50 | 待领取 |
| [RWP-54　企业租户与部署验收](cards/RWP-54.md) | 质量 | RWP-47、RWP-48、RWP-49、RWP-50、RWP-51、RWP-52、RWP-53 | 待领取 |

## F　Linux、网页与 iOS 共享

| 任务卡 | 负责方向 | 技术前置 | 状态 |
| --- | --- | --- | --- |
| [RWP-55　Linux 工程、打包与账号内核接入](cards/RWP-55.md) | Linux | RWP-01 | 待领取 |
| [RWP-56　Linux 原生主控](cards/RWP-56.md) | Linux | RWP-55 | 待领取 |
| [RWP-57　Linux X11 被控](cards/RWP-57.md) | Linux | RWP-55 | 待领取 |
| [RWP-58　Wayland 被控与恢复边界](cards/RWP-58.md) | Linux | RWP-55 | 待领取 |
| [RWP-59　浏览器端到端互通原型](cards/RWP-59.md) | Web | RWP-01 | 双浏览器原型已验；新版主机 WebRTC 配对方案已选定 |
| [RWP-60　中继浏览器入口和短期网页设备](cards/RWP-60.md) | Web | RWP-59、RWP-04 | 新版主机配对、短期浏览器身份及账号会合已合并；生产 HTTPS、双公网待验 |
| [RWP-61　网页主控首个闭环](cards/RWP-61.md) | Web | RWP-60 | 已合入，Chrome/WebKit 账号会话、持续键鼠和撤回已验；正式 Safari 与公网待验 |
| [RWP-62　网页端文件、剪贴板与协作](cards/RWP-62.md) | Web | RWP-61、RWP-18 | 已合入，双浏览器通过逐项授权、文件中断与协作回环；系统采音和物理多屏待验 |
| [RWP-63　iPhone/iPad 发起仅观看共享](cards/RWP-63.md) | 移动 | RWP-01、RWP-03 | 待领取 |
| [RWP-64　新平台互通与可用性表](cards/RWP-64.md) | 质量 | RWP-56、RWP-57、RWP-58、RWP-62、RWP-63 | 待领取 |

## G　工程、国际化与基础验收

| 任务卡 | 负责方向 | 技术前置 | 状态 |
| --- | --- | --- | --- |
| [RWP-65　分拆 DeskModel 与观察范围](cards/RWP-65.md) | Apple | RWP-02、RWP-03 | 待领取 |
| [RWP-66　Swift 严格并发与采集生命周期](cards/RWP-66.md) | Apple | RWP-65 | 待领取 |
| [RWP-67　macOS、iOS 国际化与无障碍](cards/RWP-67.md) | Apple | RWP-02 | 待领取 |
| [RWP-68　Windows、Android、Web 国际化](cards/RWP-68.md) | 桌面 | RWP-18、RWP-62 | 待领取 |
| [RWP-69　基础路线完整性与发布候选验收](cards/RWP-69.md) | 质量 | RWP-17、RWP-29、RWP-41、RWP-43、RWP-44、RWP-45、RWP-46、RWP-54、RWP-64、RWP-66、RWP-67、RWP-68 | 待领取 |

## H　服务台、企业协作与外设

| 任务卡 | 负责方向 | 技术前置 | 状态 |
| --- | --- | --- | --- |
| [RWP-70　服务台、工单与技术员转派](cards/RWP-70.md) | 服务端 | RWP-18、RWP-27、RWP-47 | 待领取 |
| [RWP-71　角色互换、演示与多人指针](cards/RWP-71.md) | 桌面 | RWP-30、RWP-31、RWP-33 | 待领取 |
| [RWP-72　限定应用/窗口的远程协助](cards/RWP-72.md) | 桌面 | RWP-18、RWP-28 | 待领取 |
| [RWP-73　跨设备屏幕墙与只读监看](cards/RWP-73.md) | 桌面 | RWP-18、RWP-48 | 待领取 |
| [RWP-74　手机现场摄像协助与 AR 标注](cards/RWP-74.md) | 移动 | RWP-33、RWP-40 | 待领取 |
| [RWP-75　本地麦克风和摄像头映射到远端应用](cards/RWP-75.md) | 外设 | RWP-33、RWP-16 | 待领取 |
| [RWP-76　系统级远程打印与打印队列](cards/RWP-76.md) | 外设 | RWP-40、RWP-16 | 待领取 |
| [RWP-77　USB、智能卡、扫描仪与串口重定向](cards/RWP-77.md) | 外设 | RWP-16、RWP-18 | 待领取 |
| [RWP-78　六轴鼠标、移动游戏键位和输入法](cards/RWP-78.md) | 外设 | RWP-33、RWP-46 | 待领取 |
| [RWP-79　独立文件中心、目录映射和批量分发](cards/RWP-79.md) | 桌面 | RWP-18 | 待领取 |

## I　协议互通、企业 IT 与网络

| 任务卡 | 负责方向 | 技术前置 | 状态 |
| --- | --- | --- | --- |
| [RWP-80　RDP、VNC、SSH 与远程应用入口](cards/RWP-80.md) | 桌面 | RWP-18、RWP-39 | 待领取 |
| [RWP-81　SAML、LDAP 与 SCIM 生命周期](cards/RWP-81.md) | 服务端 | RWP-52 | 待领取 |
| [RWP-82　条件访问、MSP 客户隔离与限时审批](cards/RWP-82.md) | 服务端 | RWP-48、RWP-50 | 待领取 |
| [RWP-83　Webhook、SIEM 与工单连接器](cards/RWP-83.md) | 服务端 | RWP-51、RWP-70 | 待领取 |
| [RWP-84　设备资产、健康监测与告警](cards/RWP-84.md) | 服务端 | RWP-47、RWP-51 | 待领取 |
| [RWP-85　受管补丁与软件分发](cards/RWP-85.md) | 发行 | RWP-53、RWP-84 | 待领取 |
| [RWP-86　终端备份、按文件恢复与安全产品集成](cards/RWP-86.md) | 服务端 | RWP-51、RWP-84 | 待领取 |
| [RWP-87　组织录制归档、审阅与可选 AI 摘要](cards/RWP-87.md) | 服务端 | RWP-18、RWP-51 | 待领取 |
| [RWP-88　品牌化协助与嵌入式 SDK](cards/RWP-88.md) | 发行 | RWP-27、RWP-53 | 待领取 |
| [RWP-89　多区域中继与弱网运行指标](cards/RWP-89.md) | 网络 | RWP-03、RWP-39 | 待领取 |

## J　专业体验、生态与总验收

| 任务卡 | 负责方向 | 技术前置 | 状态 |
| --- | --- | --- | --- |
| [RWP-90　专业画质、环绕声与性能档位](cards/RWP-90.md) | 媒体 | RWP-03、RWP-11、RWP-45 | 待领取 |
| [RWP-91　开机盒、智能插座与硬件 KVM 集成](cards/RWP-91.md) | 外设 | RWP-23、RWP-48 | 待领取 |
| [RWP-92　鸿蒙、ChromeOS、电视与其他终端](cards/RWP-92.md) | 移动 | RWP-59 | 待领取 |
| [RWP-93　企业私有部署、高可用与运营容量](cards/RWP-93.md) | 服务端 | RWP-48、RWP-53 | 待领取 |
| [RWP-94　截图、会后留言、设备预设与工作台](cards/RWP-94.md) | 桌面 | RWP-18、RWP-27 | 待领取 |
| [RWP-95　手机被协助与商用受管设备能力](cards/RWP-95.md) | 移动 | RWP-28、RWP-48、RWP-63 | 待领取 |
| [RWP-96　排班预约、并发席位与使用报表](cards/RWP-96.md) | 服务端 | RWP-48、RWP-51、RWP-70 | 待领取 |
| [RWP-97　一对多演示、音视频会议与投屏](cards/RWP-97.md) | 桌面 | RWP-18、RWP-33、RWP-71 | 待领取 |
| [RWP-98　强验证、受管设备访问与数据外发规则](cards/RWP-98.md) | 服务端 | RWP-50、RWP-51 | 待领取 |
| [RWP-99　开放 API、产品 SDK 与用户授权的助手](cards/RWP-99.md) | 服务端 | RWP-51、RWP-88 | 待领取 |
| [RWP-100　扩展路线总验收与竞品复查](cards/RWP-100.md) | 质量 | RWP-69、RWP-70、RWP-71、RWP-72、RWP-73、RWP-74、RWP-75、RWP-76、RWP-77、RWP-78、RWP-79、RWP-80、RWP-81、RWP-82、RWP-83、RWP-84、RWP-85、RWP-86、RWP-87、RWP-88、RWP-89、RWP-90、RWP-91、RWP-92、RWP-93、RWP-94、RWP-95、RWP-96、RWP-97、RWP-98、RWP-99 | 待领取 |

## 首批交接记录 · 2026-12-02

| 工作包 | 下游可使用的提交与边界 |
| --- | --- |
| 01 | `f448210`、`d25bd25` 建立协商，未实现的聊天只在测试样例中启用。旧 Swift 与新 Rust 的双向互通通过，生产 UI 按实际处理能力逐项接入。[协议契约](../../protocol/README.md) |
| 03 | `005783d` 接入四端诊断导出，iOS/Android 预览、取消、保存与删除已在隔离模拟器验收。Mac → 物理 Windows 的 20 次局域网首帧、物理手机经中继的三段场景和桌面保存面板交互待验。[字段与取样说明](rwp-03-diagnostics.md) |
| 27 | `58fbbfe`、`503e5ab` 交付两类发起人、原子领取、独立批准与限时中继交接。管理员在 ID 连接设置中显式开启。28 接手现场同意界面、按租约停止会话、Win 求助端与 Mac 主控的完整连通。[调用契约与三份样例](cards/RWP-27-api.md) |

`f6434be` 校正 Android 同账号与临时桌面凭据的互通测试，`6760de9`、`1d51905` 将消息注册表接入性能报告和构建范围检查。

## 第二批交接记录 · 2026-12-02

- **02** 已在 `47a64df` 接入 macOS 主被控与 iOS 主控，`0ff1afa` 合入本地 main。两条会话分别处理授权和终止。XCTest 在隔离 iPadOS 26.5 模拟器执行设备旋转后，双会话继续运行，断开一路后可连接旧端。合并后专项与 11 项连接恢复检查通过。iPhone/iPad 实机、Intel 界面、真实 Mac 被控 TCC 行为待验证。02 和 03 的专项检查已在 `2d435e4` 接入全量回归。

- **04 / 23 / 24** 的核心提交分别为 `1f26a72`、`816558d`、`694a163`。已复测同名机器隔离、机器证明与解绑撤销、同站点唤醒代理的幂等领取和目标心跳、018→019 迁移以及地址簿的离线冲突分支。代理代发与实际开机分别计入验收。参见 [机器身份](managed-machines.md)、[代理唤醒](wake-relay.md)和[地址簿契约](address-book-contract.md)。
- **05 / 10 / 13 / 18 / 21** 分别包含 `c1fcb8a`、`d5b0a9e`、`4cef90e`、`82fbcf0`、`900625e`。Windows 受管包仅在显式选择后安装，保护目录以外登记服务被拒；Wine 无法执行完整的受管服务配置。RWP-18 的权限撤回、重授权后旧票失效以及拒录零写入均已复测。iOS 模拟器录制经独立解码，本批只验证视频。
- **28** 的 Win 求助＋Mac 技术员切片（`57118c8`、`dcde218`）已完成通过隔离服务和 TLS 中继的首帧、单独授予/撤回键鼠、结束与旧码失效检查。洁净物理 Windows 与已有配对机器待验。[首个切片](cards/RWP-28-win-mac.md)
- **59 / 60** 的 Chrome、WebKit 同机试验都解码了 H.264 首帧，拒绝了被更换的主机身份和错误票据。按 2026-12-02 的产品决定，60 使用新版主机 WebRTC，首次经主机二维码或指纹配对；原型与实际客户端接入分别验收。[浏览器验证](../../prototypes/browser-control/README.md)

- **11** 在 `8309335` 接入 Windows 的 HEVC 首帧探测与 H.264 回退，并在 `a4ce9f6` 合并时保留临时求助授权门。x64 和 ARM64 的整合目标均交叉检查通过；0.7.3 本地候选的高刷放行仍要求支持硬编解码的 GPU、120 Hz 或以上显示器及独立 Windows 实机。用户已确认目前没有这套设备，列为待验。
- **28 Mac 求助端** 已在 `11a9f85` 实现，`2689571` 合并。独立 bundle 的合成会话验证了主机收到授权后才传画面、键鼠权限可单独撤回、结束及轮询失联后停流。原生系统授权与物理输入待验。[Mac 求助端](cards/RWP-28-mac-guest.md)
- **60 Mac 主机切片** 已在 `3c6a0eb` 实现，并在 `e445cd5` 合并。主机本地入口为「本机共享 → 浏览器接入」。已用真实 helper、Swift 主机和合成画面验证独立可信网页、主机指纹、一次性邀请、撤销，以及经 TURN 交付的 H.264 静止首帧。网页账号目录、再次访问的主机信任复用及远端公共部署仍需后续切片。[配对与部署](browser-host-pairing.md)

- **06 / 12 / 14 / 15 / 16** 分别包含 `0bc7050`、`c02f8c4`、`71d625b`、`01c1df7`、`bc7c695`。Windows 专属离线 VM 验证了合成桌面状态机和普通主控工具，未验证真实 UAC、重启、标准用户授权及 120 Hz。Mac 后台心跳与实际可见/可控分开。Android 两台模拟器验证传统配对与撤销，独立 Go 节点验证 Tailnet 发布。正式签名/公证均为自愿配置；macOS 受管 helper 在 `22dfbae` 纳入嵌套身份和时间戳检查。
- **28 移动主控** 的 Apple 与 Android 提交为 `139e324`、`afcd2c1`。移动协调器回环覆盖租约、拒绝、撤回、退出和后台，Android 另有独立模拟器 UI 验证。Mac 求助端引入的发送重载曾导致普通文件通道超时；`180be45` 将受授权保护的发送独立命名，原有文件传输两个回归与 Mac 临时协助联调均通过。[移动接入](cards/RWP-28-mobile.md)
- **60 账号路径** 的 `83d044d`、`d1cfd07`、`c648569`、`7e9ef0d` 于 `7d1378e` 合入。真实账号服务、出站原生主机和可信浏览器控制器已用 Chrome 完成 H.264 首帧；Chrome/WebKit 的独立配对路径也已验证。网页可显式保留或忘记指纹，每次新会话仍需新邀请及当次许可；设备换账号或停用会撤销已发网页路由。

- **07 / 19** 已分别在 `63d9a7d`、`1fc24ae` 合入。Windows 机器运行时在临时数据库和签名回环中复验登记、撤销和停用；尚缺原生重启后服务与 DPAPI 试验。Mac 与 Apple 移动主控共用权限和录制模型，已测旧主机、聊天双向同意、摘要、录制拒绝/撤销与分段。实体 Mac 的屏幕和电源动作仍待验。

- **20** 的 Windows 原生工具在 `989f2e0` 合入。保留原桌面会话租约检查，同时绑定本次会话的权限和录制器。合入后交叉编译 x64 与 ARM64，FFmpeg 实际解码了 H.264、HEVC、带 100 ms 起始偏移的 Opus，以及写入失败后保留的 31 帧。撤权后的重启动作在本地被拒绝，跨端没有收到该动作。此回归在 `f8b3c72` 加入心跳交错，并复跑 50 次。实体机器上的操作系统输入、录制和高刷新率继续待验。
- **61** 在 `11ce230` 合入。父任务用集成版账号服务、Swift 主机和 Go helper 复测，Chrome 与 WebKit 均呈现 H.264 并通过一次点击、持续控制、撤权与关闭；Firefox 测试环境缺少 WebRTC H.264，在发送 offer 前给出提示。使用模拟画面和输入计数。[配对、兼容性与部署说明](browser-host-pairing.md)
- **组网状态** 在 `a94800c` 合入。此前整包中偶发无诊断的账号节点现在同时请求初始连接状态和健康快照。父任务独立重跑 accountnode 整包通过，随后集成总回归也越过原失败点。

- **08** 在 `44be23a` 合入，`20a5a02` 补全安装目录已创建、卸载项尚未登记时的重试。两种架构的安装脚本在 Inno 编译，七种目录、发布者与服务归属状态在隔离 Wine 中执行。服务切换通过三个故障注入场景。真实证书轮换和受管版原生安装升级另行验收。[安装与恢复](../windows-managed-installation.md)
- **25 / 26** 在 `c6b55b5`、`c5d48fb` 合入。四端按稳定引用保存地址簿，离线冲突需用户选择。站点代理上报已发包之后，目标须自行报告在线。Apple 界面模型和 Win/Android 桥接、账户分域及重试已用合成数据验证。[站点与回执](wake-relay.md)
- **47** 在 `8eea116` 合入。迁移 022 保留个人目录，新增组织成员、组、设备和所有权。服务端与迁移专项已复跑竞态检查。账号所有者删号将解散仍由其拥有的组织，移交后可保留组织。[组织 API 和删除语义](../account/12-organizations.md)
- **62** 在 `fcdc127` 合入。集成源码通过 Chrome 与 WebKit 的文件分块、取消、重试、逐项撤权、剪贴板手动输入及模拟多屏回环。系统声音用合成静音 Opus 验证，真实采音、物理多屏及系统文件面板仍待现场验证。[网页功能与验证范围](browser-host-pairing.md)

## 领取登记

每次登记工作包、负责人、基线 SHA、分支、正在写入的公共文件、证据目录和下一位联调人。由一个集成人维护共享派工表；各 agent 在本卡回执中报告提交，避免同时编辑总表。状态依次为待领取、开发中、待互通、待实机、已验收；缺少硬件或外部条件写受阻、具体原因与可独立验收的部分。
