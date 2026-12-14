import AppKit
import Darwin
import Foundation

private struct ScreenRect: Codable {
    let x: CGFloat
    let y: CGFloat
    let width: CGFloat
    let height: CGFloat
}

private struct ScreenLayout: Encodable {
    let display_id: Int
    let safe_area_top: CGFloat
    let auxiliary_top_left_area: ScreenRect?
}

private struct LayoutResponse: Encodable {
    let screens: [ScreenLayout]
}

private struct OverlayCommand: Decodable {
    let visible: Bool
    let display_id: Int?
    let display: ScreenRect?
    let icon: ScreenRect?
    let state: String?
    let pending_count: Int?
}

private func screenID(_ screen: NSScreen) -> Int? {
    (screen.deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? NSNumber)?.intValue
}

private func screenLayouts() -> [ScreenLayout] {
    NSScreen.screens.map { screen in
        let frame = screen.frame
        let auxiliary = screen.auxiliaryTopLeftArea
        let area = auxiliary.map { rect in
            ScreenRect(
                x: rect.minX - frame.minX,
                y: frame.maxY - rect.maxY,
                width: rect.width,
                height: rect.height
            )
        }
        return ScreenLayout(
            display_id: screenID(screen) ?? -1,
            safe_area_top: screen.safeAreaInsets.top,
            auxiliary_top_left_area: area
        )
    }
}

private func writeJSONLine(_ value: [String: Any]) {
    guard let data = try? JSONSerialization.data(withJSONObject: value, options: [.sortedKeys]) else { return }
    FileHandle.standardOutput.write(data)
    FileHandle.standardOutput.write(Data([0x0a]))
}

@MainActor
private final class NotchButtonView: NSView {
    private let icon: NSImage?
    private let onPress: () -> Void
    private var state = "loading"
    private var pendingCount = 0

    init(iconPath: String, onPress: @escaping () -> Void) {
        self.icon = NSImage(contentsOfFile: iconPath)
        self.onPress = onPress
        super.init(frame: NSRect(x: 0, y: 0, width: 44, height: 30))
        setAccessibilityElement(true)
        setAccessibilityRole(.button)
        setAccessibilityLabel("Morde，正在读取待处理事项。打开待处理列表。")
        setAccessibilityHelp("显示 Morde 中需要你处理的事项。")
    }

    required init?(coder: NSCoder) { nil }

    override var acceptsFirstResponder: Bool { true }

    override func draw(_ dirtyRect: NSRect) {
        let tile = NSRect(x: 1, y: 2, width: 27, height: 26)
        NSColor.windowBackgroundColor.withAlphaComponent(0.96).setFill()
        NSBezierPath(roundedRect: tile, xRadius: 8, yRadius: 8).fill()
        NSColor.separatorColor.withAlphaComponent(0.45).setStroke()
        NSBezierPath(roundedRect: tile.insetBy(dx: 0.5, dy: 0.5), xRadius: 8, yRadius: 8).stroke()
        icon?.draw(in: NSRect(x: 4.5, y: 5.5, width: 20, height: 20), from: .zero,
                   operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)

        let unavailable = state == "error"
        guard pendingCount > 0 || unavailable else { return }
        let label = unavailable ? "!" : pendingCount > 99 ? "99+" : String(pendingCount)
        let badgeWidth: CGFloat = label.count > 2 ? 23 : 18
        let badge = NSRect(x: 44 - badgeWidth, y: 13, width: badgeWidth, height: 17)
        (unavailable ? NSColor.systemRed : NSColor.systemOrange).setFill()
        NSBezierPath(roundedRect: badge, xRadius: 8.5, yRadius: 8.5).fill()
        let attributes: [NSAttributedString.Key: Any] = [
            .font: NSFont.systemFont(ofSize: label.count > 2 ? 8 : 10, weight: .bold),
            .foregroundColor: NSColor.white,
        ]
        let size = (label as NSString).size(withAttributes: attributes)
        (label as NSString).draw(at: NSPoint(x: badge.midX - size.width / 2, y: badge.midY - size.height / 2 + 0.5),
                                 withAttributes: attributes)
    }

    func update(state: String, pendingCount: Int) {
        let oldLabel = accessibilityLabel()
        self.state = state
        self.pendingCount = max(0, pendingCount)
        let nextLabel: String
        if state == "error" { nextLabel = "Morde，待处理数量暂不可用。打开待处理列表。" }
        else if pendingCount > 0 { nextLabel = "Morde，有 \(pendingCount) 项待处理事项。打开待处理列表。" }
        else if state == "signed_out" { nextLabel = "Morde，未登录。打开应用。" }
        else if state == "loading" { nextLabel = "Morde，正在读取待处理事项。打开待处理列表。" }
        else { nextLabel = "Morde，暂无待处理事项。打开待处理列表。" }
        setAccessibilityLabel(nextLabel)
        needsDisplay = true
        if oldLabel != nextLabel {
            NSAccessibility.post(element: self, notification: .valueChanged)
        }
    }

