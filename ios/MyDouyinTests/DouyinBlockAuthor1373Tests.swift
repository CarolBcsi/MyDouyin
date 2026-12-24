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

    private func feed(_ works: [(id: String, author: String)], marks: [String: String] = [:]) -> Data {
        let items = works.map { work in
            let extra = marks[work.id].map { #""\#($0)":true"# } ?? ""
            return #"{"source":"douyin","id":"\#(work.id)","title":"\#(work.id)","author":"\#(work.author)","authorId":"sec-\#(work.author)","aspect":"9:16","isVertical":true,"extra":{\#(extra)}}"#
        }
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
        XCTAssertEqual(sheet.utilityActionTitles.prefix(3), ["复制链接", "系统分享", title], "in sight without scrolling the row")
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

    /// 跳过广告带货, off at first, takes the ads out of what 推荐 has loaded and of the next cold start, 增强过滤 the
    /// shopping videos too; turned off, what was loaded shows again.
    func testSkippingAdsFiltersWhatIsLoaded() async throws {
        let harness = try DouyinHarness()
        let store = harness.store
        MockURLProtocol.route("/api/v1/modes/douyin/channels", 200, Data(#"{"channels":[{"id":"recommend","title":"推荐","kind":"short_feed"}]}"#.utf8))
        MockURLProtocol.route(
            "/api/v1/modes/douyin/feed", 200,
            feed([("ad", "甲"), ("cart", "乙"), ("plain", "丙"), ("more", "丁")], marks: ["ad": "ad", "cart": "commerce"])
        )
        MockURLProtocol.route("/api/v1/settings", 200, Data("{}".utf8))
        store.selectMode(.douyin)
        let browse = BrowseViewController(store: store, router: harness.router)
        window = harness.show(browse)
        await waitFor("推荐", in: window) { browse.children.contains { $0 is ShortFeedViewController } }
        await store.refreshAll()
        XCTAssertFalse(store.settings.douyinAds.skips)
        let swipe = try XCTUnwrap(browse.children.compactMap { $0 as? ShortFeedViewController }.first)
        let works = try XCTUnwrap(swipe.view.shown(UICollectionView.self).first)
        func set(_ rules: DouyinAdRules, saving json: String) async throws {
            MockURLProtocol.route("/api/v1/settings", 200, Data(json.utf8))
            store.settings.douyinAds = rules
            window?.layoutIfNeeded()
            try await store.saveSettingsToCore()
        }
        XCTAssertEqual(works.numberOfItems(inSection: 0), 4)

        try await set(DouyinAdRules(skips: true), saving: #"{"skipAds":true}"#)
        XCTAssertEqual(works.numberOfItems(inSection: 0), 3)
        await waitFor("the next one in the ad's place", in: window) { works.visibleCells.contains { $0.shows("cart") } }
        XCTAssertEqual(cached(store), ["cart", "plain", "more"])
        let put = try XCTUnwrap(MockURLProtocol.captured(path: "/api/v1/settings").last { $0.request.httpMethod == "PUT" })
        XCTAssertTrue(try CoreJSON.decoder().decode(CoreSettings.self, from: put.body).skipAds)

        try await set(DouyinAdRules(skips: true, enhanced: true), saving: #"{"skipAds":true,"douyinFilter":{"skipCommerce":true}}"#)
        XCTAssertEqual(works.numberOfItems(inSection: 0), 2)
        XCTAssertTrue(store.settings.douyinAds.enhanced)
        try await set(DouyinAdRules(), saving: "{}")
        XCTAssertEqual(works.numberOfItems(inSection: 0), 4, "turned off, they are back")
    }

    /// 屏蔽关键词 (#1479) leave out by caption and author, in 精选 too, while 跳过广告带货 is off; saving keeps them.
    func testKeywordsLeaveVideosOutOfTheRecommendations() async throws {
        let harness = try DouyinHarness()
        func card(_ title: String, _ author: String) -> MediaCard {
            harness.repository.card(CoreMediaCard(source: .douyin, id: title, title: title, author: author, authorId: "sec-u1", aspect: "9:16", durationSec: 15, isVertical: true))
        }
        var rules = DouyinAdRules()
        rules.addKeywords(" Bitcoin，带货王,bitcoin、")
        XCTAssertEqual(rules.keywords, ["Bitcoin", "带货王"])
        for channel in ["recommend", "app", "picks"] {
            XCTAssertTrue(rules.leavesOut(card("聊聊 bitcoin", "路人"), of: channel))
            XCTAssertTrue(rules.leavesOut(card("新视频", "某某带货王"), of: channel))
            XCTAssertFalse(rules.leavesOut(card("猫咪", "路人"), of: channel))
        }
        XCTAssertFalse(rules.leavesOut(card("聊聊 bitcoin", "路人"), of: "follow"))

        let core = try CoreJSON.decoder().decode(CoreSettings.self, from: Data(#"{"douyinFilter":{"keywords":["广告"]}}"#.utf8))
        var app = CoreMediaRepository.appSettings(from: core, local: AppSettings())
        XCTAssertEqual(CoreMediaRepository.coreSettings(from: app, base: core).douyinFilter.keywords, ["广告"])
        app.douyinAds.keywords = []
        XCTAssertEqual(CoreMediaRepository.coreSettings(from: app, base: core).douyinFilter.keywords, [])
    }

    /// How far it goes shows in 设置 only while it is on.
    func testSettingsOfferTheAdSwitches() async throws {
        let harness = try DouyinHarness()
        MockURLProtocol.route("/api/v1/settings", 200, Data("{}".utf8))
        await harness.store.refreshAll()
        let page = AccountAndProxyViewController(store: harness.store)
        window = harness.show(UINavigationController(rootViewController: page))
        let table = try XCTUnwrap(page.view.shown(UITableView.self).first)
        func rows() -> Int { table.numberOfRows(inSection: 1) }
        func last() -> UISwitch? {
            let at = IndexPath(row: rows() - 1, section: 1)
            table.scrollToRow(at: at, at: .middle, animated: false)
            table.layoutIfNeeded()
            return table.cellForRow(at: at)?.shown(UISwitch.self).first
        }
        await waitFor("the row", in: window) { last() != nil }
        let off = rows()
        let toggle = try XCTUnwrap(last())
        XCTAssertFalse(toggle.isOn)
        MockURLProtocol.route("/api/v1/settings", 200, Data(#"{"skipAds":true}"#.utf8))
        toggle.isOn = true
        toggle.sendActions(for: .valueChanged)
        XCTAssertTrue(harness.store.settings.douyinAds.skips)
        XCTAssertEqual(rows(), off + 2)
    }
}
