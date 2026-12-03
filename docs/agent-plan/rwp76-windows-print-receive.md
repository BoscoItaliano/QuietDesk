# Windows 接收并打印远端 PDF

Windows 常规控制窗口能接收 Mac 在被控端现场选取或提交到一次性 IPP 队列的 PDF。一次会话只处理一份作业。被控端发起请求后，Windows 操作员在 **更多 → 确认接收 PDF…** 核对文件名和大小并确认。传输完成后，从 **更多 → 预览收到的 PDF…** 逐页查看，再打开 Windows 系统打印对话框。选择队列、纸型、方向、双面及页码后，QuietDesk 会显示具体队列，并要求在本机再次确认提交。两次确认都需要前台窗口收到实际输入。

Windows 用系统 PDF API 从内存渲染页面，通过 `PrintDlgW` 取得所选打印机的 DC，并用 GDI 提交页面。应用最多接收 64 MiB、256 页，文件名最多 120 UTF-8 字节。打印栅格每边最多 3,600 像素。来源 IPP 的纸型和双面属性供 Mac 现场确认，最终打印属性由 Windows 用户和目标队列决定。Windows 收件端未创建应用临时文件或调用文件关联程序。通过系统队列提交后，由 Windows 管理打印作业及其 spool 文件。Windows API 参考见 [PDF 渲染选项](https://learn.microsoft.com/en-us/uwp/api/windows.data.pdf.pdfpagerenderoptions)、[系统打印对话框](https://learn.microsoft.com/en-us/windows/win32/dlgbox/print-dialog-box)和 [GDI 打印 API](https://learn.microsoft.com/en-us/windows/win32/printdocs/gdi-print-api-functions)。

拒收、取消接收、关闭预览、取消系统打印、被控端取消、超时和权限收回会终止未提交的作业。会话结束时 Windows 丢弃内存数据，已打开的界面在系统调用返回后退出。正在提交时尝试中止 GDI 作业，若结果未确认，应在重试前检查同一 Windows 队列。Mac 的「PDF 已传输」表示 Windows 已收齐文档。只有 Windows spool 接受才回报 `submitted`，出纸状态仍未知。

协议沿用 PDF 能力 13、一次性队列能力 19、消息 66/67。现有 RWP-97 消息 76、能力 21 保留。旧 Mac 若只支持 PDF 能力 13，仍可用 Mac 手选 PDF；旧 Windows 未协商 PDF，Mac 不会为其启用发送和队列。Windows 端按 RWP-98 收口，组织、受管程序、仅远程桌面凭据和独立显示器分窗不协商此功能。已协商的会话还须保持观看及被控端向主控端发文件授权。

## 软件复验

运行 `bash scripts/run-windows-pdf-print-checks.sh`。测试先用 Mac 产品的两条隔离 loopback IPP 队列处理单页横向合成 PDF，再用 Rust 读取这次 Mac 发送端实际产生的协议帧。检查逐文档批准后才有首个回执、作业和序号绑定、完整接收、取消使预览授权立即失效、策略拒绝及拒绝重放。合成文件保存在 `work/windows-pdf-print-checks/sample.pdf`，供下面的 Windows 人工复验。软件用例不会触发 Windows 系统 PDF 渲染器或打印 spooler。

## Windows 正常入口验收

需要可操作的隔离 Windows 10/11 桌面及已配置的虚拟队列。使用既有的 **Microsoft Print to PDF**，或已有的隔离 loopback IPP 测试队列。开始前确认来宾禁用了宿主打印机及默认打印机同步、USB 打印机透传和实体打印队列访问。要求同一固定 Windows 接收端和同一固定虚拟队列跑完全部用例；如果 Windows 由系统自动管理默认打印机，只有在该虚拟队列已是默认队列时才继续。下面的操作不要求变更默认打印机、打印机驱动或系统权限。

1. 启动正常 Windows QuietDesk GUI，连接固定 Mac 的常规个人会话。先让 Mac 本机通过「选择 PDF 交给控制端打印」发送前述合成 PDF。Windows 拒绝接收一次，再重新发起、同意并检查横向预览的方块。
2. 在同一 Mac 的入站会话开启一次性打印队列，使用显示的 `ipp://localhost:端口/ipp/print` 提交同一份合成 PDF，再由 Mac 现场确认发送。可使用 Mac 系统打印菜单选择该临时队列，或使用 `/usr/bin/ipptool -f sample.pdf "$IPP_URI" synthetic-print.test` 提交。测试文件如下。

   ```text
   {
     OPERATION Print-Job
     GROUP operation-attributes-tag
     ATTR charset attributes-charset utf-8
     ATTR language attributes-natural-language en
     ATTR uri printer-uri $uri
     ATTR name job-name "QuietDesk synthetic landscape"
     ATTR mimeMediaType document-format application/pdf
     FILE $filename
     STATUS successful-ok
     EXPECT job-id
   }
   ```

3. Windows 收件并预览后，打开系统打印对话框，选定固定虚拟队列及横向。第一次取消系统对话框，再重新提交新的 Mac 作业。第二次在 QuietDesk 最终确认中选择实际提交。若使用 Microsoft Print to PDF，系统询问输出位置时保存到隔离来宾工作目录。检查输出仅有预期页数、方向和图形，并核对 Mac 的「已传输」与「系统已将作业提交」依序出现。清理本次合成输出。
4. 在同一组合中检查第二个 IPP 提交、Mac 取消、Windows 取消、授予文件权限后收回及断线。分别观察窗口是否关闭、预览是否作废、Mac 一次性队列临时目录是否清理、目标虚拟 spool 文件或输出是否只出现在明确提交后。核对默认打印机与测试开始前一致。
5. 使用无队列能力的旧 Mac 重试手选 PDF，再用组织或仅桌面凭据重试，核对两类会话按各自能力和策略呈现。以系统真实桌面输入核对审批按钮，另以被注入或程序触发的点击尝试批准。

当前软件验证不覆盖 Windows 系统预览和 spool 运行、打印驱动属性、物理纸张、Windows 作为被控端的系统 IPP 输入队列。现有本地隔离 Windows 来宾配置启用了宿主打印机与默认打印机同步，因此未启动该来宾。Windows 被控队列应在已有洁净 Windows 环境验证 inbox IPP 类驱动协商的文档格式、单次队列与清理后再接入产品。

## 回退

回退本分支的 Windows PDF 收件功能提交并重建 Windows 包。它没有数据库、设置或凭据迁移。已交给 Windows 的作业可在对应系统队列中查看。Mac 原有手选 PDF 和一次性 IPP 入口保持原有协商规则。
