import UIKit

/// Native declarative UIKit settings controller for any plugin declaring `.settings`
/// (`GET /api/v1/modes/{mode}/settings` and `POST /api/v1/modes/{mode}/settings/action`).
@MainActor
final class PluginSettingsViewController: UIViewController {

    private enum Row {
        case loading
        case empty(String)
        case textInput(CorePluginSettingField, isPassword: Bool)
        case toggle(CorePluginSettingField)
        case select(CorePluginSettingField)
        case button(CorePluginSettingField)
        case listHeader(CorePluginSettingField)
        case listItem(CorePluginSettingField, CorePluginSettingListItem)
        case listEmpty(String)
        case size(AppSize)
    }

    /// A size the app keeps for a plugin (#1450), set in steps on this page.
    fileprivate struct AppSize {
        let title: String
        let footer: String
        let sample: String
        let sampleFont: UIFont
        /// What its buttons act on, for VoiceOver.
        let noun: String
        let id: String
        let percents: ClosedRange<Int>
        let setting: WritableKeyPath<AppSettings, Int>
    }

    private struct TableSection {
        let title: String?
        let footer: String?
        let rows: [Row]
    }

    private let store: AppStore
    let mode: ModeID
    private let onReload: (() -> Void)?

    private(set) var schema: CorePluginSettings?
    private(set) var feedbackMessage: String?
    private(set) var lastErrorMessage: String?
    private(set) var isLoading = false
    private(set) var isSubmitting = false
    private var didReloadContent = false

    /// Current text/password input drafts keyed by `field.key`.
    /// Password fields are never pre-populated from schema values and are cleared after save.
    private var drafts: [String: String] = [:]
    private var tableSections: [TableSection] = []

    private let tableView = UITableView(frame: .zero, style: .insetGrouped)
    private let refreshControl = UIRefreshControl()
    private let headerContainer = UIView()
    private let headerStack = UIStackView()
    private let statusBanner = PluginSettingsBannerView()
    private let feedbackBanner = PluginSettingsBannerView()
    private let errorBanner = PluginSettingsBannerView()
    private var busyBarButton: UIBarButtonItem?
    private var dismissTap: UITapGestureRecognizer?

    private var accentColor: UIColor { Theme.accent(for: mode) }

    init(store: AppStore, mode: ModeID, onReload: (() -> Void)? = nil) {
        self.store = store
        self.mode = mode
        self.onReload = onReload
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = "\(mode.label) 设置"
        navigationItem.largeTitleDisplayMode = .never
        view.backgroundColor = Theme.canvas

        setupNavigationItems()
        setupTableView()
        setupHeaderBanners()
        rebuildTableModel()

        let tap = UITapGestureRecognizer(target: self, action: #selector(dismissKeyboard))
        tap.cancelsTouchesInView = false
        view.addGestureRecognizer(tap)
        dismissTap = tap

        Task { [weak self] in
            await self?.loadSchema()
        }
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        updateTableHeaderLayout()
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        if didReloadContent && (isBeingDismissed || navigationController?.isBeingDismissed == true || isMovingFromParent) {
            didReloadContent = false
            onReload?()
        }
    }

    // MARK: - Setup

    private func setupNavigationItems() {
        if presentingViewController != nil || navigationController?.presentingViewController != nil,
           navigationController?.viewControllers.first === self {
            navigationItem.rightBarButtonItem = UIBarButtonItem(
                title: "完成",
                style: .done,
                target: self,
                action: #selector(didTapClose)
            )
        }
    }

    private func setupTableView() {
        tableView.translatesAutoresizingMaskIntoConstraints = false
        tableView.backgroundColor = Theme.canvas
        tableView.separatorColor = Theme.hairline
        tableView.keyboardDismissMode = .interactive
        tableView.rowHeight = UITableView.automaticDimension
        tableView.estimatedRowHeight = 56
        tableView.sectionHeaderTopPadding = 10
        tableView.cellLayoutMarginsFollowReadableWidth = true
        tableView.dataSource = self
        tableView.delegate = self

        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "status")
        tableView.register(PluginSettingTextFieldCell.self, forCellReuseIdentifier: PluginSettingTextFieldCell.reuseId)
        tableView.register(PluginSettingToggleCell.self, forCellReuseIdentifier: PluginSettingToggleCell.reuseId)
        tableView.register(PluginSettingSelectCell.self, forCellReuseIdentifier: PluginSettingSelectCell.reuseId)
        tableView.register(PluginSettingButtonCell.self, forCellReuseIdentifier: PluginSettingButtonCell.reuseId)
        tableView.register(PluginSettingListHeaderCell.self, forCellReuseIdentifier: PluginSettingListHeaderCell.reuseId)
        tableView.register(PluginSettingListItemCell.self, forCellReuseIdentifier: PluginSettingListItemCell.reuseId)

        tableView.register(PluginSizeCell.self, forCellReuseIdentifier: PluginSizeCell.reuseId)

        refreshControl.tintColor = Theme.textSecondary
        refreshControl.addTarget(self, action: #selector(handlePullToRefresh), for: .valueChanged)
        if !hasOnlyTextSize { tableView.refreshControl = refreshControl }

        view.addSubview(tableView)
        NSLayoutConstraint.activate([
            tableView.topAnchor.constraint(equalTo: view.topAnchor),
            tableView.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            tableView.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            tableView.bottomAnchor.constraint(equalTo: view.bottomAnchor),
        ])
    }

    private func setupHeaderBanners() {
        headerStack.axis = .vertical
        headerStack.spacing = 8
        headerStack.translatesAutoresizingMaskIntoConstraints = false
        headerStack.addArrangedSubview(statusBanner)
        headerStack.addArrangedSubview(feedbackBanner)
        headerStack.addArrangedSubview(errorBanner)

        headerContainer.backgroundColor = .clear
        headerContainer.addSubview(headerStack)
        NSLayoutConstraint.activate([
            headerStack.topAnchor.constraint(equalTo: headerContainer.topAnchor, constant: 12),
            headerStack.leadingAnchor.constraint(equalTo: headerContainer.leadingAnchor, constant: Theme.Space.lg),
            headerStack.trailingAnchor.constraint(equalTo: headerContainer.trailingAnchor, constant: -Theme.Space.lg),
            headerStack.bottomAnchor.constraint(equalTo: headerContainer.bottomAnchor, constant: -4),
        ])
    }

    private func updateHeaderBanners() {
        let statusText = schema?.status.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if !statusText.isEmpty {
            let color = Self.statusColor(for: schema?.statusTone ?? "")
            statusBanner.configure(text: statusText, color: color, showsDot: true)
            statusBanner.isHidden = false
        } else {
            statusBanner.isHidden = true
        }

        let feedback = feedbackMessage?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if !feedback.isEmpty {
            feedbackBanner.configure(text: feedback, color: accentColor, showsDot: false)
            feedbackBanner.isHidden = false
        } else {
            feedbackBanner.isHidden = true
        }

        let err = lastErrorMessage?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if !err.isEmpty {
            errorBanner.configure(text: err, color: Theme.danger, showsDot: false)
            errorBanner.isHidden = false
        } else {
            errorBanner.isHidden = true
        }

        let hasAny = !statusBanner.isHidden || !feedbackBanner.isHidden || !errorBanner.isHidden
        if hasAny {
            if tableView.tableHeaderView !== headerContainer {
                tableView.tableHeaderView = headerContainer
            }
            updateTableHeaderLayout()
        } else {
            tableView.tableHeaderView = UIView(frame: CGRect(x: 0, y: 0, width: 0, height: 4))
        }
    }

    private func updateTableHeaderLayout() {
        guard tableView.tableHeaderView === headerContainer else { return }
        let width = tableView.bounds.width
        guard width > 0 else { return }
        headerContainer.frame.size.width = width
        let target = CGSize(width: width, height: UIView.layoutFittingCompressedSize.height)
        let height = headerContainer.systemLayoutSizeFitting(
            target,
            withHorizontalFittingPriority: .required,
            verticalFittingPriority: .fittingSizeLevel
        ).height
        if abs(headerContainer.frame.height - height) > 0.5 {
            headerContainer.frame = CGRect(x: 0, y: 0, width: width, height: height)
            tableView.tableHeaderView = headerContainer
        }
    }

    private static func statusColor(for rawTone: String) -> UIColor {
        switch rawTone.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "ok", "success": return Theme.positive
        case "warn", "warning": return Theme.warning
        case "error", "danger": return Theme.danger
        default: return Theme.textSecondary
        }
    }

