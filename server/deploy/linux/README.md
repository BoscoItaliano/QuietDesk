# QuietDesk 账号服务的 Linux 程序

选择与服务器架构匹配的 `QuietDesk-Server-<版本>-linux-amd64.tar.gz` 或 `QuietDesk-Server-<版本>-linux-arm64.tar.gz`，按同一发行版 `SHA256SUMS-<版本>-Server.txt` 中的 SHA-256 核对下载文件，再解压。程序由独立系统用户运行，以下示例使用名为 `quietdesk-server` 的系统用户和组。

1. 将程序安装到 `/opt/quietdesk-server/quietdesk-server`。将包内的 `quietdesk-server.env.example` 复制到 `/etc/quietdesk-server/server.env`，填写账号 HTTPS 地址、监听地址和 TLS 文件路径。
2. 准备账号服务证书链、对应的私钥和含 32 字节随机数据的 64 位十六进制主密钥。首次安装先创建 `/var/lib/quietdesk-server`（所有者为服务用户，权限 `0700`），再写入 `master.key` 并设为服务用户可读的 `0600` 普通文件。`init` 启动时就会读取此密钥。升级或恢复时请使用现有数据对应的密钥。TLS 私钥也仅向需要读取的服务用户开放。
3. 以服务用户运行初始化，然后安装随包提供的 systemd 服务文件。

```sh
sudo -u quietdesk-server /opt/quietdesk-server/quietdesk-server init \
  --data-dir /var/lib/quietdesk-server \
  --master-key-file /var/lib/quietdesk-server/master.key
sudo install -m 0644 quietdesk-server.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now quietdesk-server
```

默认监听回环。可通过 HTTPS 反向代理公开服务，或在专用地址直接提供 TLS。打开账号 HTTPS 地址的 `/setup`，创建超级管理员，再添加独立运行的公共 Headscale 实例。容器部署、备份和版本升级见仓库的 [账号服务部署指南](https://github.com/nXiaoK/QuietDesk/tree/main/server#readme)。
