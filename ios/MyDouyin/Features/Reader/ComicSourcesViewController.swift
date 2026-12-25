import UIKit
import WebKit

/// Per-source network routing mode matching `comic.SourceMeta.NetworkMode`.
enum ComicNetworkRouteMode: String, CaseIterable, Sendable {
    case global
    case direct
    case custom

    init(rawOrEmpty: String) {
        switch rawOrEmpty.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "direct": self = .direct
        case "custom": self = .custom
        default: self = .global
        }
    }

    var label: String {
        switch self {
        case .global: return "跟随全局"
        case .direct: return "直连"
        case .custom: return "自定义代理"
        }
    }
}

/// Pure helpers for comic WebView cookie filtering and CAPTCHA data-URL decoding.
enum ComicWebAuthHelper {
    private static let multiPartPublicSuffixes: Set<String> = [
        "co.jp", "ne.jp", "or.jp", "co.uk", "org.uk", "ac.uk",
        "com.tw", "org.tw", "net.tw", "com.cn", "net.cn", "org.cn",
        "com.hk", "com.sg", "co.kr", "com.au", "co.nz",
    ]

    /// Extracts the registrable root domain for a host so sibling subdomains (e.g. CDN / www)
    /// share Cloudflare clearance and login cookies.
    static func rootDomain(for rawHost: String) -> String {
        var host = rawHost.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        while host.hasPrefix(".") { host.removeFirst() }
        while host.hasSuffix(".") { host.removeLast() }
        guard !host.isEmpty else { return "" }
        if host.contains(":") { return host } // IPv6
        let labels = host.split(separator: ".").map(String.init)
        guard labels.count >= 2 else { return host }
        if labels.allSatisfy({ $0.allSatisfy(\.isASCII) && $0.allSatisfy(\.isNumber) }) {
            return host // IPv4
        }
        if labels.count >= 3 {
            let tail2 = labels.suffix(2).joined(separator: ".")
            if multiPartPublicSuffixes.contains(tail2) {
                return labels.suffix(3).joined(separator: ".")
            }
        }
        return labels.suffix(2).joined(separator: ".")
    }

    /// Filters cookies belonging to `pageURL`'s host, registrable root domain, or its subdomains,
    /// dropping expired cookies and deduplicating by name (preferring exact host matches).
    static func filterAndFormatCookies(_ cookies: [HTTPCookie], for pageURL: URL?, now: Date = Date()) -> (header: String, count: Int) {
        guard let rawHost = pageURL?.host?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
              !rawHost.isEmpty else {
            return ("", 0)
        }
        let host = rawHost.hasSuffix(".") ? String(rawHost.dropLast()) : rawHost
        let root = rootDomain(for: host)

        var chosenByName: [String: (cookie: HTTPCookie, exactHost: Bool)] = [:]
        var order: [String] = []

        for cookie in cookies {
            let name = cookie.name.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !name.isEmpty else { continue }
            if let expires = cookie.expiresDate, expires <= now { continue }

            let domain = WebLoginSite.normalized(cookie.domain)
            guard !domain.isEmpty else { continue }
            let matches = domain == host
                || (!root.isEmpty && (domain == root || domain.hasSuffix("." + root)))
                || host.hasSuffix("." + domain)
            guard matches else { continue }

            let isExactHost = (domain == host)
            if let existing = chosenByName[name] {
                if isExactHost && !existing.exactHost {
                    chosenByName[name] = (cookie, true)
                }
            } else {
                order.append(name)
                chosenByName[name] = (cookie, isExactHost)
            }
        }

        let pairs = order.compactMap { name -> String? in
            guard let cookie = chosenByName[name]?.cookie else { return nil }
            return "\(cookie.name)=\(cookie.value)"
        }
        return (pairs.joined(separator: "; "), pairs.count)
    }

    /// Decodes a `data:image/...;base64,...` (or bare base64) payload into a `UIImage`.
    static func decodeImageDataURL(_ raw: String) -> UIImage? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        let payload: String
        if trimmed.lowercased().hasPrefix("data:") {
            guard let comma = trimmed.firstIndex(of: ",") else { return nil }
            let header = trimmed[..<comma].lowercased()
            guard header.contains("base64") else { return nil }
            payload = String(trimmed[trimmed.index(after: comma)...])
        } else {
            payload = trimmed
        }
        guard let data = Data(base64Encoded: payload, options: .ignoreUnknownCharacters),
              !data.isEmpty else {
            return nil
        }
        return UIImage(data: data)
    }

    static func normalizedWebURL(from raw: String) -> URL? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        if let direct = URL(string: trimmed), let scheme = direct.scheme?.lowercased(), scheme == "http" || scheme == "https" {
            return direct
        }
        if !trimmed.contains("://") {
            return URL(string: "https://" + trimmed)
        }
        return nil
    }
}

/// Venera third-party comic plugin & repository manager for modes declaring `.comicSources`.
@MainActor
final class ComicSourcesViewController: UIViewController {

    private enum SectionKind {
        case actions
        case installedSources
        case repo(ComicRepoSubscriptionData)
    }

    private let mode: ModeID
    private let store: AppStore

    private var data = ComicSourcesData()
    private var sections: [SectionKind] = []
    private var isLoading = false
    private var isCheckingUpdates = false
    private var busyKeys: Set<String> = []

    private let tableView = UITableView(frame: .zero, style: .insetGrouped)
    private let refreshControl = UIRefreshControl()

    private var accentColor: UIColor { Theme.accent(for: mode) }

