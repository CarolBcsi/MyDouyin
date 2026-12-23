import UIKit

/// What both 私信 pages share: a list or why there is none, and a read now, on return to the
/// foreground, and once a minute while the page is on screen. Nothing reads behind another page
/// or in the background.
@MainActor
class DouyinDMPageController: UIViewController {
    /// Longer than the 30 s the core serves one read of the inbox for, and than the desktop's 40 s.
    static var pollSeconds = 60.0

    let store: AppStore
    let router: AppRouting
    let tableView = UITableView(frame: .zero, style: .plain)
    private let spinner = UIActivityIndicatorView(style: .medium)
    private let messageLabel = UILabel()
    private let actionButton = UIButton(configuration: .filled())
    private var needsLogin = false
    private var pollTask: Task<Void, Never>?
    private var isOnScreen = false

    init(store: AppStore, router: AppRouting) {
        self.store = store
        self.router = router
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    /// Reads the page's data and shows it.
    func read(refresh: Bool) async throws {}
    var isEmpty: Bool { true }
    var emptyText: String { "" }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = Theme.canvas
        navigationItem.largeTitleDisplayMode = .never

        tableView.backgroundColor = Theme.canvas
        tableView.separatorStyle = .none
        tableView.rowHeight = UITableView.automaticDimension
        tableView.cellLayoutMarginsFollowReadableWidth = true
        tableView.refreshControl = UIRefreshControl()
        tableView.refreshControl?.addAction(UIAction { [weak self] _ in
            Task { await self?.load(refresh: true) }
        }, for: .valueChanged)

        messageLabel.font = Theme.Font.body()
        messageLabel.textColor = Theme.textTertiary
        messageLabel.textAlignment = .center
        messageLabel.numberOfLines = 0
        actionButton.configuration?.cornerStyle = .capsule
        actionButton.configuration?.baseBackgroundColor = Theme.accent(for: .douyin)
        actionButton.addAction(UIAction { [weak self] _ in self?.didTapStatusAction() }, for: .touchUpInside)
        spinner.hidesWhenStopped = true
        spinner.startAnimating()
        actionButton.isHidden = true
        let status = UIStackView(arrangedSubviews: [spinner, messageLabel, actionButton])
        status.axis = .vertical
        status.alignment = .center
        status.spacing = 14

        for subview in [tableView, status] {
            subview.translatesAutoresizingMaskIntoConstraints = false
            view.addSubview(subview)
        }
        NSLayoutConstraint.activate([
            tableView.topAnchor.constraint(equalTo: view.topAnchor),
            tableView.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            tableView.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            status.centerXAnchor.constraint(equalTo: view.centerXAnchor),
            status.centerYAnchor.constraint(equalTo: view.centerYAnchor, constant: -40),
            status.widthAnchor.constraint(lessThanOrEqualTo: view.widthAnchor, constant: -64),
        ])

        let center = NotificationCenter.default
        center.addObserver(self, selector: #selector(didEnterBackground), name: UIApplication.didEnterBackgroundNotification, object: nil)
        center.addObserver(self, selector: #selector(resume), name: UIApplication.willEnterForegroundNotification, object: nil)
        center.addObserver(self, selector: #selector(resume), name: .myDouyinAuthDidChange, object: store)
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        isOnScreen = true
        resume()
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        isOnScreen = false
        pollTask?.cancel()
    }

    @objc private func didEnterBackground() {
        pollTask?.cancel()
    }

    @objc private func resume() {
        guard isOnScreen else { return }
        pollTask?.cancel()
        pollTask = Task { [weak self] in
            while !Task.isCancelled {
                await self?.load(refresh: false)
                try? await Task.sleepCompat(milliseconds: Int(Self.pollSeconds * 1000))
            }
        }
    }

    private func load(refresh: Bool) async {
        do {
            try await read(refresh: refresh)
            guard !Task.isCancelled else { return }
            showStatus(isEmpty ? emptyText : nil, action: nil)
        } catch {
            guard !Task.isCancelled else { return }
            if case .server(_, let detail)? = error as? CoreClientError, detail.action == .login {
                needsLogin = true
                showStatus("登录抖音后才能查看和发送私信", action: "去登录")
            } else if isEmpty {
                needsLogin = false
                showStatus(PlaybackEngine.message(for: error), action: "重试")
            } else if refresh {
                ToastPresenter.show(PlaybackEngine.message(for: error), in: self) // the list read before stays
            }
        }
        tableView.refreshControl?.endRefreshing()
    }

    /// nil shows the list.
    func showStatus(_ message: String?, action: String?) {
        spinner.stopAnimating()
        tableView.isHidden = action != nil
        messageLabel.text = message
        messageLabel.isHidden = message == nil
        actionButton.configuration?.title = action
        actionButton.isHidden = action == nil
    }

    private func didTapStatusAction() {
        if needsLogin {
            router.openAccounts(highlighting: .douyin, from: self)
        } else {
            resume()
        }
    }

    func client() async throws -> CoreClient {
        _ = try await store.media() // starts the core when nothing has yet
        guard let client = store.coreClient else { throw CoreClientError.invalidResponse }
        return client
    }

    /// The hour today, the day this year, else the date, as Android words it.
    static func timeText(_ ms: Int64, now: Date = Date()) -> String {
        guard ms > 0 else { return "" }
        let at = Date(timeIntervalSince1970: Double(ms) / 1000)
        let calendar = Calendar.current
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "zh_CN")
        formatter.dateFormat = calendar.isDate(at, inSameDayAs: now) ? "HH:mm"
            : calendar.isDate(at, equalTo: now, toGranularity: .year) ? "M月d日" : "yyyy年M月d日"
        return formatter.string(from: at)
    }
}

// MARK: - Inbox

/// 抖音私信: the conversations, the latest first (#1386).
@MainActor
final class DouyinDMInboxViewController: DouyinDMPageController, UITableViewDataSource, UITableViewDelegate {
    private var conversations: [CoreDMConversation] = []
    var onUnreadChange: ((Int) -> Void)?

    func refreshFromTop() {
        tableView.setContentOffset(CGPoint(x: 0, y: -tableView.adjustedContentInset.top), animated: false)
        tableView.refreshControl?.sendActions(for: .valueChanged)
    }

    override var isEmpty: Bool { conversations.isEmpty }
    override var emptyText: String { "还没有私信" }

    override func viewDidLoad() {
        super.viewDidLoad()
        navigationItem.title = "私信"
        tableView.dataSource = self
        tableView.delegate = self
        tableView.register(DMConversationCell.self, forCellReuseIdentifier: DMConversationCell.reuseId)
        tableView.bottomAnchor.constraint(equalTo: view.bottomAnchor).isActive = true
        if navigationController?.viewControllers.first === self, presentingViewController != nil {
            navigationItem.leftBarButtonItem = UIBarButtonItem(systemItem: .close, primaryAction: UIAction { [weak self] _ in
                self?.dismiss(animated: true)
            })
        }
    }

    override func read(refresh: Bool) async throws {
        let inbox = try await client().dmInbox(refresh: refresh)
        guard !Task.isCancelled else { return }
        onUnreadChange?(inbox.conversations.reduce(0) { $0 + $1.unread })
        guard inbox.conversations != conversations else { return }
        conversations = inbox.conversations
        tableView.reloadData()
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { conversations.count }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let cell = tableView.dequeueReusableCell(withIdentifier: DMConversationCell.reuseId, for: indexPath) as! DMConversationCell
        let conversation = conversations[indexPath.row]
        cell.configure(conversation, avatarURL: store.coreClient?.dmImageURL(conversation.avatar))
        return cell
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        let thread = DouyinDMThreadViewController(conversation: conversations[indexPath.row], store: store, router: router)
        thread.hidesBottomBarWhenPushed = true // the inbox's own flag shows the bar again on a push
        navigationController?.pushViewController(thread, animated: true)
    }
}

@MainActor
private final class DMConversationCell: UITableViewCell {
    static let reuseId = "DMConversationCell"

    private let avatarView = AvatarBadgeView()
    private let nameLabel = UILabel()
    private let timeLabel = UILabel()
    private let lastLabel = UILabel()
    private let unreadBadge = DMUnreadBadge()

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        backgroundColor = .clear
        nameLabel.font = .systemFont(ofSize: 16, weight: .medium)
        nameLabel.textColor = Theme.textPrimary
        timeLabel.font = Theme.Font.tabularMeta(size: 12, weight: .regular)
        timeLabel.textColor = Theme.textTertiary
        timeLabel.setContentCompressionResistancePriority(.required, for: .horizontal)
        timeLabel.setContentHuggingPriority(.required, for: .horizontal)
        lastLabel.font = .systemFont(ofSize: 13.5)
        lastLabel.textColor = Theme.textSecondary

        let top = UIStackView(arrangedSubviews: [nameLabel, timeLabel])
        top.spacing = 8
        let bottom = UIStackView(arrangedSubviews: [lastLabel, unreadBadge])
        bottom.spacing = 8
        bottom.alignment = .center
        let text = UIStackView(arrangedSubviews: [top, bottom])
        text.axis = .vertical
        text.spacing = 5
        let row = UIStackView(arrangedSubviews: [avatarView, text])
        row.spacing = 12
        row.alignment = .center
        row.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(row)
        NSLayoutConstraint.activate([
            avatarView.widthAnchor.constraint(equalToConstant: 50),
            avatarView.heightAnchor.constraint(equalToConstant: 50),
            bottom.heightAnchor.constraint(greaterThanOrEqualToConstant: 18),
            row.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 10),
            row.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
            row.leadingAnchor.constraint(equalTo: contentView.layoutMarginsGuide.leadingAnchor),
            row.trailingAnchor.constraint(equalTo: contentView.layoutMarginsGuide.trailingAnchor),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(_ conversation: CoreDMConversation, avatarURL: URL?) {
        avatarView.configure(name: conversation.name, mood: CoreMediaRepository.mood(seed: conversation.id), fontSize: 20, avatarURL: avatarURL)
        nameLabel.text = conversation.name
        timeLabel.text = DouyinDMPageController.timeText(conversation.lastAt)
        lastLabel.text = conversation.lastText
        unreadBadge.count = conversation.unread
        isAccessibilityElement = true
        accessibilityTraits = .button
        accessibilityLabel = [conversation.name, conversation.unread > 0 ? "\(conversation.unread) 条未读" : "", conversation.lastText]
            .filter { !$0.isEmpty }.joined(separator: "，")
    }
}

/// A red count, gone at zero.
@MainActor
final class DMUnreadBadge: UILabel {
    var count = 0 {
        didSet {
            text = count > 99 ? "99+" : "\(count)"
            isHidden = count <= 0
        }
    }

    override init(frame: CGRect) {
        super.init(frame: frame)
        font = Theme.Font.tabularMeta(size: 10.5, weight: .bold)
        textColor = .white
        textAlignment = .center
        backgroundColor = UIColor(hex: 0xFE2C55)
        layer.cornerRadius = 8
        clipsToBounds = true
        isHidden = true
        setContentHuggingPriority(.required, for: .horizontal)
        setContentCompressionResistancePriority(.required, for: .horizontal)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override var intrinsicContentSize: CGSize {
        CGSize(width: max(16, super.intrinsicContentSize.width + 8), height: 16)
    }
}

// MARK: - Conversation

/// One conversation: text, stickers, pictures and shared works, and a line to answer in.
@MainActor
final class DouyinDMThreadViewController: DouyinDMPageController, UITableViewDataSource, UITableViewDelegate, UITextFieldDelegate {
    private let conversation: CoreDMConversation
    private var messages: [CoreDMMessage] = []
    private var isSending = false
    private var listHeight: CGFloat = 0
    /// Why the last message was not sent, above the field: a toast would sit under the keyboard.
    private let failureLabel = UILabel()
    private let inputField = UITextField()
    private let sendButton = UIButton(configuration: .filled())

    /// The time shows again once five minutes pass between two messages.
    private static let timeGapMs: Int64 = 5 * 60 * 1000

    init(conversation: CoreDMConversation, store: AppStore, router: AppRouting) {
        self.conversation = conversation
        super.init(store: store, router: router)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override var isEmpty: Bool { messages.isEmpty }
    override var emptyText: String { "收件箱里没有这段对话的消息" }

    override func viewDidLoad() {
        super.viewDidLoad()
        navigationItem.title = conversation.name
        tableView.dataSource = self
        tableView.delegate = self
        tableView.allowsSelection = false
        tableView.keyboardDismissMode = .interactive
        tableView.contentInset = UIEdgeInsets(top: 8, left: 0, bottom: 8, right: 0)
        tableView.register(DMMessageCell.self, forCellReuseIdentifier: DMMessageCell.reuseId)
        setupInputBar()
    }

    private func setupInputBar() {
        inputField.placeholder = "发消息"
        inputField.font = .systemFont(ofSize: 15)
        inputField.textColor = Theme.textPrimary
        inputField.backgroundColor = Theme.surfaceElevated
        inputField.applyContinuousCorners(19)
        inputField.leftView = UIView(frame: CGRect(x: 0, y: 0, width: 15, height: 1))
        inputField.leftViewMode = .always
        inputField.clearButtonMode = .whileEditing
        inputField.returnKeyType = .send
        inputField.enablesReturnKeyAutomatically = true
        inputField.delegate = self
        inputField.addAction(UIAction { [weak self] _ in
            self?.failureLabel.isHidden = true
            self?.refreshSendButton()
        }, for: .editingChanged)
        failureLabel.font = Theme.Font.caption()
        failureLabel.textColor = Theme.danger
        failureLabel.numberOfLines = 0
        failureLabel.isHidden = true
        sendButton.configuration?.cornerStyle = .capsule
        sendButton.configuration?.baseBackgroundColor = Theme.accent(for: .douyin)
        sendButton.addAction(UIAction { [weak self] _ in self?.sendText() }, for: .touchUpInside)
        sendButton.setContentHuggingPriority(.required, for: .horizontal)
        sendButton.setContentCompressionResistancePriority(.required, for: .horizontal)

        let bar = UIView()
        bar.backgroundColor = Theme.canvas
        let hairline = UIView()
        hairline.backgroundColor = Theme.hairline
        let row = UIStackView(arrangedSubviews: [inputField, sendButton])
        row.spacing = 10
        row.alignment = .center
        let rows = UIStackView(arrangedSubviews: [failureLabel, row])
        rows.axis = .vertical
        rows.spacing = 8
        for (subview, parent) in [(bar, view!), (hairline, bar), (rows, bar)] {
            subview.translatesAutoresizingMaskIntoConstraints = false
            parent.addSubview(subview)
        }
        NSLayoutConstraint.activate([
            tableView.bottomAnchor.constraint(equalTo: bar.topAnchor),
            bar.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            bar.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            bar.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            hairline.topAnchor.constraint(equalTo: bar.topAnchor),
            hairline.leadingAnchor.constraint(equalTo: bar.leadingAnchor),
            hairline.trailingAnchor.constraint(equalTo: bar.trailingAnchor),
            hairline.heightAnchor.constraint(equalToConstant: 0.5),
            rows.topAnchor.constraint(equalTo: bar.topAnchor, constant: 8),
            rows.leadingAnchor.constraint(equalTo: view.readableContentGuide.leadingAnchor),
            rows.trailingAnchor.constraint(equalTo: view.readableContentGuide.trailingAnchor),
            rows.bottomAnchor.constraint(equalTo: view.keyboardLayoutGuide.topAnchor, constant: -8),
            inputField.heightAnchor.constraint(equalToConstant: 38),
        ])
        refreshSendButton()
    }

    override func read(refresh: Bool) async throws {
        guard !isSending else { return } // the answer to the send brings the messages
        let thread = try await client().dmThread(id: conversation.id, refresh: refresh)
        guard !Task.isCancelled else { return }
        show(thread)
    }

    /// Follows the newest message, unless the reader has scrolled up to older ones.
    private func show(_ thread: CoreDMThread, toEnd: Bool = false) {
        guard thread.messages != messages else { return }
        let follows = toEnd || messages.isEmpty || isAtEnd(listHeight: tableView.bounds.height)
        messages = thread.messages
        tableView.reloadData()
        if follows { scrollToEnd() }
    }

    /// The keyboard takes the list's height: the newest message stays above it.
    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        let height = tableView.bounds.height
        guard height != listHeight else { return }
        let follows = isAtEnd(listHeight: listHeight)
        listHeight = height
        if follows { scrollToEnd() }
    }

    private func isAtEnd(listHeight: CGFloat) -> Bool {
        tableView.contentOffset.y > tableView.contentSize.height + tableView.adjustedContentInset.bottom - listHeight - 80
    }

    private func scrollToEnd() {
        guard !messages.isEmpty else { return }
        tableView.layoutIfNeeded()
        tableView.scrollToRow(at: IndexPath(row: messages.count - 1, section: 0), at: .bottom, animated: false)
    }

    // MARK: Sending

    private var draft: String { (inputField.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }

    private func refreshSendButton() {
        sendButton.configuration?.title = isSending ? "发送中" : "发送"
        sendButton.isEnabled = !isSending && !draft.isEmpty
    }

    func textFieldShouldReturn(_ textField: UITextField) -> Bool {
        sendText()
        return false
    }

    /// Sends once. A failure keeps the words in the field and says why; trying again is the user's call.
    private func sendText() {
        let text = draft
        guard !text.isEmpty, !isSending else { return }
        isSending = true
        failureLabel.isHidden = true
        refreshSendButton()
        Task { [weak self, conversation] in
            guard let self else { return }
            do {
                let thread = try await self.client().sendDM(id: conversation.id, text: text)
                if self.draft == text { self.inputField.text = "" } // else the next one is being written
                self.show(thread, toEnd: true)
                self.showStatus(nil, action: nil)
            } catch {
                self.failureLabel.text = PlaybackEngine.message(for: error)
                self.failureLabel.isHidden = false
            }
            self.isSending = false
            self.refreshSendButton()
        }
    }

    // MARK: Messages

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { messages.count }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let cell = tableView.dequeueReusableCell(withIdentifier: DMMessageCell.reuseId, for: indexPath) as! DMMessageCell
        let message = messages[indexPath.row]
        let previous = indexPath.row > 0 ? messages[indexPath.row - 1].at : 0
        cell.configure(
            message, time: message.at - previous >= Self.timeGapMs ? Self.timeText(message.at) : "",
            imageURL: { [weak store] in store?.coreClient?.dmImageURL($0) }
        )
        cell.onTap = { [weak self] in self?.open(message) }
        return cell
    }

    private func open(_ message: CoreDMMessage) {
        if let share = message.share, let repository = store.coreRepository {
            var seen = Set<String>()
            let shared = messages.compactMap(\.share).filter { !$0.id.isEmpty && seen.insert($0.id).inserted }
            guard let index = shared.firstIndex(where: { $0.id == share.id }) else { return }
            router.openShortFeed(items: shared.map(repository.card), startIndex: index, from: self)
        } else if message.kind == "picture", let url = store.coreClient?.dmImageURL(message.image, whole: true) {
            present(ImageGalleryViewController(urls: [url], startIndex: 0), animated: true)
        }
    }
}

extension CoreClient {
    /// An image a 私信 answer names. `whole` asks for a picture as it was sent, not its preview.
    func dmImageURL(_ raw: String, whole: Bool = false) -> URL? {
        guard !raw.isEmpty, let url = tokenizedURL(raw) else { return nil }
        return whole ? URL(string: url.absoluteString + "&full=1") : url
    }
}

@MainActor
private final class DMMessageCell: UITableViewCell {
    static let reuseId = "DMMessageCell"

    var onTap: (() -> Void)?

    private let timeLabel = UILabel()
    private let avatarView = AvatarBadgeView()
    private let senderLabel = UILabel()
    private let bubble = UIControl()
    private let textLabel_ = UILabel()
    private let pictureView = MediaArtworkView()
    private let hintLabel = UILabel()
    private let row = UIStackView()
    private let leadingSpace = UIView()
    private let trailingSpace = UIView()
    private var pictureWidth: NSLayoutConstraint!
    private var pictureHeight: NSLayoutConstraint!
    private var bubblePadding: [NSLayoutConstraint] = []

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        backgroundColor = .clear
        timeLabel.font = Theme.Font.tabularMeta(size: 11.5, weight: .regular)
        timeLabel.textColor = Theme.textTertiary
        timeLabel.textAlignment = .center
        senderLabel.font = Theme.Font.meta()
        senderLabel.textColor = Theme.textTertiary
        textLabel_.numberOfLines = 0
        textLabel_.setContentHuggingPriority(.required, for: .horizontal)
        hintLabel.font = Theme.Font.meta()
        hintLabel.textColor = Theme.accent(for: .douyin)
        hintLabel.text = "点按播放"
        pictureView.applyContinuousCorners(10)
        pictureView.clipsToBounds = true
        pictureView.isUserInteractionEnabled = false
        bubble.applyContinuousCorners(16)
        bubble.addAction(UIAction { [weak self] _ in self?.onTap?() }, for: .touchUpInside)

        let words = UIStackView(arrangedSubviews: [textLabel_, hintLabel])
        words.axis = .vertical
        words.spacing = 6
        let content = UIStackView(arrangedSubviews: [pictureView, words])
        content.spacing = 10
        content.alignment = .center
        content.isUserInteractionEnabled = false
        content.translatesAutoresizingMaskIntoConstraints = false
        bubble.addSubview(content)

        let column = UIStackView(arrangedSubviews: [senderLabel, bubble])
        column.axis = .vertical
        column.alignment = .leading
        column.spacing = 4
        row.alignment = .top
        row.spacing = 8
        for part in [leadingSpace, avatarView, column, trailingSpace] { row.addArrangedSubview(part) }

        let stack = UIStackView(arrangedSubviews: [timeLabel, row])
        stack.axis = .vertical
        stack.spacing = 10
        stack.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(stack)

        pictureWidth = pictureView.widthAnchor.constraint(equalToConstant: 60)
        pictureHeight = pictureView.heightAnchor.constraint(equalToConstant: 80)
        bubblePadding = [
            content.topAnchor.constraint(equalTo: bubble.topAnchor),
            bubble.bottomAnchor.constraint(equalTo: content.bottomAnchor),
            content.leadingAnchor.constraint(equalTo: bubble.leadingAnchor),
            bubble.trailingAnchor.constraint(equalTo: content.trailingAnchor),
        ]
        let bottom = stack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -5)
        bottom.priority = .init(999)
        NSLayoutConstraint.activate(bubblePadding + [
            pictureWidth, pictureHeight, bottom,
            avatarView.widthAnchor.constraint(equalToConstant: 34),
            avatarView.heightAnchor.constraint(equalToConstant: 34),
            leadingSpace.widthAnchor.constraint(greaterThanOrEqualToConstant: 48),
            trailingSpace.widthAnchor.constraint(greaterThanOrEqualToConstant: 48),
            bubble.widthAnchor.constraint(lessThanOrEqualToConstant: 300),
            stack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 5),
            stack.leadingAnchor.constraint(equalTo: contentView.layoutMarginsGuide.leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: contentView.layoutMarginsGuide.trailingAnchor),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(_ message: CoreDMMessage, time: String, imageURL: (String) -> URL?) {
        timeLabel.text = time
        timeLabel.isHidden = time.isEmpty
        let isTip = message.kind == "tip"
        let isShare = message.share != nil
        let isImage = !message.image.isEmpty && !isShare

        // One of the two spacers takes the free side: the left for what the user sent.
        leadingSpace.isHidden = !message.mine || isTip
        trailingSpace.isHidden = message.mine || isTip
        avatarView.isHidden = message.senderAvatar.isEmpty || message.mine
        avatarView.configure(name: message.sender, mood: .slateCobalt, avatarURL: imageURL(message.senderAvatar))
        senderLabel.text = message.sender
        senderLabel.isHidden = message.sender.isEmpty || message.mine

        pictureView.isHidden = !isShare && !isImage
        let size = isShare ? CGSize(width: 60, height: 80) : message.kind == "sticker" ? CGSize(width: 96, height: 96) : CGSize(width: 150, height: 200)
        pictureWidth.constant = size.width
        pictureHeight.constant = size.height
        pictureView.configure(mood: .slateCobalt, monogram: "", showBottomScrim: false, coverURL: imageURL(message.share?.cover ?? message.image))

        textLabel_.isHidden = isImage
        textLabel_.superview?.isHidden = isImage
        hintLabel.isHidden = !isShare
        textLabel_.text = isShare ? message.share.map { $0.title.isEmpty ? "抖音作品" : $0.title } : message.text
        textLabel_.font = .systemFont(ofSize: isTip ? 12 : isShare ? 13.5 : 15)
        textLabel_.numberOfLines = isShare ? 3 : 0
        textLabel_.textAlignment = isTip ? .center : .natural
        textLabel_.textColor = isTip ? Theme.textTertiary : message.mine && !isShare ? .white : Theme.textPrimary

        bubble.backgroundColor = isTip || isImage ? .clear : message.mine && !isShare ? Theme.accent(for: .douyin) : Theme.surfaceElevated
        bubble.isUserInteractionEnabled = isShare || message.kind == "picture"
        let padding: (v: CGFloat, h: CGFloat) = isImage || isTip ? (0, 0) : isShare ? (8, 8) : (9, 13)
        for (constraint, value) in zip(bubblePadding, [padding.v, padding.v, padding.h, padding.h]) { constraint.constant = value }

        bubble.isAccessibilityElement = true
        bubble.accessibilityTraits = bubble.isUserInteractionEnabled ? .button : .staticText
        bubble.accessibilityLabel = (message.mine ? "我：" : "") + (textLabel_.isHidden ? message.text : textLabel_.text ?? "")
    }
}