    override func mouseUp(with event: NSEvent) { onPress() }
    override func accessibilityPerformPress() -> Bool { onPress(); return true }
}

@MainActor
private final class NotchPanel: NSPanel {
    override func constrainFrameRect(_ frameRect: NSRect, to screen: NSScreen?) -> NSRect { frameRect }
}

@MainActor
private final class OverlayController: NSObject, NSApplicationDelegate {
    private let iconPath: String
    private var panel: NotchPanel?
    private var button: NotchButtonView?

    init(iconPath: String) { self.iconPath = iconPath }

    func applicationDidFinishLaunching(_ notification: Notification) {
        let button = NotchButtonView(iconPath: iconPath) {
            writeJSONLine(["type": "action", "action": "toggle"])
        }
        let panel = NotchPanel(contentRect: button.bounds,
                               styleMask: [.borderless, .nonactivatingPanel],
                               backing: .buffered,
                               defer: false)
        panel.title = "Morde Pending"
        panel.contentView = button
        panel.backgroundColor = .clear
        panel.isOpaque = false
        panel.hasShadow = false
        panel.isFloatingPanel = true
        panel.hidesOnDeactivate = false
        panel.isMovable = false
        panel.isReleasedWhenClosed = false
        panel.level = .statusBar
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary]
        panel.ignoresMouseEvents = false
        self.button = button
        self.panel = panel
        readCommands()
    }

    private func readCommands() {
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            while let line = readLine(strippingNewline: true) {
                guard let data = line.data(using: .utf8),
                      let command = try? JSONDecoder().decode(OverlayCommand.self, from: data) else { continue }
                DispatchQueue.main.async { self?.apply(command) }
            }
            DispatchQueue.main.async { NSApp.terminate(nil) }
        }
    }

    private func apply(_ command: OverlayCommand) {
        guard command.visible else {
            self.panel?.orderOut(nil)
            return
        }
        guard let panel = self.panel, let button = self.button,
              let displayID = command.display_id, let displayRect = command.display,
              let iconRect = command.icon, let screen = NSScreen.screens.first(where: { screenID($0) == displayID }) else {
            self.panel?.orderOut(nil)
            return
        }
        let frame = screen.frame
        guard let auxiliary = screen.auxiliaryTopLeftArea else {
            panel.orderOut(nil)
            writeJSONLine(["type": "geometry", "visible": false])
            return
        }
        let localX = iconRect.x - displayRect.x
        let localY = iconRect.y - displayRect.y
        let expected = NSRect(x: frame.minX + localX,
                              y: frame.maxY - localY - iconRect.height,
                              width: iconRect.width,
                              height: iconRect.height)
        let allowed = NSRect(x: auxiliary.minX,
                             y: auxiliary.minY,
                             width: auxiliary.width,
                             height: auxiliary.height)
        guard allowed.contains(expected) else {
            panel.orderOut(nil)
            writeJSONLine(["type": "geometry", "visible": false])
            return
        }

        button.update(state: command.state ?? "loading", pendingCount: command.pending_count ?? 0)
        panel.setFrame(expected, display: true, animate: false)
        let actual = panel.frame
        let actualLocalX = actual.minX - frame.minX
        let actualLocalY = frame.maxY - actual.maxY
        guard abs(actualLocalX - localX) < 1,
              abs(actualLocalY - localY) < 1,
              abs(actual.width - expected.width) < 1,
              abs(actual.height - expected.height) < 1,
              allowed.contains(actual) else {
            panel.orderOut(nil)
            writeJSONLine(["type": "geometry", "visible": false,
                           "frame": ["x": actualLocalX, "y": actualLocalY, "width": actual.width, "height": actual.height]])
            return
        }
        panel.orderFrontRegardless()
        writeJSONLine(["type": "geometry", "visible": true,
                       "frame": ["x": actualLocalX, "y": actualLocalY, "width": actual.width, "height": actual.height]])
    }
}

@main
private struct NotchLayoutTool {
    static func main() {
        if CommandLine.arguments.count == 3 && CommandLine.arguments[1] == "--overlay" {
            let app = NSApplication.shared
            app.setActivationPolicy(.accessory)
            let controller = OverlayController(iconPath: CommandLine.arguments[2])
            app.delegate = controller
            app.run()
            return
        }

        do {
            let data = try JSONEncoder().encode(LayoutResponse(screens: screenLayouts()))
            FileHandle.standardOutput.write(data)
            FileHandle.standardOutput.write(Data([0x0a]))
        } catch {
            FileHandle.standardError.write(Data("Unable to read Mac screen layout\n".utf8))
            Darwin.exit(1)
        }
    }
}