    init(mode: ModeID, store: AppStore) {
        self.mode = mode
        self.store = store
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = Theme.canvas
        navigationItem.title = "漫源管理"
        navigationItem.largeTitleDisplayMode = .never

        if navigationController?.viewControllers.first === self && presentingViewController != nil {
            navigationItem.leftBarButtonItem = UIBarButtonItem(title: "完成", style: .done, target: self, action: #selector(didTapClose))
        }

        let addMenu = UIMenu(children: [
            UIAction(title: "订阅 Venera 源仓库 (index.json)", image: UIImage(systemName: "tray.and.arrow.down")) { [weak self] _ in
                self?.presentAddRepoAlert()
            },
            UIAction(title: "导入漫源脚本 URL (.js)", image: UIImage(systemName: "doc.badge.plus")) { [weak self] _ in
                self?.presentInstallURLAlert()
            },
            UIAction(title: "检查书架更新", image: UIImage(systemName: "arrow.triangle.2.circlepath")) { [weak self] _ in
                self?.didTapCheckShelfUpdates()
            },
        ])
        let addItem = UIBarButtonItem(image: UIImage(systemName: "plus"), menu: addMenu)
        addItem.accessibilityLabel = "添加源仓库或漫源"
        navigationItem.rightBarButtonItem = addItem

        tableView.backgroundColor = Theme.canvas
        tableView.dataSource = self
        tableView.delegate = self
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "ActionCell")
        tableView.register(ComicInstalledSourceCell.self, forCellReuseIdentifier: ComicInstalledSourceCell.reuseId)
        tableView.register(ComicRepoSourceCell.self, forCellReuseIdentifier: ComicRepoSourceCell.reuseId)
        tableView.translatesAutoresizingMaskIntoConstraints = false
        refreshControl.addTarget(self, action: #selector(handlePullToRefresh), for: .valueChanged)
        tableView.refreshControl = refreshControl
        view.addSubview(tableView)

        NSLayoutConstraint.activate([
            tableView.topAnchor.constraint(equalTo: view.topAnchor),
            tableView.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            tableView.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            tableView.bottomAnchor.constraint(equalTo: view.bottomAnchor),
        ])

        rebuildSections()
        loadSources()
    }

    override func viewWillAppear(_ animated: Bool) {
        super.viewWillAppear(animated)
        navigationController?.setNavigationBarHidden(false, animated: animated)
    }

    // MARK: - Data

    private func rebuildSections() {
        var built: [SectionKind] = [.actions, .installedSources]
        for repo in data.repos {
            built.append(.repo(repo))
        }
        sections = built
        tableView.reloadData()
    }

    private func loadSources() {
        guard !isLoading else { return }
        isLoading = true
        Task { [weak self] in
            guard let self else { return }
            defer {
                self.isLoading = false
                self.refreshControl.endRefreshing()
            }
            do {
                self.data = try await self.store.comicSources(mode: self.mode)
                self.rebuildSections()
            } catch {
                ToastPresenter.show("加载漫源失败：\(error.localizedDescription)", in: self)
            }
        }
    }

    // MARK: - Actions

    @objc private func didTapClose() {
        dismiss(animated: true)
    }

    @objc private func handlePullToRefresh() {
        loadSources()
    }

    private func presentAddRepoAlert() {
        let alert = UIAlertController(
            title: "订阅 Venera 源仓库",
            message: "输入兼容 Venera 的 index.json 仓库地址（https://...）",
            preferredStyle: .alert
        )
        alert.addTextField { field in
            field.placeholder = "https://.../index.json"
            field.keyboardType = .URL
            field.autocapitalizationType = .none
            field.autocorrectionType = .no
            field.clearButtonMode = .whileEditing
        }
        alert.addAction(UIAlertAction(title: "取消", style: .cancel))
        alert.addAction(UIAlertAction(title: "订阅", style: .default) { [weak self, weak alert] _ in
            let url = alert?.textFields?.first?.text?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            guard let self, !url.isEmpty else { return }
            self.subscribeRepo(url: url)
        })
        present(alert, animated: true)
    }

    private func subscribeRepo(url: String) {
        Task { [weak self] in
            guard let self else { return }
            do {
                let sub = try await self.store.addComicRepo(mode: self.mode, url: url)
                ToastPresenter.show("已订阅「\(sub.name.isEmpty ? url : sub.name)」(\(sub.sources.count) 个漫源)", in: self)
                self.loadSources()
            } catch {
                ToastPresenter.show("订阅失败：\(error.localizedDescription)", in: self)
            }
        }
    }

    private func refreshRepo(url: String) {
        Task { [weak self] in
            guard let self else { return }
            do {
                let sub = try await self.store.refreshComicRepo(mode: self.mode, url: url)
                ToastPresenter.show("已刷新「\(sub.name.isEmpty ? url : sub.name)」", in: self)
                self.loadSources()
            } catch {
                ToastPresenter.show("刷新仓库失败：\(error.localizedDescription)", in: self)
            }
        }
    }

    private func confirmRemoveRepo(_ repo: ComicRepoSubscriptionData) {
        let alert = UIAlertController(
            title: "删除源仓库「\(repo.name.isEmpty ? repo.url : repo.name)」？",
            message: "已安装的漫源脚本不会被卸载",
            preferredStyle: .alert
        )
        alert.addAction(UIAlertAction(title: "取消", style: .cancel))
        alert.addAction(UIAlertAction(title: "删除", style: .destructive) { [weak self] _ in
            guard let self else { return }
            Task {
                do {
                    try await self.store.removeComicRepo(mode: self.mode, url: repo.url)
                    ToastPresenter.show("已删除仓库订阅", in: self)
                    self.loadSources()
                } catch {
                    ToastPresenter.show("删除失败：\(error.localizedDescription)", in: self)
                }
            }
        })
        present(alert, animated: true)
    }

    private func presentInstallURLAlert() {
        let alert = UIAlertController(
            title: "导入漫源脚本",
            message: "输入 Venera 漫源的 .js 脚本直链 URL",
            preferredStyle: .alert
        )
        alert.addTextField { field in
            field.placeholder = "https://.../source.js"
            field.keyboardType = .URL
            field.autocapitalizationType = .none
            field.autocorrectionType = .no
            field.clearButtonMode = .whileEditing
        }
        alert.addAction(UIAlertAction(title: "取消", style: .cancel))
        alert.addAction(UIAlertAction(title: "导入", style: .default) { [weak self, weak alert] _ in
            let url = alert?.textFields?.first?.text?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            guard let self, !url.isEmpty else { return }
            self.installSource(url: url, repoUrl: "", keyHint: url)
        })
        present(alert, animated: true)
    }

    private func installSource(url: String, repoUrl: String, keyHint: String) {
        guard !busyKeys.contains(keyHint) else { return }
        busyKeys.insert(keyHint)
        tableView.reloadData()
        Task { [weak self] in
            guard let self else { return }
            defer {
                self.busyKeys.remove(keyHint)
            }
            do {
                let meta = try await self.store.installComicSource(mode: self.mode, url: url, repoUrl: repoUrl, allowLocal: false)
                ToastPresenter.show("已安装「\(meta.name.isEmpty ? meta.key : meta.name)」", in: self)
                self.loadSources()
            } catch {
                ToastPresenter.show("安装失败：\(error.localizedDescription)", in: self)
                self.tableView.reloadData()
            }
        }
    }

    private func toggleSourceEnabled(key: String, enabled: Bool) {
        Task { [weak self] in
            guard let self else { return }
            do {
                let updated = try await self.store.updateComicSource(mode: self.mode, key: key, enabled: enabled)
                if let idx = self.data.sources.firstIndex(where: { $0.key == key }) {
                    self.data.sources[idx] = updated
                }
            } catch {
                ToastPresenter.show("更新失败：\(error.localizedDescription)", in: self)
                self.loadSources()
            }
        }
    }

    private func removeSource(_ source: ComicSourceMetaData) {
        Task { [weak self] in
            guard let self else { return }
            do {
                try await self.store.removeComicSource(mode: self.mode, key: source.key)
                ToastPresenter.show("已卸载「\(source.name.isEmpty ? source.key : source.name)」", in: self)
                self.loadSources()
            } catch {
                ToastPresenter.show("卸载失败：\(error.localizedDescription)", in: self)
            }
        }
    }

    private func didTapCheckShelfUpdates() {
        guard !isCheckingUpdates else { return }
        isCheckingUpdates = true
        tableView.reloadSections(IndexSet(integer: 0), with: .none)
        Task { [weak self] in
            guard let self else { return }
            defer {
                self.isCheckingUpdates = false
                self.tableView.reloadSections(IndexSet(integer: 0), with: .none)
            }
            do {
                let items = try await self.store.checkComicShelfUpdates(mode: self.mode)
                let updatedCount = items.filter(\.hasUpdate).count
                if items.isEmpty {
                    ToastPresenter.show("书架中还没有收藏的漫画", in: self)
                } else if updatedCount > 0 {
                    ToastPresenter.show("检查完成：\(updatedCount) / \(items.count) 部漫画有新章节", in: self)
                } else {
                    ToastPresenter.show("检查完成：书架 \(items.count) 部漫画均已是最新", in: self)
                }
            } catch {
                ToastPresenter.show("检查更新失败：\(error.localizedDescription)", in: self)
            }
        }
    }

    private func openSourceConfig(_ source: ComicSourceMetaData) {
        let vc = ComicSourceConfigViewController(mode: mode, source: source, store: store) { [weak self] in
            self?.loadSources()
        }
        navigationController?.pushViewController(vc, animated: true)
    }
}

// MARK: - UITableViewDataSource & UITableViewDelegate

extension ComicSourcesViewController: UITableViewDataSource, UITableViewDelegate {

    func numberOfSections(in tableView: UITableView) -> Int {
        sections.count
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        switch sections[section] {
        case .actions:
            return 3
        case .installedSources:
            return max(data.sources.count, 1)
        case .repo(let repo):
            return max(repo.sources.count, 1)
        }
    }

    func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? {
        switch sections[section] {
        case .actions:
            return "快捷操作"
        case .installedSources:
            return "已安装漫源（\(data.sources.count)）"
        case .repo:
            return nil
        }
    }

    func tableView(_ tableView: UITableView, viewForHeaderInSection section: Int) -> UIView? {
        guard case .repo(let repo) = sections[section] else { return nil }
        let header = ComicRepoSectionHeaderView()
        header.configure(
            repo: repo,
            accent: accentColor,
            onRefresh: { [weak self] in self?.refreshRepo(url: repo.url) },
            onDelete: { [weak self] in self?.confirmRemoveRepo(repo) }
        )
        return header
    }

    func tableView(_ tableView: UITableView, heightForHeaderInSection section: Int) -> CGFloat {
        if case .repo = sections[section] {
            return 52
        }
        return UITableView.automaticDimension
    }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        switch sections[indexPath.section] {
        case .actions:
            let cell = tableView.dequeueReusableCell(withIdentifier: "ActionCell", for: indexPath)
            var cfg = cell.defaultContentConfiguration()
            cfg.imageProperties.tintColor = accentColor
            switch indexPath.row {
            case 0:
                cfg.image = UIImage(systemName: "tray.and.arrow.down")
                cfg.text = "订阅 Venera 源仓库"
                cfg.secondaryText = "通过 index.json 订阅第三方漫源列表"
            case 1:
                cfg.image = UIImage(systemName: "doc.badge.plus")
                cfg.text = "直接导入 .js 漫源"
                cfg.secondaryText = "粘贴单个 Venera 漫源脚本 URL"
            default:
                cfg.image = UIImage(systemName: "arrow.triangle.2.circlepath")
                cfg.text = isCheckingUpdates ? "正在检查书架更新…" : "检查书架更新"
                cfg.secondaryText = "检测已加入书架的漫画是否有新章节"
            }
            cfg.secondaryTextProperties.color = Theme.textSecondary
            cell.contentConfiguration = cfg
            cell.accessoryType = .disclosureIndicator
            cell.backgroundColor = Theme.surface
            return cell

        case .installedSources:
            if data.sources.isEmpty {
                let cell = tableView.dequeueReusableCell(withIdentifier: "ActionCell", for: indexPath)
                var cfg = cell.defaultContentConfiguration()
                cfg.text = "暂未安装漫源"
                cfg.secondaryText = "先在上方订阅 Venera 源仓库或导入单个 .js 漫源"
                cfg.textProperties.color = Theme.textSecondary
                cfg.secondaryTextProperties.color = Theme.textTertiary
                cell.contentConfiguration = cfg
                cell.accessoryType = .none
                cell.selectionStyle = .none
                cell.backgroundColor = Theme.surface
                return cell
            }
            guard let cell = tableView.dequeueReusableCell(
                withIdentifier: ComicInstalledSourceCell.reuseId,
                for: indexPath
            ) as? ComicInstalledSourceCell else { return UITableViewCell() }
            let source = data.sources[indexPath.row]
            cell.configure(source: source, accent: accentColor) { [weak self] enabled in
                self?.toggleSourceEnabled(key: source.key, enabled: enabled)
            }
            return cell

        case .repo(let repo):
            if repo.sources.isEmpty {
                let cell = tableView.dequeueReusableCell(withIdentifier: "ActionCell", for: indexPath)
                var cfg = cell.defaultContentConfiguration()
                cfg.text = "仓库中暂无漫源"
                cfg.textProperties.color = Theme.textSecondary
                cell.contentConfiguration = cfg
                cell.accessoryType = .none
                cell.selectionStyle = .none
                cell.backgroundColor = Theme.surface
                return cell
            }
            guard let cell = tableView.dequeueReusableCell(
                withIdentifier: ComicRepoSourceCell.reuseId,
                for: indexPath
            ) as? ComicRepoSourceCell else { return UITableViewCell() }
            let entry = repo.sources[indexPath.row]
            let installed = data.sources.first(where: { $0.key == entry.key })
            let busy = busyKeys.contains(entry.key) || busyKeys.contains(entry.url)
            cell.configure(entry: entry, installed: installed, isBusy: busy, accent: accentColor) { [weak self] in
                guard !entry.url.isEmpty else {
                    if let self { ToastPresenter.show("该漫源缺少脚本 URL", in: self) }
                    return
                }
                self?.installSource(url: entry.url, repoUrl: repo.url, keyHint: entry.key.isEmpty ? entry.url : entry.key)
            }
            return cell
        }
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        switch sections[indexPath.section] {
        case .actions:
            switch indexPath.row {
            case 0: presentAddRepoAlert()
            case 1: presentInstallURLAlert()
            default: didTapCheckShelfUpdates()
            }
        case .installedSources:
            guard data.sources.indices.contains(indexPath.row) else { return }
            openSourceConfig(data.sources[indexPath.row])
        case .repo(let repo):
            guard repo.sources.indices.contains(indexPath.row) else { return }
            let entry = repo.sources[indexPath.row]
            if let installed = data.sources.first(where: { $0.key == entry.key }) {
                openSourceConfig(installed)
            } else if !entry.url.isEmpty {
                installSource(url: entry.url, repoUrl: repo.url, keyHint: entry.key.isEmpty ? entry.url : entry.key)
            }
        }
    }