    // MARK: - Schema & Draft Management

    func setDraft(_ value: String, forKey key: String) {
        if isPasswordField(key: key) && value.isEmpty {
            drafts.removeValue(forKey: key)
        } else {
            drafts[key] = value
        }
    }

    func draftValue(forKey key: String) -> String {
        drafts[key] ?? ""
    }

    private func isPasswordField(key: String) -> Bool {
        guard let schema else { return false }
        for section in schema.sections {
            if let field = section.fields.first(where: { $0.key == key }) {
                return field.kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "password"
            }
        }
        return false
    }

    private func applySchema(_ next: CorePluginSettings) {
        schema = next
        let resolvedTitle = next.title.trimmingCharacters(in: .whitespacesAndNewlines)
        title = resolvedTitle.isEmpty ? "\(mode.label) 设置" : resolvedTitle

        // Reset drafts from text fields only; password fields are NEVER pre-filled and always cleared after save.
        var nextDrafts: [String: String] = [:]
        for section in next.sections {
            for field in section.fields {
                let kind = field.kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                if kind == "text" {
                    nextDrafts[field.key] = field.value
                }
            }
        }
        drafts = nextDrafts
        rebuildTableModel()
        updateHeaderBanners()
        tableView.reloadData()
    }

    /// The page has only what the app keeps itself: the plugin has no settings to ask the core for.
    private var hasOnlyTextSize: Bool { mode.hasTextSize && !mode.supportsPluginSettings }

    private func rebuildTableModel() {
        tableSections = hasOnlyTextSize ? [] : pluginSections()
        if mode.hasTextSize {
            let sizes = Self.appSizes.map { TableSection(title: $0.title, footer: $0.footer, rows: [.size($0)]) }
            tableSections.insert(contentsOf: sizes, at: 0)
        }
    }

    private static let appSizes = [
        AppSize(
            title: "首页缩放",
            footer: "「发现」等首页列表的封面、标题、作者和点赞数按这个比例显示，列数随之增减：放大后每行更少，缩小后每行更多。",
            sample: "今天的穿搭分享",
            sampleFont: Theme.Font.cardTitleCompact(),
            noun: "首页卡片",
            id: "browseSize",
            percents: AppSettings.xhsBrowsePercents,
            setting: \.xhsBrowsePercent
        ),
        AppSize(
            title: "文字大小",
            footer: "笔记的标题、正文、评论和回复按这个大小显示。图片和按钮不变，也不影响其他插件。",
            sample: "今天的穿搭分享，评论和回复也是这个大小",
            sampleFont: .systemFont(ofSize: 15.5),
            noun: "文字",
            id: "textSize",
            percents: AppSettings.xhsTextPercents,
            setting: \.xhsTextPercent
        ),
    ]

