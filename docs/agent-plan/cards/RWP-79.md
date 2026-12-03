# RWP-79 独立文件中心、目录映射和批量分发

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-18](RWP-18.md)。

**仓库入口**　`Sources/QuietDeskCore/FileTransferProtocol.swift`、`windows/core/src/file_transfer.rs`、`ios/QuietDeskMobile/MobileAccountFilesSheet.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 先盘点已支持的目录、断点续传与拖放；统一任务历史、重试、校验和冲突决策，再交付受限目录挂载。
2. 多主机分发按设备各自授权和结果，文件授权不隐含桌面控制。

## 专项验收

1. 大文件中断续传哈希相同、取消清理临时文件；拒绝路径越界/符号链接逃逸。
2. 十台接收有一台离线，能只重试失败项。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## 重启后恢复传输

在 Mac「文件中心」或 Windows 账号设备页的「文件中心」打开历史任务。用原账号选中原设备，核对目录映射和源文件后重试。批量分发可只重试未完成的设备，每个接收端重新批准。Mac 如果在写入源文件校验值前被中断，需要重新选择源文件。Windows 接收端在分发授权结束时清理未完成的临时文件，重新获准后会重发该文件。

Mac 的实现为 `8429b012`，Windows 为 `f332a021`。Mac 隔离测试强制终止了发送进程，恢复后逐字节校验。Windows x64 在 Wine 中覆盖了历史隔离、映射恢复和取消，ARM64 通过编译。双端使用同一套续传和逐台批准协议。跨公网大文件和实体 Windows 仍待验。[Mac 续传](../../../outputs/agent-roadmap/rwp-79/recovery/apple-transfer.log) · [Windows 复测](../../../outputs/agent-roadmap/rwp-79/recovery/file-recovery-win-wine.log)
