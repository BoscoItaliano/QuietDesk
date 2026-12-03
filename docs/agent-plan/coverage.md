# 竞品来源、QuietDesk 基线与能力去向

[总方案](README.md) · [逐包派工](dispatch.md) · [技术与验收](acceptance.md)

核对日期为 2026-12-02。以下以公开产品说明中的**用户操作结果**为单位，一项能力只开发一次，多个竞品可共同引用它。付费版、受管设备、特定 OS、配件及厂商云均按实际前提验收。相同按钮名容易掩盖方向差异，因此所有媒体和外设需求都要写明“东西在哪端、哪个应用最后用到它”。

## 当前项目有何基础

| 领域 | 核查到的现有基础 | 派工时应确认的差额 | 可核查的仓库入口 |
| --- | --- | --- | --- |
| 身份与入网 | 局域网直连、邀请、设备 ID、账号内/跨账号连接、个人线路、双 Tailnet 和中继均有实现。信任分配对与账号两套流程 | 临时协助的一次性来访身份、团队资源授权、离职撤权、弱网路径及实网质量 | `account/kernel/id_sessions.go`、`account/kernel/routes.go`、`docs/account.md`、`tailnet/`、`relay/` |
| Windows 线路与工具 | 账号同步节点、被控中继注册、文件工具及受审批的具体 TCP 目标已有入口 | 按手工配置/账号同步、主控/被控、身份和目标四个维度逐格验证，补 Windows 原生 UI 差额 | `windows/app/src/win/account_synced_relay.rs`、`windows/app/src/win/relay_dialog.rs`、`windows/app/src/win/canvas/mapping.rs` |
| Windows 视频和共享 | 原生双角色，Win 编码参数限制到 60 fps，采集/编码/解码有 H.264 路径，现有安装器以普通用户为基线 | Win 发送 HEVC/高刷与 Win 接收 HEVC 分开验收；锁定/注销/UAC 分格验证 | `windows/app/src/win/codec.rs`、`windows/installer/QuietDesk.iss`、`docs/windows.md` |
| Mac | 双角色、登录项、ScreenCaptureKit、VideoToolbox、HEVC/部分组合 4:4:4、多出站窗口和选屏；应用级配置允许高帧率 | 登录项只覆盖登录后启动；多窗口连不同主机、同主机多屏、多观众是三种用户故事；设置上限需要实测呈现 | `Sources/QuietDesk/LaunchSettings.swift`、`Sources/QuietDeskCore/Video.swift`、`Sources/QuietDeskCore/MultiSessionPolicy.swift` |
| 移动端 | iOS/iPadOS 为主控。Android 已有主控、MediaProjection 被控、无障碍服务、账号 ID 现场准入/信任和撤销；已有系统动作与触控 | 检查传统地址首连、Tailnet 实际可达性；新增 iOS 观看被控、Android 厂商级能力各有独立条件 | `ios/QuietDeskMobile.xcodeproj`、`android/app/src/main/java/local/quietdesk/mobile/host/HostCaptureService.java`、`docs/mobile.md` |
| 工具及音频 | 文件分块/续传、剪贴板、端口映射、相对指针、远端动作、受支持的系统声音与部分隐私效果 | 独立文件中心/目录挂载、反向语音/会议外设、按平台完善权限及效果，保留旧凭据范围 | `Sources/QuietDeskCore/FileTransferProtocol.swift`、`Sources/QuietDeskCore/PortMapping.swift`、`Sources/QuietDeskCore/RemoteAudio.swift`、`windows/core/src/clipboard_session.rs` |
| 账户与自托管 | 服务级角色、TOTP、新设备审批、审计/留存、服务指标、封禁、数据库备份恢复和升级管理均有实现 | 组织/租户隔离、租户级审计导出、SSO/目录、端点资产、受管设备文件备份、服务台及外部工单是增量 | `server/internal/accounts/totp.go`、`server/internal/audit/`、`server/internal/retention/`、`server/internal/store/operations.go`、`server/internal/updater/` |
| 新平台与性能工程 | Linux 有账户服务和中继可部署，已有 Web 管理站；Swift 与 Rust 有互通检查、性能采样和弱网检查 | Linux 图形客户端、浏览器主控、匿名诊断包、实机覆盖表；将 9,085 行 DeskModel 按测量和职责逐步拆分 | `server/web/`、`Sources/QuietDesk/DeskModel.swift`、`AppChecks/WindowsInteropChecks.swift`、`scripts/run-media-impairment-checks.sh` |

## 厂商公开能力如何落到工作包

