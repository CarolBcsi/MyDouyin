import UIKit
import XCTest
@testable import MyDouyin

/// #1508: the live grid opens with whatever rooms there are, and 频道列表 changes the one that is heard.
@MainActor
final class LiveGrid1508Tests: XCTestCase {
    private var window: UIWindow?

    override func tearDown() async throws {
        window?.isHidden = true
        window = nil
        MockURLProtocol.reset()
    }

    private func open(_ harness: DouyinHarness, liveList: [String]) async throws -> LongPlayerViewController {
        let clip = try await DouyinHarness.clip()
        MockURLProtocol.route("/api/v1/play", 200, Data(#"{"sessionId":"s","source":"live","id":"r","isLive":true,"streamUrl":"\#(clip.absoluteString)","streamType":"progressive","danmaku":{},"actions":{}}"#.utf8))
        MockURLProtocol.route("/api/v1/modes/live/channels", 200, Data(#"{"channels":[{"id":"live","title":"开播中","kind":"live"}]}"#.utf8))
        MockURLProtocol.route("/api/v1/modes/live/feed", 200, Data(#"{"items":[]}"#.utf8))
        harness.store.setLiveGridLayout(.single)
        let vc = LongPlayerViewController(
            card: room(harness, "a"), episodeIndex: 0, multiLive: false, liveList: liveList.map { room(harness, $0) },
            store: harness.store, router: harness.router
        )
        window = harness.show(vc)
        await waitFor("the room itself", in: window) { self.plays().map(\.id) == ["a"] }
        return vc
    }

    private func room(_ harness: DouyinHarness, _ id: String) -> MediaCard {
        harness.repository.card(CoreMediaCard(source: .live, id: id, title: "直播 \(id)", author: "主播\(id)", isLive: true))
    }

    private func plays() -> [(id: String, keepLive: Bool)] {
        MockURLProtocol.captured(path: "/api/v1/play").compactMap {
            guard let body = try? JSONSerialization.jsonObject(with: $0.body) as? [String: Any], let id = body["id"] as? String else { return nil }
            return (id, body["keepLive"] as? Bool ?? false)
        }
    }

    /// Nobody else followed is on air: 1+2 still opens, with places to fill by hand.
    func testTheGridOpensWithOneRoomAndTakesMore() async throws {
        let harness = try DouyinHarness()
        let vc = try await open(harness, liveList: [])
        try XCTUnwrap(vc.view.button(titled: "1+2 主辅")).sendActions(for: .touchUpInside)
        await waitFor("two free places", in: window) { self.free(in: vc).count == 2 }

        vc.pickLiveRoom(room(harness, "b"), for: 1)
        await waitFor("the room picked", in: window) { self.free(in: vc).count == 1 && self.plays().map(\.id) == ["a", "b"] }
        XCTAssertEqual(plays().last?.keepLive, true, "the first room plays on")
    }

    func testAChannelPickedGoesToTheRoomThatIsHeard() async throws {
        let harness = try DouyinHarness()
        let vc = try await open(harness, liveList: ["a", "b", "c", "d"])
        try XCTUnwrap(vc.view.button(titled: "2×2 四宫格")).sendActions(for: .touchUpInside)
        await waitFor("four rooms", in: window) { self.plays().count == 4 }
        XCTAssertEqual(heard(in: vc), "主播a")

        // The first place holds the main player: it takes the new room itself.
        vc.pickLiveRoom(room(harness, "x"), for: 0)
        await waitFor("x in place of a", in: window) { self.plays().count == 5 }
        XCTAssertEqual(plays().last?.id, "x")
        XCTAssertEqual(plays().last?.keepLive, true)
        XCTAssertEqual(names(in: vc), ["主播x", "主播b", "主播c", "主播d"])

        // On screen already: the two trade places, and nothing opens again.
        vc.pickLiveRoom(room(harness, "c"), for: 0)
        await waitFor("c heard", in: window) { self.heard(in: vc) == "主播c" }
        XCTAssertEqual(names(in: vc), ["主播c", "主播b", "主播x", "主播d"])
        try await Task.sleepCompat(milliseconds: 200)
        XCTAssertEqual(plays().count, 5)
    }

    private func free(in vc: UIViewController) -> [UIButton] {
        vc.view.shown(UIButton.self).filter { $0.accessibilityIdentifier == "longPlayer.liveAdd" }
    }

    private func tiles(in vc: UIViewController) -> [UIControl] {
        vc.view.shown(UIControl.self).filter { $0.layer.borderWidth > 0 && $0.shows("主播") }.sorted { $0.tag < $1.tag }
    }

    private func names(in vc: UIViewController) -> [String] {
        tiles(in: vc).compactMap(name)
    }

    private func heard(in vc: UIViewController) -> String? {
        tiles(in: vc).first { $0.layer.borderWidth > 2 }.flatMap(name)
    }

    private func name(_ tile: UIControl) -> String? {
        tile.shown(UILabel.self).compactMap(\.text).first { $0.hasPrefix("主播") }
    }
}
