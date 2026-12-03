# QuietDesk 路线验收与可用范围

首轮实现及原型核对基线为本地 main `c0fdb1ff`，版本 0.7.3（25）。本轮代表性用例在该提交执行。集成候选冻结于 `50eb15a2`，增量为发行路径分类及其测试。四端候选已完成同源构建和独立验包。macOS 主程序和两个助手通过 Universal 与临时签名校验，iOS 含 arm64 广播扩展，Windows 包含 x64/ARM64，Android 的两个测试 APK 均通过 16 KiB 对齐与 v3 签名校验。源码 ZIP 的 1,797 个文件逐项匹配。同一提交的 `scripts/run-all-checks.sh` 全量回归以 0 退出。[总回归摘要](../../outputs/agent-roadmap/base-50eb15a2/evidence/full-regression.txt) · [制品及校验](../../outputs/agent-roadmap/README.md)。历史四端同源包使用 `963f7b6f`，后续集成复验的黑洞 10 项及 `63359adc` 的损伤 11 项沿用 [RWP-69 的版本与日志记录](rwp69-foundation-acceptance.md)。旧包的签名、架构和源码校验仅适用于其标记的版本。

补录后的产品候选为 `16e658ae`。macOS Universal 及求助版、iOS/iPadOS、两种 Windows 架构的普通安装器及便携包和求助包、Android 两种 APK、Linux 两种桌面 deb、浏览器控制器、账号服务、中继与源码均按该提交构建或归档。源码 ZIP 已核对 1,815 个条目。该提交的全量回归以 0 退出。Windows x64 普通安装器在隔离 Wine 通过安装和卸载；受管安装器的可信发布签名、系统打印面板及实体外设留待现场验收。[下载与各端运行记录](../../outputs/agent-roadmap/base-16e658ae/README.md) · [总回归](../../outputs/agent-roadmap/base-16e658ae/evidence/full-regression.txt) · [22 件制品的 SHA-256](../../outputs/agent-roadmap/base-16e658ae/SHA256SUMS.txt)

文件中心跨启动恢复和受管 Mac 空闲锁定在 `1a85b73a` 另做了完整回归。这个提交的 macOS、iOS、Windows 和账号服务共有八份归档。Ubuntu ARM64 的会话麦克风及双会话音源竞争另在 `16e8b431` 上从安装包复测。[桌面与账号服务验证包](../../outputs/agent-roadmap/base-1a85b73a/README.md) · [完整回归](../../outputs/agent-roadmap/base-1a85b73a/evidence/full-regression.txt) · [Linux 音源复验](../../outputs/agent-roadmap/rwp-75/linux/16e8b431-independent-acceptance.log)

后续跨端候选 `e8260d87` 收录 Android 摄像对讲、iOS 独立截图授权、Linux 麦克风与 Windows 多声道。17 件归档通过 SHA-256 核验，包含 Ubuntu ARM64 和 Debian amd64 的桌面包。全量回归以 0 退出，源码归档的 1,824 个文件均匹配该提交。Windows 截图与线路排序的后续补充包来自 `32f222bd`，含两种架构，源码 1,826 项已核对。[跨端下载](../../outputs/agent-roadmap/base-e8260d87/README.md) · [完整回归](../../outputs/agent-roadmap/base-e8260d87/evidence/full-regression.txt) · [Windows 补充包](../../outputs/agent-roadmap/base-32f222bd/README.md)

- **找操作入口**　从[使用指南](../usage.md)进入日常远控，再按下表核查新功能的平台、方向、授权与测试边界。
- **查基础能力**　[RWP-01 至 68 逐卡矩阵及 RWP-69 验收结论](rwp69-foundation-acceptance.md)包含桌面、移动、Linux、网页、账号服务、旧端兼容和发行门槛。
- **查竞品与档位**　[公开出处和对应场景](rwp100-competitor-review.md)保留厂商原始链接。表中采用公开文档和 QuietDesk 的分范围证据，付费 SKU、同环境性能和真实运营条件均须另验。

