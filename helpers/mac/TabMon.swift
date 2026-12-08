// Tablet Monitor for macOS: the Lenovo tablet becomes an extra screen with touch control.
//
//   ./tabmon                       USB cable if connected (adb), else finds the tablet on Wi-Fi
//   ./tabmon --host 192.168.7.69
//   ./tabmon --fps 60 --bitrate 6000
//
// Build: ./build.sh   (needs Xcode Command Line Tools: xcode-select --install)

import Foundation
import CoreGraphics
import CoreMedia
import CoreVideo
import VideoToolbox
import ScreenCaptureKit
import Network
import CryptoKit
import ApplicationServices
import Darwin

// MARK: - settings

let tabletPort: UInt16 = 8443
// SHA-256 of the certificate built into the Tablet Monitor app (assets/server.p12).
let tabletCertSHA256 = "3D5675ED35D2AF8E29FBC5ED071E4A29A013E5B053826F5AF5CE92A635F9DE5E"

struct Options {
    var host: String? = nil
    var width = 1280, height = 720, fps = 0, kbps = 0   // 0 = automatic (USB 60 fps / Wi-Fi 30 fps)
    var noBackup = false                                // true = no standby link on the other path
    var gui = false                                     // started by the Tablet Monitor app
}

func parseOptions() -> Options {
    var o = Options()
    var it = CommandLine.arguments.dropFirst().makeIterator()
    while let a = it.next() {
        switch a {
        case "--host": o.host = it.next()
        case "--fps": o.fps = Int(it.next() ?? "") ?? 0
        case "--bitrate": o.kbps = Int(it.next() ?? "") ?? 0
        case "--no-backup": o.noBackup = true
        case "--gui": o.gui = true
        case "--size":
            let p = (it.next() ?? "").split(separator: "x").compactMap { Int($0) }
            if p.count == 2 { o.width = p[0]; o.height = p[1] }
        default:
            print("usage: tabmon [--host IP] [--size 1280x720] [--fps 30] [--bitrate 4000] [--no-backup]"); exit(0)
        }
    }
    return o
}

func log(_ s: String) {
    let f = DateFormatter(); f.dateFormat = "HH:mm:ss"
    print("\(f.string(from: Date())) \(s)")
    fflush(stdout)
}

// Config: ~/Library/Application Support/tabmon/<name>
let cfgDir = FileManager.default.homeDirectoryForCurrentUser
    .appendingPathComponent("Library/Application Support/tabmon")
func cfgGet(_ n: String) -> String {
    (try? String(contentsOf: cfgDir.appendingPathComponent(n), encoding: .utf8))?
        .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
}
func cfgSet(_ n: String, _ v: String) {
    try? FileManager.default.createDirectory(at: cfgDir, withIntermediateDirectories: true,
                                             attributes: [.posixPermissions: 0o700])
    let url = cfgDir.appendingPathComponent(n)
    try? v.write(to: url, atomically: true, encoding: .utf8)
    try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
}

// MARK: - virtual monitor

final class VirtualScreen {
    let display: CGVirtualDisplay
    var id: CGDirectDisplayID { display.displayID }

    init(width: Int, height: Int, fps: Int) throws {
        let d = CGVirtualDisplayDescriptor()
        d.queue = DispatchQueue(label: "tabmon.display")
        d.name = "Tablet"
        d.maxPixelsWide = UInt32(width)
        d.maxPixelsHigh = UInt32(height)
        d.sizeInMillimeters = CGSize(width: 154, height: 87)   // a 7-inch 16:9 panel
        d.vendorID = 0x17EF                                    // Lenovo
        d.productID = 0x7504
        d.serialNum = 1
        d.terminationHandler = { _, _ in log("macOS removed the virtual screen") }
        display = CGVirtualDisplay(descriptor: d)
        let s = CGVirtualDisplaySettings()
        s.hiDPI = 0
        s.modes = [CGVirtualDisplayMode(width: UInt32(width), height: UInt32(height), refreshRate: Double(fps))]
        if !display.apply(s) || display.displayID == 0 {
            throw NSError(domain: "tabmon", code: 1, userInfo: [NSLocalizedDescriptionKey: "could not create the virtual screen"])
        }
    }
}

