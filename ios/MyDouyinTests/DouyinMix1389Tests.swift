import AVFoundation
import UIKit
import XCTest
@testable import MyDouyin

/// 抖音 screens over a canned core.
@MainActor
struct DouyinHarness {
    let store: AppStore
    let router: AppRouter
    let repository: CoreMediaRepository

    init() throws {
        MockURLProtocol.reset()
        let defaults = try XCTUnwrap(UserDefaults(suiteName: "DouyinHarness"))
        defaults.removePersistentDomain(forName: "DouyinHarness")
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [MockURLProtocol.self]
        let endpoint = CoreEndpoint(apiBaseUrl: "http://127.0.0.1:43210", mediaBaseUrl: "http://127.0.0.1:43211", token: "t")
        let client = try CoreClient(endpoint: endpoint, configuration: config)
        repository = CoreMediaRepository(client: client)
        store = AppStore(repository: MockMediaRepository.shared, defaults: defaults)
        store.attachCore(state: .stopped, client: client, repository: repository)
        router = AppRouter(store: store)
    }

    func stubChannels() {
        MockURLProtocol.route("/api/v1/modes/douyin/channels", 200, Data("""
        {"channels":[{"id":"recommend","title":"推荐","kind":"short_feed"},
                     {"id":"app","title":"App 推荐","kind":"short_feed"},
                     {"id":"follow","title":"关注","kind":"grid"},
                     {"id":"follow_live","title":"关注直播","kind":"live"}]}
        """.utf8))
    }

    func card(_ id: String, extra: [String: JSONValue] = [:]) -> MediaCard {
        repository.card(CoreMediaCard(
            source: .douyin, id: id, title: "作品 \(id)", author: "作者", authorId: "sec-u1",
            aspect: "9:16", durationSec: 15, isVertical: true, extra: extra
        ))
    }

    /// A one-minute picture, so a player has something to hold.
    static func clip(width: Int = 90, height: Int = 160) async throws -> URL {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID().uuidString).mp4")
        let writer = try AVAssetWriter(outputURL: url, fileType: .mp4)
        let input = AVAssetWriterInput(mediaType: .video, outputSettings: [
            AVVideoCodecKey: AVVideoCodecType.h264, AVVideoWidthKey: width, AVVideoHeightKey: height,
        ])
        let adaptor = AVAssetWriterInputPixelBufferAdaptor(assetWriterInput: input, sourcePixelBufferAttributes: nil)
        writer.add(input)
        writer.startWriting()
        writer.startSession(atSourceTime: .zero)
        var frame: CVPixelBuffer?
        CVPixelBufferCreate(nil, width, height, kCVPixelFormatType_32BGRA, nil, &frame)
        adaptor.append(try XCTUnwrap(frame), withPresentationTime: .zero)
        input.markAsFinished()
        writer.endSession(atSourceTime: CMTime(seconds: 60, preferredTimescale: 600))
        await writer.finishWriting()
        return url
    }

    func show(_ vc: UIViewController) -> UIWindow {
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 390, height: 844))
        window.rootViewController = vc
        window.makeKeyAndVisible()
        return window
    }
}

@MainActor
func waitFor(_ what: String, in window: UIWindow?, timeout: TimeInterval = 4, file: StaticString = #filePath, line: UInt = #line, _ condition: () -> Bool) async {
    let deadline = Date().addingTimeInterval(timeout)
    while !condition() {
        window?.layoutIfNeeded()
        guard Date() < deadline else { return XCTFail("timed out: \(what)", file: file, line: line) }
        try? await Task.sleepCompat(milliseconds: 20)
    }
}

extension UIView {
    /// Every shown view of a type, this one included.
    func shown<V: UIView>(_ type: V.Type) -> [V] {
        guard !isHidden else { return [] }
        return ((self as? V).map { [$0] } ?? []) + subviews.flatMap { $0.shown(type) }
    }

    func button(titled title: String) -> UIButton? {
        shown(UIButton.self).first {
            ($0.title(for: .normal) ?? $0.attributedTitle(for: .normal)?.string ?? $0.configuration?.title ?? "") == title
        }
    }

    func shows(_ text: String) -> Bool {
        shown(UILabel.self).contains { ($0.text ?? "").contains(text) }
    }
}

@MainActor
final class DouyinChannel1418Tests: XCTestCase {
    private let feedPath = "/api/v1/modes/douyin/feed"
    private var window: UIWindow?

    override func tearDown() async throws {
        window?.isHidden = true
        window = nil
        MockURLProtocol.reset()
    }

