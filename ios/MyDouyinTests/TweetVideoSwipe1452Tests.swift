import UIKit
import XCTest
@testable import MyDouyin

/// 推特's 刷视频 tab: its videos in the swipe player, page after page (#1452).
@MainActor
final class TweetVideoSwipe1452Tests: XCTestCase {
    private let feedPath = "/api/v1/modes/twitter/feed"
    private var window: UIWindow?

    override func setUp() async throws {
        ModeRegistry.shared.update(plugins: [
            CoreModeInfo(
                id: .twitter, name: "MyTwitter", label: "推特", group: "video_community", ready: true,
                capabilities: ["home", "catalog", "detail", "comments", "interact", "cookie_auth"], isPlugin: true, layout: "timeline"
            ),
        ]) { _ in nil }
    }

    override func tearDown() async throws {
        window?.isHidden = true
        window = nil
        ModeRegistry.shared.reset()
        MockURLProtocol.reset()
    }

    private func tweet(_ id: String, video: Bool, aspect: Double = 1.78) -> String {
        """
        {"source":"twitter","id":"\(id)","title":"标题 \(id)…","subtitle":"0:42","author":"作者","authorId":"someone",
         "aspect":"9:16","isVertical":true,"badge":"0:42",
         "extra":{"contentKind":"\(video ? "" : "gallery")"\(video ? ",\"playable\":true" : ""),"posterAspect":\(aspect),
         "authorHandle":"@someone","fullText":"推文 \(id) 的完整正文","liked":true,"following":true,
         "likeCount":97,"commentCount":6,"repostCount":19,"collectCount":14}}
        """
    }

    private func page(_ cursor: String, next: String?, _ tweets: [String]) {
        let more = next.map { #","nextCursor":"\#($0)","hasMore":true"# } ?? ""
        MockURLProtocol.route("\(feedPath)?cursor=\(cursor)", 200, Data(#"{"items":[\#(tweets.joined(separator: ","))]\#(more)}"#.utf8))
    }

    /// 推特 opened on 主页, as a user finds it.
    private func openTwitter() async throws -> (BrowseViewController, AppStore) {
        let harness = try DouyinHarness()
        MockURLProtocol.route("/api/v1/modes/twitter/channels", 200, Data("""
        {"channels":[{"id":"home","title":"主页","kind":"grid"},{"id":"explore","title":"探索","kind":"grid"},
                     {"id":"video","title":"视频","kind":"short_feed"}]}
        """.utf8))
        page("", next: nil, [tweet("home", video: false)])
        harness.store.selectMode(.twitter)
        let browse = BrowseViewController(store: harness.store, router: harness.router)
        window = harness.show(browse)
        await waitFor("tabs", in: window) { harness.store.channels(for: .twitter).count == 3 && browse.view.shows("推文 home") }
        return (browse, harness.store)
    }

    private func pages(of browse: BrowseViewController) -> UICollectionView? {
        browse.children.compactMap { $0 as? ShortFeedViewController }.first?.view.shown(UICollectionView.self).first
    }

    func testTheTabSwipesTheVideosOfMixedPagesAndLoadsOn() async throws {
        let (browse, store) = try await openTwitter()
        XCTAssertEqual(store.channels(for: .twitter).map(\.title), ["主页", "探索", "刷视频"])

        page("", next: "2", [tweet("photo", video: false), tweet("v1", video: true)])
        page("2", next: "3", [tweet("photo2", video: false)])
        page("3", next: nil, [tweet("v1", video: true), tweet("v2", video: true, aspect: 0.56), tweet("photo3", video: false)])
        XCTAssertEqual(browse.handleChannelTabTap(at: 2), .switched)
        await waitFor("the video of the third page", in: window) { self.pages(of: browse)?.numberOfItems(inSection: 0) == 2 }

        let feed = try XCTUnwrap(browse.children.compactMap { $0 as? ShortFeedViewController }.first)
        XCTAssertTrue(browse.isImmersiveChromeVisible)
        XCTAssertEqual(feed.currentVideoPosition?.id, "v1")
        await waitFor("the first video", in: window) { feed.view.shows("推文 v1 的完整正文") }
        for text in ["97", "6", "14", "19"] {
            XCTAssertTrue(feed.view.shows(text), text)
        }
        XCTAssertFalse(feed.view.shows("标题 v1"), "the cut title gives way to the whole post")

        feed.scrollToPage(1, animated: false)
        XCTAssertEqual(feed.currentVideoPosition?.id, "v2")
        XCTAssertEqual(feed.performHorizontalSwipe(startX: 370, translationX: -20, velocityX: -100), .creatorProfile)
    }

    func testTheTabSaysWhenThereAreNoVideosAndTriesAgain() async throws {
        let (browse, _) = try await openTwitter()
        for number in 1...9 {
            page(number == 1 ? "" : "\(number)", next: "\(number + 1)", [tweet("p\(number)", video: false)])
        }
        let before = MockURLProtocol.captured(path: feedPath).count
        browse.handleChannelTabTap(at: 2)
        await waitFor("the empty tab", in: window) { browse.view.shows("暂时没有刷到视频推文") }
        XCTAssertNil(pages(of: browse))
        XCTAssertEqual(MockURLProtocol.captured(path: feedPath).count - before, 6, "it gives up after five more pages")

        page("", next: nil, [tweet("v1", video: true)])
        try XCTUnwrap(browse.view.button(titled: "刷新")).sendActions(for: .touchUpInside)
        await waitFor("the video", in: window) { self.pages(of: browse)?.numberOfItems(inSection: 0) == 1 }
    }

    func testSharingATweetVideoSendsItsTextAndLink() {
        let card = MediaCard(
            id: "42", source: .twitter, title: "标题…", subtitle: "", author: "作者", authorId: "someone", aspect: .vertical,
            badge: "", categoryTag: "", score: "", durationSec: 0, progressSec: 0, episode: 0, totalEpisodes: 0, isLive: false,
            isVertical: true, viewerCountText: "", likeCountText: "", commentCountText: "", publishedText: "",
            artworkMood: .slateCobalt, artworkMonogram: "T", coverURL: nil, extra: ["fullText": .string("正文")]
        )
        let items = XTimelinePostModel(card: card).shareItems(id: card.id)
        XCTAssertEqual(items.first as? String, "正文")
        XCTAssertEqual(items.last as? URL, URL(string: "https://x.com/someone/status/42"))
    }
}