    private func pluginSections() -> [TableSection] {
        guard let schema else {
            return [
                TableSection(
                    title: nil,
                    footer: nil,
                    rows: [isLoading ? .loading : .empty(lastErrorMessage ?? "暂无可配置项")]
                ),
            ]
        }

        if schema.sections.isEmpty {
            return [
                TableSection(title: nil, footer: nil, rows: [.empty("暂无可配置项")]),
            ]
        }

        return schema.sections.map { section in
            var rows: [Row] = []
            for field in section.fields {
                let kind = field.kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                switch kind {
                case "text":
                    rows.append(.textInput(field, isPassword: false))
                case "password":
                    rows.append(.textInput(field, isPassword: true))
                case "toggle":
                    rows.append(.toggle(field))
                case "select":
                    rows.append(.select(field))
                case "button":
                    rows.append(.button(field))
                case "list":
                    if !field.label.isEmpty || !field.description.isEmpty {
                        rows.append(.listHeader(field))
                    }
                    if field.items.isEmpty {
                        rows.append(.listEmpty("暂无条目"))
                    } else {
                        for item in field.items {
                            rows.append(.listItem(field, item))
                        }
                    }
                default:
                    continue
                }
            }
            let titleText = section.title.trimmingCharacters(in: .whitespacesAndNewlines)
            let descText = section.description.trimmingCharacters(in: .whitespacesAndNewlines)
            return TableSection(
                title: titleText.isEmpty ? nil : titleText,
                footer: descText.isEmpty ? nil : descText,
                rows: rows
            )
        }
    }

    func loadSchema() async {
        guard !hasOnlyTextSize else { return }
        isLoading = true
        lastErrorMessage = nil
        if schema == nil {
            rebuildTableModel()
            tableView.reloadData()
        }
        defer {
            isLoading = false
            refreshControl.endRefreshing()
        }
        do {
            let loaded = try await store.pluginSettings(mode: mode)
            applySchema(loaded)
        } catch {
            lastErrorMessage = error.localizedDescription
            rebuildTableModel()
            updateHeaderBanners()
            tableView.reloadData()
        }
    }

    /// Builds the payload sent for a field action.
    /// For `"button"` fields, collects all current non-empty `"text"` / `"password"` drafts in the form
    /// alongside `"key": field.key` so multi-field forms submit in one tap.
    func buildActionPayload(for field: CorePluginSettingField, extra: [String: String] = [:]) -> [String: String] {
        let kind = field.kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        var payload: [String: String] = [:]
        if kind == "button", let schema {
            for section in schema.sections {
                for f in section.fields {
                    let fKind = f.kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                    if fKind == "text" || fKind == "password" {
                        if let val = drafts[f.key], !val.isEmpty {
                            payload[f.key] = val
                        }
                    }
                }
            }
        }
        payload["key"] = field.key
        for (k, v) in extra {
            payload[k] = v
        }
        return payload
    }

    @discardableResult
    func submitAction(for field: CorePluginSettingField, extra: [String: String] = [:]) async -> CorePluginSettingActionResult? {
        guard !isSubmitting else { return nil }
        let actionId = field.actionId.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            ? field.key
            : field.actionId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !actionId.isEmpty else { return nil }

        view.endEditing(true)
        let payload = buildActionPayload(for: field, extra: extra)

        isSubmitting = true
        lastErrorMessage = nil
        updateBusyState()
        defer {
            isSubmitting = false
            updateBusyState()
        }

        do {
            let result = try await store.callPluginSettingAction(mode: mode, actionId: actionId, payload: payload)
            let msg = result.message.trimmingCharacters(in: .whitespacesAndNewlines)
            feedbackMessage = msg.isEmpty ? nil : msg
            if let updatedSchema = result.schema {
                applySchema(updatedSchema)
            } else {
                // Clear password drafts and refresh schema from server.
                clearPasswordDrafts()
                await loadSchema()
            }
            if !msg.isEmpty && view.window != nil {
                ToastPresenter.show(msg, in: self)
            }
            if result.reload {
                didReloadContent = true
            }
            return result
        } catch {
            lastErrorMessage = error.localizedDescription
            updateHeaderBanners()
            if view.window != nil {
                ToastPresenter.show(error.localizedDescription, in: self)
            }
            return nil
        }
    }

    private func clearPasswordDrafts() {
        guard let schema else { return }
        for section in schema.sections {
            for field in section.fields {
                if field.kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "password" {
                    drafts.removeValue(forKey: field.key)
                }
            }
        }
    }

    private func updateBusyState() {
        if isSubmitting {
            let spinner = UIActivityIndicatorView(style: .medium)
            spinner.startAnimating()
            let item = UIBarButtonItem(customView: spinner)
            busyBarButton = item
            navigationItem.leftBarButtonItem = item
        } else if busyBarButton != nil {
            navigationItem.leftBarButtonItem = nil
            busyBarButton = nil
        }
        tableView.isUserInteractionEnabled = !isSubmitting
    }

    // MARK: - Actions

    @objc private func handlePullToRefresh() {
        Task { [weak self] in
            await self?.loadSchema()
        }
    }

    @objc private func didTapClose() {
        dismiss(animated: true)
    }

