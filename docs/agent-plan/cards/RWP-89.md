# RWP-89 多区域中继与弱网运行指标

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　网络 agent。**前置**　[RWP-03](RWP-03.md)、[RWP-39](RWP-39.md)。

**仓库入口**　`relay`、`account/kernel/lines.go`、`Sources/QuietDeskCore/MediaPathPolicy.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 复用现有多线路和打洞；按地区、路径、拥塞与中继配额建探测/选择策略，保存实际选择理由。
2. 分别评估企业 PAC/系统代理、经批准的认证方式与必经代理策略。

## 专项验收

1. 两地区测试节点演练单区掉线、禁 UDP、对称 NAT、IPv6 和热点换网；对比首帧/重连分位、出口费用与配置漂移。
2. 无公网数据只报实验结论。

**回归起点**　`scripts/run-relay-connection-checks.sh`、`scripts/run-media-blackhole-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## iPhone 和 iPad 的普通账号连接

从设备目录或同账号设备 ID 发起连接后，「连接详情」和诊断导出会显示本次选路原因。客户端按已认证的桌面握手耗时、会话往返延迟和近期故障排序。尝试备用线路前重新向账号服务核对同一设备的可用线路，必经代理要求随重连保留。退出账号或更换登录身份会清除旧测量。

本地 `main` 在 `74407d65` 收录 `94f16e6b`。在 macOS 上编译 iOS 查看端代码，使用临时账号服务及两个发送合成 H.264 的桌面对端。线路计划由夹具提供。断路后在获准的备用线路重新握手并解出新帧。另通过凭据刷新、错目标、明确拒绝、代理 407、取消、旧端兼容和重新登录。实体 iPhone/iPad、跨区中继和组网线路仍待实测。[主线回环](../../../outputs/agent-roadmap/rwp-89/ios/integrated-loopback.log) · [测试环境](../../../outputs/agent-roadmap/rwp-89/ios/acceptance.md)

## Android 的普通账号连接

从「我的设备」或同账号设备 ID 进入普通会话。诊断中可查看实际控制线路和选择原因。每轮重连使用当前登录身份重新查询同一设备。局域网、个人线路、公共线路和中继沿用账号内核给出的顺序，同一组内才比较建连耗时、会话往返延迟和近期故障。Windows 与 iOS 也按此顺序选择。遇到必须经代理的线路，后续尝试继续遵守该约束。

Android 实现为 `f30c2cee`，三端的线路顺序修正为 `77d015c3`。隔离账号服务与 macOS 上的 Android JNI 查看端验证了双线路、明确拒绝、取消和撤权。主线路中断后，备用线路约 1.75 秒收到经认证的 Hello 和首个合成视频包。HTTP CONNECT 返回 407 后结束，502 时两条线路均仅尝试代理。Windows 在 Wine 中通过普通账号备用线路取得合成显示器状态。公网中继和蜂窝网切换仍待现场验证。[Android 双线路](../../../outputs/agent-roadmap/rwp-89/android/signed-account-dual-line.log) · [代理复验](../../../outputs/agent-roadmap/rwp-89/android/signed-account-proxy-dual-line.log) · [Windows 复验](../../../outputs/agent-roadmap/rwp-89/windows/transport-priority.log)

iOS 的后续修正 `71f9fc7f` 处理了两条线路同时中断的情况。已连接且开启自动重连的会话会退避，重新查询同一设备的授权线路。隔离回环仅恢复备用线路后再次解出了画面。明确拒绝、错目标和代理认证失败均结束当次连接。[基线与修复对照](../../../outputs/agent-roadmap/rwp-89/ios/total-outage.md) · [传输顺序与回环](../../../outputs/agent-roadmap/rwp-89/ios/transport-priority.log)

`77d015c3` 的 arm64 APK 已在 Android 15 模拟器从普通账号的可见设备目录连接。640×360 H.264 首帧用时 1,654 毫秒。关闭测试主机的 IPv4 监听和当前控制连接后，同一设备经 IPv6 在 5 秒内显示了另一幅合成画面。详情显示「局域网直连」，匿名诊断记录「其他线路会话断开」。取消待授权的连接后，30 秒内没有新拨号。两条线路共享同一个 AVD NAT，实体网络切换仍待验。[AVD 记录](../../../outputs/agent-roadmap/rwp-89/android/avd-77d015c3/README.md) · [切换后画面](../../../outputs/agent-roadmap/rwp-89/android/avd-77d015c3/failover-after.png)

本轮客户端选路沿用原协议和账号数据库。需要切回旧客户端验证时，iOS 可使用 `53019e9f` 的设备包，Android 可使用 `e804a5c1` 的验证包。两端保留原连接记录。[先前 Apple 候选](../../../outputs/agent-roadmap/base-53019e9f/README.md) · [先前 Android 包](../../../outputs/agent-roadmap/base-e804a5c1/android/SHA256SUMS-0.7.3-Android.txt)