// MARK: - H.264 encoder (VideoToolbox, hardware, real-time)

final class Encoder {
    private var session: VTCompressionSession?
    private var forceKey = true
    var onAccessUnit: ((Data, Bool) -> Void)?

    init(width: Int, height: Int, fps: Int, kbps: Int) throws {
        let spec: [CFString: Any] = [kVTVideoEncoderSpecification_EnableLowLatencyRateControl: true]
        var s: VTCompressionSession?
        let st = VTCompressionSessionCreate(allocator: nil, width: Int32(width), height: Int32(height),
                                            codecType: kCMVideoCodecType_H264, encoderSpecification: spec as CFDictionary,
                                            imageBufferAttributes: nil, compressedDataAllocator: nil,
                                            outputCallback: nil, refcon: nil, compressionSessionOut: &s)
        guard st == noErr, let s else { throw NSError(domain: "tabmon", code: Int(st)) }
        let props: [CFString: Any] = [
            kVTCompressionPropertyKey_RealTime: true,
            kVTCompressionPropertyKey_ProfileLevel: kVTProfileLevel_H264_Main_AutoLevel,
            kVTCompressionPropertyKey_AllowFrameReordering: false,          // no B-frames: lowest latency
            kVTCompressionPropertyKey_AverageBitRate: kbps * 1000,
            kVTCompressionPropertyKey_MaxKeyFrameInterval: fps * 2,
            kVTCompressionPropertyKey_ExpectedFrameRate: fps,
        ]
        for (k, v) in props { VTSessionSetProperty(s, key: k, value: v as CFTypeRef) }
        VTCompressionSessionPrepareToEncodeFrames(s)
        session = s
    }

    func requestKeyframe() { forceKey = true }

    /// Changes the bitrate on the fly (used when switching between the cable and Wi-Fi).
    func setQuality(fps: Int, kbps: Int) {
        guard let session else { return }
        VTSessionSetProperty(session, key: kVTCompressionPropertyKey_AverageBitRate, value: (kbps * 1000) as CFTypeRef)
        VTSessionSetProperty(session, key: kVTCompressionPropertyKey_ExpectedFrameRate, value: fps as CFTypeRef)
        forceKey = true
    }

    func encode(_ pixels: CVPixelBuffer, pts: CMTime) {
        guard let session else { return }
        var opts: CFDictionary? = nil
        if forceKey {
            forceKey = false
            opts = [kVTEncodeFrameOptionKey_ForceKeyFrame: true] as CFDictionary
        }
        VTCompressionSessionEncodeFrame(session, imageBuffer: pixels, presentationTimeStamp: pts, duration: .invalid,
                                        frameProperties: opts, infoFlagsOut: nil) { [weak self] status, _, sample in
            guard status == noErr, let sample else { return }
            self?.emit(sample)
        }
    }

    /// AVCC (length-prefixed) -> Annex B (start codes), with SPS/PPS before every keyframe.
    private func emit(_ sample: CMSampleBuffer) {
        var key = true
        if let atts = CMSampleBufferGetSampleAttachmentsArray(sample, createIfNecessary: false) as? [[CFString: Any]],
           let first = atts.first, let notSync = first[kCMSampleAttachmentKey_NotSync] as? Bool {
            key = !notSync
        }
        var out = Data()
        let start: [UInt8] = [0, 0, 0, 1]
        if key, let fmt = CMSampleBufferGetFormatDescription(sample) {
            var count = 0
            CMVideoFormatDescriptionGetH264ParameterSetAtIndex(fmt, parameterSetIndex: 0, parameterSetPointerOut: nil,
                                                               parameterSetSizeOut: nil, parameterSetCountOut: &count,
                                                               nalUnitHeaderLengthOut: nil)
            for i in 0..<count {
                var ptr: UnsafePointer<UInt8>?; var size = 0
                if CMVideoFormatDescriptionGetH264ParameterSetAtIndex(fmt, parameterSetIndex: i, parameterSetPointerOut: &ptr,
                                                                      parameterSetSizeOut: &size, parameterSetCountOut: nil,
                                                                      nalUnitHeaderLengthOut: nil) == noErr, let ptr {
                    out.append(contentsOf: start); out.append(ptr, count: size)
                }
            }
        }
        guard let block = CMSampleBufferGetDataBuffer(sample) else { return }
        var total = 0; var base: UnsafeMutablePointer<CChar>?
        guard CMBlockBufferGetDataPointer(block, atOffset: 0, lengthAtOffsetOut: nil, totalLengthOut: &total,
                                          dataPointerOut: &base) == noErr, let base else { return }
        base.withMemoryRebound(to: UInt8.self, capacity: total) { p in
            var off = 0
            while off + 4 <= total {
                let len = Int(p[off]) << 24 | Int(p[off + 1]) << 16 | Int(p[off + 2]) << 8 | Int(p[off + 3])
                off += 4
                guard len > 0, off + len <= total else { break }
                out.append(contentsOf: start); out.append(p + off, count: len)
                off += len
            }
        }
        onAccessUnit?(out, key)
    }
}