    @objc private func dismissKeyboard() {
        view.endEditing(true)
    }
}

// MARK: - UITableViewDataSource & UITableViewDelegate

extension PluginSettingsViewController: UITableViewDataSource, UITableViewDelegate {

    func numberOfSections(in tableView: UITableView) -> Int {
        tableSections.count
    }

    func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? {
        tableSections[section].title
    }

    func tableView(_ tableView: UITableView, titleForFooterInSection section: Int) -> String? {
        tableSections[section].footer
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        tableSections[section].rows.count
    }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let row = tableSections[indexPath.section].rows[indexPath.row]
        switch row {
        case .loading:
            let cell = tableView.dequeueReusableCell(withIdentifier: "status", for: indexPath)
            var config = cell.defaultContentConfiguration()
            config.text = "正在加载插件设置…"
            config.textProperties.color = Theme.textSecondary
            cell.contentConfiguration = config
            applyNativeSettingsCellChrome(cell, selectable: false)
            return cell

        case .empty(let message), .listEmpty(let message):
            let cell = tableView.dequeueReusableCell(withIdentifier: "status", for: indexPath)
            var config = cell.defaultContentConfiguration()
            config.text = message
            config.textProperties.color = Theme.textSecondary
            config.textProperties.font = Theme.Font.caption()
            cell.contentConfiguration = config
            applyNativeSettingsCellChrome(cell, selectable: false)
            return cell

        case .size(let size):
            let cell = tableView.dequeueReusableCell(withIdentifier: PluginSizeCell.reuseId, for: indexPath) as! PluginSizeCell
            cell.configure(size, percent: store.settings[keyPath: size.setting]) { [weak self, weak cell] percent in
                guard let self else { return }
                self.store.settings[keyPath: size.setting] = percent
                cell?.show(percent)
                self.tableView.performBatchUpdates(nil) // the sample's height
            }
            return cell

        case .textInput(let field, let isPassword):
            let cell = tableView.dequeueReusableCell(
                withIdentifier: PluginSettingTextFieldCell.reuseId,
                for: indexPath
            ) as! PluginSettingTextFieldCell
            let currentText = isPassword ? (drafts[field.key] ?? "") : (drafts[field.key] ?? field.value)
            let placeholder: String
            if isPassword && field.hasSecret {
                placeholder = field.placeholder.isEmpty ? "已保存密钥（留空保持不变）" : field.placeholder
            } else {
                placeholder = field.placeholder
            }
            let badgeText = field.badge.isEmpty ? (isPassword && field.hasSecret ? "已保存" : "") : field.badge
            let inlineButtonTitle: String?
            if !field.buttonLabel.isEmpty {
                inlineButtonTitle = field.buttonLabel
            } else if !field.actionId.isEmpty {
                inlineButtonTitle = "保存"
            } else {
                inlineButtonTitle = nil
            }
            cell.configure(
                label: field.label.isEmpty ? field.key : field.label,
                description: field.description,
                text: currentText,
                placeholder: placeholder,
                badge: badgeText,
                isPassword: isPassword,
                inlineButtonTitle: inlineButtonTitle,
                accent: accentColor,
                onChange: { [weak self] newValue in
                    self?.setDraft(newValue, forKey: field.key)
                },
                onInlineSubmit: { [weak self] currentValue in
                    guard let self else { return }
                    self.setDraft(currentValue, forKey: field.key)
                    Task {
                        await self.submitAction(for: field, extra: ["value": currentValue])
                    }
                }
            )
            return cell

        case .toggle(let field):
            let cell = tableView.dequeueReusableCell(
                withIdentifier: PluginSettingToggleCell.reuseId,
                for: indexPath
            ) as! PluginSettingToggleCell
            cell.configure(
                title: field.label.isEmpty ? field.key : field.label,
                description: field.description,
                isOn: field.boolValue,
                accent: accentColor
            ) { [weak self] isOn in
                guard let self else { return }
                Task {
                    await self.submitAction(for: field, extra: ["value": isOn ? "true" : "false"])
                }
            }
            return cell

        case .select(let field):
            let cell = tableView.dequeueReusableCell(
                withIdentifier: PluginSettingSelectCell.reuseId,
                for: indexPath
            ) as! PluginSettingSelectCell
            cell.configure(
                title: field.label.isEmpty ? field.key : field.label,
                description: field.description,
                selectedValue: field.value,
                options: field.options
            ) { [weak self] selectedOption in
                guard let self else { return }
                Task {
                    await self.submitAction(for: field, extra: ["value": selectedOption.value])
                }
            }
            return cell

        case .button(let field):
            let cell = tableView.dequeueReusableCell(
                withIdentifier: PluginSettingButtonCell.reuseId,
                for: indexPath
            ) as! PluginSettingButtonCell
            let buttonTitle = field.buttonLabel.isEmpty ? (field.label.isEmpty ? field.key : field.label) : field.buttonLabel
            cell.configure(
                title: buttonTitle,
                description: field.description,
                accent: accentColor
            ) { [weak self] in
                guard let self else { return }
                Task {
                    await self.submitAction(for: field)
                }
            }
            return cell

        case .listHeader(let field):
            let cell = tableView.dequeueReusableCell(
                withIdentifier: PluginSettingListHeaderCell.reuseId,
                for: indexPath
            ) as! PluginSettingListHeaderCell
            cell.configure(
                title: field.label.isEmpty ? field.key : field.label,
                description: field.description
            )
            return cell

        case .listItem(let field, let item):
            let cell = tableView.dequeueReusableCell(
                withIdentifier: PluginSettingListItemCell.reuseId,
                for: indexPath
            ) as! PluginSettingListItemCell
            cell.configure(
                item: item,
                accent: accentColor,
                onToggle: { [weak self] isOn in
                    guard let self else { return }
                    Task {
                        await self.submitAction(
                            for: field,
                            extra: [
                                "item_id": item.id,
                                "op": "toggle",
                                "enabled": isOn ? "true" : "false",
                            ]
                        )
                    }
                },
                onRemove: { [weak self] in
                    guard let self else { return }
                    Task {
                        await self.submitAction(
                            for: field,
                            extra: [
                                "item_id": item.id,
                                "op": "remove",
                            ]
                        )
                    }
                }
            )
            return cell
        }
    }
}