表中“部分/新增”等状态是 QuietDesk 在上述源码基线上的判断。厂商列提供可回查的证据，不据此推断其所有版本都支持该功能。本表中的编号均可在[派工表](dispatch.md)查到。

| 厂商 / 产品范围 | 按用户场景拆解的对标项 | QuietDesk 要交付或补证的工作包 | 官方依据 |
| --- | --- | --- | --- |
| TeamViewer QuickSupport、Remote | 免安装求助、临时会话、队列中认领或转派、客户同意及关闭 | 现有设备 ID → 27/28 临时访客；70 服务台、71 操作权交接，96 排班统计 | [QuickSupport](https://www.teamviewer.com/en/solutions/use-cases/quicksupport/) · [服务队列](https://www.teamviewer.com/en-us/global/support/knowledge-base/teamviewer-remote/service-management/service-queue-with-teamviewer-remote/) |
| TeamViewer 企业及附加产品 | 工单集成、现场摄像指导、会后摘要、端点监测/补丁、备份和安全服务 | 74/83/84–87；终端采集、现场相机、文字摘要各有独立许可，EDR/MDM/备份按所选供应商验真实结果 | [ServiceNow](https://www.teamviewer.com/en/integrations/servicenow/) · [Assist AR](https://www.teamviewer.com/en/global/support/knowledge-base/other-products/assist-ar/how-to-use-assist-ar/start-an-assist-ar-session-during-a-remote-session/) · [会话摘要](https://www.teamviewer.com/en/global/support/knowledge-base/teamviewer-remote/remote-control/generate-session-summaries-with-session-insights/) · [Remote Management 产品说明](https://www.teamviewer.com/en-us/legal/product-descriptions/teamviewer-remote-management/) |
| AnyDesk | 已有人在场的请求、会话队列、中央设置、地址簿、会话操作、跨网络唤醒 | 23/25/26 用同站点在线代理；24/47–51 管目录与策略；18–22、70/71/94 管会话；39/89 验企业出口 | [功能目录](https://support.anydesk.com/docs/features) · [唤醒条件](https://support.anydesk.com/docs/wake-on-lan) · [会话选项](https://support.anydesk.com/docs/session-settings) |
| RustDesk OSS / Server Pro | 自建服务、Linux 客户端、Web 控制台、组织访问、设备分组、授权 API、OIDC/LDAP 与审计 | 自建已有；47–54、55–58、81–83、93 补企业与客户端；51 复用已有账号审计 | [自托管版本说明](https://rustdesk.com/docs/en/self-host/index.html) · [Pro 控制台](https://rustdesk.com/docs/en/self-host/rustdesk-server-pro/console/) · [LDAP](https://rustdesk.com/docs/en/self-host/rustdesk-server-pro/ldap/) · [Linux](https://rustdesk.com/docs/en/client/linux/) |
| ToDesk 个人、专业与企业功能清单 | 多屏/扩展、单窗口协助、多人、文件中心、打印、屏幕墙、数字笔/游戏输入、外设映射、长连保护、设备策略与 AI 审计 | 09–12、18–26、30–37、42–46；新增 72/73、75–79、87、90、92、94、98/99。将媒体宣传上限转成硬件测试档 | [功能总表](https://www.todesk.com/special.html) · [外设映射](https://www.todesk.com/special_peripheralmapping.html) |
| 向日葵个人、企业与硬件 | 多协议与应用映射、游戏手柄、数位板、远端相机、远程开机、SDK、文件/目录和系统工具 | 23 软件 WoL、38 授权终端、40 看相机、72/79/80 单窗口/目录/协议、88 SDK、91 物理设备；95 做移动端 OEM 条件 | [产品功能](https://sunlogin.oray.com/product/feat) · [各端下载与功能表](https://sunlogin.oray.com/download?categ=sdk) · [硬件 KVM 实例](https://sunlogin.oray.com/news/5546.html) |
| Parsec 各端及订阅档 | 低延时、HEVC、额外显示屏、真实色度、高级笔、手柄及反馈、麦克风/摄像头映射，平台支持有差异 | 10/11、32、33–37、42–46、75/77/78/90；按发送/接收硬件和真实应用建立证据 | [主控与被控能力矩阵](https://support.parsec.app/hc/en-us/articles/32381463419924-Feature-Matrix) |
| Jump Desktop | RDP/VNC/Fluid、远程应用、批量部署、分段性能与音视频统计 | 03/53 复用已有诊断/打包；80 接入已启用服务；90 给出链路和声道实际数据 | [部署与 RDP/VNC](https://support.jumpdesktop.com/hc/en-us/articles/360007181691-Jump-Desktop-Connect-Mass-Deployment-Unattended-installation-Automated-installation) · [Fluid 统计](https://support.jumpdesktop.com/hc/en-us/articles/4423458049165-Live-Fluid-Connection-Statistics) |
| Moonlight / Sunshine | 自建游戏主机、应用/游戏选择、HDR、高帧率、电视和轻型终端 | 42–46、72、78、90、92；按实际操作与可发行平台验收。若需要互认第三方 GameStream 协议，另登记兼容性和许可证验证 | [Moonlight 支持的客户端和视频模式](https://moonlight-stream.org/) · [Sunshine 主机项目](https://github.com/SunshineStream/Sunshine) |
| Apple 屏幕共享 | 系统支持的高性能模式、虚拟显示、HDR/4:4:4、硬件与显示模式限制 | 32/42/43/45/90；第三方能否提供同等模式按公开接口及实测判定，Intel 继续支持原有功能 | [高性能共享的系统条件](https://support.apple.com/en-ie/guide/mac-help/mchl1883115d/27/mac/27) |
| Chrome Remote Desktop | 浏览器主控，访问自己的设备，或用一次性码并经本机同意分享 | 27/28 做临时身份；59–62 做端到端网页接入；92 区分浏览器可用与原生平台支持 | [远程访问及分享流程](https://support.google.com/chrome/answer/1649523) |
| Microsoft Windows App / RDP | 已有主机与远程资源接入、剪贴板/驱动器、打印机、摄像头、麦克风、智能卡及扫描仪按环境重定向 | 75–77/79/80/98；先验证一个实体打印或会议应用场景，再扩设备类别 | [按平台和宿主划分的官方表](https://learn.microsoft.com/en-us/windows-app/compare-platforms-features) |
| Splashtop Remote Support / Enterprise | 按需协助、并发访问、远程打印、USB、麦克风映射、品牌 SOS、服务台、资产与补丁 | 27/28/70、75–77、82–86、88、96。部分功能限性能或企业档，合作软件与原生能力分别验收 | [Remote Support 团队功能](https://support-splashtopbusiness.splashtop.com/hc/en-us/articles/27918642303259-Kickstart-your-Splashtop-Remote-Support-Team) · [SOS 功能矩阵](https://www.splashtop.com/api/assets/1NgnWVH1HZ2UEi6euJrVj9/Splashtop-SOS-Feature-Matrix.pdf) |

## 容易漏算的需求

| 用户说的“有这个功能” | 分别能验收什么 |
| --- | --- |
| “电脑重启以后我还能用” | 软件启用后启动、服务在线、能够看屏、可以输入、系统同意后的恢复，五件事分别测。05–08、14、17 |
| “能连/看好几个屏幕” | 同一电脑选屏、同一主机多屏分窗、同一主机多人、同时看多台设备、自己扩展一块远端屏、向多人演示，分属 30–32、42/43、71/73、97 |
| “能听声音也能用设备” | 主机系统声到控制端、技术员和客户通话、把本机麦克风提供给远端会议软件、听环绕声，分属已有音频路径和 33–37、75、90 |
| “有摄像头和打印” | 看主机的相机、手机举起相机请工程师指导、把自己相机映射给远程应用，分别为 40、74、75；传 PDF 调本地打印面板是 40，从远端应用打印对话框直接出纸是 76 |
| 手机现场摄像协助（74） | iOS 临时协助 → 现场摄像协助，macOS 临时协助提供 ASCII 协助码和二维码。后摄经现场确认开启，可切镜头、冻结后二维标记，手机可选开通双向按住说话。复用 Wire 59、62–65 和能力 7、10–12，旧技术员端协商失败时结束，原临时桌面协助的能力和授权保持兼容。空间标定、Android 后摄及其他技术员端仍待实现。见 [专项验收](cards/RWP-74.md#当前覆盖与验收)。 |
| “有录制和审计” | 会话元数据、手动本地录制、组织归档、受许可的转写/摘要、单次截图各有权限、数据边界和留存期限。18–22、51、87、94 |
| “还能运维整批设备” | 账号服务自身的备份/升级已经存在；受管终端上的软件清单、告警、补丁、文件恢复、终端安全连接器和规模化灾备分别为 84–86、93 |
| “其他竞品未来还有新功能” | 100 负责回访。遇到新能力，登记厂商/日期/版本、主被控方向、操作前提与用户故事，查已有卡并补验收，确有独立能力再新增编号 |

公开资料能证明厂商描述了相应能力。付费租户中的具体配置、渠道专属功能和未公开 SKU 仍需有授权的产品环境逐项验证。硬件制造、云资源采购、订阅定价和第三方许可证属于商业决策；91、93、95、96 都有相应的可行性或集成任务。