// MARK: - capture (ScreenCaptureKit)

final class Capture: NSObject, SCStreamOutput, SCStreamDelegate {
    private var stream: SCStream?
    private var config: SCStreamConfiguration?
    private let encoder: Encoder
    private let queue = DispatchQueue(label: "tabmon.capture", qos: .userInteractive)

    init(encoder: Encoder) { self.encoder = encoder }

    func start(displayID: CGDirectDisplayID, width: Int, height: Int, fps: Int) async throws {
        var display: SCDisplay?
        for _ in 0..<20 {                                     // the new screen can take a moment to appear
            let content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true)
            display = content.displays.first { $0.displayID == displayID }
            if display != nil { break }
            try await Task.sleep(nanoseconds: 250_000_000)
        }
        guard let display else { throw NSError(domain: "tabmon", code: 2, userInfo: [NSLocalizedDescriptionKey: "virtual screen not visible to ScreenCaptureKit"]) }
        let filter = SCContentFilter(display: display, excludingWindows: [])
        let cfg = SCStreamConfiguration()
        cfg.width = width
        cfg.height = height
        cfg.minimumFrameInterval = CMTime(value: 1, timescale: CMTimeScale(fps))
        cfg.pixelFormat = kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange
        cfg.showsCursor = true
        cfg.queueDepth = 3
        let s = SCStream(filter: filter, configuration: cfg, delegate: self)
        try s.addStreamOutput(self, type: .screen, sampleHandlerQueue: queue)
        try await s.startCapture()
        stream = s
        config = cfg
    }

    /// Changes the capture frame rate without restarting (cable 60 fps <-> Wi-Fi 30 fps).
    func setFPS(_ fps: Int) {
        guard let stream, let config else { return }
        config.minimumFrameInterval = CMTime(value: 1, timescale: CMTimeScale(fps))
        stream.updateConfiguration(config) { e in
            if let e { log("could not change the frame rate: \(e.localizedDescription)") }
        }
    }

    func stream(_ stream: SCStream, didOutputSampleBuffer sb: CMSampleBuffer, of type: SCStreamOutputType) {
        guard type == .screen, sb.isValid, let px = CMSampleBufferGetImageBuffer(sb) else { return }
        // Only "complete" frames carry new pixels (idle frames repeat the last image).
        if let atts = CMSampleBufferGetSampleAttachmentsArray(sb, createIfNecessary: false) as? [[SCStreamFrameInfo: Any]],
           let raw = atts.first?[.status] as? Int, let st = SCFrameStatus(rawValue: raw), st != .complete { return }
        encoder.encode(px, pts: CMSampleBufferGetPresentationTimeStamp(sb))
    }

    func stream(_ stream: SCStream, didStopWithError error: Error) { log("screen capture stopped: \(error.localizedDescription)") }
}

// MARK: - mouse input (CGEvent)

final class Mouse {
    private let displayID: CGDirectDisplayID
    private var left = false, right = false
    private var pos = CGPoint.zero
    private var lastClick = Date.distantPast, lastClickPos = CGPoint.zero, clicks = 0

    init(displayID: CGDirectDisplayID) { self.displayID = displayID }