// MARK: - Supporting Views & Cells

@MainActor
private final class PluginSettingsBannerView: UIView {
    private let dotView = UIView()
    private let textLabel = UILabel()

    override init(frame: CGRect) {
        super.init(frame: frame)
        applyContinuousCorners(Theme.Radius.control)
        layer.borderWidth = 1

        dotView.layer.cornerRadius = 4
        dotView.translatesAutoresizingMaskIntoConstraints = false

        textLabel.font = Theme.Font.caption()
        textLabel.numberOfLines = 0

        let stack = UIStackView(arrangedSubviews: [dotView, textLabel])
        stack.axis = .horizontal
        stack.alignment = .center
        stack.spacing = 8
        stack.translatesAutoresizingMaskIntoConstraints = false
        addSubview(stack)

        NSLayoutConstraint.activate([
            dotView.widthAnchor.constraint(equalToConstant: 8),
            dotView.heightAnchor.constraint(equalToConstant: 8),
            stack.topAnchor.constraint(equalTo: topAnchor, constant: 10),
            stack.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -10),
            stack.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 12),
            stack.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -12),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(text: String, color: UIColor, showsDot: Bool) {
        dotView.isHidden = !showsDot
        dotView.backgroundColor = color
        textLabel.text = text
        textLabel.textColor = color
        backgroundColor = color.withAlphaComponent(0.12)
        layer.borderColor = color.withAlphaComponent(0.28).cgColor
    }
}

@MainActor
private final class PluginSettingTextFieldCell: UITableViewCell, UITextFieldDelegate {
    static let reuseId = "PluginSettingTextFieldCell"

    private let titleLabel = UILabel()
    private let badgePill = PillBadgeView()
    private let descriptionLabel = UILabel()
    private let textField = UITextField()
    private let saveButton = UIButton(type: .system)

    private var onChange: ((String) -> Void)?
    private var onInlineSubmit: ((String) -> Void)?
    private var hasInlineAction = false

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        applyNativeSettingsCellChrome(self, selectable: false)

        titleLabel.font = Theme.Font.cardTitleCompact()
        titleLabel.textColor = Theme.textPrimary

        descriptionLabel.font = Theme.Font.meta()
        descriptionLabel.textColor = Theme.textSecondary
        descriptionLabel.numberOfLines = 0

        textField.font = Theme.Font.body()
        textField.textColor = Theme.textPrimary
        textField.backgroundColor = Theme.surfaceElevated
        textField.applyContinuousCorners(10)
        textField.autocorrectionType = .no
        textField.autocapitalizationType = .none
        textField.spellCheckingType = .no
        textField.clearButtonMode = .whileEditing
        textField.leftView = UIView(frame: CGRect(x: 0, y: 0, width: 10, height: 1))
        textField.leftViewMode = .always
        textField.delegate = self
        textField.addTarget(self, action: #selector(editingChanged), for: .editingChanged)
        textField.translatesAutoresizingMaskIntoConstraints = false
        textField.heightAnchor.constraint(equalToConstant: 40).isActive = true

        var btnConfig = UIButton.Configuration.filled()
        btnConfig.cornerStyle = .medium
        btnConfig.buttonSize = .small
        btnConfig.contentInsets = NSDirectionalEdgeInsets(top: 8, leading: 14, bottom: 8, trailing: 14)
        saveButton.configuration = btnConfig
        saveButton.addTarget(self, action: #selector(didTapSave), for: .touchUpInside)
        saveButton.setContentHuggingPriority(.required, for: .horizontal)
        saveButton.setContentCompressionResistancePriority(.required, for: .horizontal)

        let headRow = UIStackView(arrangedSubviews: [titleLabel, badgePill, UIView()])
        headRow.axis = .horizontal
        headRow.alignment = .center
        headRow.spacing = 6

        let inputRow = UIStackView(arrangedSubviews: [textField, saveButton])
        inputRow.axis = .horizontal
        inputRow.alignment = .center
        inputRow.spacing = 8

        let stack = UIStackView(arrangedSubviews: [headRow, inputRow, descriptionLabel])
        stack.axis = .vertical
        stack.spacing = 6
        stack.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(stack)

        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 12),
            stack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -12),
            stack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: Theme.Space.lg),
            stack.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -Theme.Space.lg),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(
        label: String,
        description: String,
        text: String,
        placeholder: String,
        badge: String,
        isPassword: Bool,
        inlineButtonTitle: String?,
        accent: UIColor,
        onChange: @escaping (String) -> Void,
        onInlineSubmit: @escaping (String) -> Void
    ) {
        self.onChange = onChange
        self.onInlineSubmit = onInlineSubmit
        self.hasInlineAction = inlineButtonTitle != nil

        titleLabel.text = label
        if !badge.isEmpty {
            badgePill.configure(text: badge, fill: accent.withAlphaComponent(0.14), ink: accent)
            badgePill.isHidden = false
        } else {
            badgePill.isHidden = true
        }

        descriptionLabel.text = description
        descriptionLabel.isHidden = description.isEmpty

        textField.isSecureTextEntry = isPassword
        textField.textContentType = isPassword ? .password : nil
        textField.keyboardType = isPassword ? .default : .URL
        textField.returnKeyType = inlineButtonTitle != nil ? .done : .default
        textField.placeholder = placeholder
        textField.text = text

        if let inlineButtonTitle {
            saveButton.isHidden = false
            var cfg = saveButton.configuration ?? .filled()
            cfg.title = inlineButtonTitle
            cfg.baseBackgroundColor = accent
            cfg.baseForegroundColor = .white
            saveButton.configuration = cfg
        } else {
            saveButton.isHidden = true
        }
    }

    @objc private func editingChanged() {
        onChange?(textField.text ?? "")
    }

    @objc private func didTapSave() {
        onInlineSubmit?(textField.text ?? "")
    }

    func textFieldShouldReturn(_ textField: UITextField) -> Bool {
        textField.resignFirstResponder()
        if hasInlineAction {
            onInlineSubmit?(textField.text ?? "")
        }
        return true
    }
}

