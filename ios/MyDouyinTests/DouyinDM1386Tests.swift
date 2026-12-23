import UIKit
import XCTest
@testable import MyDouyin

/// 抖音私信 on iOS: the way in, the inbox, a conversation and sending to it (#1386).
@MainActor
final class DouyinDM1386Tests: XCTestCase {
    private var window: UIWindow?
    private let inboxPath = "/api/v1/douyin/dms"
    private let threadPath = "/api/v1/douyin/dms/0:1:111:222"
    private let conversation = #"{"id":"0:1:111:222","name":"小明","lastText":"看这个","lastAt":1765764000000,"unread":2}"#

    override func tearDown() async throws {
        window?.isHidden = true
        window = nil
        DouyinDMPageController.pollSeconds = 60
        MockURLProtocol.reset()
    }

    private func thread(_ messages: String...) -> Data {
        Data(#"{"conversation":\#(conversation),"messages":[\#(messages.joined(separator: ","))]}"#.utf8)
    }

    private func reads(_ path: String) -> Int {
        MockURLProtocol.captured(path: path).filter { $0.request.httpMethod == "GET" }.count
    }

    private func open(_ harness: DouyinHarness) -> UINavigationController {
        let nav = UINavigationController(rootViewController: DouyinDMInboxViewController(store: harness.store, router: harness.router))
        window = harness.show(nav)
        return nav
    }

    func testSignedOutInboxAsksToSignIn() async throws {
        let harness = try DouyinHarness()
        MockURLProtocol.route(inboxPath, 401, Data(#"{"error":{"code":"need_login","message":"登录抖音后才能查看私信","action":"login"}}"#.utf8))
        let presenter = UIViewController()
        let nav = UINavigationController(rootViewController: presenter)
        window = harness.show(nav)
        harness.router.openDouyinDMs(from: presenter)
        await waitFor("the way to sign in", in: window) { nav.view.button(titled: "去登录") != nil }
        XCTAssertTrue(nav.view.shows("登录抖音后才能查看和发送私信"))
    }

    func testReadsAConversationAndSendsOnceKeepingTheWordsOnFailure() async throws {
        let harness = try DouyinHarness()
        MockURLProtocol.route(inboxPath, 200, Data(#"{"conversations":[\#(conversation)]}"#.utf8))
        let first = #"{"kind":"text","text":"在吗","at":1765763900000}"#
        let share = #"{"kind":"share","text":"看这个","at":1765764000000,"share":{"source":"douyin","id":"v42","title":"猫猫视频"}}"#
        MockURLProtocol.route(threadPath, 200, thread(first, share))
        let nav = open(harness)
        await waitFor("the conversation with its unread count", in: window) { nav.view.shows("小明") && nav.view.shows("2") }

        let inbox = try XCTUnwrap(nav.view.shown(UITableView.self).first)
        inbox.delegate?.tableView?(inbox, didSelectRowAt: IndexPath(row: 0, section: 0))
        await waitFor("its messages", in: window) { nav.view.shows("在吗") && nav.view.shows("猫猫视频") }

        let field = try XCTUnwrap(nav.view.shown(UITextField.self).first)
        let send = try XCTUnwrap(nav.view.button(titled: "发送"))
        XCTAssertFalse(send.isEnabled)
        field.text = "好的"
        field.sendActions(for: .editingChanged)
        MockURLProtocol.route(threadPath, 502, Data(#"{"error":{"code":"upstream","message":"私信发送受限"}}"#.utf8))
        send.sendActions(for: .touchUpInside)
        await waitFor("why it was not sent", in: window) { nav.view.shows("私信发送受限") }
        await waitFor("the button again", in: window) { send.isEnabled }
        XCTAssertEqual(field.text, "好的")

        MockURLProtocol.route(threadPath, 200, thread(first, share, #"{"kind":"text","mine":true,"text":"好的","at":1765764100000}"#))
        send.sendActions(for: .touchUpInside)
        await waitFor("the message sent", in: window) { nav.view.shows("好的") }
        XCTAssertEqual(field.text, "")
        let posts = MockURLProtocol.captured(path: threadPath).filter { $0.request.httpMethod == "POST" }
        XCTAssertEqual(posts.map { String(decoding: $0.body, as: UTF8.self) }, [#"{"text":"好的"}"#, #"{"text":"好的"}"#], "one request per tap")
    }

    func testReadsAgainOnlyWhileItsPageIsOnScreenAndInTheForeground() async throws {
        let harness = try DouyinHarness()
        DouyinDMPageController.pollSeconds = 0.1
        MockURLProtocol.route(inboxPath, 200, Data(#"{"conversations":[\#(conversation)]}"#.utf8))
        MockURLProtocol.route(threadPath, 200, thread())
        let nav = open(harness)
        await waitFor("reads while open", in: window) { self.reads(self.inboxPath) >= 3 }

        NotificationCenter.default.post(name: UIApplication.didEnterBackgroundNotification, object: nil)
        try await Task.sleepCompat(milliseconds: 100)
        let inBackground = reads(inboxPath)
        try await Task.sleepCompat(milliseconds: 500)
        XCTAssertEqual(reads(inboxPath), inBackground, "no reads in the background")
        NotificationCenter.default.post(name: UIApplication.willEnterForegroundNotification, object: nil)
        await waitFor("reads again in the foreground", in: window) { self.reads(self.inboxPath) > inBackground }

        nav.setViewControllers([UIViewController()], animated: false)
        await waitFor("the page to leave", in: window) { nav.view.shown(UITableView.self).isEmpty }
        try await Task.sleepCompat(milliseconds: 100)
        let left = reads(inboxPath)
        try await Task.sleepCompat(milliseconds: 500)
        XCTAssertEqual(reads(inboxPath), left, "no reads once the page is left")
    }

    func testDiscoverOffersDMsIn抖音() async throws {
        for sizeClass in [UIUserInterfaceSizeClass.compact, .regular] {
            let harness = try DouyinHarness()
            harness.stubChannels()
            harness.store.selectMode(.douyin)
            let shell = MainShellController(store: harness.store, router: harness.router, defaults: try XCTUnwrap(UserDefaults(suiteName: "DouyinHarness")))
            harness.router.shell = shell
            guard #available(iOS 17.0, *) else { throw XCTSkip("needs traitOverrides") }
            shell.traitOverrides.horizontalSizeClass = sizeClass
            window = harness.show(shell)
            if sizeClass == .regular {
                window?.frame = CGRect(x: 0, y: 0, width: 1024, height: 1366)
                window?.layoutIfNeeded()
            }
            let browse = try XCTUnwrap(shell.activeNavigationController.topViewController as? BrowseViewController)
            func entry(unread: Bool = false) -> UICollectionViewCell? {
                let labels = unread ? ["私信，2 条未读", "Messages, 2 unread"] : ["私信", "Messages"]
                return browse.view.shown(UICollectionViewCell.self).first { labels.contains($0.accessibilityLabel ?? "") && $0.bounds.width > 0 }
            }
            await waitFor("the entry in \(sizeClass.rawValue)", in: window) { entry() != nil }
            let strip = browse.immersiveChannelBar
            XCTAssertEqual(strip.indexPath(for: try XCTUnwrap(entry()))?.item, 1)
            XCTAssertEqual(reads(inboxPath), 0, "signed out, nothing to count")
            MockURLProtocol.route(inboxPath, 401, Data(#"{"error":{"code":"need_login","message":"登录抖音后才能查看私信","action":"login"}}"#.utf8))
            XCTAssertTrue(browse.stepChannel(by: 1))
            await waitFor("sign in on the inbox tab", in: window) { browse.view.button(titled: "去登录") != nil }
            XCTAssertTrue(shell.activeNavigationController.topViewController === browse)
            XCTAssertTrue(browse.stepChannel(by: -1))
            XCTAssertTrue(browse.isImmersiveChromeVisible)

            harness.store.selectMode(.bili)
            await waitFor("no entry in another mode", in: window) { entry() == nil }
            harness.store.selectMode(.douyin)
            await waitFor("the entry again", in: window) { entry() != nil }

            MockURLProtocol.route("/api/v1/modes", 200, Data(#"{"modes":[{"id":"douyin"},{"id":"bili"}]}"#.utf8))
            MockURLProtocol.route("/api/v1/auth/status", 200, Data(#"{"modes":{"douyin":{"signedIn":true}}}"#.utf8))
            let older = (1...30).map { #"{"id":"older\#($0)","name":"会话\#($0)"}"# }
            let conversations = ([conversation] + older).joined(separator: ",")
            MockURLProtocol.route(inboxPath, 200, Data(#"{"conversations":[\#(conversations)]}"#.utf8))
            await harness.store.refreshModeStatuses()
            await waitFor("the unread count", in: window) { entry(unread: true) != nil }
            let tab = try XCTUnwrap(entry(unread: true))
            DouyinDMPageController.pollSeconds = 0.1
            let index = try XCTUnwrap(strip.indexPath(for: tab))
            strip.delegate?.collectionView?(strip, didSelectItemAt: index)
            XCTAssertTrue(shell.activeNavigationController.topViewController === browse)
            XCTAssertEqual(reads(threadPath), 0)

            MockURLProtocol.route(threadPath, 200, thread(#"{"kind":"text","text":"在吗","at":1765763900000}"#))
            let nav = shell.activeNavigationController
            await waitFor("the conversation", in: window) { nav.view.shows("小明") }
            XCTAssertTrue(try XCTUnwrap(entry(unread: true)).accessibilityTraits.contains(.selected))
            let list = try XCTUnwrap(browse.view.shown(UITableView.self).first)
            list.layoutIfNeeded()
            list.contentOffset.y = 320
            XCTAssertTrue(browse.stepChannel(by: -1))
            let before = reads(inboxPath)
            try await Task.sleepCompat(milliseconds: 350)
            XCTAssertEqual(reads(inboxPath), before)
            DouyinDMPageController.pollSeconds = 60
            XCTAssertTrue(browse.stepChannel(by: 1))
            let inbox = try XCTUnwrap(browse.view.shown(UITableView.self).first)
            inbox.layoutIfNeeded()
            XCTAssertEqual(inbox.numberOfRows(inSection: 0), older.count + 1)
            XCTAssertEqual(inbox.contentOffset.y, 320, accuracy: 1)
            XCTAssertEqual(reads(threadPath), 0)
            guard inbox.numberOfRows(inSection: 0) > 0 else { return }
            XCTAssertEqual(browse.handleChannelTabTap(at: index.item, now: 1), .armedDoubleTap)
            XCTAssertEqual(browse.handleChannelTabTap(at: index.item, now: 1.2), .refreshed)
            XCTAssertEqual(inbox.contentOffset.y, -inbox.adjustedContentInset.top, accuracy: 1)
            inbox.delegate?.tableView?(inbox, didSelectRowAt: IndexPath(row: 0, section: 0))
            await waitFor("its messages", in: window) { nav.topViewController is DouyinDMThreadViewController && nav.view.shows("在吗") }
            try await Task.sleepCompat(milliseconds: 600) // the push settles
            let field = try XCTUnwrap(nav.topViewController?.view.shown(UITextField.self).first)
            let center = field.convert(CGPoint(x: field.bounds.midX, y: field.bounds.midY), to: window)
            let hit = try XCTUnwrap(window?.hitTest(center, with: nil))
            XCTAssertTrue(hit.isDescendant(of: field), "the field is under \(type(of: hit))")
            window?.isHidden = true
        }
    }
}
