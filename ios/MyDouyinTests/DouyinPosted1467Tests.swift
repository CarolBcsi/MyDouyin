import UIKit
import XCTest
@testable import MyDouyin

/// After a short video's author come the day it was posted and the region Douyin names (#1467).
@MainActor
final class DouyinPosted1467Tests: XCTestCase {
    private var window: UIWindow?
    private var clip: URL?

    override func tearDown() async throws {
        window?.isHidden = true
        window = nil
        if let clip { try? FileManager.default.removeItem(at: clip) }
        MockURLProtocol.reset()
    }

    /// The author's line of a feed opened on a card with `extra`, once its play session, with `posted`, has arrived.
    private func authorLine(cardExtra: [String: JSONValue], posted: String) async throws -> String? {
        let harness = try DouyinHarness()
        let file = try await DouyinHarness.clip()
        clip = file
        MockURLProtocol.route("/api/v1/play", 200, Data(#"{"sessionId":"s","source":"douyin","id":"v","author":"作者"\#(posted),"streamUrl":"\#(file.absoluteString)","streamType":"progressive","danmaku":{},"actions":{}}"#.utf8))
        let feed = ShortFeedViewController(items: [harness.card("v", extra: cardExtra)], embedded: false, store: harness.store, router: harness.router)
        window = harness.show(feed)
        await waitFor("the video", in: window) {
            (feed.view.shown(PlayerVideoView.self).first?.playerLayer.player?.currentItem?.presentationSize.width ?? 0) > 0
        }
        return feed.view.shown(UIButton.self).compactMap { $0.attributedTitle(for: .normal)?.string }.first { $0.hasPrefix("@") }
    }

    func testTheCardsDayAndRegionShow() async throws {
        let line = try await authorLine(cardExtra: ["pubTime": .string("2024-05-03"), "ipLabel": .string("广东")], posted: "")
        XCTAssertEqual(line, "@作者 · 2024-05-03 · 广东")
    }

    /// 观看历史 and shared links give cards without a date.
    func testTheSessionFillsInWhatTheCardLacks() async throws {
        let line = try await authorLine(cardExtra: [:], posted: #","pubTime":"2024-05-03","ipLabel":"广东""#)
        XCTAssertEqual(line, "@作者 · 2024-05-03 · 广东")
    }

    func testNothingFollowsAnUndatedVideo() async throws {
        let line = try await authorLine(cardExtra: [:], posted: "")
        XCTAssertEqual(line, "@作者")
    }
}
