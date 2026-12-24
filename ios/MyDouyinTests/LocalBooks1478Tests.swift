import XCTest
@testable import MyDouyin

/// #1478: TXT and EPUB files import onto 番茄's shelf, and read aloud in the system voice.
final class LocalBooks1478Tests: XCTestCase {
    override func tearDown() {
        MockURLProtocol.reset()
        super.tearDown()
    }

    @MainActor
    func testImportSendsTheFileUnderItsNameAndSaysHowItWent() async throws {
        let client = try makeClient()
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("孤舟 记.txt")
        try Data("第一章\n风停了。".utf8).write(to: file)
        defer { try? FileManager.default.removeItem(at: file) }

        let path = "/api/v1/fanqie/books"
        MockURLProtocol.route(path, 200, Data(#"{"source":"fanqie","id":"src:local-txt:ab","title":"孤舟记"}"#.utf8))
        let done = await LocalBookImporter.importBooks(at: [file], client: client)
        XCTAssertEqual(done.imported, 1)
        XCTAssertEqual(done.message, "已导入《孤舟记》")
        let sent = try XCTUnwrap(MockURLProtocol.captured(path: path).first)
        let query = URLComponents(url: try XCTUnwrap(sent.request.url), resolvingAgainstBaseURL: false)?.queryItems
        XCTAssertEqual(query?.first { $0.name == "name" }?.value, "孤舟 记.txt")
        XCTAssertEqual(String(decoding: sent.body, as: UTF8.self), "第一章\n风停了。")

        MockURLProtocol.route(path, 400, Data(#"{"error":{"code":"bad_request","message":"不是有效的 EPUB 文件"}}"#.utf8))
        let refused = await LocalBookImporter.importBooks(at: [file], client: client)
        XCTAssertEqual(refused.imported, 0)
        XCTAssertTrue(refused.message.contains("不是有效的 EPUB 文件"), refused.message)
    }

    func testOnlyFanqiesOwnBooksHaveOfficialVoices() throws {
        let repository = CoreMediaRepository(client: try makeClient())
        let own = repository.card(CoreMediaCard(source: .fanqie, id: "7143038691944959011", title: "十日终焉"))
        let local = repository.card(CoreMediaCard(source: .fanqie, id: "src:local-txt:ab", title: "孤舟记"))
        XCTAssertTrue(NovelReaderViewController.hasOfficialVoices(own))
        XCTAssertTrue(local.isLocalBook)
        XCTAssertFalse(NovelReaderViewController.hasOfficialVoices(local))
    }

    private func makeClient() throws -> CoreClient {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [MockURLProtocol.self]
        return try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1:43210", token: "test-token"), configuration: configuration)
    }
}
