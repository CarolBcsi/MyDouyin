import UIKit
import UniformTypeIdentifiers

/// Picks TXT and EPUB files with the Files picker and copies them onto 番茄's shelf (#1478).
@MainActor
final class LocalBookImporter: NSObject, UIDocumentPickerDelegate {
    private let client: CoreClient
    private weak var presenter: UIViewController?
    private let onImported: () -> Void
    /// The picker holds its delegate weakly; this keeps the one on screen alive.
    private static var pending: LocalBookImporter?

    private init(client: CoreClient, presenter: UIViewController, onImported: @escaping () -> Void) {
        self.client = client
        self.presenter = presenter
        self.onImported = onImported
    }

    /// `onImported` runs once when any book made it onto the shelf.
    static func present(client: CoreClient, from presenter: UIViewController, onImported: @escaping () -> Void) {
        let importer = LocalBookImporter(client: client, presenter: presenter, onImported: onImported)
        let picker = UIDocumentPickerViewController(forOpeningContentTypes: [.plainText, .epub], asCopy: true)
        picker.allowsMultipleSelection = true
        picker.delegate = importer
        pending = importer
        presenter.present(picker, animated: true)
    }

    /// Imports each file, and says how it went.
    static func importBooks(at files: [URL], client: CoreClient) async -> (imported: Int, message: String) {
        var titles: [String] = []
        var failure = ""
        for file in files {
            do {
                titles.append(try await client.importBook(at: file).title)
            } catch {
                failure = "导入失败：\(error.localizedDescription)"
            }
        }
        let done = titles.count == 1 ? "已导入《\(titles[0])》" : "已导入 \(titles.count) 本书"
        return (titles.count, titles.isEmpty ? failure : failure.isEmpty ? done : "\(done)，\(failure)")
    }

    func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
        Self.pending = nil
        guard !urls.isEmpty else { return }
        ToastPresenter.show("正在导入…", in: presenter)
        Task { [client, onImported, weak presenter] in
            let result = await Self.importBooks(at: urls, client: client)
            if result.imported > 0 { onImported() }
            ToastPresenter.show(result.message, in: presenter)
        }
    }

    func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) {
        Self.pending = nil
    }
}
