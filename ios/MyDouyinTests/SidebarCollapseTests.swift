import XCTest
@testable import MyDouyin

/// The iPad sidebar folds away from its own header button and comes back from the content's
/// button; the fold survives a relaunch and gives the content the whole width (#1073).
@MainActor
final class SidebarCollapseTests: XCTestCase {

    private let windowSize = CGSize(width: 1024, height: 768)

    func testSidebarStartsExpandedBesideTheContent() {
        let shell = makeShell(sizeClass: .regular, defaults: makeDefaults())

        XCTAssertFalse(shell.isSidebarCollapsed)
        XCTAssertFalse(shell.showsSidebarRevealButton)
        XCTAssertEqual(contentFrame(of: shell).minX, MainShellController.sidebarWidth, accuracy: 0.5)
        XCTAssertEqual(contentFrame(of: shell).width, windowSize.width - MainShellController.sidebarWidth, accuracy: 0.5)
        XCTAssertNotNil(visibleControl(labeled: "隐藏侧边栏", in: shell.view))
        XCTAssertNil(visibleControl(labeled: "显示侧边栏", in: shell.view))
    }

    func testHeaderButtonFoldsTheSidebarAndTheContentTakesTheWholeWidth() throws {
        let defaults = makeDefaults()
        let shell = makeShell(sizeClass: .regular, defaults: defaults)

        try XCTUnwrap(visibleControl(labeled: "隐藏侧边栏", in: shell.view)).sendActions(for: .touchUpInside)
        settle(shell)

        XCTAssertTrue(shell.isSidebarCollapsed)
        XCTAssertTrue(defaults.bool(forKey: MainShellController.sidebarCollapsedKey))
        XCTAssertEqual(contentFrame(of: shell).minX, 0, accuracy: 0.5)
        XCTAssertEqual(contentFrame(of: shell).width, windowSize.width, accuracy: 0.5)
        XCTAssertNil(visibleControl(labeled: "隐藏侧边栏", in: shell.view), "the folded sidebar leaves the screen")
    }

    func testDiscoverTopRowBringsTheSidebarBack() throws {
        let defaults = makeDefaults()
        defaults.set(true, forKey: MainShellController.sidebarCollapsedKey)
        let shell = makeShell(sizeClass: .regular, defaults: defaults)

        let reveal = try XCTUnwrap(visibleControl(labeled: "显示侧边栏", in: shell.activeNavigationController.view))
        reveal.sendActions(for: .touchUpInside)
        settle(shell)

        XCTAssertFalse(shell.isSidebarCollapsed)
        XCTAssertFalse(defaults.bool(forKey: MainShellController.sidebarCollapsedKey))
        XCTAssertEqual(contentFrame(of: shell).width, windowSize.width - MainShellController.sidebarWidth, accuracy: 0.5)
        XCTAssertNil(visibleControl(labeled: "显示侧边栏", in: shell.activeNavigationController.view))
    }

    func testFoldIsRememberedAcrossLaunchesAndTabs() throws {
        let defaults = makeDefaults()
        makeShell(sizeClass: .regular, defaults: defaults).setSidebarCollapsed(true, animated: false)

        let relaunched = makeShell(sizeClass: .regular, defaults: defaults)
        XCTAssertTrue(relaunched.isSidebarCollapsed)
        XCTAssertEqual(contentFrame(of: relaunched).width, windowSize.width, accuracy: 0.5)

        relaunched.selectTab(.search)
        settle(relaunched)
        XCTAssertTrue(relaunched.isSidebarCollapsed, "switching tabs never brings the sidebar back")
        XCTAssertEqual(contentFrame(of: relaunched).width, windowSize.width, accuracy: 0.5)
        let item = try XCTUnwrap(relaunched.searchController?.navigationItem.leftBarButtonItems?.first)
        XCTAssertEqual(item.accessibilityLabel, "显示侧边栏")
    }

    func testCompactWidthKeepsTheTabBarWhateverWasFolded() {
        let defaults = makeDefaults()
        defaults.set(true, forKey: MainShellController.sidebarCollapsedKey)
        let shell = makeShell(sizeClass: .compact, defaults: defaults)

        XCTAssertFalse(shell.showsSidebarRevealButton)
        XCTAssertTrue(shell.children.contains { $0 is UITabBarController })
        XCTAssertNil(visibleControl(labeled: "显示侧边栏", in: shell.view))
        XCTAssertNil(shell.searchController?.navigationItem.leftBarButtonItems)
        XCTAssertEqual(contentFrame(of: shell).width, windowSize.width, accuracy: 0.5)
    }

