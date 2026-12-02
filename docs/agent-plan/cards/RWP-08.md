# RWP-08 服务更新、回滚和卸载

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Windows agent。**前置**　[RWP-07](RWP-07.md)。

**仓库入口**　`windows/app/src/win/update.rs`、`windows/installer/QuietDesk.iss`、`scripts/package-windows-installer.py`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 先验签和架构，再暂存、原子切换、健康探测和回退；保存用户记录和配对。
2. 用安装状态日志使途中退出可重试。

## 专项验收

1. 模拟断电、磁盘满、错架构、签名无效、首次启动失败。
2. 每次只留下一个可运行版本；卸载后服务消失，保留/删除用户数据按明确选择执行。

**回归起点**　`scripts/run-windows-interop-checks.sh`、`scripts/run-windows-wine-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
