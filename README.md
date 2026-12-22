# Mihomo Node Picker

Mihomo 节点自动优选工具，适合与 Clash Verge Rev 配合使用。结合本轮延迟和历史可靠性选择节点，减少线路波动时的手动切换。macOS 支持终端、后台和菜单栏，Windows 11 amd64 支持系统托盘。

启动后立即测速，默认每 1 分钟执行一轮，结果保存在本机 SQLite 数据库。测速衡量的是请求延迟，不是下载带宽；本项目不提供代理节点或订阅，也不包含 Mihomo 内核。

[GitHub 仓库](https://github.com/ICF-M78/mihomo-node-picker) · [问题反馈](https://github.com/ICF-M78/mihomo-node-picker/issues) · [0BSD 许可证](LICENSE)

## 快速开始

### 发布 Windows 测试源码

当前 Windows 移植由目标机器上的 Codex 接续。macOS 端执行：

```sh
bash scripts/release-windows.sh
```

脚本使用本机 `.env.windows-release` 中的 SMB 连接，当前发布目标为 `192.168.12.77`，无需输入账号密码。按原有部署方式，打包、复制并解压覆盖到固定目录 `services/mihomo-node-picker/`，已有 `config.yaml`、密钥、数据库和日志保留。本机连接配置已被 Git 忽略，不随包分发。共享目录中的 ZIP 包在解压后删除。

这是源码交接包。包内配置默认启用观察模式，不包含 Mihomo 密钥、历史数据库或日志。Windows 构建和使用方式见下节。

### Windows 11 amd64

从本地源码目录用 Go 1.24.9 或更高版本构建。构建后运行 EXE 无需安装 Go。

~~~powershell
.\scripts\build-windows.ps1
~~~

输出位于 dist/windows-amd64，也可通过 -OutputDirectory 指定其他本地目录。构建只在首次创建目标目录配置，后续更新保留 config.yaml。更新 EXE 前先从托盘退出。

编辑输出目录的 config.yaml，把 mihomo.group 设为 Clash 中的实际手动选择组，并配置控制接口。HTTP 接口继续使用原有地址和密钥文件配置。若 Clash Verge 使用本机命名管道，将形如 \\.\pipe\<名称> 的实际管道写成 npipe://./pipe/<名称>。可在 PowerShell 查看当前运行的管道：

~~~powershell
[IO.Directory]::EnumerateFiles('\\.\pipe\') | Where-Object { $_ -match '\\verge-mihomo-' }
~~~

服务模式与 Sidecar 模式的活动管道名称可能不同。先保持 runtime.observe: true，观察模式会测速、评分和记录建议。配置相对路径以 config.yaml 所在目录为基准。

双击 mihomo-node-picker.exe 启动，Windows 通知区域可能把白色圆底、黑色梯子图标放在隐藏图标中。托盘菜单显示模式、状态、当前节点和下轮时间，并可查看日志或退出。程序会等待 Mihomo 和策略组就绪，再执行第一轮。对默认 Windows 配置，history.db 和 picker.log 保存在部署目录。

随 Clash Verge Rev 2.5.10 启动时，在「设置 → Verge 基础设置 → 启动脚本」选择部署目录的 start-with-clash.bat。脚本启动托盘程序后立即返回，等待接口的工作由托盘程序完成。重复启动沿用原实例。取消联动时清空该设置，已运行的托盘程序可独立退出。

Windows 联动脚本使用 ShellExecute 启动独立 GUI 程序。旧版 BAT 的 start 命令会让优选进程继承 Clash 捕获的 stdout/stderr 管道，脚本进程虽然已退出，Clash 仍可能等待管道 EOF，直到优选退出才继续创建托盘。验收时应确认脚本退出且两条输出管道关闭。当前通过 PowerShell 内联命令设置 UseShellExecute=true，避免修改系统执行策略。

实测该版本的启动脚本路径包含空格时，PowerShell 会把路径拆开。请将随 Clash 启动的部署目录放在无空格路径，例如当前用户的 AppData/Local/mihomo-node-picker/app。直接运行 EXE 支持中文和空格路径。

### 准备环境

- macOS，已安装并配置好 Clash Verge Rev（或兼容的 Mihomo 控制接口）。菜单栏使用 AppKit。Windows 构建方式见上节。
- Go 1.24.9 或更高版本，以及 Git。可从 [Go 官网](https://go.dev/dl/)安装 Go。
- Xcode Command Line Tools，提供菜单栏构建需要的 Swift 编译器。未安装时执行 `xcode-select --install`，在系统弹窗中完成安装。

当前提供源码构建方式。首次构建需要联网下载 Go 依赖；构建后的程序运行时不需要 Go 或 Swift 编译器。

### 下载并安装

```sh
git clone https://github.com/ICF-M78/mihomo-node-picker.git
cd mihomo-node-picker
sh scripts/release.sh
```

安装目录为 `~/local/mihomo-node-picker/`，包含命令行程序、菜单栏应用、配置和密钥文件。脚本使用本机临时签名，不包含 Apple Developer ID 签名或公证。

### 连接 Mihomo

在 Clash Verge Rev 中查看实际的控制接口地址、鉴权密钥和要管理的策略组名称，再编辑安装目录的 `config.yaml`。仓库里的 `127.0.0.1:9097` 和 `Proxies` 只是默认值，需与你的设置一致。策略组应支持手动选择节点。

```yaml
mihomo:
  controller: "http://127.0.0.1:9097"
  group: "Proxies"
  secret_file: "mihomo.secret"
runtime:
  interval: 1m
  observe: true
```

上面是需要核对的配置项，可修改完整配置中的相应字段，其他参数保留默认值。将实际密钥填入安装目录的 `mihomo.secret`（仅密钥文本，无需 `Bearer` 前缀或引号），不要把密钥写进仓库。控制接口建议只监听本机。

如果控制接口没有设置密钥，将 `secret_file` 设为 `""`，并确保 `MIHOMO_SECRET` 未设置；程序不会接受空的密钥文件。

**macOS 仓库配置默认自动切换；Windows 模板和源码交接包默认观察模式。首次使用先确认策略组与候选，再将 observe 改为 false 并重启以启用自动切换。**

### 启动

前台运行，按 Ctrl+C 停止：

```sh
sh "$HOME/local/mihomo-node-picker/run.sh"
```

菜单栏运行，从菜单中查看状态、日志或退出：

```sh
sh "$HOME/local/mihomo-node-picker/run.sh" -menubar
```

配置调整后需要重启。每个用户仅允许一个优选进程，切换运行方式前先停止旧实例。

### 更新与卸载

更新前停止旧实例、备份安装目录的自定义配置，并确认源码目录没有未保存的修改，然后在源码目录执行：

```sh
git pull --ff-only
sh scripts/release.sh
```

**发布脚本每次都会用源码目录的 `config.yaml` 覆盖安装目录配置。** 更新后请重新核对配置或恢复备份；密钥文件与历史数据库会保留。若安装中途失败，解决错误后重新执行脚本。

卸载时先清空 Clash Verge 的启动脚本设置并退出优选程序，然后删除 `~/local/mihomo-node-picker/`；该目录也包含默认的历史数据库和日志，如需保留请先备份。

## 部署与手动启动

在项目根目录执行以下命令，构建并安装到 `$HOME/local/mihomo-node-picker/`。更新时再次执行。

```sh
./scripts/release.sh
```

首次部署会在同一目录创建空的 `mihomo.secret`。填入 Clash Verge Rev 的 Mihomo 控制接口密钥，确认 Clash Verge Rev 已启动后，从任意目录手动启动。

```sh
"$HOME/local/mihomo-node-picker/mihomo-node-picker"
```

每次部署都会用项目中的 `config.yaml` 覆盖安装目录配置，密钥文件继续保留。只测速、评分和记录建议时，将配置中的 `runtime.observe` 改为 `true`，重启程序生效。

部署时还会更新启动脚本 `run.sh`，可执行 `sh "$HOME/local/mihomo-node-picker/run.sh"`，固定使用安装目录的程序和配置。旧脚本中的 `-secret-file` 已取消，密钥文件改由配置中的 `mihomo.secret_file` 指定。

## 菜单栏运行

在 macOS 上构建需要 Xcode Command Line Tools（提供 Swift 编译器）。`scripts/release.sh` 会同时部署 `节点优选.app`。双击部署目录内的应用，或执行：

```sh
sh "$HOME/local/mihomo-node-picker/run.sh" -menubar
```

应用静默运行，菜单栏显示“梯子与右下角刷新箭头”图标。点击后仅显示下一轮刷新时间、当前节点及「省流优先 / 性能优先」两个模式选项，下方可通过“节点筛选…”设置包含或排除关键词，也可查看日志、停止和重新启动优选。发生异常时图标旁显示 `!`，停止后图标变淡并显示 `·`。应用负责启动和停止 Go 子进程，退出菜单栏时会等待测速取消及数据库收尾。

菜单栏由 Swift 和 macOS AppKit 实现，界面代码位于 [macos/MenuBar.swift](macos/MenuBar.swift)，Go 继续负责测速、优选和数据库记录。菜单栏通过实际子进程状态判断存活，并每秒读取 Go 输出的临时 JSON 快照来更新节点、时间和错误。快照写入见 [status.go](status.go)。

菜单栏使用部署目录的 `config.yaml`，日志写入部署目录的 `picker.log`，继续使用同一份历史数据库。“节点筛选…”中可输入多个关键词，用中英文逗号分隔；保存后自动重启优选进程。筛选偏好由菜单栏独立保存，后续启动及部署仍保留，并覆盖菜单栏子进程的配置；终端运行继续使用配置文件。重复打开应用会沿用菜单栏实例。已有独立运行的优选实例时，新子进程会被单实例锁拒绝，菜单栏显示退出错误，可在日志中查看原因。先停止原实例，再从菜单启动优选。升级前同样需先停止旧版本。

下一轮刷新时间来自测速进程的调度时间，测速中或等待接口时显示相应状态。详细错误通过图标提示和日志查看。两个模式选项用勾选标明当前模式，点击目标选项后正常停止旧进程再启动，期间显示“正在切换到…”；新进程回报实际模式后再更新勾选。重复选择当前模式不会重启，停止时点击只保存偏好。省流优先会优先选择无三倍标记节点，必要时仍可选三倍；性能优先忽略倍率，沿用稳定性与延迟综合评分。首次启动沿用配置，点选后记住菜单栏模式并在后续启动时覆盖倍率偏好；终端运行仍使用配置。图标状态依据真实子进程和结构化状态快照，停止后保留最后一轮信息供查看。菜单栏启动时的接口就绪等待见下节。

## 随 Clash Verge 启动

Clash Verge Rev 2.5.10 支持通过 `verge.yaml` 的 `startup_script` 指定启动脚本。配置文件通常位于 `~/Library/Application Support/io.github.clash-verge-rev.clash-verge-rev/verge.yaml`。优先在 Clash Verge 设置中选择部署后的 `start-with-clash.sh`；如需手动编辑，路径示例如下（将 `<用户名>` 替换为实际用户名）。

```yaml
startup_script: "/Users/<用户名>/local/mihomo-node-picker/start-with-clash.sh"
```

其他机器可在 Clash Verge 设置中的“启动脚本”选择部署后的文件。手动编辑 `verge.yaml` 时先退出 Clash Verge，填写当前用户的绝对路径，再重新启动。该字段应填写完整脚本路径。

脚本及入口文件的职责如下。

- [scripts/start-with-clash.sh](scripts/start-with-clash.sh) 是联动脚本源文件，发布时复制到 `~/local/mihomo-node-picker/start-with-clash.sh`，后续维护修改项目中的源文件后重新部署。
- [run.sh](run.sh) 发布到部署目录，接收 `-menubar` 后，通过 `/usr/bin/open -g` 打开同目录的 `节点优选.app`。
- `节点优选.app` 提供菜单栏图标，启动同目录的 Go 程序，并传入部署目录的配置文件及 `-wait-ready` 参数。

Clash Verge 的加载和执行顺序如下。

1. Clash Verge 启动时读取 `verge.yaml`，取出 `startup_script` 的文件路径。
2. 识别到 `.sh` 扩展名后，以脚本所在目录为工作目录，通过 `bash` 执行文件。
3. 联动脚本执行以下命令，拉起菜单栏应用后返回，接口等待在后台进行。

   ```sh
   exec /bin/sh "$HOME/local/mihomo-node-picker/run.sh" -menubar
   ```

4. Go 程序通过已配置的鉴权请求 `GET /version`，再读取目标策略组的当前节点。两项检查通过后开始首轮测速，之后按 `runtime.interval` 执行。

接口尚未就绪时，菜单显示“等待 Mihomo 就绪”及具体错误。每次检查受 HTTP 超时限制，失败后间隔 2 秒重试。等待期间不生成测速轮次，停止操作会取消等待。重复调用脚本沿用已有菜单栏实例，Go 进程另有当前用户范围的单实例锁。

退出 Clash Verge 后优选程序继续驻留，运行中的接口异常按正常测速周期记录，接口恢复后继续测速。登录后自动启动由 Clash Verge 自身的“开机自启”设置控制。解除关联时，在 Clash Verge 设置中清空“启动脚本”，或退出后将 `startup_script` 改为 `null`。已运行的优选程序可从菜单栏退出。

本机已验证只启动 Clash Verge 能自动带起菜单栏与唯一的优选进程，接口从不可用恢复后正常完成首轮测速。重复执行脚本保持原实例。对应版本的启动脚本加载实现见 [Clash Verge Rev 源码](https://github.com/clash-verge-rev/clash-verge-rev/blob/v2.5.10/src-tauri/src/utils/init.rs#L555)。

## 后台静默启动

部署后可从任意目录执行以下命令，程序脱离终端运行，不打开终端窗口。启动方在配置、密钥和数据库初始化成功后返回后台进程号。

```sh
sh "$HOME/local/mihomo-node-picker/run.sh" -background
```

直接启动可执行文件时同样支持 `-background`，并可搭配 `-config`。测速摘要和错误追加写入数据库同目录的 `picker.log`。日志目前持续追加，需按使用情况自行清理；SQLite 测速记录照常保存。通过启动时输出的 `kill -TERM <PID>` 命令停止后台实例，程序取消当前操作并正常收尾。配置调整后停止旧实例，再执行启动命令。

当前用户只允许一个新版程序实例运行，前台、后台和不同配置共同受进程锁保护。锁文件位于 `~/local/mihomo-node-picker/instance.lock`，退出后保留文件，实际锁由系统自动释放。升级前需先停止已运行的旧版本。后台启动失败时命令返回错误，详细原因写入日志。

后台模式沿用配置中的观察或自动切换模式。Clash Verge 的菜单栏联动入口使用 `-menubar`，配置方式见上节。

## 稳定性优选规则

可在配置文件最外层的 `include_names` 和 `exclude_names` 中填写节点名称关键词，例如 `include_names: ["新加坡"]`、`exclude_names: ["香港"]`。匹配区分大小写；包含列表非空时，节点须包含其中任一词，排除列表命中任一词则不参与选择，排除优先。两个列表默认为空，修改配置后重启生效。

筛选只影响自动选点，所有节点仍测速并保存历史。当前节点不符合筛选时，冷却及外部切换暂停结束后会切换到有效候选；没有符合条件的有效节点时保持当前节点。

名称包含 `4.5x流量` 的节点不参与自动选点，包括正常、改善和故障恢复候选；测速及历史记录仍保留。如果当前节点带此标记，冷却及外部切换暂停结束后，有其他有效候选时立即切离；没有其他有效候选时保持当前节点。

默认低延迟目标为 100 ms，可接受上限为 160 ms，**正好 160 ms 可接受**。历史窗口取同一控制器、策略组、测速地址、超时条件下，本轮之前最近 20 个取得有效批量响应的轮次。

- 节点历史至少 5 次、可接受率至少 80%，且本轮可接受，才能进入正常候选池。开启 `prefer_low_multiplier` 时优先选择名称无 `3x流量` 标记的节点，再按综合分降序、历史 P90 升序、本轮延迟升序、节点名升序排序。当前配置为 `prefer_low_multiplier: false`，忽略倍率偏好。不推断其他节点的实际倍率。
- 历史分为历史可接受率 × 100；本轮按延迟计算分段分数，综合分默认历史占 60%、本轮占 40%。无历史时分数显示为空，不能进入正常候选池。
- 当前节点可接受时，正常候选综合分至少领先 10 分、同一条件连续满足 2 轮才切换。启用倍率偏好时，从带三倍标记节点降至无标记节点也需连续 2 轮，但不要求分差。当前样本不足时不做正常分差切换。
- 当前节点超过 160 ms 时，目标需同时改善至少 30 ms 和 30%，连续满足 2 轮才切换。没有正常候选时可从其他有效节点中选择最快节点改善。
- 当前节点失败或已移除时立即选择恢复候选：先选历史可靠且可接受的节点，再选可接受但历史不足或不可靠的节点，最后选本轮最快有效节点。后两个池不按倍率优先。
- 当前节点至少 320 ms，且正常候选至少快 50% 时，当轮切换。整轮接口异常或全组无有效结果时保持原节点。

自动切换已回读到目标后，默认冷却 **3 分钟**；检测到外部切换后，默认暂停自动切换 **9 分钟**。两者都在 `stability` 中配置，`0s` 可关闭对应限制。期间继续测速、评分和保存记录，但清空连续计数，不执行自动切换（包括故障恢复与严重变慢分支）。两个限制同时存在时按较晚的截止时间恢复；正好到期即可重新判断。重启后通过持久化的事件时间继续计算，重复读到相同节点不会延长暂停，检测到再次变化才重新计时。每次程序启动后首次读到当前节点时只建立基准，即使与停机前保存的节点不同，也不触发新的外部暂停；已记录且未到期的限制继续生效。当前节点未知时同样只重建基准。节点清单、评分参数、测速条件或运行模式变化，外部切换、中断及轮次间隔超过配置间隔的 1.5 倍，都会清空连续计数。重启仅在上轮完整结束、上下文一致且间隔未超限时衔接计数。

默认参数来自[算法讨论](docs/节点稳定性评分与自动切换算法.ai.md)和[伪代码](docs/节点稳定性评分与自动切换伪代码.ai.md)，已接入主程序，可通过 `config.yaml` 调整。`stability.go` 仍是独立的纯算法文件，`round.go` 负责测速、持久化及真实执行。

## 统一配置

项目根目录的 [config.yaml](config.yaml) 是应用统一配置，使用 Go YAML v3 读取。默认依次查找工作目录、可执行文件目录下的 `config.yaml`。从项目目录启动时使用项目配置；从其他目录启动部署后的程序时使用安装目录配置。也可显式指定：

```sh
"$HOME/local/mihomo-node-picker/mihomo-node-picker" -config "/配置目录/config.yaml"
```

命令行支持 `-config`、`-background`、`-wait-ready` 和 `-help`，原来的接口、间隔、观察模式和算法参数全部迁入配置文件。

- `mihomo`：控制地址、策略组、密钥文件、测速地址、测速超时、HTTP 总超时和切换后独立回读超时。`secret_file` 留空时读取 `MIHOMO_SECRET`，配置了文件时以文件为准；不要在 YAML 中填写真实密钥。
- `runtime`：测速间隔 `interval` 和观察模式 `observe`。
- `database`：数据库文件 `path` 和锁等待时间 `busy_timeout`。
- `stability.prefer_low_multiplier`：当前配置为 `false`；设为 `true` 时优先无 `3x流量` 标记节点，设为 `false` 后，正常候选和可靠恢复候选忽略倍率，按综合分、P90 和本轮延迟排序，也不再触发降倍率专用切换分支。稳定性、分差、连续轮数和冷却门槛继续生效。修改后重启程序。
- `stability`：延迟目标、可接受上限、历史窗口与可靠门槛、历史权重、分差、连续轮数、改善条件、严重变慢门槛、允许的跨轮间隔倍数、`switch_cooldown` 自动切换冷却与 `external_switch_pause` 外部切换暂停（默认分别为 `3m`、`9m`）。本轮权重自动等于 `1 - history_weight`，不能单独配置。

时间使用 `3m`、`10s` 等格式。相对文件路径按配置文件所在目录解析，支持 `~/` 展开主目录。可只覆盖部分字段，未填写项取构建时内置的 `config.yaml` 默认值；文件缺失、未知字段、重复键、null、多文档或非法参数都会在启动时明确报错，不启动测速。

[config.go](config.go) 提供 `LoadConfig(path) (Config, error)` 和 `Config.Validate()`。主程序只加载一次，再将配置按值传给各模块；其他模块通过 `options.Mihomo`、`options.Runtime`、`options.Database`、`options.Stability` 读取，不重复读文件。`Config.ReadSecret()` 单独读取凭据，配置值本身不携带真实密钥。配置修改后重启生效。

终端默认输出精简摘要，每轮主要保留当前节点与候选的延迟、综合分（历史分/本轮分），以及保持、等待或实际切换结果。候选就是当前节点时不重复列出；没有历史时标明样本不足。冷却与外部暂停只显示较晚的一项及剩余时间，错误始终显示。

完整节点评分、历史可接受率、P50/P90 和原始决策仍保存到 SQLite，通过日志头部的轮次编号查询。终端不再重复打印算法参数、所有节点排名和逐项门槛比较。分数展示保留两位小数，实际判断继续使用原始精度；两轮之间显示倒计时。

## 数据库与执行记录

数据库使用 SQLite，默认文件为 `~/local/mihomo-node-picker/history.db`。可通过配置中的 `database.path` 覆盖，相对路径按配置文件所在目录解析。

程序启动时自动创建所需表与索引，不清空旧库，不修改既有 V1 记录。旧记录按原始延迟重新计算评分，不沿用旧门槛的达标标记。无足够历史时正常候选池可能为空，故障恢复仍可选本轮有效节点。

- `rounds`：轮次时间、测速条件、开始节点、候选、判断和执行结果。时间以 UTC RFC3339Nano 保存；新记录的 `threshold_ms` 为可接受上限，`decision` 为 `hold`、`wait` 或 `suggest`。旧 V1 字段值保留。
- `measurements`：以 `(round_id, node)` 为主键，保存清单内每个节点的原始结果。`ok` 为成功，`missing` 为响应中缺失，`failed` 为无效延迟；失败的 `delay_ms` 为 `NULL`。
- `stability_rounds`：关联 `rounds.id`，保存运行模式、参数、完整节点评分与决策 JSON、最终回读节点及成功切换时间。JSON 中保留正常候选和最终目标、恢复池、连续次数。评分中的 `State` 是判断时快照，最终跨轮状态以 `stability_states` 为准。
- `stability_states`：按控制器和策略组保存状态指纹、已确认节点、上轮清单、时间、完成标志、连续计数及最近自动/外部切换事件时间。

每轮先落盘未完成标记，再执行测速；原始记录、评分、决策和状态在同一事务中保存。切换前再读取 `now`，若已发生外部切换则取消本轮提交。发送 PUT 前先保存 `preparing`，提交报错也会回读；只有提交成功且回读目标一致才记为 `switched`。若提交报错但回读已到目标，仍记录错误及 `unconfirmed`，同时启动冷却，避免马上切回。回读未知时清零并记录未知状态，下一轮先重新读取。

`pending`、`preparing` 可能因中断保留，不能当作成功；重启会按未完成状态重新建立基准。整轮 `api_error` 或 `interrupted` 不生成逐节点失败样本、不占历史窗口；全组有有效批量响应但均失败的轮次仍占窗口。观察模式记录 `observation_only`，保留实际连续次数，不模拟已切换。

完整建表语句及字段说明见[数据结构.sql](docs/数据结构.sql)。测试使用离线输入和接口传输替身验证算法与 SQLite、执行流程，不代表已完成本机 Mihomo 联调或真实数据回放。

## 常见问题

- **连接被拒绝或一直等待就绪**：检查 Clash Verge 是否启动、控制接口是否启用，以及 `mihomo.controller` 的地址和端口。菜单栏会等待接口和策略组就绪；前台可加 `-wait-ready` 使用相同行为。
- **HTTP 401 / 403**：检查密钥文件内容与控制接口设置是否一致，或确认使用的 `MIHOMO_SECRET`。不要在 Issue 中粘贴真实密钥。
- **找不到策略组**：确认 `mihomo.group` 是实际策略组名称，区分大小写；切换目标必须是该组中的节点。
- **提示程序已在运行**：从菜单栏退出已有实例，或停止终端／后台进程，再重新启动。删除锁文件不能代替停止进程。
- **有候选却没有切换**：检查观察模式、历史样本数、连续轮数、最小改善幅度，以及冷却或人工切换暂停。默认自动切换后冷却 3 分钟，检测到外部切换后暂停 9 分钟，期间即使当前节点失败也不自动切换。
- **Go 依赖下载失败**：根据错误检查网络和当前 `GOPROXY` 设置。不要把节点订阅或控制接口密钥当作构建配置提交。
- **日志或数据库持续增长**：目前未实现自动清理或日志轮转。可在停止程序后备份、清理日志；删除数据库会丢失历史评分与跨轮状态，重启时自动创建新库。

## 开发与贡献

欢迎通过 [Issue](https://github.com/ICF-M78/mihomo-node-picker/issues) 提交使用问题、建议或通过 Pull Request 改进代码。具体步骤见 [贡献指南](CONTRIBUTING.md)。

```sh
go test ./...
go vet ./...
sh scripts/build.sh
```

`build.sh` 仅在源码目录构建，不安装、不启动程序。`release.sh` 会构建并安装到用户目录。现有自动化测试使用离线输入及接口替身，不需要真实控制密钥，也不会切换实际节点。菜单栏与后台入口的真实交互仍需在 macOS 上手工验证。

算法讨论文档保留了设计过程与历史参数；当前行为以代码和 [config.yaml](config.yaml) 为准，外部读者无需访问作者本机的需求笔记。

## 许可证

本项目原创代码和文档使用 [BSD Zero Clause（0BSD）](LICENSE) 许可证：可以自由使用、复制、修改、商用和再分发，无需署名、保留本项目许可声明或公开修改。软件按原样提供，不提供担保。

第三方依赖仍适用各自的许可证，随附声明见 [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt)。本项目是独立工具，与 Mihomo、Clash Verge Rev 无隶属关系。
