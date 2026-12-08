// Tablet Monitor for Mac - the app window. Start / Stop, pairing code box and status.
// The work is done by `tabmon` (inside the app bundle), which this app runs in the background.
import AppKit

// MARK: - status from tabmon's log lines

enum EngineState { case stopped, starting, searching, pairing, connected, reconnecting, failed }

struct EngineStatus {
    var state = EngineState.stopped
    var how = "", backup = "", quality = "", note = "", last = ""

    private static func match(_ t: String, _ pattern: String) -> String? {
        guard let re = try? NSRegularExpression(pattern: pattern),
              let m = re.firstMatch(in: t, range: NSRange(t.startIndex..., in: t)),
              let r = Range(m.range(at: 1), in: t) else { return nil }
        return String(t[r]).trimmingCharacters(in: .whitespaces)
    }

    mutating func handle(_ line: String) -> Bool {
        var t = line.trimmingCharacters(in: .whitespaces)
        if t.range(of: #"^\d\d:\d\d:\d\d "#, options: .regularExpression) != nil { t = String(t.dropFirst(9)) }
        guard !t.isEmpty else { return false }
        last = t
        if let h = Self.match(t, #"(?:connected over|switched to) (.+)$"#) {
            how = h; state = .connected; note = ""
            if backup == how { backup = "" }
            return true
        }
        if let q = Self.match(t, #"quality: (.+)$"#) { quality = q; return true }
        if let b = Self.match(t, #"backup link ready over (.+)$"#) { backup = b; return true }
        if t.contains("backup link over") && t.contains("lost") { backup = ""; return true }
        if t.hasPrefix("looking for the tablet") { state = .searching; note = ""; return true }
        if t.contains("6-digit code") { state = .pairing; note = ""; return true }
        if t.hasPrefix("paired with") { state = .starting; note = "Paired. Starting the extra screen…"; return true }
        if t.hasPrefix("connection lost") { state = .reconnecting; note = ""; return true }
        if t.hasPrefix("ready") { state = .connected; note = ""; return true }
        return false
    }

    var title: String {
        switch state {
        case .stopped, .failed: return "Stopped"
        case .starting: return "Starting…"
        case .searching: return "Looking for the tablet…"
        case .pairing: return "Pair with the tablet"
        case .connected: return "Connected over \(how)"
        case .reconnecting: return "Reconnecting…"
        }
    }

    var detail: String {
        if !note.isEmpty { return note }
        switch state {
        case .stopped: return "The extra screen is off."
        case .starting: return ""
        case .searching: return "Plug in the USB cable or join the same Wi-Fi, and open Tablet Monitor on the tablet."
        case .pairing: return "Type the 6-digit code shown on the tablet."
        case .reconnecting: return "The extra screen stays; it comes back by itself."
        case .failed: return last
        case .connected:
            var parts: [String] = []
            if !quality.isEmpty { parts.append(quality) }
            parts.append(backup.isEmpty ? "no backup link" : "backup: \(backup)")
            return parts.joined(separator: " · ") + "\nDrag windows onto the tablet. Arrange it in System Settings › Displays."
        }
    }

    var color: NSColor {
        switch state {
        case .stopped: return .systemGray
        case .starting, .searching, .reconnecting: return .systemOrange
        case .pairing: return .systemBlue
        case .connected: return .systemGreen
        case .failed: return .systemRed
        }
    }
}

// MARK: - window

final class AppDelegate: NSObject, NSApplicationDelegate, NSTextFieldDelegate {
    var window: NSWindow!
    let statusDot = NSView()
    let statusLabel = NSTextField(labelWithString: "Stopped")
    let detailLabel = NSTextField(wrappingLabelWithString: "")
    let pinField = NSTextField()
    let pairButton = NSButton(title: "Pair", target: nil, action: nil)
    let pinRow = NSStackView()
    let startButton = NSButton(title: "Start", target: nil, action: nil)
    let backupCheck = NSButton(checkboxWithTitle: "Backup link: keep Wi-Fi ready while on the cable", target: nil, action: nil)
    let logView = NSTextView()

    var process: Process?
    var stdinPipe: Pipe?
    var status = EngineStatus()
    var stopping = false
    var quitWhenStopped = false
    var partial = ""
    let defaults = UserDefaults.standard

    func applicationDidFinishLaunching(_ n: Notification) {
        buildMenu()
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 440, height: 600),
                          styleMask: [.titled, .closable, .miniaturizable], backing: .buffered, defer: false)
        window.title = "Tablet Monitor"
        window.isReleasedWhenClosed = false

        let icon = NSImageView(image: NSApp.applicationIconImage ?? NSImage())
        icon.imageScaling = .scaleProportionallyUpOrDown
        icon.widthAnchor.constraint(equalToConstant: 104).isActive = true
        icon.heightAnchor.constraint(equalToConstant: 104).isActive = true

        let title = NSTextField(labelWithString: "Tablet Monitor")
        title.font = .systemFont(ofSize: 24, weight: .bold)

        statusDot.wantsLayer = true
        statusDot.layer?.cornerRadius = 6
        statusDot.widthAnchor.constraint(equalToConstant: 12).isActive = true
        statusDot.heightAnchor.constraint(equalToConstant: 12).isActive = true
        statusLabel.font = .systemFont(ofSize: 17, weight: .semibold)
        let statusRow = NSStackView(views: [statusDot, statusLabel])
        statusRow.spacing = 8
        statusRow.alignment = .centerY

        detailLabel.alignment = .center
        detailLabel.textColor = .secondaryLabelColor
        detailLabel.preferredMaxLayoutWidth = 380

        pinField.placeholderString = "6-digit code"
        pinField.alignment = .center
        pinField.font = .monospacedDigitSystemFont(ofSize: 17, weight: .regular)
        pinField.widthAnchor.constraint(equalToConstant: 140).isActive = true
        pinField.target = self
        pinField.action = #selector(sendPin)
        pairButton.target = self
        pairButton.action = #selector(sendPin)
        pairButton.bezelStyle = .rounded
        pinRow.setViews([pinField, pairButton], in: .center)
        pinRow.spacing = 8
        pinRow.isHidden = true

        startButton.target = self
        startButton.action = #selector(toggle)
        startButton.bezelStyle = .rounded
        startButton.controlSize = .large
        startButton.keyEquivalent = "\r"
        startButton.widthAnchor.constraint(equalToConstant: 180).isActive = true

        backupCheck.target = self
        backupCheck.action = #selector(saveOptions)
        backupCheck.state = (defaults.object(forKey: "backup") as? Bool ?? true) ? .on : .off

        let displays = NSButton(title: "Display Settings…", target: self, action: #selector(openDisplays))
        displays.bezelStyle = .rounded

        logView.isEditable = false
        logView.font = .monospacedSystemFont(ofSize: 10, weight: .regular)
        logView.textContainerInset = NSSize(width: 4, height: 4)
        let logScroll = NSScrollView()
        logScroll.documentView = logView
        logScroll.hasVerticalScroller = true
        logScroll.borderType = .bezelBorder
        logView.autoresizingMask = [.width]
        logScroll.heightAnchor.constraint(equalToConstant: 120).isActive = true
        logScroll.widthAnchor.constraint(equalToConstant: 392).isActive = true
        let detailsTitle = NSTextField(labelWithString: "Details")
        detailsTitle.textColor = .secondaryLabelColor

        let help = NSTextField(wrappingLabelWithString:
            "Touch: tap = click · drag = drag · long-press = right-click · two fingers = scroll")
        help.font = .systemFont(ofSize: 11)
        help.textColor = .tertiaryLabelColor
        help.alignment = .center
        help.preferredMaxLayoutWidth = 380

        let stack = NSStackView(views: [icon, title, statusRow, detailLabel, pinRow, startButton,
                                        backupCheck, displays, detailsTitle, logScroll, help])
        stack.orientation = .vertical
        stack.alignment = .centerX
        stack.spacing = 10
        stack.setCustomSpacing(4, after: title)
        stack.setCustomSpacing(16, after: startButton)
        stack.setCustomSpacing(16, after: displays)
        stack.setCustomSpacing(4, after: detailsTitle)
        stack.edgeInsets = NSEdgeInsets(top: 20, left: 24, bottom: 20, right: 24)
        window.contentView = stack
        window.center()
        refresh()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    func buildMenu() {
        let main = NSMenu()
        let appItem = NSMenuItem()
        main.addItem(appItem)
        let appMenu = NSMenu()
        appMenu.addItem(withTitle: "About Tablet Monitor", action: #selector(NSApplication.orderFrontStandardAboutPanel(_:)), keyEquivalent: "")
        appMenu.addItem(.separator())
        appMenu.addItem(withTitle: "Hide Tablet Monitor", action: #selector(NSApplication.hide(_:)), keyEquivalent: "h")
        appMenu.addItem(withTitle: "Quit Tablet Monitor", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        appItem.submenu = appMenu
        let editItem = NSMenuItem()
        main.addItem(editItem)
        let edit = NSMenu(title: "Edit")
        edit.addItem(withTitle: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        edit.addItem(withTitle: "Paste", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        edit.addItem(withTitle: "Select All", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        editItem.submenu = edit
        NSApp.mainMenu = main
    }

    func refresh() {
        statusLabel.stringValue = status.title
        statusDot.layer?.backgroundColor = status.color.cgColor
        let d = status.detail
        detailLabel.stringValue = d
        detailLabel.isHidden = d.isEmpty
        let running = process != nil
        startButton.title = stopping ? "Stopping…" : (running ? "Stop" : "Start")
        startButton.isEnabled = !stopping
        backupCheck.isEnabled = !running
        let pairing = status.state == .pairing && !stopping
        pinRow.isHidden = !pairing
        startButton.keyEquivalent = pairing ? "" : "\r"
        if pairing { window.makeFirstResponder(pinField) }
    }

    func addLog(_ line: String) {
        let s = logView.textStorage!
        s.append(NSAttributedString(string: line + "\n", attributes: [.font: logView.font!, .foregroundColor: NSColor.textColor]))
        if s.length > 40000 { s.deleteCharacters(in: NSRange(location: 0, length: s.length - 30000)) }
        logView.scrollToEndOfDocument(nil)
    }

    @objc func saveOptions() { defaults.set(backupCheck.state == .on, forKey: "backup") }

    @objc func openDisplays() {
        if let u = URL(string: "x-apple.systempreferences:com.apple.Displays-Settings.extension") { NSWorkspace.shared.open(u) }
    }

    @objc func toggle() { process == nil ? start() : stop() }

    func start() {
        guard let exe = Bundle.main.url(forAuxiliaryExecutable: "tabmon") else {
            status.state = .failed; status.note = "tabmon is missing from the app."; refresh(); return
        }
        let p = Process()
        p.executableURL = exe
        var args = ["--gui"]
        if backupCheck.state == .off { args.append("--no-backup") }
        p.arguments = args
        let out = Pipe(), inp = Pipe()
        p.standardOutput = out
        p.standardError = out
        p.standardInput = inp
        out.fileHandleForReading.readabilityHandler = { [weak self] h in
            let data = h.availableData
            guard !data.isEmpty else { h.readabilityHandler = nil; return }
            let text = String(decoding: data, as: UTF8.self)
            DispatchQueue.main.async { self?.received(text) }
        }
        p.terminationHandler = { [weak self] proc in
            DispatchQueue.main.async { self?.ended(proc.terminationStatus) }
        }
        status = EngineStatus(state: .starting)
        partial = ""
        do { try p.run() } catch {
            status.state = .failed; status.note = "Could not start: \(error.localizedDescription)"; refresh(); return
        }
        process = p
        stdinPipe = inp
        addLog("--- started")
        refresh()
    }

    func received(_ text: String) {
        partial += text
        var lines = partial.components(separatedBy: "\n")
        partial = lines.removeLast()
        var changed = false
        for l in lines where !l.isEmpty {
            addLog(l)
            if status.handle(l) { changed = true }
        }
        if changed { refresh() }
    }

    func ended(_ code: Int32) {
        let wasStopping = stopping
        process = nil
        stdinPipe = nil
        stopping = false
        addLog("--- stopped")
        if code != 0 && !wasStopping {
            status.state = .failed; status.note = ""
            if status.last.contains("Screen Recording") || status.last.contains("capture") {
                status.note = "Allow Tablet Monitor in System Settings › Privacy & Security › Screen Recording, then press Start again."
            }
        } else {
            status.state = .stopped; status.note = ""
        }
        refresh()
        if quitWhenStopped { NSApp.reply(toApplicationShouldTerminate: true) }
    }

    func stop() {
        guard let p = process, !stopping else { return }
        stopping = true
        status.note = "Stopping… (the extra screen is removed)"
        p.interrupt()                         // SIGINT: tabmon removes the extra screen and exits
        DispatchQueue.main.asyncAfter(deadline: .now() + 5) { [weak self] in
            if self?.process === p { p.terminate() }
        }
        refresh()
    }

    @objc func sendPin() {
        guard status.state == .pairing else { return }
        let code = pinField.stringValue.filter { $0.isNumber }
        guard code.count == 6 else { status.note = "The code has 6 digits."; refresh(); return }
        pinField.stringValue = ""
        stdinPipe?.fileHandleForWriting.write((code + "\n").data(using: .utf8)!)
        status.state = .starting
        status.note = "Checking the code…"
        refresh()
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ s: NSApplication) -> Bool { true }

    func applicationShouldTerminate(_ s: NSApplication) -> NSApplication.TerminateReply {
        guard process != nil else { return .terminateNow }
        quitWhenStopped = true
        stop()
        return .terminateLater
    }
}

let app = NSApplication.shared
let delegate = AppDelegate()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