    func move(nx: Double, ny: Double) {
        let b = CGDisplayBounds(displayID)                    // global coordinates, top-left origin
        pos = CGPoint(x: b.minX + nx * (b.width - 1), y: b.minY + ny * (b.height - 1))
        let type: CGEventType = left ? .leftMouseDragged : right ? .rightMouseDragged : .mouseMoved
        CGEvent(mouseEventSource: nil, mouseType: type, mouseCursorPosition: pos, mouseButton: left ? .left : .right)?
            .post(tap: .cghidEventTap)
    }

    func button(_ b: Int, down: Bool) {
        let isLeft = b != 3
        if isLeft { left = down } else { right = down }
        if down {                                             // macOS needs a click count for double-clicks
            let near = hypot(pos.x - lastClickPos.x, pos.y - lastClickPos.y) < 8
            clicks = (Date().timeIntervalSince(lastClick) < 0.45 && near) ? clicks + 1 : 1
            lastClick = Date(); lastClickPos = pos
        }
        let type: CGEventType = isLeft ? (down ? .leftMouseDown : .leftMouseUp) : (down ? .rightMouseDown : .rightMouseUp)
        let e = CGEvent(mouseEventSource: nil, mouseType: type, mouseCursorPosition: pos, mouseButton: isLeft ? .left : .right)
        e?.setIntegerValueField(.mouseEventClickState, value: Int64(clicks))
        e?.post(tap: .cghidEventTap)
    }

    func scroll(dx: Double, dy: Double) {
        // finger up (dy > 0 here) moves content up = negative wheel value
        CGEvent(scrollWheelEvent2Source: nil, units: .pixel, wheelCount: 2,
                wheel1: Int32(-dy), wheel2: Int32(-dx), wheel3: 0)?.post(tap: .cghidEventTap)
    }
}

// MARK: - link to the tablet (TLS pinned WebSocket via Network.framework)

/// One connection to the tablet, over the USB cable (adb forward to 127.0.0.1) or over Wi-Fi.
final class TabletLink {
    let host: String, usb: Bool, how: String
    private var conn: NWConnection?
    private let q = DispatchQueue(label: "tabmon.net")
    private(set) var connected = false
    private var lastRx = Date()
    var onText: ((String) -> Void)?
    var onDrop: (() -> Void)?
    var tabletFPS = 0
    let w: Int, h: Int

    init(host: String, w: Int, h: Int) {
        self.host = host; self.w = w; self.h = h
        usb = host == "127.0.0.1"
        how = usb ? "USB cable" : "Wi-Fi \(host)"
    }

    /// We ping every 0.5 s and the tablet answers at once, so silence this long means a dead link.
    /// Wi-Fi gets more slack: this tablet's Wi-Fi sometimes stalls for ~0.5 s.
    var deadAfter: TimeInterval { usb ? 1.5 : 3 }

    /// Connects, verifies it's our app (pinned certificate) and pairs. Blocks until done.
    /// A standby link stays idle (answering pings) until it is sent "activate".
    func connect(standby: Bool) throws {
        let tls = NWProtocolTLS.Options()
        sec_protocol_options_set_verify_block(tls.securityProtocolOptions, { _, trust, complete in
            let t = sec_trust_copy_ref(trust).takeRetainedValue()
            var ok = false
            if let chain = SecTrustCopyCertificateChain(t) as? [SecCertificate], let leaf = chain.first {
                let der = SecCertificateCopyData(leaf) as Data
                let hex = SHA256.hash(data: der).map { String(format: "%02X", $0) }.joined()
                ok = hex == tabletCertSHA256
            }
            complete(ok)
        }, q)
        let params = NWParameters(tls: tls)
        (params.defaultProtocolStack.transportProtocol as? NWProtocolTCP.Options)?.noDelay = true
        params.defaultProtocolStack.applicationProtocols.insert(NWProtocolWebSocket.Options(), at: 0)
        guard let url = URL(string: "wss://\(host):\(tabletPort)/ws") else { throw err("bad address") }
        let c = NWConnection(to: .url(url), using: params)
        let ready = DispatchSemaphore(value: 0)
        var failure: Error?
        c.stateUpdateHandler = { st in
            switch st {
            case .ready: ready.signal()
            case .failed(let e), .waiting(let e): failure = e; ready.signal()
            default: break
            }
        }
        c.start(queue: q)
        if ready.wait(timeout: .now() + (standby ? 3 : 8)) == .timedOut { c.cancel(); throw err("timed out") }
        if let failure { c.cancel(); throw failure }
        c.stateUpdateHandler = { [weak self] st in
            switch st {
            case .failed, .cancelled: self?.dropped()
            default: break
            }
        }
        conn = c
        do {
            try pair(name: (Host.current().localizedName ?? "Mac") + " (Mac)", standby: standby)
        } catch {
            c.cancel(); throw error
        }
        connected = true
        lastRx = Date()
        receiveLoop()
    }