Linux 桌面包已补录两种架构。Ubuntu 24.04 ARM64 的安装、X11/Wayland、Mac 协议组件 → Linux 的 H.264 首帧及断线清帧通过，包取自 `e4858bc2`。Debian 13 amd64 在 ARM64 宿主的仿真容器内，从已安装的桌面入口验证 X11 首帧、挂断及关窗，包取自 `deb8e97d`。实体 GPU 和 Wayland 系统面板批准后的真实采集仍待验。[ARM64 记录](../../outputs/agent-roadmap/linux-e4858bc2/README.md) · [amd64 运行记录](../../outputs/agent-roadmap/linux-amd64-deb8e97d/runtime.log)

四端普通账号选路的同源候选为 `77d015c3`，8 件归档通过 SHA-256 校验。Android 15 验证了 IPv4 断开后经 IPv6 显示新画面。iOS 查看端在两条授权线路均掉线时进入退避，仅恢复备用线路后重新解码。Android 补充候选 `02d6b9da` 的截图经系统文件夹选择与单独授权，实际 PNG 保留合成素材的组织水印。该补充候选的全量回归以 0 退出，含 105 项 Python 测试和 531 项 Swift 核心检查。Windows 的本机现场留言批准仍需原生桌面复验。[总回归](../../outputs/agent-roadmap/base-02d6b9da/evidence/full-regression.txt) · [四端同源包](../../outputs/agent-roadmap/base-77d015c3/README.md) · [截图包与同源源码](../../outputs/agent-roadmap/base-02d6b9da/README.md) · [Windows 实测边界](../../outputs/agent-roadmap/rwp-94/windows-notes/onsite-boundary/README.md)

## RWP-70 至 99 逐卡状态

箭头从主控或技术员指向被控或现场端。原生入口表示接入了应用，隔离运行表示实际执行了原生代码、浏览器或服务端，可同时使用合成画面、设备或账号。编译、原型、待验及关闭的产品能力均在相应行注明。每行编号链接任务卡及回归入口，代码列为可从基线追溯的实现或复验提交。日志名相对于主工作区的本地 `outputs/agent-roadmap/`，属于分项历史证据。维护责任沿用任务卡 **主责** 与[派工表](dispatch.md)。

