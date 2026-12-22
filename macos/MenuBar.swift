import AppKit
import CoreImage
import Darwin

// 菜单栏持有测速子进程，使用真实进程状态判断存活，使用结构化快照展示业务状态。
struct PickerStatus: Decodable {
    let phase: String
    let node: String
    let next_round: String
    let prefer_low_multiplier: Bool
    let error: String
    let observe: Bool
    let include_names: [String]?
    let exclude_names: [String]?
}

final class AppDelegate: NSObject, NSApplicationDelegate, NSMenuDelegate {
    private var statusItem: NSStatusItem!
    private var child: Process?
    private var logHandle: FileHandle?
    private var timer: Timer?
    private var terminationSignal: DispatchSourceSignal?
    private var quitting = false
    private var stopping = false
    private var restarting = false
    // 切换目标只用于展示进度；新进程回报实际模式后才更新勾选。
    private var switchingMode: Bool?
    private let modePreferenceKey = "preferLowMultiplier"
    private let filterPreferenceKey = "nodeNameFilter"
    // 首次启动沿用配置；用户点选后记住菜单栏模式，后续重启继续使用。
    private var preferLowMultiplier: Bool? {
        UserDefaults.standard.object(forKey: modePreferenceKey) as? Bool
    }
    private var startupError = ""
    private var lastStatus: PickerStatus?
    private let sessionDir = FileManager.default.temporaryDirectory.appendingPathComponent("mihomo-picker-" + UUID().uuidString)
    private var statusURL: URL { sessionDir.appendingPathComponent("status.json") }
    private var logURL: URL { installDir.appendingPathComponent("picker.log") }
    private var installDir: URL { Bundle.main.bundleURL.deletingLastPathComponent() }

    func applicationDidFinishLaunching(_ notification: Notification) {
        // 即便直接运行 app 内的可执行文件，也只保留一个菜单栏实例。
        let peers = NSRunningApplication.runningApplications(withBundleIdentifier: Bundle.main.bundleIdentifier ?? "")
        if peers.contains(where: { $0.processIdentifier != getpid() }) {
            NSApp.terminate(nil)
            return
        }
        NSApp.setActivationPolicy(.accessory)
        // 系统停止应用时也走与菜单退出相同的子进程收尾流程。
        signal(SIGTERM, SIG_IGN)
        terminationSignal = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
        terminationSignal?.setEventHandler {
            // AppKit 的异步退出会进入嵌套事件循环，避免占住主 Dispatch 队列。
            RunLoop.main.perform { NSApp.terminate(nil) }
        }
        terminationSignal?.resume()
        statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        if let source = NSImage(contentsOf: Bundle.main.resourceURL!.appendingPathComponent("StatusIcon.png")),
           let icon = makeStatusIcon(source: source) {
            statusItem.button?.image = icon
        } else {
            statusItem.button?.title = "优选"
        }
        let menu = NSMenu()
        menu.delegate = self
        statusItem.menu = menu
        startPicker()
        timer = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { [weak self] _ in self?.refresh() }
        refresh()
    }

    // 直接显示用户确认的整张图。将白底亮度转为透明度，保留原图的轮廓和抗锯齿。
    // Template 模式由系统按菜单栏深浅色着色，避免出现白色底板。
    private func makeStatusIcon(source: NSImage) -> NSImage? {
        guard let bitmap = source.cgImage(forProposedRect: nil, context: nil, hints: nil) else { return nil }
        let input = CIImage(cgImage: bitmap)
        let mask = input.applyingFilter("CIColorMatrix", parameters: [
            "inputRVector": CIVector(x: 0, y: 0, z: 0, w: 0),
            "inputGVector": CIVector(x: 0, y: 0, z: 0, w: 0),
            "inputBVector": CIVector(x: 0, y: 0, z: 0, w: 0),
            "inputAVector": CIVector(x: -0.2126, y: -0.7152, z: -0.0722, w: 1)
        ])
        let context = CIContext(options: [.workingColorSpace: NSNull()])
        guard let output = context.createCGImage(mask, from: input.extent) else { return nil }
        let size = NSSize(width: 22 * CGFloat(bitmap.width) / CGFloat(bitmap.height), height: 22)
        let icon = NSImage(cgImage: output, size: size)
        icon.isTemplate = true
        return icon
    }

