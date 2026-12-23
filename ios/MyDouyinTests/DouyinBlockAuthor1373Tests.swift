import UIKit
import XCTest
@testable import MyDouyin

/// 屏蔽作者 takes every video of an author out of 推荐, what a cold start shows first included; 不感兴趣
/// hides the one video (#1373).
@MainActor
final class DouyinBlockAuthor1373Tests: XCTestCase {
    private var window: UIWindow?

    override func tearDown() async throws {
        window?.isHidden = true
        window = nil
        MockURLProtocol.reset()
    }

    private func feed(_ works: [(id: String, author: String)]) -> Data {
        let items = works.map { #"{"source":"douyin","id":"\#($0.id)","title":"\#($0.id)","author":"\#($0.author)","authorId":"sec-\#($0.author)","aspect":"9:16","isVertical":true}"# }
        return Data(#"{"items":[\#(items.joined(separator: ","))],"hasMore":false}"#.utf8)
    }

    private func cached(_ store: AppStore) -> [String] {
        store.cachedFeedSnapshot(mode: .douyin, channelId: "recommend")?.snapshot.gridItems.map(\.id) ?? []
    }

    private func tapInShareSheet(_ title: String, id: String, of swipe: ShortFeedViewController) async throws {
        swipe.triggerShareForCurrentPageForTesting()
        await waitFor("the share sheet", in: window) { swipe.presentedViewController?.view.shows(title) == true }
        let sheet = try XCTUnwrap(swipe.presentedViewController as? DouyinShareSheetController)
        if let dir = ProcessInfo.processInfo.environment["MYDOUYIN_SHOTS"] {
            sheet.view.layoutIfNeeded()
            for row in sheet.view.shown(UIScrollView.self) where row.contentSize.width > row.bounds.width {
                row.contentOffset.x = row.contentSize.width - row.bounds.width
            }
            let image = UIGraphicsImageRenderer(bounds: sheet.view.bounds).image { sheet.view.layer.render(in: $0.cgContext) }
            try image.pngData()?.write(to: URL(fileURLWithPath: dir).appendingPathComponent("1373-ios-share.png"))
        }
        XCTAssertTrue(sheet.triggerUtilityAction(id: id))
        await waitFor("the sheet to close", in: window) { swipe.presentedViewController == nil }
    }

    func testBlockingAnAuthorEmptiesTheFeedAndTheNextColdStartOfThem() async throws {
        let harness = try DouyinHarness()
        let store = harness.store
        MockURLProtocol.route("/api/v1/modes/douyin/channels", 200, Data(#"{"channels":[{"id":"recommend","title":"推荐","kind":"short_feed"}]}"#.utf8))
        MockURLProtocol.route("/api/v1/modes/douyin/feed", 200, feed([("a1", "官方号"), ("a2", "官方号"), ("b1", "别人"), ("a3", "官方号"), ("c1", "路人")]))
        MockURLProtocol.route("/api/v1/settings", 200, Data("{}".utf8))
        store.selectMode(.douyin)
        let browse = BrowseViewController(store: store, router: harness.router)
        window = harness.show(browse)
        await waitFor("推荐", in: window) { browse.children.contains { $0 is ShortFeedViewController } }
        let swipe = try XCTUnwrap(browse.children.compactMap { $0 as? ShortFeedViewController }.first)
        XCTAssertEqual(cached(store).first, "a1")

        await store.refreshAll()
        let saved = #"{"douyinFilter":{"blockedAuthors":[{"secUid":"sec-官方号","uid":"","name":"官方号"}]}}"#
        MockURLProtocol.route("/api/v1/settings", 200, Data(saved.utf8))
        try await tapInShareSheet("屏蔽作者", id: "block_author", of: swipe)

        let works = try XCTUnwrap(swipe.view.shown(UICollectionView.self).first)
        await waitFor("the author to leave", in: window) { works.numberOfItems(inSection: 0) == 2 && works.shows("b1") }
        let put = try XCTUnwrap(MockURLProtocol.captured(path: "/api/v1/settings").last { $0.request.httpMethod == "PUT" })
        XCTAssertEqual(try CoreJSON.decoder().decode(CoreSettings.self, from: put.body).douyinFilter.blockedAuthors, [CoreBlockedAuthor(secUid: "sec-官方号", name: "官方号")])
        XCTAssertEqual(cached(store), ["b1", "c1"], "a cold start opens on these before the core answers")
        XCTAssertEqual(store.settings.douyinBlockedAuthors.map(\.label), ["官方号"])

        // 设置 takes it back.
        store.settings.douyinBlockedAuthors.removeAll()
        MockURLProtocol.route("/api/v1/settings", 200, Data("{}".utf8))
        try await store.saveSettingsToCore()
        let undo = try XCTUnwrap(MockURLProtocol.captured(path: "/api/v1/settings").last { $0.request.httpMethod == "PUT" })
        XCTAssertTrue(try CoreJSON.decoder().decode(CoreSettings.self, from: undo.body).douyinFilter.blockedAuthors.isEmpty)
    }
}