    private func err(_ s: String) -> NSError { NSError(domain: "tabmon", code: 3, userInfo: [NSLocalizedDescriptionKey: s]) }

    private func dropped() {
        guard connected else { return }
        connected = false
        onDrop?()
    }

    func close() { conn?.cancel() }

    private func send(_ data: Data, binary: Bool) {
        let meta = NWProtocolWebSocket.Metadata(opcode: binary ? .binary : .text)
        let ctx = NWConnection.ContentContext(identifier: binary ? "video" : "text", metadata: [meta])
        guard let c = conn else { return }
        c.send(content: data, contentContext: ctx, isComplete: true, completion: .contentProcessed { e in
            if e != nil { c.cancel() }
        })
    }

    func sendText(_ s: String) { send(Data(s.utf8), binary: false) }

    func sendVideo(_ au: Data, key: Bool) {
        guard connected else { return }
        var m = Data([key ? 1 : 0, UInt8(w >> 8), UInt8(w & 255), UInt8(h >> 8), UInt8(h & 255)])
        m.append(au)
        send(m, binary: true)
    }

    /// Synchronous receive used during pairing.
    private func receiveText(timeout: TimeInterval) throws -> String {
        let sem = DispatchSemaphore(value: 0)
        var text: String?; var failure: Error?
        conn?.receiveMessage { data, ctx, _, e in
            if let e { failure = e }
            else if let data, let meta = ctx?.protocolMetadata(definition: NWProtocolWebSocket.definition) as? NWProtocolWebSocket.Metadata,
                    meta.opcode == .text { text = String(decoding: data, as: UTF8.self) }
            else { text = "" }
            sem.signal()
        }
        if sem.wait(timeout: .now() + timeout) == .timedOut { throw err("tablet did not answer") }
        if let failure { throw failure }
        return text ?? ""
    }

    private func pair(name: String, standby: Bool) throws {
        let clean = name.replacingOccurrences(of: ":", with: " ")
        // A standby hello never triggers pairing: the tablet just refuses an unknown token.
        sendText("hello:\(clean):\(cfgGet("token"))" + (standby ? ":standby" : ""))
        while true {
            let t = try receiveText(timeout: standby ? 5 : 200)
            if t == "ok" { return }
            if t.hasPrefix("paired:") {
                cfgSet("token", String(t.dropFirst(7)))
                log("paired with the tablet; you won't be asked again")
                return
            }
            if t == "pin?" {
                print("Type the 6-digit code shown on the tablet: ", terminator: opts.gui ? "\n" : ""); fflush(stdout)
                let pin = (readLine() ?? "").filter { $0.isNumber }
                sendText("pin:\(pin)")
            }
            if t == "denied" { throw err("pairing failed: wrong code") }
        }
    }

    private func receiveLoop() {
        guard let c = conn else { return }
        c.receiveMessage { [weak self] data, ctx, _, e in
            guard let self else { return }
            if e != nil { c.cancel(); return }
            self.lastRx = Date()
            if let data, let meta = ctx?.protocolMetadata(definition: NWProtocolWebSocket.definition) as? NWProtocolWebSocket.Metadata,
               meta.opcode == .text {
                self.onText?(String(decoding: data, as: UTF8.self))
            }
            self.receiveLoop()
        }
    }

    /// Called every 0.5 s: keep-alive, and drop the link if the tablet has gone silent.
    func heartbeat() {
        q.async {
            guard self.connected else { return }
            if Date().timeIntervalSince(self.lastRx) > self.deadAfter { self.close(); return }
            self.sendText("ping")
        }
    }
}

// MARK: - finding the tablet