/// `A−  110%  A+` over a sample at that size, and 恢复默认.
@MainActor
private final class PluginSizeCell: UITableViewCell {
    static let reuseId = "PluginSizeCell"
    private static let step = 10

    private let sample = UILabel()
    private let value = UILabel()
    private let smaller = UIButton(type: .system)
    private let larger = UIButton(type: .system)
    private let reset = UIButton(type: .system)
    private var size: PluginSettingsViewController.AppSize?
    private var percent = 100
    private var onChange: ((Int) -> Void)?

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        applyNativeSettingsCellChrome(self, selectable: false)

        sample.textColor = Theme.textPrimary
        sample.numberOfLines = 0

        value.font = Theme.Font.tabularMeta(size: 15, weight: .semibold)
        value.textColor = Theme.textPrimary
        value.textAlignment = .center

        setUp(smaller, title: "A−") { $0 - Self.step }
        setUp(larger, title: "A+") { $0 + Self.step }
        setUp(reset, title: "恢复默认") { _ in 100 }

        let controls = UIStackView(arrangedSubviews: [smaller, value, larger, UIView(), reset])
        controls.alignment = .center
        controls.spacing = 8
        let stack = UIStackView(arrangedSubviews: [sample, controls])
        stack.axis = .vertical
        stack.spacing = 14
        stack.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(stack)
        NSLayoutConstraint.activate([
            value.widthAnchor.constraint(equalToConstant: 56),
            smaller.widthAnchor.constraint(equalToConstant: 48),
            larger.widthAnchor.constraint(equalToConstant: 48),
            stack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 14),
            stack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -12),
            stack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: Theme.Space.lg),
            stack.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -Theme.Space.lg),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    private func setUp(_ button: UIButton, title: String, next: @escaping (Int) -> Int) {
        var config = button === reset ? UIButton.Configuration.plain() : .gray()
        config.title = title
        config.baseForegroundColor = Theme.textPrimary
        config.contentInsets = NSDirectionalEdgeInsets(top: 8, leading: 4, bottom: 8, trailing: 4)
        button.configuration = config
        button.addAction(UIAction { [weak self] _ in
            guard let self else { return }
            UIImpactFeedbackGenerator(style: .light).impactOccurred()
            self.onChange?(next(self.percent))
        }, for: .touchUpInside)
    }

    func configure(_ size: PluginSettingsViewController.AppSize, percent: Int, onChange: @escaping (Int) -> Void) {
        self.size = size
        self.onChange = onChange
        sample.text = size.sample
        smaller.accessibilityLabel = "缩小\(size.noun)"
        larger.accessibilityLabel = "放大\(size.noun)"
        reset.accessibilityLabel = "恢复默认\(size.noun)大小"
        sample.accessibilityIdentifier = "\(size.id).sample"
        value.accessibilityIdentifier = "\(size.id).value"
        smaller.accessibilityIdentifier = "\(size.id).smaller"
        larger.accessibilityIdentifier = "\(size.id).larger"
        reset.accessibilityIdentifier = "\(size.id).reset"
        show(percent)
    }

    func show(_ percent: Int) {
        guard let size else { return }
        self.percent = percent
        sample.font = size.sampleFont.withSize(size.sampleFont.pointSize * CGFloat(percent) / 100)
        value.text = "\(percent)%"
        smaller.isEnabled = percent > size.percents.lowerBound
        larger.isEnabled = percent < size.percents.upperBound
        reset.isEnabled = percent != 100
    }
}

@MainActor
private final class PluginSettingToggleCell: UITableViewCell {
    static let reuseId = "PluginSettingToggleCell"

    private let titleLabel = UILabel()
    private let descriptionLabel = UILabel()
    private let toggle = UISwitch()
    private var onToggle: ((Bool) -> Void)?

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        applyNativeSettingsCellChrome(self, selectable: false)

        titleLabel.font = Theme.Font.body()
        titleLabel.textColor = Theme.textPrimary

        descriptionLabel.font = Theme.Font.meta()
        descriptionLabel.textColor = Theme.textSecondary
        descriptionLabel.numberOfLines = 0

        let textStack = UIStackView(arrangedSubviews: [titleLabel, descriptionLabel])
        textStack.axis = .vertical
        textStack.spacing = 2
        textStack.translatesAutoresizingMaskIntoConstraints = false

