import XCTest
@testable import MyDouyin

/// #1571: an answer opened by itself swipes on to the others of its question, and back.
@MainActor
final class ZhihuAnswerSwipeTests: XCTestCase {

    private final class StubPan: UIPanGestureRecognizer {
        var stubState = UIGestureRecognizer.State.changed
        var moved = CGPoint.zero
        var speed = CGPoint.zero
        var at = CGPoint(x: 200, y: 400)
        override var state: UIGestureRecognizer.State {
            get { stubState }
            set { stubState = newValue }
        }
        override func translation(in view: UIView?) -> CGPoint { moved }
        override func velocity(in view: UIView?) -> CGPoint { speed }
        override func location(in view: UIView?) -> CGPoint { at }
    }

    override func setUp() {
        super.setUp()
        MockURLProtocol.reset()
    }

    private func detail(_ id: String, author: String, comments: Int, episodes: [(String, String)]) -> Data {
        let eps = episodes.enumerated().map { ["index": $0.offset, "id": "\($0.element.0)|\($0.element.0)", "title": $0.element.1] as [String: Any] }
        let body: [String: Any] = [
            "card": [
                "source": "zhihu", "id": id, "title": "同一个问题", "author": author, "authorId": "token-\(author)",
                "extra": ["contentKind": id.hasPrefix("question:") ? "question" : "answer", "workId": "question:9", "commentCount": comments],
            ],
            "routes": [["id": "auto", "name": "默认排序", "episodes": eps]],
        ]
        return try! JSONSerialization.data(withJSONObject: body)
    }

    private func routeChapter(_ id: String, _ text: String, delay: TimeInterval = 0) {
        let body: [String: Any] = ["bookId": "question:9", "itemId": id, "title": "", "index": 0, "total": 1, "paragraphs": [text]]
        MockURLProtocol.route("/api/v1/modes/zhihu/chapter", 200, try! JSONSerialization.data(withJSONObject: body))
        MockURLProtocol.delay("/api/v1/modes/zhihu/chapter", delay)
    }

    private func makeClient() throws -> CoreClient {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [MockURLProtocol.self]
        return try CoreClient(
            endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1:43210", token: "test-token"),
            configuration: configuration
        )
    }

    private func labels(in view: UIView) -> [String] {
        if view.isHidden { return [] }
        return ((view as? UILabel)?.text.map { [$0] } ?? []) + view.subviews.flatMap { labels(in: $0) }
    }

    private func wait(_ what: String, _ done: () -> Bool) async throws {
        for _ in 0..<100 where !done() { try await Task.sleepCompat(milliseconds: 30) }
        XCTAssertTrue(done(), what)
    }

    func testSwipingGoesThroughTheQuestionsAnswers() async throws {
        let client = try makeClient()
        let store = AppStore(repository: MockMediaRepository.shared)
        store.attachCore(state: .stopped, client: client, repository: CoreMediaRepository(client: client))
        let path = "/api/v1/modes/zhihu/detail"
        MockURLProtocol.route("\(path)?id=answer:101", 200, detail("answer:101", author: "甲", comments: 500, episodes: [("answer:101", "甲 · 9 赞同")]))
        MockURLProtocol.route("\(path)?id=answer:102", 200, detail("answer:102", author: "乙", comments: 3, episodes: [("answer:102", "乙")]))
        MockURLProtocol.route("\(path)?id=question:9", 200, detail("question:9", author: "", comments: 0, episodes: [
            ("answer:102", "乙 · 5 赞同"), ("answer:101", "甲 · 9 赞同"),
        ]))
        routeChapter("answer:101", "甲的正文")

        let card = MediaCard(
            id: "answer:101", source: ModeID(rawValue: "zhihu"), title: "同一个问题", subtitle: "", author: "甲", authorId: "",
            aspect: .landscape, badge: "", categoryTag: "", score: "", durationSec: 0, progressSec: 0, episode: 0, totalEpisodes: 0,
            isLive: false, isVertical: false, viewerCountText: "", likeCountText: "", commentCountText: "", publishedText: "",
            artworkMood: .slateCobalt, artworkMonogram: "知", coverURL: nil, extra: ["workId": .string("question:9")]
        )
        let vc = ZhihuArticleViewController(card: card, store: store, router: AppRouter(store: store))
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 390, height: 844))
        window.rootViewController = UINavigationController(rootViewController: vc)
        window.makeKeyAndVisible()
        defer { window.isHidden = true }

        try await wait("the other answer joins the one opened") { labels(in: vc.view).contains("第 1 / 2 个回答") }
        XCTAssertTrue(labels(in: vc.view).contains("甲的正文"))

        let pan = StubPan()
        // A swipe to the right goes back from the first answer; one that is mostly down scrolls.
        pan.speed = CGPoint(x: 600, y: 0)
        XCTAssertNil(vc.answerStep(for: pan))
        pan.speed = CGPoint(x: -300, y: 600)
        XCTAssertNil(vc.answerStep(for: pan))
        pan.speed = CGPoint(x: -600, y: 20)
        XCTAssertEqual(vc.answerStep(for: pan), 1)

        // Stopping short changes nothing.
        pan.moved = CGPoint(x: -60, y: 0)
        pan.speed = .zero
        pan.stubState = .ended
        vc.handleAnswerPan(pan)
        try await Task.sleepCompat(milliseconds: 400)
        XCTAssertTrue(labels(in: vc.view).contains("甲的正文"))

        routeChapter("answer:102", "乙的正文", delay: 0.6)
        pan.moved = CGPoint(x: -200, y: 0)
        vc.handleAnswerPan(pan)
        try await wait("on to the second") { labels(in: vc.view).contains("第 2 / 2 个回答") }
        XCTAssertFalse(labels(in: vc.view).contains("甲的正文"), "the first answer's text stands in for the second's")
        XCTAssertTrue(labels(in: vc.view).contains("乙"), "the second's author, from the list")
        try await wait("the second's text and counts") {
            let shown = labels(in: vc.view)
            return shown.contains("乙的正文") && shown.contains("3") && !shown.contains("500")
        }
        let asked = MockURLProtocol.captured(path: "/api/v1/modes/zhihu/chapter").last?.request.url?.query ?? ""
        XCTAssertTrue(asked.removingPercentEncoding?.contains("question:9") == true, "read from the question: \(asked)")

        pan.speed = CGPoint(x: 600, y: 0)
        XCTAssertEqual(vc.answerStep(for: pan), -1)
        pan.at = CGPoint(x: 210, y: 400) // began at x = 10, the edge that goes back
        pan.moved = CGPoint(x: 200, y: 0)
        XCTAssertNil(vc.answerStep(for: pan))

        routeChapter("answer:101", "甲的正文")
        vc.handleAnswerPan(pan)
        try await wait("back to the first") {
            let shown = labels(in: vc.view)
            return shown.contains("甲的正文") && shown.contains("第 1 / 2 个回答") && shown.contains("500")
        }
    }
}