    func tableView(
        _ tableView: UITableView,
        trailingSwipeActionsConfigurationForRowAt indexPath: IndexPath
    ) -> UISwipeActionsConfiguration? {
        guard case .installedSources = sections[indexPath.section],
              data.sources.indices.contains(indexPath.row) else { return nil }
        let source = data.sources[indexPath.row]
        let delete = UIContextualAction(style: .destructive, title: "卸载") { [weak self] _, _, done in
            self?.removeSource(source)
            done(true)
        }
        return UISwipeActionsConfiguration(actions: [delete])
    }
}

// MARK: - Installed Source Detail & Dynamic Settings Editor

@MainActor
private final class ComicSourceConfigViewController: UIViewController, UITableViewDataSource, UITableViewDelegate {

    private enum SectionKind {
        case basic
        case network
        case settings
        case auth
        case danger
    }

    private enum AuthRow {
        case status
        case webLogin
        case accountLogin
        case importCookie
        case logout
    }

    private let mode: ModeID
    private var source: ComicSourceMetaData
    private let store: AppStore
    private let onChanged: () -> Void

    private var sections: [SectionKind] = []
    private var authRows: [AuthRow] = []
    private let tableView = UITableView(frame: .zero, style: .insetGrouped)

    // Interactive prompt polling state during login / callback actions.
    private var promptPollTask: Task<Void, Never>?
    private var presentedPromptIDs: Set<String> = []
    private var seenNoticeIDs: Set<String> = []
    private var lastShownNoticeText: String = ""
    private var showedNoticeInCurrentOperation = false
    private var isPresentingPrompt = false
    private weak var activePromptController: UIViewController?

    private var accentColor: UIColor { Theme.accent(for: mode) }
    private var networkRouteMode: ComicNetworkRouteMode { ComicNetworkRouteMode(rawOrEmpty: source.networkMode) }
    private var preferredWebURL: String {
        let web = source.webLoginUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        if !web.isEmpty { return web }
        return source.siteUrl.trimmingCharacters(in: .whitespacesAndNewlines)
    }
    private var hasAccountCapabilities: Bool {
        source.hasAccount || source.hasAccountLogin || source.hasCookieLogin || source.hasWebLogin || source.signedIn
    }
    private var showsAuthSection: Bool {
        hasAccountCapabilities || !preferredWebURL.isEmpty
    }

    init(mode: ModeID, source: ComicSourceMetaData, store: AppStore, onChanged: @escaping () -> Void) {
        self.mode = mode
        self.source = source
        self.store = store
        self.onChanged = onChanged
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = Theme.canvas
        navigationItem.title = source.name.isEmpty ? source.key : source.name
        navigationItem.largeTitleDisplayMode = .never

        tableView.backgroundColor = Theme.canvas
        tableView.dataSource = self
        tableView.delegate = self
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "Cell")
        tableView.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(tableView)

        NSLayoutConstraint.activate([
            tableView.topAnchor.constraint(equalTo: view.topAnchor),
            tableView.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            tableView.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            tableView.bottomAnchor.constraint(equalTo: view.bottomAnchor),
        ])