        toggle.translatesAutoresizingMaskIntoConstraints = false
        toggle.addTarget(self, action: #selector(toggleChanged), for: .valueChanged)

        contentView.addSubview(textStack)
        contentView.addSubview(toggle)

        let minHeight = contentView.heightAnchor.constraint(greaterThanOrEqualToConstant: 48)
        minHeight.priority = .defaultHigh
        NSLayoutConstraint.activate([
            minHeight,
            textStack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: Theme.Space.lg),
            textStack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 10),
            textStack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
            textStack.trailingAnchor.constraint(lessThanOrEqualTo: toggle.leadingAnchor, constant: -Theme.Space.md),

            toggle.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -Theme.Space.lg),
            toggle.centerYAnchor.constraint(equalTo: contentView.centerYAnchor),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(title: String, description: String, isOn: Bool, accent: UIColor, onToggle: @escaping (Bool) -> Void) {
        titleLabel.text = title
        descriptionLabel.text = description
        descriptionLabel.isHidden = description.isEmpty
        toggle.onTintColor = Theme.positive
        toggle.setOn(isOn, animated: false)
        self.onToggle = onToggle
    }

    @objc private func toggleChanged() {
        onToggle?(toggle.isOn)
    }
}

@MainActor
private final class PluginSettingSelectCell: UITableViewCell {
    static let reuseId = "PluginSettingSelectCell"

    private let titleLabel = UILabel()
    private let descriptionLabel = UILabel()
    private let pickerButton = UIButton(type: .system)

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        applyNativeSettingsCellChrome(self, selectable: false)

        titleLabel.font = Theme.Font.body()
        titleLabel.textColor = Theme.textPrimary

        descriptionLabel.font = Theme.Font.meta()
        descriptionLabel.textColor = Theme.textSecondary
        descriptionLabel.numberOfLines = 0

        let textStack = UIStackView(arrangedSubviews: [titleLabel, descriptionLabel])
        textStack.axis = .vertical
        textStack.spacing = 2
        textStack.translatesAutoresizingMaskIntoConstraints = false

        var config = UIButton.Configuration.plain()
        config.baseForegroundColor = Theme.textSecondary
        config.contentInsets = NSDirectionalEdgeInsets(top: 6, leading: 8, bottom: 6, trailing: 0)
        if #available(iOS 16.0, *) {
            config.indicator = .popup
        } else {
            config.image = UIImage(systemName: "chevron.up.chevron.down", withConfiguration: UIImage.SymbolConfiguration(pointSize: 11, weight: .medium))
            config.imagePlacement = .trailing
            config.imagePadding = 4
        }
        pickerButton.configuration = config
        pickerButton.showsMenuAsPrimaryAction = true
        pickerButton.setContentHuggingPriority(.required, for: .horizontal)
        pickerButton.setContentCompressionResistancePriority(.required, for: .horizontal)
        pickerButton.translatesAutoresizingMaskIntoConstraints = false

        contentView.addSubview(textStack)
        contentView.addSubview(pickerButton)

        let minHeight = contentView.heightAnchor.constraint(greaterThanOrEqualToConstant: 48)
        minHeight.priority = .defaultHigh
        NSLayoutConstraint.activate([
            minHeight,
            textStack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: Theme.Space.lg),
            textStack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 10),
            textStack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
            textStack.trailingAnchor.constraint(lessThanOrEqualTo: pickerButton.leadingAnchor, constant: -Theme.Space.md),

            pickerButton.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -Theme.Space.lg),
            pickerButton.centerYAnchor.constraint(equalTo: contentView.centerYAnchor),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(
        title: String,
        description: String,
        selectedValue: String,
        options: [CoreFilterOption],
        onSelect: @escaping (CoreFilterOption) -> Void
    ) {
        titleLabel.text = title
        descriptionLabel.text = description
        descriptionLabel.isHidden = description.isEmpty

        let current = options.first(where: { $0.value == selectedValue }) ?? options.first
        var cfg = pickerButton.configuration ?? .plain()
        cfg.title = current.map { $0.label.isEmpty ? $0.value : $0.label } ?? selectedValue
        pickerButton.configuration = cfg

        let actions = options.map { option in
            let optLabel = option.label.isEmpty ? option.value : option.label
            return UIAction(
                title: optLabel,
                state: option.value == selectedValue ? .on : .off
            ) { _ in
                UIImpactFeedbackGenerator(style: .light).impactOccurred()
                onSelect(option)
            }
        }
        pickerButton.menu = UIMenu(children: actions)
    }
}

@MainActor
private final class PluginSettingButtonCell: UITableViewCell {
    static let reuseId = "PluginSettingButtonCell"

    private let actionButton = UIButton(type: .system)
    private let descriptionLabel = UILabel()
    private var onTap: (() -> Void)?

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        applyNativeSettingsCellChrome(self, selectable: false)

