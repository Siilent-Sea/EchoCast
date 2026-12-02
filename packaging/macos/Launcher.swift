import AppKit
import Foundation

final class EchoLauncher: NSObject, NSApplicationDelegate {
    private var first: Process?
    private var receivedBookmark = false

    func applicationDidFinishLaunching(_ event: Notification) {
        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(200)) {
            if self.first == nil && !self.receivedBookmark { self.launch(nil) }
        }
    }

    func application(_ application: NSApplication, open urls: [URL]) {
        for url in urls where url.scheme == "echocast" {
            receivedBookmark = true
            launch(url.absoluteString)
        }
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        launch(nil)
        return false
    }

    private func launch(_ bookmark: String?) {
        guard let location = Bundle.main.executableURL?.deletingLastPathComponent() else { return }
        let process = Process()
        process.executableURL = location.appendingPathComponent("echocast")
        if let bookmark { process.arguments = ["--bookmark", bookmark] }
        if first == nil {
            process.terminationHandler = { _ in DispatchQueue.main.async { NSApp.terminate(nil) } }
            first = process
        }
        do { try process.run() }
        catch { if first === process { NSApp.terminate(nil) } }
    }
}

let app = NSApplication.shared
app.setActivationPolicy(.accessory)
let delegate = EchoLauncher()
app.delegate = delegate
app.run()
