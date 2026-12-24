import UIKit
import WebKit
import XCTest
@testable import MyDouyin

/// The login Douyin's page renewed outlives the older one in cookies.json, which used to be written over it before
/// each use of the hidden page (#1455). No test here opens a Douyin page.
@MainActor
final class DouyinRenewedLogin1455Tests: XCTestCase {
    private let suite = "DouyinRenewedLogin1455Tests"
    private let page = "https://www.douyin.com/user/self"
    private var jar: WKHTTPCookieStore { WKWebsiteDataStore.default().httpCookieStore }
    private var defaults: UserDefaults!
    private var stores: [AppStore] = []

    override func setUp() async throws {
        MockURLProtocol.reset()
        defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defaults.removePersistentDomain(forName: suite)
        await clearJar()
    }

    override func tearDown() async throws {
        stores.forEach { $0.bridge?.stop() }
        stores = []
        defaults.removePersistentDomain(forName: suite)
        await clearJar()
        MockURLProtocol.reset()
    }

    private func clearJar() async {
        for cookie in await jar.allCookies() where cookie.domain.hasSuffix("douyin.com") {
            await jar.deleteCookie(cookie)
        }
    }

    /// The app started over a canned core, on the settings the run before left.
    private func launch() async throws -> (store: AppStore, bridge: NativeReverseBridge) {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [MockURLProtocol.self]
        let endpoint = CoreEndpoint(apiBaseUrl: "http://127.0.0.1:43210", mediaBaseUrl: "http://127.0.0.1:43211", token: "t")
        let store = AppStore(
            repository: MockMediaRepository.shared, defaults: defaults,
            startRuntime: { .running(endpoint) }, coreClientConfiguration: config
        )
        stores.append(store)
        _ = try await store.media()
        return (store, try XCTUnwrap(store.bridge))
    }

    private func login(_ session: String) -> [CoreCookie] {
        ["sessionid", "sid_tt", "sid_guard"].map { CoreCookie(name: $0, value: session, domain: ".douyin.com", httpOnly: true) }
    }

    /// Douyin's page answers with a new login, as a Set-Cookie would.
    private func pageSets(_ session: String) async throws {
        for cookie in login(session) {
            await jar.setCookie(try XCTUnwrap(HTTPCookie(properties: [
                .name: cookie.name, .value: cookie.value, .domain: cookie.domain, .path: "/", .secure: "TRUE",
                HTTPCookiePropertyKey("HttpOnly"): "TRUE",
            ])))
        }
    }

    /// The login cookies the core reads back after a call, as `name=value`.
    private func readBack(_ bridge: NativeReverseBridge) async throws -> [String] {
        let request = CoreBridgeRequest(id: "1", method: "webview.eval", params: .object([
            "url": .string(page), "js": .string("1"), "timeoutMs": .int(15_000), "blank": .bool(true),
        ]))
        let frame = String(decoding: try CoreJSON.encoder().encode(request), as: UTF8.self)
        let reply = try CoreJSON.decoder().decode(CoreBridgeReply.self, from: Data(await bridge.handle(frame).utf8))
        XCTAssertEqual(reply.error, "")
        guard case .array(let cookies)? = reply.result?["cookies"] else { return [] }
        let names = Set(login("").map(\.name))
        return cookies.compactMap { cookie in
            guard let name = cookie["name"]?.stringValue, names.contains(name) else { return nil }
            return "\(name)=\(cookie["value"]?.stringValue ?? "")"
        }.sorted()
    }

    private func all(_ session: String) -> [String] {
        ["sessionid=\(session)", "sid_guard=\(session)", "sid_tt=\(session)"]
    }

    func testARenewedLoginOutlivesARestart() async throws {
        let first = try await launch().bridge
        let isNew = await first.seed(login("saved"), for: page)
        XCTAssertTrue(isNew)
        try await pageSets("renewed")
        XCTAssertFalse(defaults.dictionaryRepresentation().values.contains { "\($0)".contains("saved") }, "only a digest is kept")

        let restarted = try await launch().bridge
        let reloads = await restarted.seed(login("saved"), for: page)
        XCTAssertFalse(reloads, "the page already has the login it renewed")
        var held = try await readBack(restarted)
        XCTAssertEqual(held, all("renewed"), "the core reads the renewed login back")

        // The core has saved it; then another account comes in by a switch or a sync.
        _ = await restarted.seed(login("renewed"), for: page)
        let switched = await restarted.seed(login("another"), for: page)
        XCTAssertTrue(switched)
        held = try await readBack(restarted)
        XCTAssertEqual(held, all("another"))
    }

    func testAPastedLoginTakesOverWhatThePageHolds() async throws {
        MockURLProtocol.route("/api/v1/auth/douyin/import", 200, Data(#"{"signedIn":true}"#.utf8))
        let (store, bridge) = try await launch()
        _ = await bridge.seed(login("saved"), for: page)

        // A pasted header says nothing of HttpOnly, which the page's own cookies are.
        let pasted = AuthLoginFlow.parseCookies("sessionid=pasted; sid_tt=pasted; sid_guard=pasted", domain: "douyin.com")
        try await store.importCookies(pasted, for: .douyin)
        _ = await bridge.seed(pasted, for: page)
        var held = try await readBack(bridge)
        XCTAssertEqual(held, all("pasted"))

        // Pasting the older login again is still the user's word against the page's.
        try await pageSets("renewed")
        try await store.importCookies(pasted, for: .douyin)
        _ = await bridge.seed(pasted, for: page)
        held = try await readBack(bridge)
        XCTAssertEqual(held, all("pasted"))
    }

    func testAWebLoginRenewedRightAfterItsImportStays() async throws {
        MockURLProtocol.route("/api/v1/auth/douyin/import", 200, Data(#"{"signedIn":true}"#.utf8))
        let (store, bridge) = try await launch()
        try await pageSets("web")
        try await store.importCookies(login("web"), for: .douyin)
        try await pageSets("renewed")
        _ = await bridge.seed(login("web"), for: page)
        let held = try await readBack(bridge)
        XCTAssertEqual(held, all("renewed"))
    }

    func testSigningOutForgetsTheAgreedLogin() async throws {
        let (store, bridge) = try await launch()
        _ = await bridge.seed(login("saved"), for: page)
        try await store.logout(.douyin)
        try await pageSets("left over")
        _ = await bridge.seed(login("saved"), for: page)
        let held = try await readBack(bridge)
        XCTAssertEqual(held, all("saved"))
    }

    func testALoginUnderWayIsNotARenewedOne() async throws {
        MockURLProtocol.route("/api/v1/auth/douyin/qr/start", 200, Data(#"{"sessionId":"q","qrUrl":"https://example.com/q","expiresInSec":60,"pollIntervalSec":30}"#.utf8))
        let (store, bridge) = try await launch()
        _ = await bridge.seed(login("saved"), for: page)

        let signIn = QRLoginViewController(mode: .douyin, store: store)
        signIn.loadViewIfNeeded()
        try await pageSets("unfinished")
        _ = await bridge.seed(login("saved"), for: page)
        var held = try await readBack(bridge)
        XCTAssertEqual(held, all("saved"))

        store.endSignIn(on: signIn)
        _ = await bridge.seed(login("saved"), for: page)
        try await pageSets("renewed")
        _ = await bridge.seed(login("saved"), for: page)
        held = try await readBack(bridge)
        XCTAssertEqual(held, all("renewed"), "with the page closed, a new session is a renewed one again")
    }
}