    // MARK: - Discover's mode pill and search (#1342)

    /// The bottom tab bar has 发现 (tapped again, the mode deck) and 搜索, so Discover's top row
    /// leaves both to it, on a swipe feed (抖音) and on browse pages (B站, 直播) alike.
    func testDiscoverLeavesModeAndSearchToTheBottomTabBar() throws {
        for mode in [ModeID.douyin, .bili, .live] {
            let shell = makeShell(sizeClass: .compact, defaults: makeDefaults(), mode: mode)
            let discover = try XCTUnwrap(shell.activeNavigationController.topViewController as? BrowseViewController)
            XCTAssertNil(visibleControl(labeled: "搜索", in: discover.view), mode.rawValue)
            XCTAssertNil(visibleControl(labeled: "当前平台 \(mode.label)，点击切换", in: discover.view), mode.rawValue)
            let tabs: UICollectionView = discover.isImmersiveChromeVisible ? discover.immersiveChannelBar : discover.browseChannelBar
            let frame = tabs.convert(tabs.bounds, to: shell.view)
            XCTAssertLessThan(frame.minX, 40, "\(mode.rawValue): the tabs take the pill's place")

            shell.selectTab(.discover)
            settle(shell)
            XCTAssertNotNil(shell.presentedViewController, "\(mode.rawValue): 发现 tapped again opens the mode deck")
        }
    }

    func testDiscoverKeepsModeAndSearchWithoutABottomTabBar() throws {
        for mode in [ModeID.douyin, .bili, .live] {
            for collapsed in [false, true] {
                let defaults = makeDefaults()
                defaults.set(collapsed, forKey: MainShellController.sidebarCollapsedKey)
                let shell = makeShell(sizeClass: .regular, defaults: defaults, mode: mode)
                let discover = try XCTUnwrap(shell.activeNavigationController.topViewController as? BrowseViewController)
                XCTAssertNotNil(visibleControl(labeled: "搜索", in: discover.view), mode.rawValue)
                XCTAssertNotNil(visibleControl(labeled: "当前平台 \(mode.label)，点击切换", in: discover.view), mode.rawValue)
            }
        }
    }

    // MARK: - Helpers