        var cfg = UIButton.Configuration.filled()
        cfg.cornerStyle = .medium
        cfg.contentInsets = NSDirectionalEdgeInsets(top: 11, leading: 16, bottom: 11, trailing: 16)
        actionButton.configuration = cfg
        actionButton.addTarget(self, action: #selector(didTap), for: .touchUpInside)

        descriptionLabel.font = Theme.Font.meta()
        descriptionLabel.textColor = Theme.textSecondary
        descriptionLabel.numberOfLines = 0
        descriptionLabel.textAlignment = .center

        let stack = UIStackView(arrangedSubviews: [actionButton, descriptionLabel])
        stack.axis = .vertical
        stack.spacing = 6
        stack.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(stack)

        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 10),
            stack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
            stack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: Theme.Space.lg),
            stack.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -Theme.Space.lg),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(title: String, description: String, accent: UIColor, onTap: @escaping () -> Void) {
        self.onTap = onTap
        var cfg = actionButton.configuration ?? .filled()
        cfg.title = title
        cfg.baseBackgroundColor = accent
        cfg.baseForegroundColor = .white
        cfg.attributedTitle = AttributedString(
            title,
            attributes: AttributeContainer([.font: UIFont.systemFont(ofSize: 15, weight: .semibold)])
        )
        actionButton.configuration = cfg
        descriptionLabel.text = description
        descriptionLabel.isHidden = description.isEmpty
    }

    @objc private func didTap() {
        UIImpactFeedbackGenerator(style: .medium).impactOccurred()
        onTap?()
    }
}

@MainActor
private final class PluginSettingListHeaderCell: UITableViewCell {
    static let reuseId = "PluginSettingListHeaderCell"

    private let titleLabel = UILabel()
    private let descriptionLabel = UILabel()

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        applyNativeSettingsCellChrome(self, selectable: false)

        titleLabel.font = Theme.Font.cardTitleCompact()
        titleLabel.textColor = Theme.textPrimary

        descriptionLabel.font = Theme.Font.meta()
        descriptionLabel.textColor = Theme.textSecondary
        descriptionLabel.numberOfLines = 0

        let stack = UIStackView(arrangedSubviews: [titleLabel, descriptionLabel])
        stack.axis = .vertical
        stack.spacing = 2
        stack.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(stack)

        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 10),
            stack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
            stack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: Theme.Space.lg),
            stack.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -Theme.Space.lg),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(title: String, description: String) {
        titleLabel.text = title
        descriptionLabel.text = description
        descriptionLabel.isHidden = description.isEmpty
    }
}

@MainActor
private final class PluginSettingListItemCell: UITableViewCell {
    static let reuseId = "PluginSettingListItemCell"

    private let titleLabel = UILabel()
    private let badgePill = PillBadgeView()
    private let subtitleLabel = UILabel()
    private let toggle = UISwitch()
    private let removeButton = UIButton(type: .system)

    private var onToggle: ((Bool) -> Void)?
    private var onRemove: (() -> Void)?

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        applyNativeSettingsCellChrome(self, selectable: false)

        titleLabel.font = Theme.Font.body()
        titleLabel.textColor = Theme.textPrimary
        titleLabel.numberOfLines = 1

        subtitleLabel.font = Theme.Font.meta()
        subtitleLabel.textColor = Theme.textSecondary
        subtitleLabel.numberOfLines = 2

        let titleRow = UIStackView(arrangedSubviews: [titleLabel, badgePill, UIView()])
        titleRow.axis = .horizontal
        titleRow.alignment = .center
        titleRow.spacing = 6

        let textStack = UIStackView(arrangedSubviews: [titleRow, subtitleLabel])
        textStack.axis = .vertical
        textStack.spacing = 3

        toggle.onTintColor = Theme.positive
        toggle.addTarget(self, action: #selector(didToggle), for: .valueChanged)

        var rmCfg = UIButton.Configuration.tinted()
        rmCfg.baseBackgroundColor = Theme.danger
        rmCfg.baseForegroundColor = Theme.danger
        rmCfg.cornerStyle = .capsule
        rmCfg.buttonSize = .mini
        rmCfg.image = UIImage(systemName: "trash")
        rmCfg.title = "移除"
        rmCfg.imagePadding = 4
        removeButton.configuration = rmCfg
        removeButton.addTarget(self, action: #selector(didTapRemove), for: .touchUpInside)
        removeButton.setContentHuggingPriority(.required, for: .horizontal)
        removeButton.setContentCompressionResistancePriority(.required, for: .horizontal)

        let controlsStack = UIStackView(arrangedSubviews: [toggle, removeButton])
        controlsStack.axis = .horizontal
        controlsStack.alignment = .center
        controlsStack.spacing = 8
        controlsStack.setContentHuggingPriority(.required, for: .horizontal)

        let row = UIStackView(arrangedSubviews: [textStack, controlsStack])
        row.axis = .horizontal
        row.alignment = .center
        row.spacing = 10
        row.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(row)

        NSLayoutConstraint.activate([
            row.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 10),
            row.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
            row.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: Theme.Space.lg),
            row.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -Theme.Space.lg),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(
        item: CorePluginSettingListItem,
        accent: UIColor,
        onToggle: @escaping (Bool) -> Void,
        onRemove: @escaping () -> Void
    ) {
        self.onToggle = onToggle
        self.onRemove = onRemove

        titleLabel.text = item.title.isEmpty ? item.id : item.title
        subtitleLabel.text = item.subtitle
        subtitleLabel.isHidden = item.subtitle.isEmpty

        if !item.badge.isEmpty {
            badgePill.configure(text: item.badge, fill: accent.withAlphaComponent(0.14), ink: accent)
            badgePill.isHidden = false
        } else {
            badgePill.isHidden = true
        }

        toggle.isHidden = !item.hasToggle
        toggle.setOn(item.enabled, animated: false)
        removeButton.isHidden = !item.removable
    }

    @objc private func didToggle() {
        onToggle?(toggle.isOn)
    }

    @objc private func didTapRemove() {
        onRemove?()
    }
}