    // 日志直接写文件，父进程退出时不依赖管道读取，避免输出阻塞测速。
    @objc private func startPicker() {
        guard child?.isRunning != true else { return }
        stopping = false
        startupError = ""
        lastStatus = nil
        do {
            try FileManager.default.createDirectory(at: sessionDir, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
            try? FileManager.default.removeItem(at: statusURL)
            if !FileManager.default.fileExists(atPath: logURL.path) {
                FileManager.default.createFile(atPath: logURL.path, contents: nil, attributes: [.posixPermissions: 0o600])
            }
            logHandle = try FileHandle(forWritingTo: logURL)
            try logHandle?.seekToEnd()
            let process = Process()
            process.executableURL = installDir.appendingPathComponent("mihomo-node-picker")
            process.arguments = ["-config", installDir.appendingPathComponent("config.yaml").path, "-wait-ready"]
            process.currentDirectoryURL = installDir
            var environment = ProcessInfo.processInfo.environment
            environment["MIHOMO_PICKER_STATUS_FILE"] = statusURL.path
            environment.removeValue(forKey: "MIHOMO_PICKER_READY_FD")
            environment.removeValue(forKey: "MIHOMO_PICKER_PREFER_LOW_MULTIPLIER")
            if let preference = preferLowMultiplier {
                environment["MIHOMO_PICKER_PREFER_LOW_MULTIPLIER"] = preference ? "true" : "false"
            }
            environment.removeValue(forKey: "MIHOMO_PICKER_NAME_FILTER")
            if let filter = UserDefaults.standard.dictionary(forKey: filterPreferenceKey),
               let data = try? JSONSerialization.data(withJSONObject: filter),
               let value = String(data: data, encoding: .utf8) {
                environment["MIHOMO_PICKER_NAME_FILTER"] = value
            }
            process.environment = environment
            process.standardInput = FileHandle.nullDevice
            process.standardOutput = logHandle
            process.standardError = logHandle
            process.terminationHandler = { [weak self] process in
                DispatchQueue.main.async {
                    guard let self = self else { return }
                    if !self.stopping && process.terminationStatus != 0 {
                        self.startupError = "程序异常退出（\(process.terminationStatus)），请查看日志"
                        self.switchingMode = nil
                    }
                    self.logHandle?.closeFile()
                    self.logHandle = nil
                    self.stopping = false
                    // 必须等原子进程退出、释放数据库与单实例锁后，再按新模式启动。
                    if self.restarting && !self.quitting {
                        self.restarting = false
                        self.startPicker()
                    }
                    self.refresh()
                    if self.quitting { NSApp.reply(toApplicationShouldTerminate: true) }
                }
            }
            child = process
            try process.run()
        } catch {
            startupError = "启动失败，\(error.localizedDescription)"
            switchingMode = nil
            logHandle?.closeFile()
            logHandle = nil
        }
        refresh()
    }

    private func refresh() {
        if let data = try? Data(contentsOf: statusURL), let snapshot = try? JSONDecoder().decode(PickerStatus.self, from: data) {
            lastStatus = snapshot
        }
        let running = child?.isRunning == true
        if running && !stopping, let target = switchingMode,
           lastStatus?.prefer_low_multiplier == target {
            switchingMode = nil
        }
        var label = "已停止"
        if running {
            label = "正在初始化"
            if let snapshot = lastStatus {
                switch snapshot.phase {
                case "waiting_mihomo": label = "等待 Mihomo 就绪"
                case "measuring": label = "正在测速"
                case "waiting": label = "运行中，等待下轮测速"
                case "error": label = "运行中，最近一轮异常"
                default: break
                }
            }
        }
        if stopping { label = "正在停止" }
        let failed = !startupError.isEmpty || (running && lastStatus?.phase == "error")
        statusItem.button?.title = failed ? "!" : (running ? "" : "·")
        statusItem.button?.appearsDisabled = !running
        // 详细错误留在日志和图标提示中，菜单信息区保持简洁。
        let error = startupError.isEmpty ? (lastStatus?.error ?? "") : startupError
        statusItem.button?.toolTip = "节点优选 · " + label + (error.isEmpty ? "" : "\n" + error)
        guard let menu = statusItem.menu else { return }
        menu.removeAllItems()
        var nextRefresh = running ? "正在初始化" : "已停止"
        if stopping {
            nextRefresh = "正在停止"
        } else if running, let snapshot = lastStatus {
            if snapshot.phase == "measuring" {
                nextRefresh = "正在测速"
            } else if snapshot.phase == "waiting_mihomo" {
                nextRefresh = "等待 Mihomo 就绪"
            } else if let date = ISO8601DateFormatter().date(from: snapshot.next_round) {
                let formatter = DateFormatter()
                formatter.dateFormat = "HH:mm:ss"
                nextRefresh = date <= Date() ? "即将刷新" : formatter.string(from: date)
            }
        }
        addInfo("下一轮刷新 \(nextRefresh)", to: menu)
        let node = lastStatus?.node ?? ""
        addInfo("当前节点 \(node.isEmpty ? "等待获取" : node)", to: menu)
        // 运行时以子进程快照为准，停止时展示下次启动会使用的偏好。
        let saving = running || stopping ? lastStatus?.prefer_low_multiplier : preferLowMultiplier ?? lastStatus?.prefer_low_multiplier
        if let target = switchingMode {
            addInfo("正在切换到\(target ? "省流优先" : "性能优先")…", to: menu)
        } else if saving == nil {
            addInfo("正在读取模式…", to: menu)
        }
        let modeEnabled = saving != nil && !stopping && switchingMode == nil
        addMode("省流优先", saving: true, selected: saving == true, enabled: modeEnabled, to: menu)
        addMode("性能优先", saving: false, selected: saving == false, enabled: modeEnabled, to: menu)
        menu.addItem(.separator())
        addAction("节点筛选…", #selector(editNodeFilter), to: menu, enabled: !stopping && (lastStatus != nil || UserDefaults.standard.dictionary(forKey: filterPreferenceKey) != nil))
        addAction("查看日志", #selector(openLog), to: menu)
        addAction(running ? "停止优选" : "启动优选", running ? #selector(stopPicker) : #selector(startPicker), to: menu, enabled: !stopping)
        addAction("退出", #selector(quit), to: menu)
    }

    private func addInfo(_ title: String, to menu: NSMenu) {
        let item = NSMenuItem(title: title, action: nil, keyEquivalent: "")
        item.isEnabled = false
        // 信息行不可点击，但仍使用正常文字颜色，保证透明菜单上的可读性。
        item.attributedTitle = NSAttributedString(string: title, attributes: [.foregroundColor: NSColor.labelColor])
        menu.addItem(item)
    }

    private func addAction(_ title: String, _ action: Selector, to menu: NSMenu, enabled: Bool = true) {
        let item = NSMenuItem(title: title, action: action, keyEquivalent: "")
        item.target = self
        item.isEnabled = enabled
        menu.addItem(item)
    }

    func menuWillOpen(_ menu: NSMenu) { refresh() }
    private func addMode(_ title: String, saving: Bool, selected: Bool, enabled: Bool, to menu: NSMenu) {
        let item = NSMenuItem(title: title, action: #selector(selectMode(_:)), keyEquivalent: "")
        item.target = self
        item.tag = saving ? 1 : 0
        item.state = selected ? .on : .off
        item.isEnabled = enabled
        menu.addItem(item)
    }

    // 点击明确的目标模式；重复选择当前模式不会重启测速进程。
    @objc private func selectMode(_ sender: NSMenuItem) {
        guard !stopping, switchingMode == nil else { return }
        let saving = sender.tag == 1
        let current = child?.isRunning == true ? lastStatus?.prefer_low_multiplier : preferLowMultiplier ?? lastStatus?.prefer_low_multiplier
        guard let current = current, current != saving else { return }
        UserDefaults.standard.set(saving, forKey: modePreferenceKey)
        if child?.isRunning == true {
            switchingMode = saving
            restarting = true
            stopPicker()
        } else {
            refresh()
        }
    }
    // 空输入表示不限制；中文或英文逗号分隔多个关键词。
    @objc private func editNodeFilter() {
        let saved = UserDefaults.standard.dictionary(forKey: filterPreferenceKey)
        let include = saved?["include"] as? [String] ?? lastStatus?.include_names ?? []
        let exclude = saved?["exclude"] as? [String] ?? lastStatus?.exclude_names ?? []
        let alert = NSAlert()
        alert.messageText = "节点筛选"
        alert.informativeText = "多个关键词用逗号分隔，留空表示不限制。排除优先。"
        alert.addButton(withTitle: "保存")
        alert.addButton(withTitle: "取消")
        let view = NSView(frame: NSRect(x: 0, y: 0, width: 340, height: 92))
        let includeLabel = NSTextField(labelWithString: "只选择包含")
        includeLabel.frame = NSRect(x: 0, y: 65, width: 100, height: 20)
        let includeField = NSTextField(string: include.joined(separator: "，"))
        includeField.placeholderString = "例如：新加坡"
        includeField.frame = NSRect(x: 105, y: 62, width: 230, height: 24)
        let excludeLabel = NSTextField(labelWithString: "排除包含")
        excludeLabel.frame = NSRect(x: 0, y: 25, width: 100, height: 20)
        let excludeField = NSTextField(string: exclude.joined(separator: "，"))
        excludeField.placeholderString = "例如：香港"
        excludeField.frame = NSRect(x: 105, y: 22, width: 230, height: 24)
        [includeLabel, includeField, excludeLabel, excludeField].forEach { view.addSubview($0) }
        alert.accessoryView = view
        NSApp.activate(ignoringOtherApps: true)
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        func words(_ text: String) -> [String] {
            text.components(separatedBy: CharacterSet(charactersIn: ",，"))
                .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
                .filter { !$0.isEmpty }
        }
        let newInclude = words(includeField.stringValue)
        let newExclude = words(excludeField.stringValue)
        guard newInclude != include || newExclude != exclude else { return }
        UserDefaults.standard.set(["include": newInclude, "exclude": newExclude], forKey: filterPreferenceKey)
        if child?.isRunning == true {
            restarting = true
            stopPicker()
        } else {
            refresh()
        }
    }

    @objc private func openLog() { NSWorkspace.shared.open(logURL) }
    @objc private func stopPicker() {
        guard let process = child, process.isRunning else { return }
        stopping = true
        process.terminate()
        refresh()
    }
    @objc private func quit() { NSApp.terminate(nil) }

    // 等待 Go 完成取消和数据库收尾，避免退出菜单栏后测速仍在后台运行。
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard child?.isRunning == true else { return .terminateNow }
        quitting = true
        stopPicker()
        return .terminateLater
    }

    func applicationWillTerminate(_ notification: Notification) {
        timer?.invalidate()
        try? FileManager.default.removeItem(at: sessionDir)
    }
}

let application = NSApplication.shared
let delegate = AppDelegate()
application.delegate = delegate
application.run()
