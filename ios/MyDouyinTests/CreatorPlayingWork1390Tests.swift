import UIKit
import XCTest
@testable import MyDouyin

/// From the video playing, its author's page opens at that video (#1390).
@MainActor
final class CreatorPlayingWork1390Tests: XCTestCase {
    private var window: UIWindow?
    private let path = "/api/v1/modes/douyin/feed"

    override func tearDown() async throws {
        window?.isHidden = true
        window = nil
        MockURLProtocol.reset()
    }

    /// A page of the works numbered `range`, the lower the newer, each with a thousand likes more than its number.
    private func page(_ range: ClosedRange<Int>, next: String = "", prev: String = "", hero: Bool = false) -> Data {
        let items = range.map { #"{"source":"douyin","id":"p\#($0)","title":"作品 \#($0)","author":"作者","authorId":"sec-u1","aspect":"9:16","extra":{"likes":\#($0 + 1000)}}"# }
        let heroJSON = hero ? #""hero":{"source":"douyin","id":"user:sec-u1","title":"作者","author":"作者"},"# : ""
        return Data(#"{\#(heroJSON)"items":[\#(items.joined(separator: ","))],"nextCursor":"\#(next)","hasMore":\#(!next.isEmpty),"prevCursor":"\#(prev)"}"#.utf8)
    }

    private func requests() -> [[String: String]] {
        MockURLProtocol.captured(path: path).map { capture in
            let items = URLComponents(url: capture.request.url!, resolvingAgainstBaseURL: false)?.queryItems ?? []
            return Dictionary(items.map { ($0.name, $0.value ?? "") }, uniquingKeysWith: { $1 })
        }
    }

    /// Swipes left on p500 in a feed and waits for its author's works.
    private func openCreator(_ harness: DouyinHarness) async throws -> (page: CreatorProfileViewController, grid: UICollectionView) {
        let feed = ShortFeedViewController(items: [harness.card("p500")], store: harness.store, router: harness.router)
        let nav = UINavigationController(rootViewController: feed)
        window = harness.show(nav)
        window?.layoutIfNeeded()
        feed.performHorizontalSwipe(startX: 350, translationX: -120, velocityX: -900)
        let creator = try XCTUnwrap(nav.topViewController as? CreatorProfileViewController)
        await waitFor("the works", in: window) { (creator.view.shown(UICollectionView.self).first?.numberOfItems(inSection: 1) ?? 0) > 0 }
        return (creator, try XCTUnwrap(creator.view.shown(UICollectionView.self).first))
    }

    /// Where on screen work `number` is, told by its likes; nil when it is not.
    private func y(of number: Int, in grid: UICollectionView) -> CGFloat? {
        grid.visibleCells.first { $0.shows("\(number + 1000)") }.map { $0.convert($0.bounds, to: nil).midY }
    }

    func testOpensAtTheVideoWithNewerWorksAboveAndOlderBelow() async throws {
        let harness = try DouyinHarness()
        MockURLProtocol.route(path, 200, page(500...517, next: "older", prev: "newer", hero: true))
        MockURLProtocol.route(path + "?cursor=newer", 200, page(488...499, prev: "newer2"))
        let (creator, grid) = try await openCreator(harness)
        XCTAssertEqual(requests().first?["filter"], "at=p500")

        await waitFor("the newer works", in: window) { grid.numberOfItems(inSection: 1) == 30 }
        await waitFor("works on both sides", in: window) { self.y(of: 497, in: grid) != nil && self.y(of: 503, in: grid) != nil }
        XCTAssertEqual(y(of: 500, in: grid) ?? -1, 422, accuracy: 60, "the video is mid-screen")
        XCTAssertEqual(grid.visibleCells.filter { $0.shows("正在看") }.map { $0.shows("1500") }, [true], "it alone is marked")
        XCTAssertEqual(requests().filter { $0["cursor"] == "newer2" }.count, 0, "the next batch waits for a scroll")

        grid.setContentOffset(CGPoint(x: 0, y: 200), animated: false)
        await waitFor("the way to the newest", in: window) { creator.view.button(titled: "看最新") != nil }
        MockURLProtocol.route(path, 200, page(0...17, next: "p18", hero: true))
        creator.view.button(titled: "看最新")?.sendActions(for: .touchUpInside)
        await waitFor("the newest works", in: window) { self.y(of: 0, in: grid) != nil }
        XCTAssertNil(requests().last?["filter"].flatMap { $0.isEmpty ? nil : $0 })
        XCTAssertNil(creator.view.button(titled: "看最新"))
    }

    func testNewerWorksDoNotMoveWhatTheReaderScrolledTo() async throws {
        let harness = try DouyinHarness()
        MockURLProtocol.route(path, 200, page(500...529, next: "older", prev: "newer", hero: true))
        MockURLProtocol.route(path + "?cursor=newer", 200, page(490...499))
        MockURLProtocol.delay(path + "?cursor=newer", 0.6)
        let (_, grid) = try await openCreator(harness)

        grid.delegate?.scrollViewWillBeginDragging?(grid)
        grid.scrollToItem(at: IndexPath(item: 15, section: 1), at: .centeredVertically, animated: false)
        grid.layoutIfNeeded()
        let before = try XCTUnwrap(y(of: 515, in: grid))
        XCTAssertEqual(grid.numberOfItems(inSection: 1), 30)
        await waitFor("the newer works", in: window) { grid.numberOfItems(inSection: 1) == 40 }
        window?.layoutIfNeeded()
        // Ten more works move the grid's columns by one; the row stays within one row of where it was.
        XCTAssertEqual(y(of: 515, in: grid) ?? -1, before, accuracy: 175)
    }

    func testAVideoNotAmongTheWorksShowsTheNewest() async throws {
        let harness = try DouyinHarness()
        MockURLProtocol.route(path, 200, page(0...17, next: "older", hero: true))
        let (creator, grid) = try await openCreator(harness)
        await waitFor("the newest works", in: window) { self.y(of: 0, in: grid) != nil }
        XCTAssertFalse(creator.view.shows("正在看"))
        XCTAssertEqual(grid.contentOffset.y, 0, accuracy: 1, "the page starts at its top")
    }

    /// The profile came and the works did not: that is no author without works, as a visitor was told.
    func testWorksThatDidNotComeSayWhyAndLoadAgain() async throws {
        let harness = try DouyinHarness()
        MockURLProtocol.route(path, 200, Data(#"{"hero":{"source":"douyin","id":"user:sec-u1","title":"作者","extra":{"works":2}},"items":[],"itemsError":{"code":"upstream","message":"抖音网页还没准备好，请稍后重试","action":"retry"}}"#.utf8))
        let creator = CreatorProfileViewController(authorId: "sec-u1", initialName: "作者", source: .douyin, store: harness.store, router: harness.router)
        window = harness.show(UINavigationController(rootViewController: creator))
        await waitFor("the reason", in: window) { creator.view.shows("抖音网页还没准备好") }
        XCTAssertFalse(creator.view.shows("暂无公开作品"))

        MockURLProtocol.route(path, 200, page(0...1, hero: true))
        try XCTUnwrap(creator.view.button(titled: "重新加载")).sendActions(for: .touchUpInside)
        await waitFor("the works", in: window) { creator.view.shown(UICollectionView.self).first?.numberOfItems(inSection: 1) == 2 }
        XCTAssertNil(creator.view.button(titled: "重新加载"))

        // 抖音 keeps an author's recent works from a visitor.
        MockURLProtocol.route(path, 200, Data(#"{"hero":{"source":"douyin","id":"user:sec-u3","title":"作者","extra":{"works":2}},"items":[],"itemsError":{"code":"need_login","message":"登录后可以看全部","action":"login"}}"#.utf8))
        let kept = CreatorProfileViewController(authorId: "sec-u3", initialName: "作者", source: .douyin, store: harness.store, router: harness.router)
        creator.navigationController?.pushViewController(kept, animated: false)
        await waitFor("the login", in: window) { kept.view.shows("登录后可以看全部") && kept.view.button(titled: "去登录") != nil }
        XCTAssertFalse(kept.view.shows("暂无公开作品"))

        MockURLProtocol.route(path, 200, Data(#"{"hero":{"source":"douyin","id":"user:sec-u2","title":"作者"},"items":[]}"#.utf8))
        let none = CreatorProfileViewController(authorId: "sec-u2", initialName: "作者", source: .douyin, store: harness.store, router: harness.router)
        creator.navigationController?.pushViewController(none, animated: false)
        await waitFor("an author without works", in: window) { none.view.shows("暂无公开作品") }
    }

    /// 抖音 refuses a visitor the works after the first page: the reason shows, and the page is asked for
    /// again when the reader scrolls, not over and over (#1459).
    func testARefusedOlderPageWaitsForTheReader() async throws {
        let harness = try DouyinHarness()
        MockURLProtocol.route(path, 200, page(500...517, next: "older", hero: true))
        MockURLProtocol.route(path + "?cursor=older", 401, Data(#"{"error":{"code":"need_login","message":"登录抖音后可以看全部","action":"login"}}"#.utf8))
        let (_, grid) = try await openCreator(harness)
        func asked() -> Int { requests().filter { $0["cursor"] == "older" }.count }
        func scroll(to item: Int) {
            grid.scrollToItem(at: IndexPath(item: item, section: 1), at: .centeredVertically, animated: false)
            grid.layoutIfNeeded()
        }

        scroll(to: 17)
        await waitFor("the refusal", in: window) { asked() > 0 }
        try await Task.sleep(nanoseconds: 800_000_000)
        XCTAssertEqual(asked(), 1, "not asked again by itself")
        scroll(to: 0)
        await waitFor("the reason", in: window) { grid.shows("登录抖音后可以看全部") }

        MockURLProtocol.route(path + "?cursor=older", 200, page(518...529))
        grid.delegate?.scrollViewWillBeginDragging?(grid)
        scroll(to: 17)
        await waitFor("the older works", in: window) { grid.numberOfItems(inSection: 1) == 30 }
    }
}
