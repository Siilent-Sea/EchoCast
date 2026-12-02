import AppKit
import Foundation

final class TrayDelegate: NSObject, NSApplicationDelegate {
    private var item: NSStatusItem?
    private var status: NSMenuItem?
    private var input = Data()

    func applicationDidFinishLaunching(_ notification: Notification) {
        let bar = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        item = bar
        bar.button?.title = "◉ EchoCast"
        let menu = NSMenu()
        menu.addItem(make("Open Web Console", #selector(openConsole)))
        let count = NSMenuItem(title: "Active recordings: 0", action: nil, keyEquivalent: "")
        status = count
        menu.addItem(count)
        menu.addItem(make("Open Recording Folder", #selector(openFolder)))
        menu.addItem(NSMenuItem.separator())
        menu.addItem(make("Safe Stop & Quit", #selector(safeQuit)))
        bar.menu = menu
        FileHandle.standardInput.readabilityHandler = { [weak self] file in
            let data = file.availableData
            DispatchQueue.main.async {
                if data.isEmpty { NSApp.terminate(nil) }
                else { self?.consume(data) }
            }
        }
        signal("ready")
    }

    private func make(_ title: String, _ action: Selector) -> NSMenuItem {
        let entry = NSMenuItem(title: title, action: action, keyEquivalent: "")
        entry.target = self
        return entry
    }

    private func consume(_ data: Data) {
        input.append(data)
        while let end = input.firstIndex(of: 10) {
            let row = Data(input[..<end])
            input.removeSubrange(...end)
            guard let state = try? JSONDecoder().decode(State.self, from: row) else { continue }
            status?.title = "Active recordings: \(state.count)"
            if let notice = state.notice {
                let event = NSUserNotification()
                event.title = "EchoCast"
                event.informativeText = notice
                NSUserNotificationCenter.default.deliver(event)
            }
        }
        if input.count > 8192 { input.removeAll(keepingCapacity: true) }
    }

    struct State: Decodable { let count: Int; let notice: String? }
    private func signal(_ message: String) { FileHandle.standardOutput.write(Data((message + "\n").utf8)) }
    @objc private func openConsole() { signal("open") }
    @objc private func openFolder() { signal("folder") }
    @objc private func safeQuit() { signal("quit") }
}

let app = NSApplication.shared
app.setActivationPolicy(.accessory)
let delegate = TrayDelegate()
app.delegate = delegate
app.run()
