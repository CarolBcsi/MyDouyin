import AVFoundation
import UIKit
import XCTest
@testable import MyDouyin

/// 铺满裁剪 crops portrait videos only; a landscape one is shown whole (#1461).
@MainActor
final class CropPortraitOnly1461Tests: XCTestCase {
    private var window: UIWindow?
    private var clip: URL?

    override func tearDown() async throws {
        window?.isHidden = true
        window = nil
        if let clip { try? FileManager.default.removeItem(at: clip) }
        MockURLProtocol.reset()
    }

    /// 推荐 on one video, which its card and play session call vertical or not, and whose file is `size`;
    /// without a size the core never answers with a stream.
    private func open(_ scale: VideoScaleOption, vertical: Bool, size: (width: Int, height: Int)?) async throws -> (feed: ShortFeedViewController, store: AppStore) {
        let harness = try DouyinHarness()
        harness.stubChannels()
        let aspect = vertical ? "9:16" : "16:9"
        MockURLProtocol.route("/api/v1/modes/douyin/feed", 200, Data(#"{"items":[{"id":"v","source":"douyin","title":"v","durationSec":60,"aspect":"\#(aspect)","isVertical":\#(vertical)}]}"#.utf8))
        if let size {
            let file = try await DouyinHarness.clip(width: size.width, height: size.height)
            clip = file
            MockURLProtocol.route("/api/v1/play", 200, Data(#"{"sessionId":"s","source":"douyin","id":"v","streamUrl":"\#(file.absoluteString)","streamType":"progressive","isVertical":\#(vertical),"danmaku":{},"actions":{}}"#.utf8))
        } else {
            MockURLProtocol.route("/api/v1/play", 200, Data("{}".utf8))
            MockURLProtocol.delay("/api/v1/play", 60)
        }
        harness.store.settings.shortVideoScale = scale
        harness.store.selectMode(.douyin)
        let browse = BrowseViewController(store: harness.store, router: harness.router)
        window = harness.show(browse)
        func feed() -> ShortFeedViewController? { browse.children.compactMap { $0 as? ShortFeedViewController }.first }
        await waitFor("the video", in: window) {
            guard let feed = feed(), let layer = self.layer(in: feed) else { return false }
            return size == nil || (layer.player?.currentItem?.presentationSize.width ?? 0) > 0
        }
        // The size reaches the feed a main-actor turn after the player has it.
        try await Task.sleepCompat(milliseconds: 100)
        return (try XCTUnwrap(feed()), harness.store)
    }

    private func layer(in feed: ShortFeedViewController) -> AVPlayerLayer? {
        feed.view.shown(PlayerVideoView.self).first?.playerLayer
    }

    private func coverIsWhole(in feed: ShortFeedViewController) -> Bool? {
        feed.view.shown(MediaArtworkView.self).first { $0.bounds.width == feed.view.bounds.width }?.isLetterboxed
    }

    func testAPortraitVideoIsCropped() async throws {
        let (feed, _) = try await open(.cropZoom, vertical: true, size: (90, 160))
        XCTAssertEqual(layer(in: feed)?.videoGravity, .resizeAspectFill)
        XCTAssertEqual(coverIsWhole(in: feed), false)
    }

    func testTheCoresWordStandsUntilTheSizeIsKnown() async throws {
        let portrait = try await open(.cropZoom, vertical: true, size: nil).feed
        XCTAssertEqual(layer(in: portrait)?.videoGravity, .resizeAspectFill)
        XCTAssertEqual(coverIsWhole(in: portrait), false)
        window?.isHidden = true
        let landscape = try await open(.cropZoom, vertical: false, size: nil).feed
        XCTAssertEqual(layer(in: landscape)?.videoGravity, .resizeAspect)
        XCTAssertEqual(coverIsWhole(in: landscape), true)
    }

    func testTheSizeThePlayerReportsOverrulesTheCore() async throws {
        let wide = try await open(.cropZoom, vertical: true, size: (160, 90)).feed
        XCTAssertEqual(layer(in: wide)?.videoGravity, .resizeAspect)
        XCTAssertEqual(coverIsWhole(in: wide), true)
        window?.isHidden = true
        let tall = try await open(.cropZoom, vertical: false, size: (90, 160)).feed
        XCTAssertEqual(layer(in: tall)?.videoGravity, .resizeAspectFill)
        XCTAssertEqual(coverIsWhole(in: tall), false)
    }

    func testPickingItOverALandscapeVideoSaysWhyNothingChanges() async throws {
        let (feed, store) = try await open(.fitCenter, vertical: false, size: (160, 90))
        let hint = "铺满裁剪只用于竖屏视频，横屏视频仍完整显示"
        XCTAssertEqual(layer(in: feed)?.videoGravity, .resizeAspect)
        XCTAssertEqual(coverIsWhole(in: feed), false, "the other modes' covers are as they were")

        feed.triggerShareForCurrentPageForTesting()
        await waitFor("the share sheet", in: window) { feed.presentedViewController is DouyinShareSheetController }
        let sheet = try XCTUnwrap(feed.presentedViewController as? DouyinShareSheetController)
        XCTAssertTrue(sheet.triggerUtilityAction(id: "scale"))
        await waitFor("the scales", in: window) { feed.presentedViewController is UIAlertController }
        let titles = (feed.presentedViewController as? UIAlertController)?.actions.map(\.title)
        XCTAssertEqual(titles, ["自适应居中（当前）", "置顶自适应", "铺满裁剪", "拉伸填满", "取消"])

        feed.pickVideoScale(.stretchFill)
        XCTAssertEqual(layer(in: feed)?.videoGravity, .resize)
        XCTAssertEqual(window?.shows(hint), false)
        feed.pickVideoScale(.cropZoom)
        XCTAssertEqual(layer(in: feed)?.videoGravity, .resizeAspect)
        XCTAssertEqual(coverIsWhole(in: feed), true)
        XCTAssertEqual(window?.shows(hint), true)
        XCTAssertEqual(store.settings.shortVideoScale, .cropZoom, "the setting is saved as picked")
    }

    func testAVideoNothingIsKnownOfIsNotCropped() {
        XCTAssertTrue(FeedPlayerPool.isLandscape(videoSize: .zero, session: nil, cardIsVertical: false))
        XCTAssertFalse(FeedPlayerPool.isLandscape(videoSize: CGSize(width: 90, height: 90), session: nil, cardIsVertical: false), "a square is not wide")
        for scale in VideoScaleOption.allCases where scale != .cropZoom {
            XCTAssertEqual(scale.applied(toLandscape: true), scale)
        }
    }
}