func adbPath() -> String? {
    let here = URL(fileURLWithPath: CommandLine.arguments[0]).deletingLastPathComponent()
    let candidates = [here.appendingPathComponent("platform-tools/adb").path, here.appendingPathComponent("adb").path,
                      "/opt/homebrew/bin/adb", "/usr/local/bin/adb"]
    return candidates.first { FileManager.default.isExecutableFile(atPath: $0) }
}

@discardableResult
func run(_ path: String, _ args: [String], timeout: TimeInterval = 8) -> String {
    let p = Process(); p.executableURL = URL(fileURLWithPath: path); p.arguments = args
    let pipe = Pipe(); p.standardOutput = pipe; p.standardError = FileHandle.nullDevice
    do { try p.run() } catch { return "" }
    let deadline = Date().addingTimeInterval(timeout)
    while p.isRunning && Date() < deadline { usleep(50_000) }
    if p.isRunning { p.terminate(); return "" }
    return String(decoding: pipe.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
        .trimmingCharacters(in: .whitespacesAndNewlines)
}

/// True if adb sees the tablet over the USB cable.
func usbReady() -> Bool {
    guard let adb = adbPath() else { return false }
    return run(adb, ["get-state"], timeout: 3) == "device"
}

/// Forwards the tablet port through adb and (optionally) brings the app to the front.
func prepareUSB(openApp: Bool) {
    guard let adb = adbPath() else { return }
    run(adb, ["forward", "tcp:8443", "tcp:8443"])
    if openApp {
        run(adb, ["shell", "-n", "input", "keyevent", "KEYCODE_WAKEUP"])
        run(adb, ["shell", "-n", "am", "start", "-n", "com.vairag.tabletmonitor/.MainActivity"])
    }
}

/// Remembers the tablet's Wi-Fi address from its UDP beacon "TABMON1 <port> <name>" (port 8444).
final class Beacon {
    private let lock = NSLock()
    private var ip: String?
    private var seen = Date.distantPast

    init() {
        Thread.detachNewThread { [self] in listenLoop() }
    }

    private func listenLoop() {
        let fd = socket(AF_INET, SOCK_DGRAM, 0)
        guard fd >= 0 else { return }
        var yes: Int32 = 1
        setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &yes, socklen_t(MemoryLayout<Int32>.size))
        setsockopt(fd, SOL_SOCKET, SO_REUSEPORT, &yes, socklen_t(MemoryLayout<Int32>.size))
        var addr = sockaddr_in()
        addr.sin_family = sa_family_t(AF_INET); addr.sin_port = in_port_t(8444).bigEndian; addr.sin_addr.s_addr = INADDR_ANY
        let bound = withUnsafePointer(to: &addr) { $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
            bind(fd, $0, socklen_t(MemoryLayout<sockaddr_in>.size)) } }
        guard bound == 0 else { close(fd); return }
        var buf = [UInt8](repeating: 0, count: 256)
        while true {
            var from = sockaddr_in(); var fromLen = socklen_t(MemoryLayout<sockaddr_in>.size)
            let n = withUnsafeMutablePointer(to: &from) { $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                recvfrom(fd, &buf, buf.count, 0, $0, &fromLen) } }
            if n < 0 { usleep(500_000); continue }
            guard n > 8, String(decoding: buf[0..<8], as: UTF8.self) == "TABMON1 " else { continue }
            let a = String(cString: inet_ntoa(from.sin_addr))
            if a.hasPrefix("127.") { continue }
            lock.lock(); ip = a; seen = Date(); lock.unlock()
        }
    }

    /// The tablet's address if a beacon arrived in the last 10 s.
    var current: String? {
        lock.lock(); defer { lock.unlock() }
        return Date().timeIntervalSince(seen) < 10 ? ip : nil
    }

    func wait(_ secs: Double) -> String? {
        let end = Date().addingTimeInterval(secs)
        while Date() < end {
            if let a = current { return a }
            usleep(100_000)
        }
        return nil
    }
}

// MARK: - active + standby links (fast failover)
//
// The active link carries video and touch. A standby link on the other path (cable <-> Wi-Fi) stays
// connected and answers pings, so when the active one dies we switch in well under a second.
// When the cable comes back, we move back to it automatically.

let opts = parseOptions()
setvbuf(stdout, nil, _IOLBF, 0)