        rebuildSections()
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        if isMovingFromParent || isBeingDismissed {
            promptPollTask?.cancel()
            promptPollTask = nil
        }
    }

    private func rebuildSections() {
        var built: [SectionKind] = [.basic, .network]
        if !source.settingsSchema.isEmpty {
            built.append(.settings)
        }
        var builtAuth: [AuthRow] = []
        if hasAccountCapabilities {
            builtAuth.append(.status)
            builtAuth.append(.webLogin)
            if source.hasAccountLogin || source.hasAccount {
                builtAuth.append(.accountLogin)
            }
            builtAuth.append(.importCookie)
            if source.signedIn {
                builtAuth.append(.logout)
            }
        } else if !preferredWebURL.isEmpty {
            builtAuth.append(.webLogin)
            builtAuth.append(.importCookie)
        }
        authRows = builtAuth
        if !authRows.isEmpty {
            built.append(.auth)
        }
        built.append(.danger)
        sections = built
        tableView.reloadData()
    }

    private func currentSettingValue(for field: ComicSettingFieldData) -> JSONValue? {
        source.settings[field.key] ?? field.defaultValue
    }

    private func currentSettingDisplayText(for field: ComicSettingFieldData) -> String {
        let value = currentSettingValue(for: field)
        let raw: String
        switch value {
        case .string(let s): raw = s
        case .int(let i): raw = String(i)
        case .double(let d): raw = String(d)
        case .bool(let b): raw = b ? "开" : "关"
        default: raw = ""
        }
        if field.type.lowercased() == "select" {
            if let match = field.options.first(where: { $0.value == raw }) {
                return match.text.isEmpty ? match.value : match.text
            }
        }
        return raw.isEmpty ? "默认" : raw
    }

    private func currentSettingBool(for field: ComicSettingFieldData) -> Bool {
        switch currentSettingValue(for: field) {
        case .bool(let b): return b
        case .string(let s): return s == "true" || s == "1"
        case .int(let i): return i != 0
        default: return false
        }
    }

    private func updateSource(
        enabled: Bool? = nil,
        allowLocal: Bool? = nil,
        networkMode: String? = nil,
        proxyUrl: String? = nil,
        settings: [String: JSONValue]? = nil,
        callbackKey: String? = nil
    ) {
        Task { [weak self] in
            guard let self else { return }
            do {
                let updated: ComicSourceMetaData
                if callbackKey != nil {
                    updated = try await self.runWithPromptPolling {
                        try await self.store.updateComicSource(
                            mode: self.mode,
                            key: self.source.key,
                            enabled: enabled,
                            allowLocal: allowLocal,
                            networkMode: networkMode,
                            proxyUrl: proxyUrl,
                            settings: settings,
                            callbackKey: callbackKey
                        )
                    }
                } else {
                    updated = try await self.store.updateComicSource(
                        mode: self.mode,
                        key: self.source.key,
                        enabled: enabled,
                        allowLocal: allowLocal,
                        networkMode: networkMode,
                        proxyUrl: proxyUrl,
                        settings: settings,
                        callbackKey: nil
                    )
                }
                self.source = updated
                self.rebuildSections()
                self.onChanged()
                if callbackKey != nil {
                    if !self.showedNoticeInCurrentOperation {
                        ToastPresenter.show("已执行漫源操作", in: self)
                    }
                } else if networkMode != nil || proxyUrl != nil {
                    ToastPresenter.show("网络路由已更新", in: self)
                }
            } catch {
                ToastPresenter.show("保存失败：\(error.localizedDescription)", in: self)
                self.tableView.reloadData()
            }
        }
    }

    // MARK: - Network Routing UI

    private func presentNetworkModeSheet(sourceView: UIView) {
        let current = networkRouteMode
        let sheet = UIAlertController(
            title: "选择网络路由",
            message: "按漫源单独控制直连、跟随全局代理或独立代理",
            preferredStyle: .actionSheet
        )
        for option in ComicNetworkRouteMode.allCases {
            let title = option == current ? "✓ \(option.label)" : option.label
            sheet.addAction(UIAlertAction(title: title, style: .default) { [weak self] _ in
                guard let self else { return }
                switch option {
                case .global, .direct:
                    self.updateSource(networkMode: option.rawValue)
                case .custom:
                    let existing = self.source.proxyUrl.trimmingCharacters(in: .whitespacesAndNewlines)
                    if existing.isEmpty {
                        self.presentCustomProxyAlert()
                    } else {
                        self.updateSource(networkMode: option.rawValue, proxyUrl: existing)
                    }
                }
            })
        }
        sheet.addAction(UIAlertAction(title: "取消", style: .cancel))
        if let popover = sheet.popoverPresentationController {
            popover.sourceView = sourceView
            popover.sourceRect = sourceView.bounds
        }
        present(sheet, animated: true)
    }

    private func presentCustomProxyAlert() {
        let alert = UIAlertController(
            title: "自定义代理地址",
            message: "支持 http://、https:// 或 socks5:// 代理地址",
            preferredStyle: .alert
        )
        alert.addTextField { [weak self] tf in
            tf.text = self?.source.proxyUrl
            tf.placeholder = "http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
            tf.keyboardType = .URL
            tf.autocapitalizationType = .none
            tf.autocorrectionType = .no
            tf.clearButtonMode = .whileEditing
        }
        alert.addAction(UIAlertAction(title: "取消", style: .cancel))
        alert.addAction(UIAlertAction(title: "保存", style: .default) { [weak self, weak alert] _ in
            guard let self else { return }
            let proxy = alert?.textFields?.first?.text?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            guard !proxy.isEmpty else {
                ToastPresenter.show("请输入自定义代理地址", in: self)
                return
            }
            self.updateSource(networkMode: ComicNetworkRouteMode.custom.rawValue, proxyUrl: proxy)
        })
        present(alert, animated: true)
    }

    // MARK: - Settings & Auth Flows

    private func presentSelectSheet(for field: ComicSettingFieldData, sourceView: UIView) {
        let sheet = UIAlertController(title: field.title.isEmpty ? field.key : field.title, message: nil, preferredStyle: .actionSheet)
        let currentRaw = currentSettingValue(for: field)?.stringValue ?? ""
        for opt in field.options {
            let label = opt.text.isEmpty ? opt.value : opt.text
            let title = opt.value == currentRaw ? "✓ \(label)" : label
            sheet.addAction(UIAlertAction(title: title, style: .default) { [weak self] _ in
                self?.updateSource(settings: [field.key: .string(opt.value)])
            })
        }
        sheet.addAction(UIAlertAction(title: "取消", style: .cancel))
        if let popover = sheet.popoverPresentationController {
            popover.sourceView = sourceView
            popover.sourceRect = sourceView.bounds
        }
        present(sheet, animated: true)
    }

    private func presentInputAlert(for field: ComicSettingFieldData) {
        let title = field.title.isEmpty ? field.key : field.title
        let current = currentSettingValue(for: field)?.stringValue ?? ""
        let alert = UIAlertController(title: title, message: nil, preferredStyle: .alert)
        alert.addTextField { tf in
            tf.text = current
            tf.placeholder = "输入设置值"
            tf.autocapitalizationType = .none
            tf.autocorrectionType = .no
        }
        alert.addAction(UIAlertAction(title: "取消", style: .cancel))
        alert.addAction(UIAlertAction(title: "保存", style: .default) { [weak self, weak alert] _ in
            let text = alert?.textFields?.first?.text ?? ""
            self?.updateSource(settings: [field.key: .string(text)])
        })
        present(alert, animated: true)
    }

    private func presentWebLogin() {
        let webVC = ComicWebLoginViewController(
            mode: mode,
            source: source,
            store: store
        ) { [weak self] res, cookieCount in
            guard let self else { return }
            self.source.signedIn = res.signedIn
            self.rebuildSections()
            self.onChanged()
            let serverMsg = res.message?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let toast: String
            if !serverMsg.isEmpty {
                toast = serverMsg
            } else if res.signedIn {
                toast = "网页登录成功（已导入 \(cookieCount) 项 Cookie）"
            } else {
                toast = "已导入 \(cookieCount) 项 Cookie 与 UA"
            }
            ToastPresenter.show(toast, in: self)
        }
        let nav = UINavigationController(rootViewController: webVC)
        nav.modalPresentationStyle = .fullScreen
        present(nav, animated: true)
    }

    private func presentLoginAlert() {
        let alert = UIAlertController(title: "账号密码登录", message: source.name, preferredStyle: .alert)
        alert.addTextField { tf in
            tf.placeholder = "用户名 / 邮箱"
            tf.autocapitalizationType = .none
            tf.autocorrectionType = .no
        }
        alert.addTextField { tf in
            tf.placeholder = "密码"
            tf.isSecureTextEntry = true
        }
        alert.addAction(UIAlertAction(title: "取消", style: .cancel))
        alert.addAction(UIAlertAction(title: "登录", style: .default) { [weak self, weak alert] _ in
            guard let self else { return }
            let username = alert?.textFields?[0].text?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let password = alert?.textFields?[1].text ?? ""
            guard !username.isEmpty else {
                ToastPresenter.show("请输入用户名", in: self)
                return
            }
            self.performAuth(action: "login", username: username, password: password)
        })
        present(alert, animated: true)
    }

    private func presentCookieAlert() {
        let alert = UIAlertController(
            title: "导入 Cookie / cURL",
            message: "粘贴该漫画源站点的 Cookie 字符串或 Copy as cURL 命令（自动提取 UA）",
            preferredStyle: .alert
        )
        alert.addTextField { tf in
            tf.placeholder = "key1=value1; key2=value2 或 curl '...'"
            tf.autocapitalizationType = .none
            tf.autocorrectionType = .no
        }
        alert.addAction(UIAlertAction(title: "取消", style: .cancel))
        alert.addAction(UIAlertAction(title: "导入", style: .default) { [weak self, weak alert] _ in
            guard let self else { return }
            let cookie = alert?.textFields?.first?.text?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            guard !cookie.isEmpty else { return }
            self.performAuth(action: "cookie", cookie: cookie)
        })
        present(alert, animated: true)
    }

    private func performAuth(
        action: String,
        username: String = "",
        password: String = "",
        cookie: String = "",
        url: String = "",
        userAgent: String = ""
    ) {
        Task { [weak self] in
            guard let self else { return }
            do {
                let res: CoreComicSourceAuthResponse
                if action.lowercased() == "login" {
                    res = try await self.runWithPromptPolling {
                        try await self.store.authComicSource(
                            mode: self.mode,
                            key: self.source.key,
                            action: action,
                            username: username,
                            password: password,
                            cookie: cookie,
                            url: url,
                            userAgent: userAgent
                        )
                    }
                } else {
                    res = try await self.store.authComicSource(
                        mode: self.mode,
                        key: self.source.key,
                        action: action,
                        username: username,
                        password: password,
                        cookie: cookie,
                        url: url,
                        userAgent: userAgent
                    )
                }
                self.source.signedIn = res.signedIn
                self.rebuildSections()
                self.onChanged()
                let serverMsg = res.message?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                if !serverMsg.isEmpty {
                    if serverMsg != self.lastShownNoticeText {
                        ToastPresenter.show(serverMsg, in: self)
                    }
                } else if !self.showedNoticeInCurrentOperation || action.lowercased() != "login" {
                    let msg: String
                    switch action {
                    case "logout": msg = "已退出登录"
                    case "cookie", "webview": msg = res.signedIn ? "Cookie 已导入" : "Cookie 已提交"
                    default: msg = res.signedIn ? "登录成功" : "已提交登录"
                    }
                    ToastPresenter.show(msg, in: self)
                }
            } catch {
                ToastPresenter.show("认证失败：\(error.localizedDescription)", in: self)
            }
        }
    }

    // MARK: - Interactive Prompt Polling (CAPTCHA / Select / Notices)

    private func runWithPromptPolling<T>(_ work: () async throws -> T) async throws -> T {
        showedNoticeInCurrentOperation = false
        lastShownNoticeText = ""
        startPromptPolling()
        do {
            let value = try await work()
            await stopPromptPollingAndDrainNotices()
            return value
        } catch {
            await stopPromptPollingAndDrainNotices()
            throw error
        }
    }

    private func startPromptPolling() {
        promptPollTask?.cancel()
        promptPollTask = Task { [weak self] in
            while !Task.isCancelled {
                guard let self else { return }
                await self.pollComicPromptsOnce(drainNotices: false)
                try? await Task.sleepCompat(milliseconds: 600)
            }
        }
    }

    private func stopPromptPollingAndDrainNotices() async {
        promptPollTask?.cancel()
        promptPollTask = nil
        if let active = activePromptController, active.presentingViewController != nil {
            active.dismiss(animated: true)
        }
        activePromptController = nil
        isPresentingPrompt = false
        await pollComicPromptsOnce(drainNotices: true)
    }

    private func pollComicPromptsOnce(drainNotices: Bool) async {
        guard let response = try? await store.comicPrompts(
            mode: mode,
            drain: drainNotices,
            source: drainNotices ? source.key : ""
        ) else {
            return
        }
        if !drainNotices, Task.isCancelled {
            return
        }

        for notice in response.notices {
            guard notice.sourceKey.isEmpty || notice.sourceKey == source.key else { continue }
            guard !notice.id.isEmpty, seenNoticeIDs.insert(notice.id).inserted else { continue }
            let formatted = Self.formatNotice(notice)
            guard !formatted.isEmpty else { continue }
            showedNoticeInCurrentOperation = true
            lastShownNoticeText = formatted
            ToastPresenter.show(formatted, in: self)
        }

        guard !drainNotices, !isPresentingPrompt, presentedViewController == nil else { return }
        if let next = response.prompts.first(where: {
            ($0.sourceKey.isEmpty || $0.sourceKey == source.key)
                && !$0.id.isEmpty
                && !presentedPromptIDs.contains($0.id)
        }) {
            presentedPromptIDs.insert(next.id)
            isPresentingPrompt = true
            presentComicPrompt(next)
        }
    }

    private static func formatNotice(_ notice: ComicPromptNoticeData) -> String {
        let title = notice.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let message = notice.message.trimmingCharacters(in: .whitespacesAndNewlines)
        if !title.isEmpty && !message.isEmpty {
            return "\(title): \(message)"
        }
        return !message.isEmpty ? message : title
    }

    private func presentComicPrompt(_ prompt: ComicPromptRequestData) {
        let kind = prompt.kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let title = prompt.title.isEmpty ? (prompt.sourceName.isEmpty ? "漫源提示" : prompt.sourceName) : prompt.title

        if kind == "select" {
            let sheet = UIAlertController(
                title: title,
                message: prompt.message.isEmpty ? nil : prompt.message,
                preferredStyle: .actionSheet
            )
            for (index, option) in prompt.options.enumerated() {
                let label = index == prompt.initialIndex ? "✓ \(option)" : option
                sheet.addAction(UIAlertAction(title: label, style: .default) { [weak self] _ in
                    self?.finishPrompt(
                        id: prompt.id,
                        reply: CoreComicPromptReplyRequest(cancelled: false, value: option, index: index)
                    )
                })
            }
            sheet.addAction(UIAlertAction(title: "取消", style: .cancel) { [weak self] _ in
                self?.finishPrompt(id: prompt.id, reply: CoreComicPromptReplyRequest(cancelled: true))
            })
            if let popover = sheet.popoverPresentationController {
                popover.sourceView = view
                popover.sourceRect = CGRect(x: view.bounds.midX, y: view.bounds.midY, width: 1, height: 1)
                popover.permittedArrowDirections = []
            }
            activePromptController = sheet
            present(sheet, animated: true)
            return
        }

        let captchaImage = ComicWebAuthHelper.decodeImageDataURL(prompt.imageDataUrl)
        if !prompt.imageDataUrl.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            let modal = ComicPromptInputViewController(
                titleText: title,
                messageText: prompt.message,
                image: captchaImage,
                accentColor: accentColor
            ) { [weak self] reply in
                self?.finishPrompt(id: prompt.id, reply: reply)
            }
            modal.modalPresentationStyle = .overFullScreen
            modal.modalTransitionStyle = .crossDissolve
            activePromptController = modal
            present(modal, animated: true)
            return
        }

        let alert = UIAlertController(
            title: title,
            message: prompt.message.isEmpty ? nil : prompt.message,
            preferredStyle: .alert
        )
        alert.addTextField { tf in
            tf.placeholder = "请输入内容"
            tf.autocapitalizationType = .none
            tf.autocorrectionType = .no
        }
        alert.addAction(UIAlertAction(title: "取消", style: .cancel) { [weak self] _ in
            self?.finishPrompt(id: prompt.id, reply: CoreComicPromptReplyRequest(cancelled: true))
        })
        alert.addAction(UIAlertAction(title: "提交", style: .default) { [weak self, weak alert] _ in
            let text = alert?.textFields?.first?.text ?? ""
            self?.finishPrompt(
                id: prompt.id,
                reply: CoreComicPromptReplyRequest(cancelled: false, value: text, index: 0)
            )
        })
        activePromptController = alert
        present(alert, animated: true)
    }

    private func finishPrompt(id: String, reply: CoreComicPromptReplyRequest) {
        activePromptController = nil
        isPresentingPrompt = false
        Task { [weak self] in
            guard let self else { return }
            do {
                try await self.store.respondComicPrompt(mode: self.mode, id: id, reply: reply)
            } catch {
                if case .server(let status, _)? = error as? CoreClientError, status == 404 {
                    return
                }
                ToastPresenter.show("提交弹窗响应失败：\(error.localizedDescription)", in: self)
            }
        }
    }

    private func confirmUninstall() {
        let alert = UIAlertController(
            title: "卸载「\(source.name.isEmpty ? source.key : source.name)」？",
            message: "卸载后将从本地移除该漫源脚本与设置",
            preferredStyle: .alert
        )
        alert.addAction(UIAlertAction(title: "取消", style: .cancel))
        alert.addAction(UIAlertAction(title: "卸载", style: .destructive) { [weak self] _ in
            guard let self else { return }
            Task {
                do {
                    try await self.store.removeComicSource(mode: self.mode, key: self.source.key)
                    self.onChanged()
                    self.navigationController?.popViewController(animated: true)
                } catch {
                    ToastPresenter.show("卸载失败：\(error.localizedDescription)", in: self)
                }
            }
        })
        present(alert, animated: true)
    }

    @objc private func didToggleEnabled(_ sender: UISwitch) {
        updateSource(enabled: sender.isOn)
    }

    @objc private func didToggleAllowLocal(_ sender: UISwitch) {
        updateSource(allowLocal: sender.isOn)
    }

    @objc private func didToggleSchemaSwitch(_ sender: UISwitch) {
        guard source.settingsSchema.indices.contains(sender.tag) else { return }
        let field = source.settingsSchema[sender.tag]
        updateSource(settings: [field.key: .bool(sender.isOn)])
    }

    // MARK: - TableView

    func numberOfSections(in tableView: UITableView) -> Int {
        sections.count
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        switch sections[section] {
        case .basic: return 3
        case .network: return networkRouteMode == .custom ? 2 : 1
        case .settings: return source.settingsSchema.count
        case .auth: return authRows.count
        case .danger: return 1
        }
    }

    func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? {
        switch sections[section] {
        case .basic: return "基本信息"
        case .network: return "网络路由"
        case .settings: return "漫源设置"
        case .auth: return hasAccountCapabilities ? "账号认证" : "网页验证与过盾"
        case .danger: return nil
        }
    }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let cell = tableView.dequeueReusableCell(withIdentifier: "Cell", for: indexPath)
        cell.accessoryView = nil
        cell.accessoryType = .none
        cell.selectionStyle = .default
        cell.backgroundColor = Theme.surface

        switch sections[indexPath.section] {
        case .basic:
            var cfg = cell.defaultContentConfiguration()
            switch indexPath.row {
            case 0:
                cfg.text = source.name.isEmpty ? source.key : source.name
                let meta = [
                    source.version.isEmpty ? nil : "v\(source.version)",
                    source.key,
                    source.siteUrl.isEmpty ? nil : source.siteUrl,
                    source.description.isEmpty ? nil : source.description,
                ].compactMap { $0 }.joined(separator: " · ")
                cfg.secondaryText = meta
                cfg.secondaryTextProperties.color = Theme.textSecondary
                cfg.secondaryTextProperties.numberOfLines = 3
                cell.selectionStyle = .none
            case 1:
                cfg.text = "启用此漫源"
                let sw = UISwitch()
                sw.isOn = source.enabled
                sw.onTintColor = accentColor
                sw.addTarget(self, action: #selector(didToggleEnabled(_:)), for: .valueChanged)
                cell.accessoryView = sw
                cell.selectionStyle = .none
            default:
                cfg.text = "允许访问局域网 / 本机"
                cfg.secondaryText = "仅自建 Komga / Kavita / LAN 漫源需要开启"
                cfg.secondaryTextProperties.color = Theme.textSecondary
                let sw = UISwitch()
                sw.isOn = source.allowLocal
                sw.onTintColor = accentColor
                sw.addTarget(self, action: #selector(didToggleAllowLocal(_:)), for: .valueChanged)
                cell.accessoryView = sw
                cell.selectionStyle = .none
            }
            cell.contentConfiguration = cfg

        case .network:
            var cfg = UIListContentConfiguration.valueCell()
            if indexPath.row == 0 {
                cfg.text = "网络路由"
                cfg.secondaryText = networkRouteMode.label
                cfg.secondaryTextProperties.color = networkRouteMode == .global ? Theme.textSecondary : accentColor
                cell.accessoryType = .disclosureIndicator
            } else {
                cfg.text = "自定义代理地址"
                cfg.secondaryText = source.proxyUrl.isEmpty ? "未设置" : source.proxyUrl
                cfg.secondaryTextProperties.color = Theme.textSecondary
                cell.accessoryType = .disclosureIndicator
            }
            cell.contentConfiguration = cfg

        case .settings:
            let field = source.settingsSchema[indexPath.row]
            var cfg = UIListContentConfiguration.valueCell()
            cfg.text = field.title.isEmpty ? field.key : field.title
            let kind = field.type.lowercased()
            if kind == "switch" {
                let sw = UISwitch()
                sw.tag = indexPath.row
                sw.isOn = currentSettingBool(for: field)
                sw.onTintColor = accentColor
                sw.addTarget(self, action: #selector(didToggleSchemaSwitch(_:)), for: .valueChanged)
                cell.accessoryView = sw
                cell.selectionStyle = .none
            } else if kind == "callback" {
                cfg.secondaryText = "执行"
                cfg.secondaryTextProperties.color = accentColor
                cell.accessoryType = .disclosureIndicator
            } else {
                cfg.secondaryText = currentSettingDisplayText(for: field)
                cfg.secondaryTextProperties.color = Theme.textSecondary
                cell.accessoryType = .disclosureIndicator
            }
            cell.contentConfiguration = cfg

        case .auth:
            var cfg = cell.defaultContentConfiguration()
            switch authRows[indexPath.row] {
            case .status:
                cfg.text = "登录状态"
                cfg.secondaryText = source.signedIn ? "已登录" : "未登录"
                cfg.secondaryTextProperties.color = source.signedIn ? Theme.positive : Theme.textSecondary
                cell.selectionStyle = .none
            case .webLogin:
                cfg.text = hasAccountCapabilities ? "网页登录 / 过盾" : "网页验证 / 过盾"
                cfg.secondaryText = preferredWebURL.isEmpty ? "打开内置浏览器完成登录或 Cloudflare 过盾" : preferredWebURL
                cfg.secondaryTextProperties.color = Theme.textSecondary
                cfg.secondaryTextProperties.numberOfLines = 1
                cfg.image = UIImage(systemName: "safari")
                cfg.imageProperties.tintColor = accentColor
                cell.accessoryType = .disclosureIndicator
            case .accountLogin:
                cfg.text = "账号密码登录"
                cfg.image = UIImage(systemName: compatSymbol("person.badge.key", fallback: "person.crop.circle"))
                cfg.imageProperties.tintColor = accentColor
                cell.accessoryType = .disclosureIndicator
            case .importCookie:
                cfg.text = hasAccountCapabilities ? "导入 Cookie / cURL" : "手动导入 Cookie / cURL"
                cfg.secondaryText = "支持 Cookie 字符串或 Copy as cURL"
                cfg.secondaryTextProperties.color = Theme.textSecondary
                cfg.image = UIImage(systemName: compatSymbol("key.horizontal", fallback: "key"))
                cfg.imageProperties.tintColor = accentColor
                cell.accessoryType = .disclosureIndicator
            case .logout:
                cfg.text = "退出登录"
                cfg.textProperties.color = Theme.danger
                cfg.textProperties.alignment = .center
            }
            cell.contentConfiguration = cfg

        case .danger:
            var cfg = cell.defaultContentConfiguration()
            cfg.text = "卸载漫源"
            cfg.textProperties.color = Theme.danger
            cfg.textProperties.alignment = .center
            cell.contentConfiguration = cfg
        }

        return cell
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        switch sections[indexPath.section] {
        case .basic:
            break
        case .network:
            if indexPath.row == 0 {
                let cellView = tableView.cellForRow(at: indexPath) ?? tableView
                presentNetworkModeSheet(sourceView: cellView)
            } else {
                presentCustomProxyAlert()
            }
        case .settings:
            let field = source.settingsSchema[indexPath.row]
            let kind = field.type.lowercased()
            if kind == "select" {
                let cellView = tableView.cellForRow(at: indexPath) ?? tableView
                presentSelectSheet(for: field, sourceView: cellView)
            } else if kind == "callback" {
                updateSource(callbackKey: field.key)
            } else if kind == "input" {
                presentInputAlert(for: field)
            } else if kind != "switch" {
                presentInputAlert(for: field)
            }
        case .auth:
            switch authRows[indexPath.row] {
            case .status: break
            case .webLogin: presentWebLogin()
            case .accountLogin: presentLoginAlert()
            case .importCookie: presentCookieAlert()
            case .logout: performAuth(action: "logout")
            }
        case .danger:
            confirmUninstall()
        }
    }
}

// MARK: - In-App Comic WebView Login & Cloudflare Bypass

@MainActor
final class ComicWebLoginViewController: UIViewController, WKNavigationDelegate, WKUIDelegate, UITextFieldDelegate {

    private let mode: ModeID
    private let source: ComicSourceMetaData
    private let store: AppStore
    private let onComplete: (CoreComicSourceAuthResponse, Int) -> Void

    private let initialURLString: String
    private let addressBar = UIView()
    private let backButton = UIButton(type: .system)
    private let reloadButton = UIButton(type: .system)
    private let urlField = UITextField()
    private let progressView = UIProgressView(progressViewStyle: .bar)
    private var webView: WKWebView!
    private var observations: [NSKeyValueObservation] = []
    private var isImporting = false

    init(
        mode: ModeID,
        source: ComicSourceMetaData,
        store: AppStore,
        onComplete: @escaping (CoreComicSourceAuthResponse, Int) -> Void
    ) {
        self.mode = mode
        self.source = source
        self.store = store
        self.onComplete = onComplete
        let web = source.webLoginUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        self.initialURLString = !web.isEmpty ? web : source.siteUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = Theme.canvas
        title = source.name.isEmpty ? source.key : source.name

        navigationItem.leftBarButtonItem = UIBarButtonItem(
            systemItem: .close,
            primaryAction: UIAction { [weak self] _ in
                self?.dismiss(animated: true)
            }
        )
        navigationItem.rightBarButtonItem = makeImportBarButton()

        setupAddressBar()
        setupWebView()

        if let initialURL = ComicWebAuthHelper.normalizedWebURL(from: initialURLString) {
            urlField.text = initialURL.absoluteString
            webView.load(URLRequest(url: initialURL))
        } else {
            urlField.placeholder = "请输入漫源站点 URL（https://...）"
        }
    }

    private func makeImportBarButton() -> UIBarButtonItem {
        UIBarButtonItem(
            title: "导入 Cookie",
            style: .done,
            target: self,
            action: #selector(didTapImportCookie)
        )
    }

    private func setupAddressBar() {
        addressBar.backgroundColor = Theme.surface
        addressBar.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(addressBar)

        let symbolCfg = UIImage.SymbolConfiguration(pointSize: 15, weight: .semibold)
        backButton.setImage(UIImage(systemName: "chevron.backward", withConfiguration: symbolCfg), for: .normal)
        backButton.tintColor = Theme.textPrimary
        backButton.isEnabled = false
        backButton.accessibilityLabel = "后退"
        backButton.addTarget(self, action: #selector(didTapBack), for: .touchUpInside)
        backButton.setContentHuggingPriority(.required, for: .horizontal)

        reloadButton.setImage(UIImage(systemName: "arrow.clockwise", withConfiguration: symbolCfg), for: .normal)
        reloadButton.tintColor = Theme.textPrimary
        reloadButton.accessibilityLabel = "刷新"
        reloadButton.addTarget(self, action: #selector(didTapReload), for: .touchUpInside)
        reloadButton.setContentHuggingPriority(.required, for: .horizontal)

        urlField.backgroundColor = Theme.well
        urlField.textColor = Theme.textPrimary
        urlField.font = .systemFont(ofSize: 13)
        urlField.placeholder = "过盾或登录后点击右上角「导入 Cookie」"
        urlField.keyboardType = .URL
        urlField.returnKeyType = .go
        urlField.autocapitalizationType = .none
        urlField.autocorrectionType = .no
        urlField.clearButtonMode = .whileEditing
        urlField.layer.cornerRadius = 9
        urlField.leftView = UIView(frame: CGRect(x: 0, y: 0, width: 10, height: 1))
        urlField.leftViewMode = .always
        urlField.delegate = self

        let row = UIStackView(arrangedSubviews: [backButton, urlField, reloadButton])
        row.axis = .horizontal
        row.alignment = .center
        row.spacing = 8
        row.translatesAutoresizingMaskIntoConstraints = false
        addressBar.addSubview(row)

        let hairline = UIView()
        hairline.backgroundColor = Theme.hairline
        hairline.translatesAutoresizingMaskIntoConstraints = false
        addressBar.addSubview(hairline)

        progressView.trackTintColor = .clear
        progressView.progressTintColor = Theme.accent(for: mode)
        progressView.isHidden = true
        progressView.translatesAutoresizingMaskIntoConstraints = false
        addressBar.addSubview(progressView)

        NSLayoutConstraint.activate([
            addressBar.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor),
            addressBar.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            addressBar.trailingAnchor.constraint(equalTo: view.trailingAnchor),

            row.topAnchor.constraint(equalTo: addressBar.topAnchor, constant: 6),
            row.leadingAnchor.constraint(equalTo: addressBar.leadingAnchor, constant: 12),
            row.trailingAnchor.constraint(equalTo: addressBar.trailingAnchor, constant: -12),
            row.bottomAnchor.constraint(equalTo: addressBar.bottomAnchor, constant: -6),

            urlField.heightAnchor.constraint(equalToConstant: 34),
            backButton.widthAnchor.constraint(equalToConstant: 28),
            reloadButton.widthAnchor.constraint(equalToConstant: 28),

            hairline.leadingAnchor.constraint(equalTo: addressBar.leadingAnchor),
            hairline.trailingAnchor.constraint(equalTo: addressBar.trailingAnchor),
            hairline.bottomAnchor.constraint(equalTo: addressBar.bottomAnchor),
            hairline.heightAnchor.constraint(equalToConstant: 1.0 / max(traitCollection.displayScale, 2.0)),

            progressView.leadingAnchor.constraint(equalTo: addressBar.leadingAnchor),
            progressView.trailingAnchor.constraint(equalTo: addressBar.trailingAnchor),
            progressView.bottomAnchor.constraint(equalTo: addressBar.bottomAnchor),
            progressView.heightAnchor.constraint(equalToConstant: 2),
        ])
    }

    private func setupWebView() {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .default()
        config.allowsInlineMediaPlayback = true

        webView = WKWebView(frame: .zero, configuration: config)
        webView.allowsBackForwardNavigationGestures = true
        webView.navigationDelegate = self
        webView.uiDelegate = self
        webView.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(webView)

        NSLayoutConstraint.activate([
            webView.topAnchor.constraint(equalTo: addressBar.bottomAnchor),
            webView.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            webView.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            webView.bottomAnchor.constraint(equalTo: view.bottomAnchor),
        ])

        observations = [
            webView.observe(\.estimatedProgress) { [weak self] _, _ in
                Task { @MainActor in
                    guard let self else { return }
                    let p = Float(self.webView.estimatedProgress)
                    self.progressView.isHidden = p >= 1.0
                    self.progressView.setProgress(p, animated: true)
                }
            },
            webView.observe(\.url) { [weak self] _, _ in
                Task { @MainActor in
                    guard let self, !self.urlField.isFirstResponder else { return }
                    if let current = self.webView.url?.absoluteString, !current.isEmpty {
                        self.urlField.text = current
                    }
                }
            },
            webView.observe(\.canGoBack) { [weak self] _, _ in
                Task { @MainActor in
                    self?.backButton.isEnabled = self?.webView.canGoBack ?? false
                }
            },
        ]
    }

    @objc private func didTapBack() {
        if webView.canGoBack {
            webView.goBack()
        }
    }

    @objc private func didTapReload() {
        if webView.isLoading {
            webView.stopLoading()
        } else if webView.url != nil {
            webView.reload()
        } else if let url = ComicWebAuthHelper.normalizedWebURL(from: urlField.text ?? initialURLString) {
            webView.load(URLRequest(url: url))
        }
    }

    func textFieldShouldReturn(_ textField: UITextField) -> Bool {
        textField.resignFirstResponder()
        guard let url = ComicWebAuthHelper.normalizedWebURL(from: textField.text ?? "") else {
            ToastPresenter.show("请输入有效的 http(s) 地址", in: self)
            return true
        }
        webView.load(URLRequest(url: url))
        return true
    }

    func webView(
        _ webView: WKWebView,
        createWebViewWith configuration: WKWebViewConfiguration,
        for navigationAction: WKNavigationAction,
        windowFeatures: WKWindowFeatures
    ) -> WKWebView? {
        if navigationAction.targetFrame == nil {
            webView.load(navigationAction.request)
        }
        return nil
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: any Error) {
        let ns = error as NSError
        if ns.domain == NSURLErrorDomain && ns.code == NSURLErrorCancelled { return }
        ToastPresenter.show("页面加载失败：\(error.localizedDescription)", in: self)
    }

    @objc private func didTapImportCookie() {
        guard !isImporting else { return }
        urlField.resignFirstResponder()
        isImporting = true
        let spinner = UIActivityIndicatorView(style: .medium)
        spinner.startAnimating()
        navigationItem.rightBarButtonItem = UIBarButtonItem(customView: spinner)

        Task { [weak self] in
            guard let self else { return }
            let resetBusy = {
                self.isImporting = false
                self.navigationItem.rightBarButtonItem = self.makeImportBarButton()
            }

            let allCookies = await self.webView.configuration.websiteDataStore.httpCookieStore.allCookies()
            let loadedURL = (self.webView.url?.host?.isEmpty == false) ? self.webView.url : nil
            let currentURL = loadedURL
                ?? ComicWebAuthHelper.normalizedWebURL(from: self.urlField.text ?? "")
                ?? ComicWebAuthHelper.normalizedWebURL(from: self.initialURLString)
            let initialURL = ComicWebAuthHelper.normalizedWebURL(from: self.initialURLString)

            var filtered = ComicWebAuthHelper.filterAndFormatCookies(allCookies, for: currentURL)
            var effectiveURL = currentURL
            if filtered.count == 0, let initialURL, initialURL.host != currentURL?.host {
                let fallback = ComicWebAuthHelper.filterAndFormatCookies(allCookies, for: initialURL)
                if fallback.count > 0 {
                    filtered = fallback
                    effectiveURL = initialURL
                }
            }

            guard filtered.count > 0 else {
                resetBusy()
                ToastPresenter.show("当前站点暂无可导入的 Cookie，请先完成过盾或登录", in: self)
                return
            }

            let userAgent = (try? await self.webView.evaluateJavaScript("navigator.userAgent") as? String) ?? ""
            let pageURLString = effectiveURL?.absoluteString ?? self.initialURLString

            do {
                let res = try await self.store.authComicSource(
                    mode: self.mode,
                    key: self.source.key,
                    action: "webview",
                    cookie: filtered.header,
                    url: pageURLString,
                    userAgent: userAgent
                )
                let count = filtered.count
                let completion = self.onComplete
                self.dismiss(animated: true) {
                    completion(res, count)
                }
            } catch {
                resetBusy()
                ToastPresenter.show("导入失败：\(error.localizedDescription)", in: self)
            }
        }
    }
}

// MARK: - Interactive CAPTCHA / Image Input Dialog

@MainActor
private final class ComicPromptInputViewController: UIViewController, UITextFieldDelegate {

    private let titleText: String
    private let messageText: String
    private let image: UIImage?
    private let accentColor: UIColor
    private let onReply: (CoreComicPromptReplyRequest) -> Void

    private let cardView = UIView()
    private let textField = UITextField()
    private var hasCompleted = false

    init(
        titleText: String,
        messageText: String,
        image: UIImage?,
        accentColor: UIColor,
        onReply: @escaping (CoreComicPromptReplyRequest) -> Void
    ) {
        self.titleText = titleText
        self.messageText = messageText
        self.image = image
        self.accentColor = accentColor
        self.onReply = onReply
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = UIColor.black.withAlphaComponent(0.45)

        cardView.backgroundColor = Theme.surface
        cardView.layer.cornerRadius = 16
        cardView.layer.cornerCurve = .continuous
        cardView.layer.borderWidth = 0.5
        cardView.layer.borderColor = Theme.hairline.cgColor
        cardView.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(cardView)

        let titleLabel = UILabel()
        titleLabel.text = titleText
        titleLabel.font = .systemFont(ofSize: 17, weight: .semibold)
        titleLabel.textColor = Theme.textPrimary
        titleLabel.textAlignment = .center
        titleLabel.numberOfLines = 0

        let stack = UIStackView(arrangedSubviews: [titleLabel])
        stack.axis = .vertical
        stack.spacing = 12
        stack.translatesAutoresizingMaskIntoConstraints = false
        cardView.addSubview(stack)

        if !messageText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            let messageLabel = UILabel()
            messageLabel.text = messageText
            messageLabel.font = .systemFont(ofSize: 13)
            messageLabel.textColor = Theme.danger
            messageLabel.textAlignment = .center
            messageLabel.numberOfLines = 0
            stack.addArrangedSubview(messageLabel)
        }

        let imageContainer = UIView()
        imageContainer.backgroundColor = .white
        imageContainer.layer.cornerRadius = 10
        imageContainer.layer.borderWidth = 0.5
        imageContainer.layer.borderColor = Theme.hairline.cgColor
        imageContainer.clipsToBounds = true
        imageContainer.translatesAutoresizingMaskIntoConstraints = false
        imageContainer.heightAnchor.constraint(equalToConstant: 96).isActive = true

        if let image {
            let imageView = UIImageView(image: image)
            imageView.contentMode = .scaleAspectFit
            imageView.translatesAutoresizingMaskIntoConstraints = false
            imageContainer.addSubview(imageView)
            NSLayoutConstraint.activate([
                imageView.topAnchor.constraint(equalTo: imageContainer.topAnchor, constant: 6),
                imageView.leadingAnchor.constraint(equalTo: imageContainer.leadingAnchor, constant: 6),
                imageView.trailingAnchor.constraint(equalTo: imageContainer.trailingAnchor, constant: -6),
                imageView.bottomAnchor.constraint(equalTo: imageContainer.bottomAnchor, constant: -6),
            ])
        } else {
            let fallbackLabel = UILabel()
            fallbackLabel.text = "验证码图片解析失败"
            fallbackLabel.font = .systemFont(ofSize: 13)
            fallbackLabel.textColor = Theme.textSecondary
            fallbackLabel.textAlignment = .center
            fallbackLabel.translatesAutoresizingMaskIntoConstraints = false
            imageContainer.addSubview(fallbackLabel)
            NSLayoutConstraint.activate([
                fallbackLabel.centerXAnchor.constraint(equalTo: imageContainer.centerXAnchor),
                fallbackLabel.centerYAnchor.constraint(equalTo: imageContainer.centerYAnchor),
            ])
        }
        stack.addArrangedSubview(imageContainer)

        textField.backgroundColor = Theme.well
        textField.textColor = Theme.textPrimary
        textField.font = .systemFont(ofSize: 16)
        textField.placeholder = "请输入验证码"
        textField.autocapitalizationType = .none
        textField.autocorrectionType = .no
        textField.returnKeyType = .done
        textField.clearButtonMode = .whileEditing
        textField.layer.cornerRadius = 10
        textField.leftView = UIView(frame: CGRect(x: 0, y: 0, width: 12, height: 1))
        textField.leftViewMode = .always
        textField.delegate = self
        textField.heightAnchor.constraint(equalToConstant: 44).isActive = true
        stack.addArrangedSubview(textField)

        var cancelCfg = UIButton.Configuration.filled()
        cancelCfg.title = "取消"
        cancelCfg.baseBackgroundColor = Theme.well
        cancelCfg.baseForegroundColor = Theme.textPrimary
        cancelCfg.cornerStyle = .medium
        let cancelButton = UIButton(configuration: cancelCfg, primaryAction: UIAction { [weak self] _ in
            self?.finish(reply: CoreComicPromptReplyRequest(cancelled: true))
        })

        var submitCfg = UIButton.Configuration.filled()
        submitCfg.title = "提交"
        submitCfg.baseBackgroundColor = accentColor
        submitCfg.baseForegroundColor = .white
        submitCfg.cornerStyle = .medium
        let submitButton = UIButton(configuration: submitCfg, primaryAction: UIAction { [weak self] _ in
            guard let self else { return }
            self.finish(reply: CoreComicPromptReplyRequest(cancelled: false, value: self.textField.text ?? "", index: 0))
        })

        let buttons = UIStackView(arrangedSubviews: [cancelButton, submitButton])
        buttons.axis = .horizontal
        buttons.distribution = .fillEqually
        buttons.spacing = 10
        buttons.heightAnchor.constraint(equalToConstant: 44).isActive = true
        stack.addArrangedSubview(buttons)

        let centerY = cardView.centerYAnchor.constraint(equalTo: view.safeAreaLayoutGuide.centerYAnchor)
        centerY.priority = .defaultHigh

        NSLayoutConstraint.activate([
            cardView.centerXAnchor.constraint(equalTo: view.centerXAnchor),
            centerY,
            cardView.leadingAnchor.constraint(greaterThanOrEqualTo: view.leadingAnchor, constant: 24),
            cardView.trailingAnchor.constraint(lessThanOrEqualTo: view.trailingAnchor, constant: -24),
            cardView.widthAnchor.constraint(lessThanOrEqualToConstant: 340),
            cardView.widthAnchor.constraint(equalToConstant: 320).withPriority(.defaultHigh),
            cardView.bottomAnchor.constraint(lessThanOrEqualTo: view.keyboardLayoutGuide.topAnchor, constant: -16),

            stack.topAnchor.constraint(equalTo: cardView.topAnchor, constant: 20),
            stack.leadingAnchor.constraint(equalTo: cardView.leadingAnchor, constant: 20),
            stack.trailingAnchor.constraint(equalTo: cardView.trailingAnchor, constant: -20),
            stack.bottomAnchor.constraint(equalTo: cardView.bottomAnchor, constant: -20),
        ])
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        textField.becomeFirstResponder()
    }

    func textFieldShouldReturn(_ textField: UITextField) -> Bool {
        finish(reply: CoreComicPromptReplyRequest(cancelled: false, value: textField.text ?? "", index: 0))
        return true
    }

    private func finish(reply: CoreComicPromptReplyRequest) {
        guard !hasCompleted else { return }
        hasCompleted = true
        textField.resignFirstResponder()
        let callback = onReply
        dismiss(animated: true) {
            callback(reply)
        }
    }
}

private extension NSLayoutConstraint {
    func withPriority(_ priority: UILayoutPriority) -> NSLayoutConstraint {
        self.priority = priority
        return self
    }
}

// MARK: - Cells & Headers

@MainActor
private final class ComicInstalledSourceCell: UITableViewCell {
    static let reuseId = "ComicInstalledSourceCell"

    private let titleLabel = UILabel()
    private let metaLabel = UILabel()
    private let descLabel = UILabel()
    private let enableSwitch = UISwitch()
    private var onToggle: ((Bool) -> Void)?

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        backgroundColor = Theme.surface
        accessoryType = .disclosureIndicator

        titleLabel.font = .systemFont(ofSize: 15, weight: .semibold)
        titleLabel.textColor = Theme.textPrimary

        metaLabel.font = Theme.Font.meta()
        metaLabel.textColor = Theme.textSecondary

        descLabel.font = Theme.Font.caption()
        descLabel.textColor = Theme.textTertiary
        descLabel.numberOfLines = 2

        let textStack = UIStackView(arrangedSubviews: [titleLabel, metaLabel, descLabel])
        textStack.axis = .vertical
        textStack.spacing = 3

        enableSwitch.addTarget(self, action: #selector(didChangeSwitch), for: .valueChanged)
        enableSwitch.setContentHuggingPriority(.required, for: .horizontal)

        let row = UIStackView(arrangedSubviews: [textStack, enableSwitch])
        row.axis = .horizontal
        row.alignment = .center
        row.spacing = 12
        row.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(row)

        NSLayoutConstraint.activate([
            row.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 10),
            row.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 16),
            row.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -8),
            row.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(source: ComicSourceMetaData, accent: UIColor, onToggle: @escaping (Bool) -> Void) {
        self.onToggle = onToggle
        titleLabel.text = source.name.isEmpty ? source.key : source.name

        var tags: [String] = []
        if !source.version.isEmpty { tags.append("v\(source.version)") }
        if source.signedIn { tags.append("已登录") }
        if source.hasExplore { tags.append("发现") }
        if source.hasCategory { tags.append("分类") }
        if source.hasSearch { tags.append("搜索") }
        if source.allowLocal { tags.append("内网") }
        switch ComicNetworkRouteMode(rawOrEmpty: source.networkMode) {
        case .direct: tags.append("直连")
        case .custom: tags.append("自定义代理")
        case .global: break
        }
        metaLabel.text = tags.isEmpty ? source.key : tags.joined(separator: " · ")

        descLabel.text = source.description
        descLabel.isHidden = source.description.isEmpty

        enableSwitch.onTintColor = accent
        enableSwitch.isOn = source.enabled
    }

    @objc private func didChangeSwitch() {
        onToggle?(enableSwitch.isOn)
    }
}

@MainActor
private final class ComicRepoSourceCell: UITableViewCell {
    static let reuseId = "ComicRepoSourceCell"

    private let titleLabel = UILabel()
    private let descLabel = UILabel()
    private let actionButton = UIButton(type: .system)
    private var onInstall: (() -> Void)?

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        backgroundColor = Theme.surface

        titleLabel.font = .systemFont(ofSize: 15, weight: .medium)
        titleLabel.textColor = Theme.textPrimary

        descLabel.font = Theme.Font.caption()
        descLabel.textColor = Theme.textSecondary
        descLabel.numberOfLines = 2

        let textStack = UIStackView(arrangedSubviews: [titleLabel, descLabel])
        textStack.axis = .vertical
        textStack.spacing = 2

        actionButton.addTarget(self, action: #selector(didTapAction), for: .touchUpInside)
        actionButton.setContentHuggingPriority(.required, for: .horizontal)
        actionButton.setContentCompressionResistancePriority(.required, for: .horizontal)

        let row = UIStackView(arrangedSubviews: [textStack, actionButton])
        row.axis = .horizontal
        row.alignment = .center
        row.spacing = 12
        row.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(row)

        NSLayoutConstraint.activate([
            row.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 10),
            row.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 16),
            row.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -14),
            row.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(
        entry: ComicRepoSourceData,
        installed: ComicSourceMetaData?,
        isBusy: Bool,
        accent: UIColor,
        onInstall: @escaping () -> Void
    ) {
        self.onInstall = onInstall
        let name = entry.name.isEmpty ? entry.key : entry.name
        titleLabel.text = entry.version.isEmpty ? name : "\(name)  v\(entry.version)"
        descLabel.text = entry.description.isEmpty ? entry.fileName : entry.description
        descLabel.isHidden = (descLabel.text ?? "").isEmpty

        var cfg = UIButton.Configuration.filled()
        cfg.cornerStyle = .capsule
        cfg.contentInsets = NSDirectionalEdgeInsets(top: 6, leading: 14, bottom: 6, trailing: 14)

        if isBusy {
            cfg.title = "安装中…"
            cfg.baseBackgroundColor = Theme.well
            cfg.baseForegroundColor = Theme.textSecondary
            actionButton.isEnabled = false
        } else if let installed {
            let needsUpdate = !entry.version.isEmpty && !installed.version.isEmpty && installed.version != entry.version
            cfg.title = needsUpdate ? "更新" : "已安装"
            cfg.baseBackgroundColor = needsUpdate ? accent : Theme.well
            cfg.baseForegroundColor = needsUpdate ? .white : Theme.textSecondary
            actionButton.isEnabled = needsUpdate
        } else {
            cfg.title = "安装"
            cfg.baseBackgroundColor = accent
            cfg.baseForegroundColor = .white
            actionButton.isEnabled = true
        }
        actionButton.configuration = cfg
    }

    @objc private func didTapAction() {
        onInstall?()
    }
}

@MainActor
private final class ComicRepoSectionHeaderView: UIView {

    private let nameLabel = UILabel()
    private let urlLabel = UILabel()
    private let refreshButton = UIButton(type: .system)
    private let deleteButton = UIButton(type: .system)
    private var onRefresh: (() -> Void)?
    private var onDelete: (() -> Void)?

    override init(frame: CGRect) {
        super.init(frame: frame)

        nameLabel.font = .systemFont(ofSize: 13, weight: .semibold)
        nameLabel.textColor = Theme.textPrimary
        nameLabel.lineBreakMode = .byTruncatingTail

        urlLabel.font = Theme.Font.meta()
        urlLabel.textColor = Theme.textTertiary
        urlLabel.lineBreakMode = .byTruncatingMiddle

        let textStack = UIStackView(arrangedSubviews: [nameLabel, urlLabel])
        textStack.axis = .vertical
        textStack.spacing = 1

        var refCfg = UIButton.Configuration.plain()
        refCfg.image = UIImage(systemName: "arrow.clockwise", withConfiguration: UIImage.SymbolConfiguration(pointSize: 13, weight: .semibold))
        refCfg.contentInsets = NSDirectionalEdgeInsets(top: 4, leading: 6, bottom: 4, trailing: 6)
        refreshButton.configuration = refCfg
        refreshButton.accessibilityLabel = "刷新仓库"
        refreshButton.addTarget(self, action: #selector(didTapRefresh), for: .touchUpInside)

        var delCfg = UIButton.Configuration.plain()
        delCfg.image = UIImage(systemName: "trash", withConfiguration: UIImage.SymbolConfiguration(pointSize: 13, weight: .semibold))
        delCfg.baseForegroundColor = Theme.danger
        delCfg.contentInsets = NSDirectionalEdgeInsets(top: 4, leading: 6, bottom: 4, trailing: 6)
        deleteButton.configuration = delCfg
        deleteButton.accessibilityLabel = "删除仓库"
        deleteButton.addTarget(self, action: #selector(didTapDelete), for: .touchUpInside)

        let row = UIStackView(arrangedSubviews: [textStack, refreshButton, deleteButton])
        row.axis = .horizontal
        row.alignment = .center
        row.spacing = 4
        row.translatesAutoresizingMaskIntoConstraints = false
        addSubview(row)

        NSLayoutConstraint.activate([
            row.topAnchor.constraint(equalTo: topAnchor, constant: 6),
            row.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 20),
            row.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -16),
            row.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -6),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(
        repo: ComicRepoSubscriptionData,
        accent: UIColor,
        onRefresh: @escaping () -> Void,
        onDelete: @escaping () -> Void
    ) {
        self.onRefresh = onRefresh
        self.onDelete = onDelete
        let title = repo.name.isEmpty ? "源仓库" : repo.name
        nameLabel.text = "\(title)（\(repo.sources.count)）"
        urlLabel.text = repo.url
        refreshButton.tintColor = accent
    }

    @objc private func didTapRefresh() { onRefresh?() }
    @objc private func didTapDelete() { onDelete?() }
}
