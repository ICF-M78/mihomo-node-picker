import AppKit
import CoreImage
import Darwin

// 菜单栏持有测速子进程，使用真实进程状态判断存活，使用结构化快照展示业务状态。
struct PickerStatus: Decodable {
    let phase: String
    let node: String
    let last_round: String
    let error: String
    let observe: Bool
}

final class AppDelegate: NSObject, NSApplicationDelegate, NSMenuDelegate {
    private var statusItem: NSStatusItem!
    private var child: Process?
    private var logHandle: FileHandle?
    private var timer: Timer?
    private var terminationSignal: DispatchSourceSignal?
    private var quitting = false
    private var stopping = false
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
            process.environment = environment
            process.standardInput = FileHandle.nullDevice
            process.standardOutput = logHandle
            process.standardError = logHandle
            process.terminationHandler = { [weak self] process in
                DispatchQueue.main.async {
                    guard let self = self else { return }
                    if !self.stopping && process.terminationStatus != 0 {
                        self.startupError = "程序异常退出（\(process.terminationStatus)），请查看日志"
                    }
                    self.logHandle?.closeFile()
                    self.logHandle = nil
                    self.stopping = false
                    self.refresh()
                    if self.quitting { NSApp.reply(toApplicationShouldTerminate: true) }
                }
            }
            child = process
            try process.run()
        } catch {
            startupError = "启动失败，\(error.localizedDescription)"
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
        statusItem.button?.toolTip = "节点优选 · " + label
        guard let menu = statusItem.menu else { return }
        menu.removeAllItems()
        addInfo("节点优选 · " + label, to: menu)
        if running, let process = child { addInfo("进程号 \(process.processIdentifier)", to: menu) }
        if let snapshot = lastStatus {
            addInfo(snapshot.observe ? "观察模式" : "自动切换模式", to: menu)
            if !snapshot.node.isEmpty { addInfo("当前节点 \(snapshot.node)", to: menu) }
            if !snapshot.last_round.isEmpty { addInfo("最近一轮 \(snapshot.last_round)", to: menu) }
            if !snapshot.error.isEmpty { addInfo(snapshot.error, to: menu) }
        }
        if !startupError.isEmpty { addInfo(startupError, to: menu) }
        menu.addItem(.separator())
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
