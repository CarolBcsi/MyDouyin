import UIKit

/// The 抖音 合集 a playing video belongs to (#1389).
struct DouyinMix: Hashable, Sendable {
    /// `mix:<id>`, which is also its feed channel.
    let id: String
    let name: String
    /// The episode on screen.
    let playingId: String

    /// nil when the session names no 合集.
    init?(session: PlaySessionData) {
        guard session.card.source == .douyin else { return nil }
        if let route = session.routes.first(where: { $0.id.hasPrefix("mix:") }) {
            self.init(id: route.id, name: route.label, playingId: session.card.id)
        } else if session.card.id.hasPrefix("mix:"), session.episodes.indices.contains(session.currentEpisodeIndex) {
            // A collected 合集 played by its own card.
            self.init(id: session.card.id, name: "合集", playingId: session.episodes[session.currentEpisodeIndex].id)
        } else {
            return nil
        }
    }

    init(id: String, name: String, playingId: String) {
        self.id = id
        self.name = name
        self.playingId = playingId
    }
}

/// The 合集 tab of the comment panel: every episode, opened at the one playing.
@MainActor
final class MixEpisodesViewController: UIViewController {
    private let mix: DouyinMix
    private let store: AppStore
    private let onPick: ([MediaCard], Int) -> Void

    private var episodes: [MediaCard] = []
    private var needsScrollToPlaying = false

    private let summaryLabel = UILabel()
    private let tableView = UITableView(frame: .zero, style: .plain)
    private let spinner = UIActivityIndicatorView(style: .medium)
    private let errorLabel = UILabel()
    private let retryButton = UIButton(configuration: .filled())

    init(mix: DouyinMix, store: AppStore, onPick: @escaping ([MediaCard], Int) -> Void) {
        self.mix = mix
        self.store = store
        self.onPick = onPick
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = Theme.canvas

        summaryLabel.text = mix.name
        summaryLabel.font = Theme.Font.caption()
        summaryLabel.textColor = Theme.textSecondary
        summaryLabel.lineBreakMode = .byTruncatingMiddle

        tableView.backgroundColor = Theme.canvas
        tableView.separatorStyle = .none
        // Fixed, so the list opens at episode 500 without measuring the ones before it.
        tableView.rowHeight = MixEpisodeCell.height
        tableView.dataSource = self
        tableView.delegate = self
        tableView.register(MixEpisodeCell.self, forCellReuseIdentifier: MixEpisodeCell.reuseId)

        errorLabel.font = Theme.Font.body()
        errorLabel.textColor = Theme.textTertiary
        errorLabel.textAlignment = .center
        errorLabel.numberOfLines = 0
        retryButton.configuration?.title = "重试"
        retryButton.configuration?.cornerStyle = .capsule
        retryButton.configuration?.baseBackgroundColor = Theme.accent(for: .douyin)
        retryButton.addAction(UIAction { [weak self] _ in self?.load() }, for: .touchUpInside)
        spinner.hidesWhenStopped = true
        let status = UIStackView(arrangedSubviews: [spinner, errorLabel, retryButton])
        status.axis = .vertical
        status.alignment = .center
        status.spacing = 12

        for subview in [summaryLabel, tableView, status] {
            subview.translatesAutoresizingMaskIntoConstraints = false
            view.addSubview(subview)
        }
        NSLayoutConstraint.activate([
            summaryLabel.topAnchor.constraint(equalTo: view.topAnchor, constant: 10),
            summaryLabel.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 16),
            summaryLabel.trailingAnchor.constraint(equalTo: view.trailingAnchor, constant: -16),

            tableView.topAnchor.constraint(equalTo: summaryLabel.bottomAnchor, constant: 6),
            tableView.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            tableView.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            tableView.bottomAnchor.constraint(equalTo: view.bottomAnchor),

            status.centerXAnchor.constraint(equalTo: view.centerXAnchor),
            status.centerYAnchor.constraint(equalTo: view.centerYAnchor, constant: -30),
            status.leadingAnchor.constraint(greaterThanOrEqualTo: view.leadingAnchor, constant: 32),
            status.trailingAnchor.constraint(lessThanOrEqualTo: view.trailingAnchor, constant: -32),
        ])
        load()
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        guard needsScrollToPlaying, tableView.bounds.height > 0 else { return }
        needsScrollToPlaying = false
        tableView.layoutIfNeeded()
        if let row = episodes.firstIndex(where: { $0.id == mix.playingId }) {
            tableView.scrollToRow(at: IndexPath(row: row, section: 0), at: .middle, animated: false)
        }
    }

    private func load() {
        spinner.startAnimating()
        errorLabel.isHidden = true
        retryButton.isHidden = true
        Task { [weak self, store, mix] in
            do {
                let page = try await store.media().feed(mode: .douyin, channelId: mix.id, cursor: "", filter: [:])
                self?.show(page.snapshot.gridItems)
            } catch {
                self?.show(error)
            }
        }
    }

    private func show(_ items: [MediaCard]) {
        spinner.stopAnimating()
        episodes = items
        summaryLabel.text = "\(mix.name) · 共 \(items.count) 集"
        tableView.reloadData()
        needsScrollToPlaying = true
        view.setNeedsLayout()
    }

    private func show(_ error: any Error) {
        spinner.stopAnimating()
        errorLabel.text = "合集加载失败：\(PlaybackEngine.message(for: error))"
        errorLabel.isHidden = false
        retryButton.isHidden = false
    }
}