| 卡片与代码锚点 | 角色和正常入口 | 实际证据与剩余门槛 |
| --- | --- | --- |
| [70 服务台](cards/RWP-70.md) · `a4abb608`、`7c5cd33d` | 网页「我的组织 → 服务台」建单、领取、转派和关闭；技术员使用原生临时协助，现场端须重新同意。 | 迁移 028。隔离 Mac 的两次转派旧查看端分别约 1.93 和 1.99 秒断开。当前验收另复跑服务台 Web、授权生命周期和恢复撤销。其他原生组合、公网停帧时点及完整 SLA 报表待验。 |
| [71 角色互换](cards/RWP-71.md) · `b5cbe4c4`、`6ea0162a`、`ee229850`、`a623c3e1` | Mac 会话菜单提出双方确认的反向仅看；Mac/Windows 在参与者入口交接控制。Mac 协作会话显示参与者指针及字幕。 | 隔离 Swift/Rust 会话与权限复验见 `rwp-71/evidence/`。实体修饰键、焦点和显示回切待验；移动端反向共享无对应原生入口。 |
| [72 限定窗口](cards/RWP-72.md) · `cd99b229`、`fff2578d`、`ca6bd627` | Mac 15.2+ 可打开本机已登记的签名 App 再选窗。Mac 14.2+ 或 Windows 便携求助端现场从单窗口入口选择目标，技术员只看。Mac 走系统选择器，Windows 用 WGC 绑定选窗。 | 普通与两个 Mac 品牌的 12 项面板与回环用例通过。已复验选窗期间服务方或技术员信息变化、窗口所有者及迟到回调。[Mac 验收与包](../../outputs/agent-roadmap/base-ca6bd627/README.md) · [冻结提交全量回归](../../outputs/agent-roadmap/base-ca6bd627/evidence/full-regression.txt)。Windows 双架构编译和既有合成验收见 `rwp-72/evidence/`。真实遮挡、弹窗、跨屏和窗口关闭待验；限定输入及已批准应用快捷启动未开放。 |
| [73 屏幕墙](cards/RWP-73.md) · `a2a675a9`、`7a2e9446` | Mac 连接页「屏幕墙」→ 多台兼容 Mac，逐台同意，缩略流只看。进入单机控制须独立授权。 | 4、16 格隔离回环及凭据作用域见 `rwp-73/evidence/`。实体设备负载与多站线路待验；Windows 屏幕墙入口未实现。 |
| [74 现场摄像](cards/RWP-74.md) · `b0679b02`、`920ee5e2`、`9df34e18` | iOS/Android 求助端选择后置镜头，Mac 技术员可在冻结帧上作二维标记。两端可单独开启按住对讲。 | Android 虚拟镜头经本地账号和中继解码。双向 Opus 用合成 PCM 验证了松手、撤权后保留画面，以及重新邀请后默认关闭语音。原生 AudioRecord 冒烟遇到 QEMU 挂起，实体收发及设备切换待验。空间锚点待开发。[摄像回环](../../outputs/agent-roadmap/rwp-74/android/validation.txt) · [对讲回环](../../outputs/agent-roadmap/rwp-74/talk/synthetic-input-voice-e2e-retry.log) |
| [75 设备映射](cards/RWP-75.md) · `611ff6dc`、`86ee9615`、`92804436` | Linux 主控指定 PipeWire 音源，被控端逐次同意后，应用可选择会话虚拟麦克风。Windows 有两个本地端点实验工具。 | Ubuntu ARM64、X11 隔离会话中，普通录音程序收到 1 kHz 合成音，静音期间录得数字静默，撤回后节点消失。两会话竞争同一源时只有一路能占用，崩溃后可重新授权。实体麦克风和商业会议应用待验，虚拟摄像头尚无产品会话入口。[Linux 安装包复验](../../outputs/agent-roadmap/rwp-75/linux/16e8b431-independent-acceptance.log) |
| [76 系统打印](cards/RWP-76.md) · `4b708384`、`273c8de8` | 被控 Mac 在入站会话选择「开启此会话的打印队列」，从办公应用提交 PDF 并确认发送。主控 Mac 或 Windows 独立接收并在系统面板选择打印机。 | 隔离队列和合成 PDF 见 `rwp-76/evidence/`。真实办公软件、实体纸张方向/双面/脱机待验；Windows 收件的协议复验和正常入口见[验收步骤](rwp76-windows-print-receive.md)，Windows 原生 spool 实机及被控端输入队列待验。 |
| [77 外设桥接](cards/RWP-77.md) · `c633da7f` | Mac ↔ Mac，主控会话工具与被控入站会话面板打开「串口转发」，双方选择并批准设备。 | 伪终端、TLS 与释放复验见 `rwp-77/evidence/`。实体串口及目标应用待验。通用 USB、智能卡、扫描仪和 Windows 系统设备映射无产品入口。[串口协议](../../protocol/SessionSerialBridge.md) |
| [78 键位和输入法](cards/RWP-78.md) · `e0598aca`、`fed06798` | iOS/Android 主控 → 支持输入的被控端。「操作 → 游戏触屏键位」单次启用，输入法仅转已确认文字；Windows 主控的现有相对鼠标使用 Raw Input。 | Android AVD 与合成互通、iOS 构建见 `rwp-78/evidence/`。物理手机输入法、实体高回报率鼠标待验；六轴虚拟设备未实现且需可发行的签名组件及 CAD 实机。 |
| [79 文件中心](cards/RWP-79.md) · `c6f7f56f`、`68d38943`、`8429b012`、`f332a021` | Mac 文件中心及 Windows 账号设备页可收发、保存目录映射，在重启应用后核对账号、设备及源文件并恢复任务。批量分发逐台重新请求授权。 | Mac 进程被强制终止后，恢复传输的 SHA-256 一致。十个接收端可单独重试失败项。Wine 验证了 Windows 历史、映射和取消。实体 Windows 与跨公网大文件待验。[Mac 恢复](../../outputs/agent-roadmap/rwp-79/recovery/apple-transfer.log) · [Windows 恢复](../../outputs/agent-roadmap/rwp-79/recovery/file-recovery-win-wine.log) |
| [80 外部协议](cards/RWP-80.md) · `3447afe5` | Mac/Windows「新建连接 → 外部协议」→ 已部署的 RDP、VNC、SSH 服务；身份核验由所选系统或已注册客户端完成。 | Mac 初始协议字节回环与 Windows 构建见 `rwp-80/evidence/`。完整真实认证、每种 Windows VNC 处理器待验。内嵌观看、RemoteApp 单窗和所需服务器许可待完成。[启动与回退](rwp80-system-client-handoff.md) |
| [81 企业身份](cards/RWP-81.md) · `f540c70d`、`61a773ee`、`90aa8231` | 账号服务对接组织 IdP，通过 SAML 或 LDAPS 登录，SCIM 管理用户与组；依现有客户端授权流程进入设备。 | 迁移 030、隔离身份提供方与存储见 `rwp-81/evidence/`。生产供应商配置、轮换与四端真实停用后撤权待验。 |
| [82 条件访问](cards/RWP-82.md) · `5bf3876f`、`14360cb3` | 网页「我的组织 → 委派与审批」，技术员经受限来源、时段和设备组获准，再从团队设备访问受管 Mac。 | 迁移 031，隔离租户/设备强制准入见 `rwp-82/evidence/`，本次另复跑服务端。Windows 补充提交 `0a4142d0` 在当前桌面监听器中处理强制规则和已记住绑定的验证过期。旧版并存程序和便携求助端仍需覆盖，后台继续禁止 Windows 启用强制策略。Android 强制模式和 Mac 现场转换待验。[Windows 复验范围](../../outputs/agent-roadmap/rwp-82/windows/validation.md) |
| [83 Webhook](cards/RWP-83.md) · `b1ba0286` | 组织「审计与管理令牌 → 出站订阅」管理 Webhook，账号服务对接租户的审计或工单接收端。 | 迁移 029；隔离签名、重试、撤销恢复及工单幂等见 `rwp-83/evidence/tenant-delivery-race.log`，本次另复跑。商业 SIEM/ServiceNow 的供应商集成和验收待完成。 |
| [84 资产与健康](cards/RWP-84.md) · `bcf46d57` | 受管 Mac/Windows 自愿上报，管理员在「我的组织 → 设备 → 资产与健康」查看和设阈值。 | 迁移 032，隔离健康、恢复与租户权限见 `rwp-84/evidence/`。Windows 实机及真实通知待验，完整软件资产盘点和运营告警待补。 |
| [85 受管更新](cards/RWP-85.md) · `fc206e1b` | 网页「我的组织 → 受管更新」配置 Windows 受管安装包、试点及维护窗口，已登记目标进行签名预检和一次性安装授权。 | 迁移 033 与合成包见 `rwp-85/evidence/rollout.log`。正式 Authenticode、原生安装/重启/回退待验；任意第三方补丁目录未交付。 |
| [86 文件备份](cards/RWP-86.md) · `7af6a7eb` | 受管 Mac 本机管理员用已登记 helper 和批准目录归档，恢复到新位置。服务端策略默认关闭。 | 隔离合成文件删除后恢复并验哈希，见 `rwp-86/evidence/`。S3、EDR 和 MDM 连接器未实现，涉及供应商许可及正式身份。[操作与回退](managed-file-backup.md) |
| [87 事件归档](cards/RWP-87.md) · `b3d546e2` | 网页「我的组织 → 事件归档」，归档双方同意的会话授权领取事件，供获准成员审阅。 | 迁移 034、隔离保留期/清理/租户检查见 `rwp-87/evidence/`。媒体上传、转写及 AI 摘要未实现，模型供应商访问须另行获得授权。 |
| [88 品牌与宿主 SDK](cards/RWP-88.md) · `5d6872d9`、`c971ded4`、`76fe3e6b`、`95907ff6`、`15ad6e35` | Mac 和 Windows 宿主 SDK 可打开各自的原生确认面板、读取状态和结束。Windows 便携协助从签名清单读取组织、服务地址和功能范围，现场核对技术员后才能批准。 | 迁移 035。Windows x64 普通和双品牌包在 Wine 中验证了本机批准、跨租户拒绝和清单过期。两架构六份包均已核验。技术员离组后，实际账号服务撤销已领取租约。[验证包与运行记录](../../outputs/agent-roadmap/base-76fe3e6b/README.md)。Windows 宿主 SDK 另覆盖同实例结束、宿主异常退出和迟到回复。移动品牌入口与实际企业签名分发仍待开发或验收。[Windows SDK](windows-assist-host-sdk.md) · [部署与 SDK](assist-brand-sdk.md) |
| [89 中继选择](cards/RWP-89.md) · `c4dc16c2`、`79af2c8d`、`94f16e6b`、`f30c2cee`、`77d015c3` | Mac、Windows、iOS/iPadOS 和 Android 在已授权的候选中按实际测量和近期失败排序，诊断显示切换原因。Windows 手填中继继续固定该地址。 | 隔离 Wine 验证了两个账号同步中继之间的容量拒绝、切换、恢复、取消与配置撤回。普通账号的两次隔离复验在断线后 295 和 84 毫秒从同一设备的另一条授权 LAN 线路取得合成显示器状态，必经代理 502 时直连数为零。iOS 查看端在 macOS 隔离回环中换路后成功解码 H.264，并通过代理 407 和取消检查。两路均中断后，iOS 能在仅恢复备路时重新解码。Android JNI 在主路中断后约 1.75 秒经备路收到首个视频包，Android 15 模拟器上从 IPv4 切至 IPv6 后 5 秒内显示了不同的画面。Windows 普通账号的真实视频首帧、移动真机及跨区网络待验。[Android 模拟器](../../outputs/agent-roadmap/rwp-89/android/avd-77d015c3/README.md) · [iOS 回环](../../outputs/agent-roadmap/rwp-89/ios/integrated-loopback.log) · [中继](../../outputs/agent-roadmap/base-32f222bd/evidence/relay-sync.log) · [普通账号复验](../../outputs/agent-roadmap/rwp-89/windows/merged-ordinary.log) |
| [90 专业媒体](cards/RWP-90.md) · `d1972555`、`9d6e862e`、`5776eb54`、`ecbb71f8`、`6f186955` | Mac 和 Windows 普通会话提供三档画质。Windows 用实际解码及主机回执分别显示格式和编码上限，按设备保存已确认的专业档。Windows 主被控端在扬声器布局匹配时传输后置 5.1 或 7.1，设备变化或旧端连接可回落到立体声。 | Windows x64 包实跑验证了办公档获批、运动档被拒，以及设计渐变收到回执前断开后恢复办公档。Wine 软件端点验证了逐声道音频和暂停恢复，录制由 FFmpeg 独立解码核对声道顺序。物理 Windows 音频设备、端到端时延、HDR、高刷和长期功耗待验，空间音频待开发。[最终便携包实跑](rwp90-windows-controller-retest.md) · [菜单与记录](../../outputs/agent-roadmap/rwp-90/windows/confirmed-win32.log) · [画质与音频说明](rwp-90-media-presets.md) · [5.1](../../outputs/agent-roadmap/rwp-90/surround/wasapi-51.log) · [7.1](../../outputs/agent-roadmap/rwp-90/surround/wasapi-71.log) |
| [91 开机设备](cards/RWP-91.md) · `8b31748a` | 默认发行关闭硬件测试接口。隔离服务对一台绑定设备记录供方回执、代理发包和目标签名上线。日常 WoL 见 RWP-23。 | 迁移 036、旧登记和回执隔离见 `rwp-91/evidence/parent.log`。开机盒/插座正式连接器和 KVM 视频/键鼠缺实现，须取得样机及正式接口后验收。[关闭与采购边界](wake-test-device.md) |
| [92 浏览器与新终端](cards/RWP-92.md) · `f9a635de` | HTTPS 只看网页 → Mac「本机共享 → 浏览器接入」，本地遥控器只操作网页。 | Mac 上真实 Chrome 解码合成 H.264；Android TV 模拟器以独立 WebView 验指纹和焦点，完整电视播放未验。Chromebook、实体电视待验；原生 TV、HarmonyOS 和无线投屏无已验实现。[型号与入口](rwp92-viewer-coverage.md) |
| [93 私有部署与恢复](cards/RWP-93.md) · `0478d1a0` | 运维使用企业部署的单写账号服务、冷备及人工写入仲裁。 | 同机隔离停机恢复与凭据失效见 `rwp-93/evidence/`。跨站隔离、真实客户端恢复、RPO/RTO 和容量 SLA 待验；自动多写与云桌面计费未实现。[恢复手册](../../server/deploy/enterprise/recovery.md) |
| [94 会话工作台](cards/RWP-94.md) · `a7070e3c`、`d511338c`、`e8260d87` | Mac 14.4+ 和 iOS/iPadOS 17.4+ 主控可保存被控 Mac 单独授权的截图。Mac、Windows、iPhone/iPad 和 Android 可在设备 ID 会话获准、成功结束后投递留言，并在打开前撤回。iOS 为 `50b2e8da`，Windows 为 `f61544dc`，Android 为 `06a9132f` 并在 `e804a5c1` 修正共享页的撤销反馈；`53019e9f` 保留旧 Go 接口。Android 15 验证了普通账号入口和重登后的旧页面失效。Mac 另有设备快捷键、窗口标签和收藏。Windows 中文资源已从两种架构的包内核验，Wine 原生收发通过，现场批准仍待原生桌面复验。[Android 界面](../../outputs/agent-roadmap/rwp-94/android-notes/android-15-ui.md) · [各端留言验证包](../../outputs/agent-roadmap/rwp-94/notes-release.md) · [留言复验](../../outputs/agent-roadmap/rwp-94/notes/merged-signed-http.log) | 迁移 037。Android 已接入按主机授权保存当前帧，选择目录后需回到会话并点「保存当前画面」。iPad 模拟器确认实际呈现像素和水印，获准截图无需键鼠，锁定后必须等解锁及新流呈现。真实文件提供方、实体设备和 Mac 标签切换待验。Windows 主控已合入 `5a8622de` 和 `d47553e3`，从会话菜单保存，迟到的显示声明与同尺寸旧画面均经 Wine 复验。[iPad 验收](../../outputs/agent-roadmap/rwp-94/ios/fixture-run.log) · [Windows 画布](../../outputs/agent-roadmap/rwp-94/windows/wine-screenshot.log) · [迟到的流绑定](../../outputs/agent-roadmap/rwp-94/windows/wine-ingress.log) |
| [95 手机被协助](cards/RWP-95.md) · `ba680c8c` | 技术员 → Android 原生「临时协助 → 分享此 Android 屏幕」，当次 MediaProjection 同意，控制还需已绑定系统无障碍和现场选择。桌面 → iOS/iPadOS 从「临时协助 → 请求帮助」进入 ReplayKit 当次只看或现场摄像。 | Android API 37 的隔离 AVD 在补录提交 `34bc89e5` 上实测了已授权服务送达点击和文字，现场关闭控制后输入停止、视频继续。通知栏结束共享已复验。无 PIN 模拟器另一次锁屏采样显示 Keyguard 已出现且投影为空，夹具随后因连接关闭退出；锁屏后的逐项按键状态仍待验证。[单独撤权](../../outputs/agent-roadmap/rwp-95/evidence/candidate-recheck-2.log) · [休眠与唤醒](../../outputs/agent-roadmap/rwp-95/evidence/lifecycle.log) · [独立锁屏采样](../../outputs/agent-roadmap/rwp-95/evidence/lockscreen.log)。真实 PIN 锁屏、iOS 签名广播与 OEM 专用能力待验。 |
| [96 排班预约](cards/RWP-96.md) · `2234bbd3` | 网页「我的组织 → 排班与预约」管理技术员时段、席位和用量。赴约后仍走独立的现场同意流程。 | 迁移 038，隔离夏令时、并发、过期和到场授权见 `rwp-96/evidence/parent.log`，本次另复跑。外部日历联调待验，付费计量未实现。 |
| [97 演示](cards/RWP-97.md) · `c862e5ed`、`bb19b369` | Mac「本机共享 → 开始演示」选屏，逐个批准最多四位只读桌面观众。兼容 Mac 主控可举手，主持方可移除。 | 隔离 H.264、慢端与撤销见 `rwp-97/evidence/parent.log`。现有逐人语音/反向共享依单独许可；完整会议混音、摄像及无线投屏未实现，公网规模待验。[演示入口与限制](rwp97-presentation.md) |
| [98 强验证和数据规则](cards/RWP-98.md) · `671548a5`、`7658fcda`、`6bcf2688`、`0dd24417`、`c4bf5a15` | 受管 Mac 按组织规则限制文件、剪贴板、录制及打印。组织可开启 15–60 秒会话空闲锁定，使用 TOTP 或允许的通行密钥恢复。 | 原生回环覆盖两种证明、真实超时与同机个人会话隔离。恢复后的新流首帧进入显示层后才解除遮罩。Chromium 验证密钥登记、目标绑定和撤销。其他被控平台、物理认证器和双机现场交互待验。[原生恢复](../../outputs/agent-roadmap/rwp-98/idle-lock/combined.log) · [浏览器验收](../../outputs/agent-roadmap/rwp-98/evidence/RWP98-browser-acceptance.txt) |
| [99 集成 API 与助手](cards/RWP-99.md) · `3b2874f7`、`906d4d4f`、`69d7508a` | 管理员「我的组织 → 产品集成」发单设备短期凭据，集成方查在线及发协助请求，保管人登录审批；原生会话另走现场授权。 | 迁移 039、租户/设备及恢复中失效复验通过。Python SDK 和离线虚构工单样例可复现人工确认。生产助手及外部工单接入、供应商标注的画质增强仍待实现或验收。[接口与示例](integration-api-v1.md) |