    func testReturningToGridAndLiveRestoresVisibleCardsAndDoesNotReload() async throws {
        let harness = try DouyinHarness()
        harness.stubChannels()
        harness.store.selectMode(.douyin)
        harness.store.selectChannel("follow", for: .douyin)
        let items = (1...60).map { #"{"id":"\#($0)","source":"douyin","title":"作品\#($0)","aspect":"9:16"}"# }
        MockURLProtocol.route(feedPath, 200, Data(#"{"items":[\#(items.joined(separator: ","))]}"#.utf8))
        let browse = BrowseViewController(store: harness.store, router: harness.router)
        window = harness.show(browse)
        func grid() -> UICollectionView? {
            browse.view.shown(UICollectionView.self).first { $0.contentSize.height > 1500 }
        }
        await waitFor("following grid", in: window) { grid() != nil }
        let list = try XCTUnwrap(grid())
        func visibleCard() throws -> (path: IndexPath, y: CGFloat) {
            list.layoutIfNeeded()
            let cell = try XCTUnwrap(list.visibleCells.min {
                abs($0.frame.midY - list.bounds.midY) < abs($1.frame.midY - list.bounds.midY)
            })
            return (try XCTUnwrap(list.indexPath(for: cell)), cell.convert(.zero, to: window).y)
        }
        list.contentOffset.y = 520
        let work = try visibleCard()
        XCTAssertTrue(browse.stepChannel(by: 1))
        await waitFor("followed live rooms", in: window) {
            MockURLProtocol.captured(path: self.feedPath).count == 2 && grid() != nil
        }
        list.contentOffset.y = 340
        let room = try visibleCard()
        let reads = MockURLProtocol.captured(path: feedPath).count
        XCTAssertEqual(browse.handleChannelTabTap(at: 0), .switched)
        browse.didReceiveMemoryWarning()
        let follow = browse.immersiveChannelBar.numberOfItems(inSection: 0) - 2
        XCTAssertEqual(browse.handleChannelTabTap(at: follow), .switched)
        browse.view.layoutIfNeeded()
        let restoredWork = try visibleCard()
        XCTAssertEqual(restoredWork.path, work.path)
        XCTAssertEqual(restoredWork.y, work.y, accuracy: 1)
        XCTAssertTrue(browse.stepChannel(by: 1))
        browse.view.layoutIfNeeded()
        let restoredRoom = try visibleCard()
        XCTAssertEqual(restoredRoom.path, room.path)
        XCTAssertEqual(restoredRoom.y, room.y, accuracy: 1)
        await waitFor("recommendation loaded", in: window) { MockURLProtocol.captured(path: self.feedPath).count > reads }
        XCTAssertEqual(MockURLProtocol.captured(path: feedPath).count, reads + 1)
    }

    func testVideoResumesAfterSwitchingThroughGridAndAnotherVideoChannel() async throws {
        let harness = try DouyinHarness()
        harness.stubChannels()
        harness.store.selectMode(.douyin)
        let clip = try await DouyinHarness.clip()
        defer { try? FileManager.default.removeItem(at: clip) }
        MockURLProtocol.route("/api/v1/play", 200, Data(#"{"sessionId":"s","source":"douyin","id":"b","streamUrl":"\#(clip.absoluteString)","streamType":"progressive","danmaku":{},"actions":{}}"#.utf8))
        let items = ["a", "b", "c"].map { #"{"id":"\#($0)","source":"douyin","title":"\#($0)","durationSec":60,"isVertical":true}"# }
        MockURLProtocol.route(feedPath, 200, Data(#"{"items":[\#(items.joined(separator: ","))]}"#.utf8))
        let browse = BrowseViewController(store: harness.store, router: harness.router)
        window = harness.show(browse)
        func feed() -> ShortFeedViewController? { browse.children.compactMap { $0 as? ShortFeedViewController }.first }
        func player() -> AVPlayer? {
            guard let feed = feed() else { return nil }
            return feed.view.shown(UIView.self).filter { feed.view.bounds.intersects($0.convert($0.bounds, to: feed.view)) }
                .compactMap { ($0.layer as? AVPlayerLayer)?.player }.first
        }
        await waitFor("first video", in: window) { player()?.currentItem != nil }
        try XCTUnwrap(feed()).scrollToPage(1, animated: false)
        await waitFor("second video", in: window) { player()?.currentItem?.status == .readyToPlay }
        let original = try XCTUnwrap(player())
        await original.seek(to: CMTime(seconds: 18, preferredTimescale: 600), toleranceBefore: .zero, toleranceAfter: .zero)
        XCTAssertEqual(original.currentTime().seconds, 18, accuracy: 0.5)
        harness.store.selectChannel("follow", for: .douyin)
        browse.syncWithStoreIfNeeded()
        await waitFor("hidden player released", in: window) { original.currentItem == nil }
        harness.store.selectChannel("app", for: .douyin)
        browse.syncWithStoreIfNeeded()
        await waitFor("app recommendations", in: window) { player()?.currentItem != nil }
        XCTAssertEqual(feed()?.currentPageIndex, 0)
        browse.handleChannelTabTap(at: 0)
        XCTAssertEqual(feed()?.currentPageIndex, 1)
        await waitFor("resumed second video", in: window) { (player()?.currentTime().seconds ?? 0) >= 17 }
    }
}

/// A 抖音 video in a 合集 offers its episodes beside the comments and plays on through them (#1389).
@MainActor
final class DouyinMix1389Tests: XCTestCase {
    private var window: UIWindow?

    override func tearDown() async throws {
        window?.isHidden = true
        window = nil
        MockURLProtocol.reset()
    }

    private func session(routes: String) async throws -> Data {
        let clip = try await DouyinHarness.clip()
        return Data(#"{"sessionId":"s","source":"douyin","id":"ep60","streamUrl":"\#(clip.absoluteString)","streamType":"progressive","danmaku":{},"actions":{},"routes":\#(routes)}"#.utf8)
    }

    /// The feed a, ep60, b with ep60 on screen and playing, and its comment panel open.
    private func openComments(_ harness: DouyinHarness) async throws -> (feed: ShortFeedViewController, sheet: CommentsSheetController) {
        MockURLProtocol.route("/api/v1/modes/douyin/comments", 200, Data(#"{"items":[],"total":0}"#.utf8))
        let feed = ShortFeedViewController(
            items: ["a", "ep60", "b"].map { harness.card($0) }, startIndex: 1, store: harness.store, router: harness.router
        )
        window = harness.show(feed)
        await waitFor("the video to play", in: window) { self.player(in: feed)?.currentItem != nil }
        let comment = try XCTUnwrap(onScreen(feed.view.shown(UIButton.self), of: feed).first { button in
            button.allTargets.contains { button.actions(forTarget: $0, forControlEvent: .touchUpInside)?.contains("didTapComment") == true }
        })
        comment.sendActions(for: .touchUpInside)
        let sheet = try XCTUnwrap(feed.presentedViewController as? CommentsSheetController)
        sheet.view.layoutIfNeeded()
        return (feed, sheet)
    }

    /// Those of `views` on the page shown, not a neighbour warmed beside it.
    private func onScreen<V: UIView>(_ views: [V], of feed: ShortFeedViewController) -> [V] {
        views.filter { feed.view.bounds.intersects($0.convert($0.bounds, to: feed.view)) }
    }

    private func player(in feed: ShortFeedViewController) -> AVPlayer? {
        onScreen(feed.view.shown(UIView.self), of: feed).compactMap { ($0.layer as? AVPlayerLayer)?.player }.first
    }

    func testVideoOutsideAMixHasNoMixTab() async throws {
        let harness = try DouyinHarness()
        MockURLProtocol.route("/api/v1/play", 200, try await session(routes: "[]"))
        let (_, sheet) = try await openComments(harness)
        XCTAssertNotNil(sheet.view.button(titled: "评论"))
        XCTAssertNil(sheet.view.button(titled: "合集"))
    }

    func testMixTabListsEpisodesAtTheOnePlayingAndPlaysOnFromThePick() async throws {
        let harness = try DouyinHarness()
        MockURLProtocol.route("/api/v1/play", 200, try await session(routes: #"[{"id":"mix:9","name":"长篇"}]"#))
        let items = (1...300).map { #"{"source":"douyin","id":"ep\#($0)","title":"故事 \#($0)","extra":{"mixEpisode":\#($0)}}"# }
        MockURLProtocol.route("/api/v1/modes/douyin/feed", 200, Data(#"{"items":[\#(items.joined(separator: ","))]}"#.utf8))
        let (feed, sheet) = try await openComments(harness)

        try XCTUnwrap(sheet.view.button(titled: "合集")).sendActions(for: .touchUpInside)
        await waitFor("the episode playing, marked", in: window) { sheet.view.shows("第60集 · 正在播放") }
        XCTAssertFalse(sheet.view.shows("第1集"), "the list opens at the episode playing")
        let request = try XCTUnwrap(MockURLProtocol.captured(path: "/api/v1/modes/douyin/feed").first?.request.url)
        XCTAssertEqual(URLComponents(url: request, resolvingAgainstBaseURL: false)?.queryItems?.first { $0.name == "channel" }?.value, "mix:9")

        let list = try XCTUnwrap(sheet.view.shown(UITableView.self).first)
        list.delegate?.tableView?(list, didSelectRowAt: IndexPath(row: 61, section: 0))
        await waitFor("the 合集 player", in: window) { feed.presentedViewController is ShortFeedViewController }
        let mix = try XCTUnwrap(feed.presentedViewController as? ShortFeedViewController)
        XCTAssertEqual(mix.currentPageIndex, 61)
        await waitFor("the picked episode to play", in: window) { self.player(in: mix)?.currentItem != nil }

        NotificationCenter.default.post(name: AVPlayerItem.didPlayToEndTimeNotification, object: player(in: mix)?.currentItem)
        XCTAssertEqual(mix.currentPageIndex, 62, "自动连播 goes on to the next episode")
        harness.store.settings.autoplayNext = false
        await waitFor("the next episode to play", in: window) { self.player(in: mix)?.currentItem != nil }
        NotificationCenter.default.post(name: AVPlayerItem.didPlayToEndTimeNotification, object: player(in: mix)?.currentItem)
        XCTAssertEqual(mix.currentPageIndex, 62, "with 自动连播 off the episode repeats")

        mix.dismiss(animated: false)
        await waitFor("the feed again", in: window) { feed.presentedViewController == nil }
        XCTAssertEqual(feed.currentPageIndex, 1, "back in the feed at the video left")
    }
}
