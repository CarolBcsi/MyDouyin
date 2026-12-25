import UIKit

/// 频道列表 of the live player (#1508): the list the room was opened from, then MyLive's rooms on air
/// and every platform's popular ones. A tap hands the room to the player.
@MainActor
final class LiveRoomPickerViewController: UITableViewController {
    private static let reuseId = "room"

    private let store: AppStore
    private let onScreen: Set<String>
    private let onPick: (MediaCard) -> Void
    private var groups: [(title: String, rooms: [MediaCard])] = []
    private var isLoading = true
    private var loadTask: Task<Void, Never>?

    init(liveList: [MediaCard], onScreen: Set<String>, store: AppStore, onPick: @escaping (MediaCard) -> Void) {
        self.store = store
        self.onScreen = onScreen
        self.onPick = onPick
        super.init(style: .insetGrouped)
        add(title: "当前列表", rooms: liveList)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    deinit {
        loadTask?.cancel()
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        tableView.backgroundColor = Theme.canvas
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: Self.reuseId)
        refreshFooter()
        loadTask = Task { [weak self, store] in
            if let repository = store.coreRepository,
               let channels = try? await repository.channels(for: .live) {
                let wanted = channels.prefix(1) + channels.dropFirst().filter { $0.id.hasPrefix("rec_") }
                for channel in wanted {
                    guard !Task.isCancelled else { return }
                    let page = try? await repository.feed(mode: .live, channelId: channel.id, cursor: "", filter: [:])
                    self?.add(title: channel.title, rooms: page.map { $0.snapshot.gridItems + $0.snapshot.shelves.flatMap(\.items) } ?? [])
                    self?.tableView.reloadData()
                }
            }
            self?.isLoading = false
            self?.refreshFooter()
        }
    }

    /// Adds a group of the rooms not listed yet.
    private func add(title: String, rooms: [MediaCard]) {
        var seen = Set(groups.flatMap(\.rooms).map(\.id))
        let fresh = rooms.filter { $0.isLiveRoomOnAir && seen.insert($0.id).inserted }
        if !fresh.isEmpty { groups.append((title, fresh)) }
    }

    private func refreshFooter() {
        let label = UILabel(frame: CGRect(x: 0, y: 0, width: 0, height: 44))
        label.textAlignment = .center
        label.font = Theme.Font.caption()
        label.textColor = Theme.textTertiary
        label.text = isLoading ? "正在加载直播间…" : (groups.isEmpty ? "暂时没有可以切换的直播间" : nil)
        tableView.tableFooterView = label
    }

    override func numberOfSections(in tableView: UITableView) -> Int { groups.count }

    override func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? { groups[section].title }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { groups[section].rooms.count }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let cell = tableView.dequeueReusableCell(withIdentifier: Self.reuseId, for: indexPath)
        let room = groups[indexPath.section].rooms[indexPath.row]
        let playing = onScreen.contains(room.id)
        var content = cell.defaultContentConfiguration()
        content.text = room.author.isEmpty ? room.title : room.author
        content.secondaryText = [playing ? "播放中" : "", room.author.isEmpty ? "" : room.title, room.categoryTag]
            .filter { !$0.isEmpty }.joined(separator: " · ")
        content.textProperties.numberOfLines = 1
        content.textProperties.color = playing ? Theme.positive : Theme.textPrimary
        content.secondaryTextProperties.numberOfLines = 1
        content.secondaryTextProperties.color = Theme.textTertiary
        cell.contentConfiguration = content
        cell.accessibilityTraits = playing ? [.button, .selected] : .button
        return cell
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        onPick(groups[indexPath.section].rooms[indexPath.row])
    }
}

extension MediaCard {
    /// A live room or TV channel that can play now.
    var isLiveRoomOnAir: Bool { (isLive || source == .live) && liveBroadcastState != .offline }
}
