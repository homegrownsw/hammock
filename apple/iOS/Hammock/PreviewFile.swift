import QuickLook
import SwiftUI

/// A previewed file kept on this phone, by its own name, for Quick Look and
/// the share sheet: both want a file. It goes a while after its sheet does
/// (AirDrop can still be reading it), or when the app next starts.
struct PreviewFile: Equatable, Sendable {
    let url: URL

    private static let all = FileManager.default.temporaryDirectory.appending(path: "previews", directoryHint: .isDirectory)

    /// Those left from the last time the app ran.
    static func removeAll() { try? FileManager.default.removeItem(at: all) }

    /// In a folder of its own, so its name can be the file's. Nil if it can't be written.
    init?(_ data: Data, named name: String) {
        let folder = Self.all.appending(path: UUID().uuidString, directoryHint: .isDirectory)
        url = folder.appending(path: name.isEmpty ? "File" : name)
        do {
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            try data.write(to: url, options: .completeFileProtection)
        } catch {
            try? FileManager.default.removeItem(at: folder)
            return nil
        }
    }

    @MainActor var canPreview: Bool { QLPreviewController.canPreview(url as NSURL) }

    @MainActor func removeSoon() {
        Task {
            try? await Task.sleep(for: .seconds(600))
            remove()
        }
    }

    func remove() { try? FileManager.default.removeItem(at: url.deletingLastPathComponent()) }
}

/// The system's preview of a file (a PDF, a movie, a spreadsheet), in a sheet of ours.
struct QuickLookView: UIViewControllerRepresentable {
    let url: URL

    func makeCoordinator() -> Coordinator { Coordinator(url) }

    func makeUIViewController(context: Context) -> QLPreviewController {
        let c = QLPreviewController()
        c.dataSource = context.coordinator
        return c
    }

    func updateUIViewController(_ c: QLPreviewController, context: Context) {}

    final class Coordinator: NSObject, QLPreviewControllerDataSource {
        let url: URL
        init(_ url: URL) { self.url = url }
        func numberOfPreviewItems(in controller: QLPreviewController) -> Int { 1 }
        func previewController(_ controller: QLPreviewController, previewItemAt index: Int) -> any QLPreviewItem { url as NSURL }
    }
}