let linksLock = NSLock()
var activeLink: TabletLink?
var standbyLink: TabletLink?
var encoderRef: Encoder?
var captureRef: Capture?
var mouseRef: Mouse?
var currentQuality = (fps: 0, kbps: 0)
let beacon = Beacon()

func currentActive() -> TabletLink? { linksLock.lock(); defer { linksLock.unlock() }; return activeLink }
func currentStandby() -> TabletLink? { linksLock.lock(); defer { linksLock.unlock() }; return standbyLink }

/// This tablet's 2.4 GHz Wi-Fi can't carry 60 fps smoothly; the USB cable can.
func quality(usb: Bool) -> (fps: Int, kbps: Int) {
    (opts.fps > 0 ? opts.fps : (usb ? 60 : 30), opts.kbps > 0 ? opts.kbps : (usb ? 6000 : 3000))
}

func handleText(_ l: TabletLink, _ t: String) {
    let p = t.split(separator: ":").map(String.init)
    switch p.first {
    case "key": encoderRef?.requestKeyframe()
    case "fps": l.tabletFPS = Int(p.count > 1 ? p[1] : "") ?? 0
    case "m" where p.count == 3: mouseRef?.move(nx: (Double(p[1]) ?? 0) / 65535, ny: (Double(p[2]) ?? 0) / 65535)
    case "d" where p.count == 2: mouseRef?.button(Int(p[1]) ?? 1, down: true)
    case "u" where p.count == 2: mouseRef?.button(Int(p[1]) ?? 1, down: false)
    case "s" where p.count == 3: mouseRef?.scroll(dx: Double(p[1]) ?? 0, dy: Double(p[2]) ?? 0)
    default: break
    }
}

/// A link just became active: match quality to the path and send a fresh keyframe.
func switched(to l: TabletLink) {
    guard let enc = encoderRef else { return }
    let q = quality(usb: l.usb)
    if q != currentQuality {
        currentQuality = q
        log("quality: \(q.fps) fps, \(q.kbps) kbit/s")
        enc.setQuality(fps: q.fps, kbps: q.kbps)
        captureRef?.setFPS(q.fps)
    }
    enc.requestKeyframe()
}

/// Makes the standby link the active one (and closes the old active link).
@discardableResult
func promote(_ why: String) -> Bool {
    linksLock.lock()
    guard let sb = standbyLink, sb.connected else { standbyLink = nil; linksLock.unlock(); return false }
    let old = activeLink
    standbyLink = nil
    activeLink = sb
    linksLock.unlock()
    sb.sendText("activate")
    old?.close()
    log("\(why) - switched to \(sb.how)")
    switched(to: sb)
    return true
}

func lostLink(_ l: TabletLink) {
    linksLock.lock()
    if l === standbyLink {
        standbyLink = nil
        let now = activeLink?.how ?? "nothing"
        linksLock.unlock()
        log("backup link over \(l.how) lost (still streaming over \(now))")
        return
    }
    guard l === activeLink else { linksLock.unlock(); return }
    activeLink = nil
    linksLock.unlock()
    if !promote("lost the \(l.usb ? "USB" : "Wi-Fi") link") {
        log("connection lost - reconnecting (the extra screen stays)")
    }
}

func wifiIP() -> String? {
    if let h = opts.host { return h }
    if let b = beacon.current { return b }
    let last = cfgGet("last_host")
    return last.isEmpty ? nil : last
}

/// Connects one link and registers it as active or standby. Exits on pairing problems.
func dial(_ host: String, standby: Bool, quiet: Bool) -> TabletLink? {
    let l = TabletLink(host: host, w: opts.width, h: opts.height)
    l.onText = { [weak l] t in if let l, currentActive() === l { handleText(l, t) } }
    l.onDrop = { [weak l] in if let l { lostLink(l) } }
    do {
        try l.connect(standby: standby)
    } catch {
        let msg = error.localizedDescription
        if msg.contains("pairing failed") { log(msg); exit(1) }
        if !quiet { log("can't reach the tablet over \(l.how): \(msg)") }
        return nil
    }
    if !l.usb { cfgSet("last_host", host) }
    linksLock.lock()
    if standby { standbyLink = l } else { activeLink = l }
    linksLock.unlock()
    if !l.connected { lostLink(l); return nil }      // dropped while we were registering it
    if !standby { switched(to: l) }
    return l
}