    private func makeShell(sizeClass: UIUserInterfaceSizeClass, defaults: UserDefaults, mode: ModeID = .douyin) -> MainShellController {
        let store = AppStore(repository: MockMediaRepository.shared)
        store.attachCore(state: .unavailable, client: nil, repository: nil)
        store.selectMode(mode)
        let shell = MainShellController(store: store, router: AppRouter(store: store), defaults: defaults)
        if #available(iOS 17.0, *) {
            shell.traitOverrides.horizontalSizeClass = sizeClass
        }
        let window = UIWindow(frame: CGRect(origin: .zero, size: windowSize))
        window.rootViewController = shell
        window.makeKeyAndVisible()
        addTeardownBlock { @MainActor in
            window.isHidden = true
            window.rootViewController = nil
        }
        settle(shell)
        return shell
    }

    private func settle(_ shell: MainShellController) {
        shell.view.layoutIfNeeded()
        RunLoop.main.run(until: Date().addingTimeInterval(0.6))
        shell.view.layoutIfNeeded()
    }

    private func contentFrame(of shell: MainShellController) -> CGRect {
        let nav = shell.activeNavigationController.view!
        return nav.convert(nav.bounds, to: shell.view)
    }

    /// A control a user could see and tap: on screen and not hidden along its ancestry.
    private func visibleControl(labeled label: String, in root: UIView) -> UIControl? {
        guard !root.isHidden, root.alpha > 0.01 else { return nil }
        if let control = root as? UIControl, control.accessibilityLabel == label,
           let window = control.window,
           window.bounds.intersects(control.convert(control.bounds, to: window)) {
            return control
        }
        for subview in root.subviews {
            if let found = visibleControl(labeled: label, in: subview) { return found }
        }
        return nil
    }

    private func makeDefaults() -> UserDefaults {
        let suite = "SidebarCollapseTests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        defaults.removePersistentDomain(forName: suite)
        addTeardownBlock { defaults.removePersistentDomain(forName: suite) }
        return defaults
    }

    // MARK: - Compact Immersive Bottom Tab Bar (#1245)

    func testCompactImmersiveFeedShowsDarkBottomTabBarAboveOverlays() throws {
        let (shell, _) = makeCompactPhoneShell()
        let tabBar = try XCTUnwrap(compactTabBar(of: shell))

        XCTAssertFalse(tabBar.isHidden, "immersive Recommend feed keeps the bottom tab bar visible")
        XCTAssertGreaterThan(tabBar.alpha, 0.9)
        XCTAssertEqual(tabBar.overrideUserInterfaceStyle, .dark)
        XCTAssertEqual(tabBar.tintColor, .white)
        XCTAssertEqual(tabBar.items?.compactMap(\.title), ["发现", "搜索", "片库", "设置"])

        let tabBarFrame = tabBar.convert(tabBar.bounds, to: shell.view)
        let expectedFromBottom = shell.view.bounds.maxY - tabBarFrame.minY
        XCTAssertGreaterThan(expectedFromBottom, 40)
        XCTAssertEqual(shell.compactTabBarClearance, expectedFromBottom, accuracy: 2.0)

        let swipeVC = try XCTUnwrap(embeddedShortFeed(in: shell))
        XCTAssertEqual(swipeVC.bottomOverlayInset, shell.compactTabBarClearance, accuracy: 1.0)

        let collectionView = try XCTUnwrap(firstDescendant(ofType: UICollectionView.self, in: swipeVC.view))
        let cell = try XCTUnwrap(collectionView.visibleCells.first)
        XCTAssertEqual(cell.bounds.height, shell.view.bounds.height, accuracy: 1.0, "video canvas stays full-bleed behind the translucent tab bar")

        let scrubber = try XCTUnwrap(firstDescendant(ofType: UIView.self, in: cell.contentView) {
            String(describing: type(of: $0)) == "ShortFeedScrubberContainerView"
        })
        let scrubberFrame = scrubber.convert(scrubber.bounds, to: shell.view)
        XCTAssertLessThanOrEqual(scrubberFrame.maxY, tabBarFrame.minY + 1.0, "progress bar must sit above the bottom tab bar")
        XCTAssertGreaterThan(scrubberFrame.maxY, tabBarFrame.minY - 40.0, "progress bar must not double-count the tab bar height")

        // Every visible label in the overlay (author/caption/right-rail counts) must also clear the tab bar.
        let overlayLabels = allDescendants(ofType: UILabel.self, in: cell.contentView).filter { label in
            !label.isHidden && label.alpha > 0.01 && !(label.text ?? "").isEmpty && label.bounds.height > 0
        }
        XCTAssertFalse(overlayLabels.isEmpty, "expected visible caption/action labels on the feed cell")
        for label in overlayLabels {
            let labelFrame = label.convert(label.bounds, to: shell.view)
            XCTAssertLessThanOrEqual(labelFrame.maxY, tabBarFrame.minY, "overlay label '\(label.text ?? "")' overlaps the bottom tab bar")
        }
    }

    func testCompactImmersiveCleanScreenHidesAndRestoresBottomTabBar() throws {
        let (shell, _) = makeCompactPhoneShell()
        let tabBar = try XCTUnwrap(compactTabBar(of: shell))
        let swipeVC = try XCTUnwrap(embeddedShortFeed(in: shell))

        XCTAssertFalse(tabBar.isHidden)
        XCTAssertGreaterThan(shell.compactTabBarClearance, 40)

        swipeVC.setCleanScreen(true, showToast: false)
        settle(shell)

        XCTAssertTrue(tabBar.isHidden || tabBar.alpha < 0.01, "clean screen hides the bottom tab bar")
        XCTAssertEqual(shell.compactTabBarClearance, 0, accuracy: 0.5)
        XCTAssertEqual(swipeVC.bottomOverlayInset, 0, accuracy: 0.5)

        swipeVC.setCleanScreen(false, showToast: false)
        settle(shell)

        XCTAssertFalse(tabBar.isHidden, "exiting clean screen restores the bottom tab bar")
        XCTAssertGreaterThan(tabBar.alpha, 0.9)
        XCTAssertEqual(tabBar.overrideUserInterfaceStyle, .dark)
        XCTAssertGreaterThan(shell.compactTabBarClearance, 40)
        XCTAssertEqual(swipeVC.bottomOverlayInset, shell.compactTabBarClearance, accuracy: 1.0)
    }

    func testCompactImmersivePushedDetailHidesTabBarAndPopRestoresIt() throws {
        let (shell, _) = makeCompactPhoneShell()
        let tabBar = try XCTUnwrap(compactTabBar(of: shell))

        XCTAssertFalse(tabBar.isHidden)

        let detail = UIViewController()
        detail.hidesBottomBarWhenPushed = true
        shell.activeNavigationController.pushViewController(detail, animated: false)
        settle(shell)

        XCTAssertTrue(tabBar.isHidden || tabBar.alpha < 0.01, "pushed detail with hidesBottomBarWhenPushed hides the tab bar")

        shell.activeNavigationController.popViewController(animated: false)
        settle(shell)

        XCTAssertFalse(tabBar.isHidden, "popping back to Recommend restores the bottom tab bar")
        XCTAssertGreaterThan(tabBar.alpha, 0.9)
        XCTAssertEqual(tabBar.overrideUserInterfaceStyle, .dark)
        XCTAssertEqual(tabBar.tintColor, .white)
    }

    func testCompactImmersiveTabSwitchUpdatesStyleAndYieldsToUnifiedAudioDock() throws {
        let (shell, store) = makeCompactPhoneShell()
        let tabBar = try XCTUnwrap(compactTabBar(of: shell))

        XCTAssertFalse(tabBar.isHidden)
        XCTAssertEqual(tabBar.overrideUserInterfaceStyle, .dark)

        shell.selectTab(.search)
        settle(shell)

        XCTAssertFalse(tabBar.isHidden)
        XCTAssertEqual(tabBar.overrideUserInterfaceStyle, .unspecified)

        let audioCard = try XCTUnwrap(
            MockMediaRepository.shared.feed(mode: .ximalaya, channelId: "recommend", filterChip: nil).gridItems.first
        )
        store.startAudio(from: audioCard)
        addTeardownBlock { @MainActor in store.dismissAudio() }
        settle(shell)

        XCTAssertTrue(tabBar.isHidden || tabBar.alpha < 0.01, "unified bottom audio dock replaces the native tab bar on non-immersive tabs")

        shell.selectTab(.discover)
        settle(shell)

        XCTAssertFalse(tabBar.isHidden, "returning to immersive Recommend restores the dark bottom tab bar")
        XCTAssertEqual(tabBar.overrideUserInterfaceStyle, .dark)
    }

    private func makeCompactPhoneShell() -> (MainShellController, AppStore) {
        let defaults = makeDefaults()
        let store = AppStore(repository: MockMediaRepository.shared)
        store.attachCore(state: .unavailable, client: nil, repository: nil)
        let shell = MainShellController(store: store, router: AppRouter(store: store), defaults: defaults)
        if #available(iOS 17.0, *) {
            shell.traitOverrides.horizontalSizeClass = .compact
        }
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 393, height: 852))
        window.rootViewController = shell
        window.makeKeyAndVisible()
        addTeardownBlock { @MainActor in
            window.isHidden = true
            window.rootViewController = nil
        }
        settle(shell)
        return (shell, store)
    }

    private func compactTabBar(of shell: MainShellController) -> UITabBar? {
        (shell.children.first { $0 is UITabBarController } as? UITabBarController)?.tabBar
    }

    private func embeddedShortFeed(in root: UIViewController) -> ShortFeedViewController? {
        if let feed = root as? ShortFeedViewController { return feed }
        for child in root.children {
            if let found = embeddedShortFeed(in: child) { return found }
        }
        return nil
    }

    private func firstDescendant<T: UIView>(ofType type: T.Type, in root: UIView, where predicate: (T) -> Bool = { _ in true }) -> T? {
        if let match = root as? T, predicate(match) { return match }
        for subview in root.subviews {
            if let found = firstDescendant(ofType: type, in: subview, where: predicate) { return found }
        }
        return nil
    }

    private func allDescendants<T: UIView>(ofType type: T.Type, in root: UIView) -> [T] {
        var result: [T] = []
        if let match = root as? T { result.append(match) }
        for subview in root.subviews {
            result.append(contentsOf: allDescendants(ofType: type, in: subview))
        }
        return result
    }
}
