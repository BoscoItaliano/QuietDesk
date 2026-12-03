# RWP-86 受管 macOS 文件备份与恢复

受管 Mac 的本机管理员可以把明确选定的文件夹写入本机 POSIX tar 目标，并从快照任选一个普通文件恢复。目标采用独立的私有目录，可以位于管理员挂载的本地磁盘。账户服务通过已有 HTTPS 受管机器接口校验机器签名、绑定版本、所属租户和目标授权。服务器收到操作阶段、快照 ID、目标 ID 和机器身份。文件内容、文件名及本机路径保存在本机。

## 启用

1. 按[受管 Mac 流程](managed-mac-lifecycle.md)登记机器、确认绑定，再[将其分配到组织](../account/12-organizations.md)。沿用该机器的受管 UUID。
2. 在账户服务设置 `QUIETDESK_SERVER_BACKUP_POLICY_FILE`，指向服务管理员维护且服务进程可读的 JSON 文件。服务端默认关闭本功能。请为每组组织、机器和目标配置一条授权，使用目标专属 UUID。容器部署时，将策略文件从宿主机只读挂载到服务容器并传入这一环境变量。以下为配置示例，`until` 使用 UTC Unix 秒，`retentionSeconds` 的范围为 1 秒至 365 天。

   ```json
   [
     {
       "organization": "80013d94-7891-4b70-bc85-dfc4327d9dab",
       "machine": "25c33f80-3775-4766-8fe9-cac45cbebacc",
       "target": "27cbc61b-673b-49d8-af8f-74358b6b4500",
       "until": 1893456000,
       "retentionSeconds": 604800
     }
   ]
   ```
3. 在 Mac 上准备一个本机管理员拥有、模式为 `0700` 的空文件夹。选用可信本地存储并检查卷的权限与 ACL。首次运行时，使用显式的初始化命令写入目标标记。重新连接磁盘时沿用原标记和 UUID。

   ```sh
   sudo /Applications/QuietDesk.app/Contents/Helpers/QuietDeskManagedMac \
     backup-target-init "$TARGET_UUID" "$EMPTY_TARGET_FOLDER"
   ```

目标内按租户和机器 UUID 分目录。备份授权及恢复范围限当前受管机器。授权文件在每次请求时重新读取，建议在相同目录准备新文件后原子替换。移除对应条目可马上拒绝后续授权请求。解绑、撤销机器、移出组织或账号设备状态失效会沿用受管身份检查。正在处理的操作在发布文件前再次校验授权和本机目标。

## 备份与恢复

```sh
sudo /Applications/QuietDesk.app/Contents/Helpers/QuietDeskManagedMac \
  backup "$TARGET_UUID" "$TARGET_FOLDER" "$SOURCE_FOLDER"

sudo /Applications/QuietDesk.app/Contents/Helpers/QuietDeskManagedMac \
  restore "$TARGET_UUID" "$TARGET_FOLDER" "$SNAPSHOT_UUID" "reports/sample.txt" \
  "/absolute/recovery-folder/sample.txt"
```

显式选择源文件夹及目标文件夹。备份结果返回快照 UUID 和归档目录。恢复时选单个相对文件路径和一个已存在的目标父目录，再在本机终端输入 `RESTORE` 确认此次操作。请在原始源目录树之外选择恢复位置。恢复通过 SHA-256 校验整个归档，完成后使用本机文件系统独占发布。若目标路径已存在或同名并发竞争，恢复失败且已有文件保留。恢复文件权限为 `0600`，归属目标父目录的所有者。

快照包含普通文件内容及相对路径。符号链接、硬链接、特殊文件和跨文件系统的源目录扫描，以及已标记为未下载的文件会使备份失败。文件权限、ACL、扩展属性和空目录不在归档中。源文件夹应在备份期间保持稳定。本功能使用文件级读取，正在运行的应用或数据库需要由应用自身提供一致的导出。

目标断开或者标记不匹配会中止操作。过期快照不再通过命令恢复，归档仍占用磁盘。备份服务器保存组织审计，可按机器、操作 ID、目标及快照追踪开始、准予发布和结果。若文件发布后账户服务不可达，命令仍显示已发布文件位置，同时报出结果审计未送达。强制终止或掉电可能留下隐藏的 `.pending-*` 或 `.quietdesk-restore-*` 暂存目录。确认没有同名活动操作后，可由本机管理员移除这些暂存目录。

## 回退与范围

删除对应的授权条目可立即停用目标。全面停用时清除服务环境变量并重启服务。原有归档保留在目标磁盘上，由管理员按保留策略另行处理。该功能不需要数据库迁移，回退应用和服务版本时保留数据库与本机归档即可。

首个连接器只覆盖受管 macOS 和管理员选择的本机文件系统。Windows、移动端、S3、EDR 和 MDM 连接器尚未实现。这里无第三方告警状态。
