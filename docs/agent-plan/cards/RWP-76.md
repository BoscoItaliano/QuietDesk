# RWP-76 系统级远程打印与打印队列

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　外设 agent。**前置**　[RWP-40](RWP-40.md)、[RWP-16](RWP-16.md)。

**仓库入口**　`windows/installer`、`Sources/QuietDeskCore/FileTransferProtocol.swift`、`windows/core/src/file_transfer.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 在受控系统的打印对话框注册可选虚拟队列，预览作业、纸型、双面和容量限制；主控选择具体打印机并发送，处理取消及重复提交。

## 专项验收

1. 在远端办公应用直接选择该打印机，实体打印纸张方向正确。
2. 脱机、本地拒绝、网络恢复、重复任务不会意外多印。

**回归起点**　`scripts/run-input-checks.sh`、`scripts/run-session-termination-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Windows 接收端

macOS 被控端可以将手选 PDF 或一次性 IPP 作业送到 Windows 常规控制窗口。支持范围、隔离 Windows 验收及回退见 [Windows 接收并打印远端 PDF](../rwp76-windows-print-receive.md)。