extension MixEpisodesViewController: UITableViewDataSource, UITableViewDelegate {
    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { episodes.count }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let cell = tableView.dequeueReusableCell(withIdentifier: MixEpisodeCell.reuseId, for: indexPath) as! MixEpisodeCell
        let episode = episodes[indexPath.row]
        cell.configure(episode: episode, playing: episode.id == mix.playingId)
        return cell
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        onPick(episodes, indexPath.row)
    }
}

@MainActor
private final class MixEpisodeCell: UITableViewCell {
    static let reuseId = "MixEpisodeCell"
    static let height: CGFloat = 88

    private let cover = MediaArtworkView()
    private let titleLabel = UILabel()
    private let metaLabel = UILabel()

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        backgroundColor = .clear
        cover.applyContinuousCorners(6)
        cover.clipsToBounds = true
        titleLabel.numberOfLines = 2
        metaLabel.font = Theme.Font.tabularMeta(size: 12, weight: .regular)

        let text = UIStackView(arrangedSubviews: [titleLabel, metaLabel])
        text.axis = .vertical
        text.spacing = 5
        for subview in [cover, text] {
            subview.translatesAutoresizingMaskIntoConstraints = false
            contentView.addSubview(subview)
        }
        NSLayoutConstraint.activate([
            cover.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 16),
            cover.centerYAnchor.constraint(equalTo: contentView.centerYAnchor),
            cover.widthAnchor.constraint(equalToConstant: 57),
            cover.heightAnchor.constraint(equalToConstant: 76),
            text.leadingAnchor.constraint(equalTo: cover.trailingAnchor, constant: 12),
            text.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -16),
            text.centerYAnchor.constraint(equalTo: contentView.centerYAnchor),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func prepareForReuse() {
        super.prepareForReuse()
        cover.prepareForReuse()
    }

    func configure(episode: MediaCard, playing: Bool) {
        let number = episode.mixEpisodeLabel
        cover.configure(mood: episode.artworkMood, monogram: "", showBottomScrim: false, coverURL: episode.coverURL)
        titleLabel.text = episode.title.isEmpty ? number : episode.title
        titleLabel.font = .systemFont(ofSize: 14.5, weight: playing ? .semibold : .regular)
        titleLabel.textColor = playing ? Theme.accent(for: .douyin) : Theme.textPrimary
        metaLabel.text = [number, episode.formattedDuration, playing ? "正在播放" : ""].filter { !$0.isEmpty }.joined(separator: " · ")
        metaLabel.textColor = playing ? Theme.accent(for: .douyin) : Theme.textTertiary
        accessibilityTraits = playing ? [.button, .selected] : .button
    }
}

extension MediaCard {
    /// 第12集 on a card of a `mix:` feed, "" elsewhere.
    var mixEpisodeLabel: String {
        extra["mixEpisode"]?.intValue.map { "第\($0)集" } ?? ""
    }
}