/// Connects over the cable if it's plugged in, else over Wi-Fi.
func connectActive(quiet: Bool) -> TabletLink? {
    var hosts: [String] = []
    if usbReady() { prepareUSB(openApp: true); hosts.append("127.0.0.1") }
    var ip = wifiIP()
    if ip == nil && hosts.isEmpty { ip = beacon.wait(3) }
    if let ip { hosts.append(ip) }
    if hosts.isEmpty && !quiet {
        log("looking for the tablet... plug in the USB cable or join the same Wi-Fi, and open Tablet Monitor")
    }
    for h in hosts {
        if let l = dial(h, standby: false, quiet: quiet) { return l }
    }
    return nil
}

/// Reconnects, keeps the standby link warm, and moves back to the cable when it returns.
func maintain() {
    var nextStandby = Date.distantPast
    while true {
        usleep(500_000)
        guard let a = currentActive() else {
            if connectActive(quiet: true) == nil { sleep(1) }
            continue
        }
        if let sb = currentStandby() {
            if !a.usb && sb.usb { promote("USB cable is back") }
            continue
        }
        if opts.noBackup || Date() < nextStandby { continue }
        var host: String?
        if a.usb {
            host = wifiIP()
        } else if usbReady() {
            prepareUSB(openApp: false)
            host = "127.0.0.1"
        }
        guard let host else { nextStandby = Date().addingTimeInterval(2); continue }
        if let l = dial(host, standby: true, quiet: true) {
            log("backup link ready over \(l.how)")
        } else {
            nextStandby = Date().addingTimeInterval(3)       // e.g. Wi-Fi off: try again a little later
        }
    }
}

// MARK: - main

// Permissions: Accessibility (to move the mouse) and Screen Recording (asked on first capture).
let axOpts = [kAXTrustedCheckOptionPrompt.takeUnretainedValue() as String: true] as CFDictionary
if !AXIsProcessTrustedWithOptions(axOpts) {
    log("Allow this app in System Settings > Privacy & Security > Accessibility so touch can move the mouse.")
}

var first: TabletLink? = nil
while first == nil {
    first = connectActive(quiet: false)
    if first == nil { sleep(2) }
}
log("connected over \(first!.how)")
currentQuality = quality(usb: first!.usb)
let (fps, kbps) = currentQuality
log("quality: \(fps) fps, \(kbps) kbit/s")

let screen: VirtualScreen
// 60 Hz screen even when starting on Wi-Fi, so moving to the cable can raise the frame rate.
do { screen = try VirtualScreen(width: opts.width, height: opts.height, fps: max(fps, 60)) }
catch { log("\(error.localizedDescription) (needs macOS 13 or newer)"); exit(1) }
log("extra screen created - arrange it in System Settings > Displays")

let encoder = try! Encoder(width: opts.width, height: opts.height, fps: fps, kbps: kbps)
encoder.onAccessUnit = { au, key in currentActive()?.sendVideo(au, key: key) }
encoderRef = encoder
mouseRef = Mouse(displayID: screen.id)

let capture = Capture(encoder: encoder)
captureRef = capture
Task {
    do {
        try await capture.start(displayID: screen.id, width: opts.width, height: opts.height, fps: fps)
        encoder.requestKeyframe()
        log("ready - drag windows onto the tablet screen, or use touch on the tablet (Ctrl+C to stop)")
    } catch {
        log("screen capture failed: \(error.localizedDescription)")
        log("Allow Terminal in System Settings > Privacy & Security > Screen Recording, then run again.")
        exit(1)
    }
}
Thread.detachNewThread { maintain() }
Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { _ in
    currentActive()?.heartbeat()
    currentStandby()?.heartbeat()
}
Timer.scheduledTimer(withTimeInterval: 30, repeats: true) { _ in
    if let a = currentActive() { log("tablet showing \(a.tabletFPS) fps over \(a.how)") }
}
signal(SIGINT) { _ in log("stopped; the extra screen was removed"); exit(0) }
withExtendedLifetime(screen) { RunLoop.main.run() }