## 继续开发与外部验收

以下由已有卡片主责续接。

| 可继续开发的软件范围 | 现有工作卡与责任 |
| --- | --- |
| 单窗口输入隔离、其他端屏幕墙、空间锚点、摄像头与其他平台的麦克风映射、Windows 被控端系统打印输入及内嵌协议 | [72–80](cards/RWP-72.md)，桌面、移动及外设负责人按各卡范围实施。 |
| Windows/Android 的受管准入与数据规则、商业连接器、媒体归档、其他平台品牌入口 | [82–88](cards/RWP-82.md)、[98](cards/RWP-98.md)，服务端和对应平台、发行负责人。 |
| 真实跨区选路与拥塞、其他平台多声道和空间音频、TV/HarmonyOS 目标、跨平台工作台、会议和助手正式入口 | [89–90](cards/RWP-89.md)、[92](cards/RWP-92.md)、[94](cards/RWP-94.md)、[97](cards/RWP-97.md)、[99](cards/RWP-99.md)，各功能主责。 |

| 外部条件 | 验收门槛与责任 |
| --- | --- |
| 正式发行身份和洁净机器 | 发行负责人按 [16](cards/RWP-16.md)、[17](cards/RWP-17.md)、[53](cards/RWP-53.md) 核对同源包及升级链。Mac 需要 Developer ID、嵌套身份、公证与 Gatekeeper、Intel/Apple 芯片 TCC；Windows 需可信时间戳及真实 UAC/SCM/升级回退；iOS 主 app 和 ReplayKit 扩展需匹配描述文件与 App Group；Android 需所用分发渠道的正式身份及实体厂商机型验收。 |
| 外设、显示链与带外电源 | 外设和媒体负责人在 [43–46](cards/RWP-43.md)、[75–78](cards/RWP-75.md)、[90](cards/RWP-90.md)、[91](cards/RWP-91.md) 登记可分发签名驱动、真实外设、会议或 CAD 目标应用、HDR/高刷链及供方硬件接口。KVM 须单独观察视频、键鼠和断电恢复；回执与真实电源状态分别记录。 |
| OEM 受管、电视及远程应用 | 移动和桌面负责人按 [80](cards/RWP-80.md)、[92](cards/RWP-92.md)、[95](cards/RWP-95.md) 取得目标型号、厂商许可、系统授权能力和正式发行资格。RemoteApp 需有权访问已发布应用的环境。 |
| 商业与运营条件 | 服务端、发行、网络负责人按 [81–89](cards/RWP-81.md)、[93](cards/RWP-93.md)、[96](cards/RWP-96.md)、[99](cards/RWP-99.md) 使用获准 IdP/SIEM/MDM/EDR/日历或外部工单沙箱、实际异地网络和生产等价部署。用户数据外发与供应商处理须有各自授权。 |

