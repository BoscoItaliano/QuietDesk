# 登记受管设备与站点唤醒

受管服务以机器身份向账号服务报告心跳。所有者可以在「我的设备」查看状态。远控还需要设备进入可共享的用户桌面、开启共享，并通过本机权限和连接审批。Windows 的安装、升级和卸载步骤见[受管版安装指南](../windows-managed-installation.md)。

## 登记受管 Mac

1. 管理员将签名有效的 QuietDesk 安装到 `/Applications/QuietDesk.app`。应用包、服务辅助程序、启动配置及程序检查的各级目录均须由 root 拥有，组和其他用户不可写。登记时应用还会校验嵌套代码及所有架构的签名完整且未被改动，但不限定签名者；自行签名的构建也能通过，请只对来源可信的安装输入管理员密码。点「登记服务」时如果归属或权限不符合，应用会请求管理员授权，把 `/Applications/QuietDesk.app` 改为 root 所有并去掉组和其他用户的写权限，然后继续登记。
2. 所有者在 QuietDesk 登录账号，打开共享设置中的「受管 Mac → 账号机器绑定」，复制本机设备 UUID。
3. 本机管理员运行以下命令。将 `HTTPS_ORIGIN`、`DEVICE_UUID` 替换为实际账号服务地址和刚复制的 UUID。部署要求固定证书时，可在命令末尾提供已核实的 HTTPS 叶证书 SHA-256 指纹。

   ```sh
   sudo /Applications/QuietDesk.app/Contents/Helpers/QuietDeskManagedMac provision HTTPS_ORIGIN DEVICE_UUID
   ```

4. 将命令输出的公开 JSON 粘贴到「账号机器绑定」，点「提交登记」。管理员用返回的版本号执行证明。

   ```sh
   sudo /Applications/QuietDesk.app/Contents/Helpers/QuietDeskManagedMac prove VERSION
   ```

5. 所有者输入机器 UUID，点「查询」。核对目标设备和 `proved` 状态，在五分钟登记期限内点「确认绑定」。选择「登记服务」，按提示到系统设置批准，再次查询实际心跳。正常运行时服务每 25 秒上报，账号服务在最后一次成功上报的 90 秒后将其标为离线。
6. 需要登录后自动恢复共享时，在该 macOS 用户下开启登录启动、自动共享和「受管登录恢复」。系统卷须已解锁、用户已进入可共享桌面且录屏权限已生效。键鼠控制还需启用辅助功能和本机控制授权。

## 配置站点唤醒

目标设备需支持并已启用局域网唤醒。选择同一物理局域网中一台保持在线的受管 Mac 或受管 Windows 设备代发唤醒包。两台设备均须完成机器绑定。

1. 在设备目录中打开「站点唤醒」，为目标设备和代发设备指定同一站点。复制完整站点 UUID，在目标设备的站点设置中选择代发设备，登记目标的有线 MAC 地址。
2. 在代发 Mac 上，用实际站点 UUID 和用于广播的 BSD 接口名替换命令参数。

   ```sh
   sudo /Applications/QuietDesk.app/Contents/Helpers/QuietDeskManagedMac wake-enable SITE_UUID BSD_INTERFACE
   ```

   在 Windows 代发设备上，管理员在受管程序目录中运行以下命令，替换站点 UUID 和接口名。受管服务需要已启动。

   ```powershell
   .\QuietDeskMachine.exe wake-enable SITE_UUID "INTERFACE_NAME"
   .\QuietDeskMachine.exe status
   ```

3. 在目标设备的操作菜单请求「站点唤醒」。分别查看服务接受、代发回执和目标心跳确认。等目标重新开启共享后再连接。「取消等待」可撤销待处理请求，已发出的广播仍可能抵达。

更换物理网段或接口时，先核对新的本地接口，再重新配置代发。停用时在代发设备上用同一管理工具运行 `wake-disable`，并在目标的站点页面移除授权。

## 移除 Mac 绑定

所有者在账号机器绑定中查询机器，核对 UUID 后点「撤销绑定」。在受管设置中点「移除服务」，再由本机管理员运行以下命令移除本地登记。账号服务离线时，恢复网络后还要完成服务端撤销。需要回到普通共享时，在每个已启用的用户下关闭「受管登录恢复」。

```sh
sudo /Applications/QuietDesk.app/Contents/Helpers/QuietDeskManagedMac remove
```
