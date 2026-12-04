# Windows 移植交接

## 目标与当前交付

发布目标主机为 `192.168.12.77`，通过其 `work` 共享下的固定目录 `services/mihomo-node-picker/` 覆盖更新源码，不使用时间戳部署目录。项目文件直接位于该目录下；已有运行配置、密钥、数据库和日志保留。

目标环境为 Windows 11 amd64（x64），客户端为 Clash Verge Rev 2.5.10。Windows 首版需要常驻系统托盘、隐藏终端窗口，并随 Clash Verge 启动。用户已要求由 Windows 上的 Codex 完成后续适配和真机验证。

首要目标是程序能够实际运行并完成节点优选。不要求对齐 macOS 菜单功能，可只提供必要的状态和退出操作；模式切换等功能不作为首版验收条件。Clash Verge 退出联动不纳入范围。

此目录是从 macOS 发布的源码快照，包含打包时未提交的源码修改，没有 Windows EXE，也没有代理控制密钥或共享账号密码。先复制源码到 Windows 的独立本地开发目录，再按其中的 `AGENTS.md` 和 `README.md` 接续；其中 macOS 专属路径、提示音和构建命令仅适用于 macOS。

## 已完成的适配与回归

- 后台与单实例逻辑已拆为 `background_unix.go`、`platform_windows.go` 等平台文件，保留 macOS 行为。
- `main.go` 通过信号取消测速并正常收尾。Windows 托盘需要正常停止通道，退出时等待子进程完成数据库收尾。如果实现模式切换，也需要先正常停止再启动。
- `tray_windows.go` 已实现同进程托盘与测速，正常退出等待数据库关闭。托盘已改用白色圆底黑色梯子图标，复用 macOS 原素材；右键有查看日志与退出。无需对齐 macOS 完整菜单。
- 已实现 Windows SQLite 文件 URI 与状态快照替换，并增加本地命名管道控制接口支持。Windows 端报告相关测试通过。
- 原 `scripts/build.sh`、`scripts/release.sh`、`run.sh` 是 macOS 入口，不直接在 Windows 上执行。

## Clash Verge 启动联动

官方 v2.5.10 的启动脚本支持 `.ps1`、`.bat`、`.sh`；脚本执行以脚本目录为工作目录，并等待脚本结束。脚本调用早于 Mihomo 内核启动，因此联动脚本必须拉起托盘后立即返回，由独立进程等待控制接口就绪，不能在脚本中等待接口再退出。

源码依据：[脚本执行器](https://github.com/clash-verge-rev/clash-verge-rev/blob/v2.5.10/src-tauri/src/utils/init.rs#L556-L590)、[启动调用顺序](https://github.com/clash-verge-rev/clash-verge-rev/blob/v2.5.10/src-tauri/src/utils/resolve/mod.rs#L51-L86)。目标客户端版本已确定为 2.5.10，仍需真机验证其行为，尤其 PowerShell 执行策略和带空格的路径。

## 配置与验收

- 随包 `config.yaml` 强制设为观察模式，先确认目标机器的控制地址、策略组和密钥。Mihomo 密钥与 SMB 发布凭据是两种不同凭据，不能混用。
- 不从 macOS 复制真实密钥、历史数据库或日志。Windows 实际数据目录与本机接口配置由 Windows Codex 在目标机器核对；按 Windows 11 amd64 构建验收。
- 先验证 Windows 构建、单实例、配置加载、数据库与状态文件读写、正常停止，再验证观察模式测速。
- 托盘重复启动不得产生多个优选进程；退出不得遗留子进程；如提供模式切换，同样不得遗留子进程。Clash Verge 启动脚本应迅速返回，接口就绪后才开始测速。
- 真实节点切换前确认 Windows 目标环境和操作授权，再验证切换回读。无需实现 Clash Verge 退出时联动退出优选程序。

## 本次交回与待核查事项

- Windows Codex 报告：Windows 11 amd64 / Clash Verge Rev 2.5.10，托盘、单实例、正常退出与随 Clash 启动已验证；14 轮观察模式测速，每轮 58 个节点，数据库完整性正常。开发端未重复执行 Windows 真机验证。
- macOS 开发端已取回源码并备份。go test、go vet、Windows GUI 及测试交叉编译通过；macOS 终端、后台、Swift 菜单栏各完成一轮本机模拟控制器观察测速，正常停止与 SQLite 完整性通过。正式运行实例未受影响。
- 原截图中的通用图标已由梯子图标替换；Windows 端已定位并修复 Clash 初始化被输出管道拖住的问题，复验记录见下节。托盘逐项鼠标交互仍待单独确认。
- Windows 实际安装目录为 %LOCALAPPDATA%\mihomo-node-picker\app，使用命名管道；服务模式和 Sidecar 管道名不同。实际安装配置、凭据和数据库保留在 Windows 本机。真实节点切换仍未授权。

## Windows 现场复测与修复
- 已从共享目录同步 macOS 重新发布的源码，保留本地开发副本与部署备份。
- 复现了旧启动 BAT 的 stdout/stderr 句柄继承问题。Clash 等待 output().await，旧优选退出后，日志随即出现 System tray created successfully。
- 修复 scripts/start-with-clash.bat，改用 PowerShell 内联 ProcessStartInfo 并设置 UseShellExecute=true。仅把 start 的输出重定向到 NUL 不能解除所有继承句柄。最终冷启动测试中脚本退出及两条捕获管道关闭共约378ms，优选继续运行。
- 用户报告默认托盘图标空白。新增 tray_icon_windows.go，复用 macos/StatusIcon.png，在内存生成白色圆底黑色梯子图标，透明圆外和平滑边缘。用户已确认满意。替换了默认系统图标，并负责释放自建 HICON。
- Windows测试、go vet、GUI构建通过，部署配置SHA256保持一致，命名管道、数据库和日志保留，继续observe=true。
- 程序正常关闭与SQLite收尾已多次通过消息关闭路径验证。用户已确认图标正常并满意，菜单逐项鼠标测试未取得单独反馈。
- 本次未重启Clash，使用原进程恢复后的日志和带输出捕获的独立启动测试验证问题。真实节点切换仍未授权。
- macOS 开发端已取回本次启动脚本与图标修复；本机 go test、go vet 和 Windows amd64 GUI/测试交叉编译、Windows go vet 通过。378ms 启动管道验证来自 Windows 端报告，本机未重跑该真机检查。