## 迁移、代表性复验与回退

检查基线的 [迁移目录](../../server/internal/store/migrations)，001–039 各出现一次且连续。后续迁移 040 增加通行密钥，再验证旧快照恢复不会启用已撤销的密钥。[039 → 040 复验](../../outputs/agent-roadmap/rwp-98/evidence/040.log)

空库从头迁移通过，旧版本选点覆盖地址簿、组织、审计、唤醒、Webhook、受管接入、健康数据及 038 快照恢复后升 039。覆盖按测试样本进行，任意生产数据库、跨机恢复和故障设备均需独立验收。

本次用 macOS 26.5.2（25F84）、Apple silicon、Go 1.26.4 运行 21 项服务端与存储用例。用例通过本地 HTTP/存储入口，使用临时 SQLite、合成组织及设备。迁移之外，覆盖工单领取和转派、Webhook 幂等、预约及独立现场批准、集成请求人工决策、委派与受管 Mac 准入及 TOTP 数据规则。用例和日志可从[本地总验收证据](../../outputs/agent-roadmap/rwp-100/evidence/) 或以下命令复核。

```sh
cd server
go test -count=1 -v ./internal/store ./internal/server -run 'Test(OpenMigratesEmptyDatabase|MigrationBacksUpCommittedWALBeforeDDL|.*Migration.*|IntegrationsUpgradeFrom38AndRestore|HelpdeskRestoreDiscardsLiveAuthorization|HelpdeskAssignmentAndAssistLifecycle|HelpdeskWebQueue|OrganizationWebhookManagementAndHelpdeskIdempotency|IntegrationV1IsolationAndHumanReview|BookingCapacityIsolationAndDST|BookingWebClaimAssistAndUsage|OrganizationDelegatedAccess|OrganizationManagedHostAccess|OrganizationDataRulesRequireVerifiedDesktopAndCompatibleHost)$'
```

回退客户端切片时按各卡回退顺序处理。组织策略先用当前账号服务清除或回退授权。涉及服务端 schema 降级，按[冷备恢复手册](../../server/deploy/enterprise/recovery.md)保留当前快照和对应密钥，在独立环境验证兼容的升级前快照，再停服恢复；部署恢复后须按功能重新发放已作废的令牌和授权。未启用的硬件、OEM 和集成能力可继续保持关闭，已通过的切片按自己的平台与信任条件独立验收。
