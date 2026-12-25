# 插件生态与懂片帝（Dongpian）指南

[返回 README 总览](../README.md) · [English](en/plugins.md)

从 `v0.3.1` 起，MyDouyin 在桌面端、无头伴侣服务端与 Android TV 同步引入了纯 Go TypeScript 插件运行时（基于 [`moejs`](https://github.com/MoeForge/moejs)）与按需安装的 **插件市场**。未安装的第三方站点插件不会在本地运行，也不会产生任何网络请求。

---

## 插件市场与按需管理

- **图形界面管理**：在桌面端顶栏品牌切换菜单或「设置 → 插件市场」中可浏览可用插件、一键安装、隐藏或卸载第三方站点插件。
- **后台更新红点与一键升级**：应用自动检查已安装插件的新版本，顶栏与设置页显示更新红点提示，支持一键全部更新并自动覆盖本地旧版。
- **独立的「插件」分组**：所有已安装的插件都放在模式菜单最后的「插件」分组里，以宫格显示，不会挤进内置的短视频、影视剧集等分组；按该分组的数字快捷键（默认 `⌘7` / `Ctrl+7`）进入，再按依次切换插件。插件同样接入统一跨源搜索、跨平台全局历史与 AI 字幕。清单里的 `group` 不再决定菜单位置，只用来区分阅读、听书这类插件的行为。

---

## 加密封面

在列表卡片或 `detail().card` 上提供 `poster_transform`（也接受 `posterTransform`）。

```ts
const card = { id, title, poster_url, poster_transform: { type: "aes-cbc", key: "hex:" + keyHex, iv: "base64:" + ivBase64, padding: "pkcs7" } }
```

`key` 支持 16、24、32 字节，`iv` 为 16 字节。两者各自支持 `hex:`、`base64:` 和 `utf8:` 前缀，省略前缀按 UTF-8 读取。填充默认 `pkcs7`，也可选 `zero` 或 `nopadding`。宿主仅在内存中保存声明，地址只带绑定插件和原图的标识，重启后需重新加载卡片。

---

## 桌面端插件首页预加载

在插件的 `manifest.json` 顶层加入 `"homePreload": true`。用户向下滚动到距首页底部约一屏时，桌面端会提前调用 `homeFeed(cursor)`。默认关闭，未开启的插件仍在页尾附近自动加载。此选项不影响分类、搜索或短剧列表。

返回下一页时设置 `has_more` 和 `next_cursor`。同一分区可沿用原来的 `id`。续页按卡片的 `work_id` 去重，没有时使用 `id`。游标不变或没有新卡片时暂停自动加载。还有下一页时可点「加载更多」。请求失败会保留列表和滚动位置，点「重试」从原游标继续。

---

## 首批上线：懂片帝（Dongpian）插件

**懂片帝**（插件 ID `dongpian`，CLI 别名 `dp` / `mydongpian`）是首批通过插件市场提供的影视站点插件，能力包括：

- **秒开起播与无缝切线**：首屏快速起播，支持播放页行内展开选集与多线路自动切线回退。
- **毫秒级全量弹幕**：支持毫秒级时间轴全量弹幕解析与原生画面叠加渲染。
- **第三方弹幕源（可选）**：在「插件设置」里填自建 [danmu_api](https://github.com/huangxd-/danmu_api) 的地址（连同 TOKEN，如 `http://192.168.1.10:9321/TOKEN`），播放时先按片名、季数和集数匹配弹幕。也可以填 XML 或 JSON 弹幕文件的直链，直链不区分剧集，换片前要清空。连不上、20 秒内没有返回或没匹配到时，用懂片帝自带弹幕。
- **独立历史与会话**：插件观看记录与会话保存在本机配置目录（如 `dongpian-history.json`、`dongpian-session.json`），同步汇入跨平台全局历史（`hub.json`）。
- **直链识别与 AI 字幕**：搜索框可直接粘贴 `dongpian.ai/watch/...` 链接直开播放，并接入桌面全局 AI 字幕管线。

---

## 小红书（MyXHS）插件

**小红书**（插件 ID `xhs`，CLI 别名 `xhs` / `xiaohongshu` / `red`）把小红书 Web 端（`edith.xiaohongshu.com` / `so.xiaohongshu.com`）的完整请求签名栈还原进了 `moejs` 插件，覆盖图文与视频笔记：

- **信息流与频道**：推荐首页 cursor 翻页（含穿搭/美食/美妆/旅行/健身/职场/数码/宠物/直播频道），视频频道走沉浸式 `short_feed` 播单。
- **关注**：登录后列出你关注的博主（小红书综合排序的前 30 位），点名字看 TA 的笔记。小红书网页版没有「关注的人最新笔记」的内容流，所以没有合在一起的时间线。
- **搜索**：综合/最新/最热/评论最多/收藏最多 排序与全部/视频/图文类型筛选，搜索联想直达。
- **详情**：视频笔记给多码率流（`video.media.stream.h264/h265/av1`，含 `origin_video_key` 兜底）；图文笔记按 `gallery` 图集打开，优先 `ci.xiaohongshu.com` 无水印原图。
- **登录**：原生**扫码登录**（小红书 App 扫一扫 → `qrcode/create`+`status` 轮询 → `web_session` 落盘）与 Cookie 导入双通道；`a1`/`webId` 本地生成、`webSsk`（X25519+AES-256-GCM）激活、`_dsl`/`b1`/`gid` 会话材料在插件内自举。
- **签名栈**：`x-s`（`XYS_`+自定义Base64 信封、MNS 0101/0201/0301 三档）、`x-s-common`、`x-rap-param`（指纹模板+自研 AES S-box+gzip+XOR 信封）、`xy-direction`、XYW_ 回退签名，全部在纯 TypeScript 里实现。

签名算法与常量基线见 `guides/dev/xhs-web-signing-spec.md`（signVersion 4.4.3 / webBuild 6.57.6）。⚠小红书发版后 signVersion/envConst/指纹模板等「易变常量」需要对齐 `reference_profile.json` 重新抓取。

> 人机验证/风控（HTTP 461/471、`{"code":-1}`）时插件提示去浏览器/App 完成验证或改用 Cookie 导入；扫码被风控时请走「手机扫码助手/桌面伴侣」导入登录态。

---

## 知乎（MyZhihu）插件

**知乎**（插件 ID `zhihu`，CLI 别名 `zhihu` / `myzhihu` / `zh` / `zhuanlan`）把知乎问答、热榜、专栏长文、想法图集与知乎视频整合进纯 Go `moejs` 插件，按内容类型自动路由到阅读器、图集或视频播放器：

- **免登录热榜与完整信息流**：未登录即可直看全站 50 条实时热榜与热榜摘要；扫码登录或导入浏览器 Cookie（`z_c0` + `d_c0`）后解锁推荐流、关注动态、专栏、想法、知乎视频、搜索联想与我的收藏。
- **主页**：登录后在频道「主页」查看自己的资料、赞同过的内容、收藏夹与自己的回答。知乎没有单独的「赞过」列表，「赞同」从个人动态里筛出。
- **多回答阅读与混合内容**：问题卡片以高赞回答列表作为阅读目录，支持 HTML 转纯文本段落、高清插图与阅读进度保存；专栏文章直开阅读器；带图想法走图集浏览；知乎视频（ZVideo / `lens`）直接解析 1080P/720P/480P/360P MP4 播放。
- **签名、评论与互动**：内置纯 TS `x-zse-96`（`101_3_3.0`）签名与 `zsEncrypt` 加密评论发布，支持 19 位雪花 ID 无损解析、`comment_v5` 评论与回复、赞同/收藏/关注与答主主页。

---

## Twitter / X（MyTwitter）插件

**推特**（插件 ID `twitter`，CLI 别名 `twitter` / `x` / `mytwitter` / `myx` / `推特`）基于 `x-web` Relay GraphQL 与 REST 1.1 实现，桌面端采用与 `x.com` 对齐的三栏时间线布局（`layout: "timeline"`）：

- **免登录访客浏览**：通过 `guest/activate` 自动获取访客令牌，可直接浏览全站热门趋势、AI/科技/资讯/游戏/体育/音乐等探索话题、视频流、推文串详情与分层回复线以及带横幅头图的公开用户主页（`帖子` / `媒体` 分栏）。
- **内置网页自动登录（支持 Google / Apple OAuth）**：桌面端、iOS、Android 手机与 Android TV 默认直开内置 `x.com` 登录页（支持用户名/邮箱/手机登录及应用内 Google / Apple OAuth 授权弹窗，无需跳出外部浏览器），检测到 `auth_token` 与 `ct0` 后即时保存登录态并自动关闭窗口，解锁主页发帖、为你推荐（For You）、正在关注（Following）、书签（Bookmarks）、全量搜索（热门/最新/媒体）、回复、转发、点赞、收藏与关注。
- **一键剪贴板 / 文件智能导入**：在桌面端、移动端、CLI 及电视「手机扫码助手」中均支持 5 种常见凭据格式自动识别与导入：原始 `Cookie:` 请求头、浏览器开发者工具 **Copy as cURL**（bash / Windows cmd）、**Copy as fetch / Node.js fetch**、**Cookie-Editor / EditThisCookie JSON** 以及 **Netscape `cookies.txt`**（自动保留 `#HttpOnly_` 行并过滤无关域名与已过期条目）。
- **多端会话同步**：通过「桌面伴侣」局域网配对或 WebDAV 备份，可将电脑或手机上的 Twitter / X 登录态一键同步到电视与其他设备。
- **媒体、引用卡片、原生自动翻译与直链**：时间线内直接展示 1-4 图拼图（点击直开原图 `?name=orig` 灯箱）、视频/GIF 卡片（详情页内联原生硬解多码率 MP4 / HLS 播放）与结构化引用推文卡片；原生接入 `x.com` 网页版 Grok 自动翻译（覆盖时间线推文、引用推文、详情页正文、分层评论回复与用户简介，默认自动展示译文并支持「显示原文 / 显示翻译后的帖子」一键切换及按需 `strato` 翻译兜底），完整保留长推（`note_tweet`）正文、`#话题` 与 `@提及`。搜索框或地址栏可直接粘贴 `x.com` / `twitter.com` / `fxtwitter.com` / `vxtwitter.com` / `fixupx.com` 推文链接直开。

---

## Instagram（MyIns）插件

**Instagram**（插件 ID `ins`，CLI 别名 `ins` / `instagram` / `ig` / `myins`）对齐 Instagram 网页版的界面布局与交互体验：

- **信息流与频道**：左侧导航提供 `首页`（居中单列动态流，支持「为你推荐 / 已关注」切换与卡片内直接点赞、书签收藏、看评）、`探索`（`3:4` 紧凑拼图网格，悬停展示点赞与评论数）、`Reels`（`9:16` 竖屏视频墙与连续播放）及登录后的 `主页`（个人头部统计与三列作品 / 收藏夹网格）。
- **博主主页与搜索**：支持关键词与 `#话题` 搜索，正文与评论内的 `#话题` 和 `@用户` 可直接点击跳转，输入 `@username` 定位博主主页，直接粘贴 `instagram.com/p/...`、`instagram.com/reel/...`、`instagram.com/reels/...`、`instagram.com/tv/...` 或 `instagr.am/p/...` 链接可在搜索框、浏览器地址栏与剪贴板识别中直开。
- **详情与互动**：多图轮播以 `gallery` 无损原图图集打开，Reels 提供多码率视频播放与自动切线回退，支持查看与发表评论以及点赞、收藏与关注互动。
- **登录**：支持应用内**网页登录**（内置官方登录页，支持账号密码、双重验证、通行密钥与 Facebook 等第三方登录，自动跟随海外代理设置并在登录成功后同步会话）与 **导入 Cookie**（可粘贴浏览器 cURL、JSON 或包含 `sessionid` / `csrftoken` / `ds_user_id` 的 Cookie 字符串）双通道，登录后解锁关注时间线与个人主页（发帖、收藏与点赞）。

---

## 漫画（MyComic）插件

**漫画**（插件 ID `comic`，CLI 别名 `comic` / `mycomic` / `manga` / `漫画`）通过「插件市场」按需安装，提供兼容 **Venera** 漫源生态的多端漫画阅读体验（覆盖桌面端、Web/Docker 与伴侣服务端）：

- **Venera 漫源兼容**：支持订阅 Venera `index.json` 源仓库（一键刷新与安装）或直接粘贴单个 `.js` 漫源直链安装；安装后可直接在「漫源管理」中启停、配置源设置项（下拉/开关/输入）及完成账号密码或 Cookie 登录。
- **条漫与页漫阅读**：详情页支持多分组目录选话，阅读器支持 **条漫零间隙瀑布流**、**左开翻页（LTR）** 与 **右开翻页（RTL）** 三种模式（键盘方向键/空格翻页与后续两页预加载），并自动通过本地图片代理完成切图还原与阅读进度同步。
- **跨源搜索与追更书架**：统一搜索聚合所有已启用漫源，支持加入书架与一键「检查书架更新」追踪新话。
- **局域网自建源开关**：出于安全考虑，默认拦截指向本机或内网 IP 的漫源请求；如需接入 Komga、Kavita 等局域网自建漫画服务器，可在安装或漫源管理中为对应漫源显式开启「允许访问本机/局域网（`allowLocal`）」。

---

## 命令行管理插件

除了图形界面外，也可以通过桌面 CLI 管理插件市场与本地插件目录：

```sh
# 查看插件市场可用插件列表与安装状态
mydouyin plugin market

# 列出当前已安装的插件
mydouyin plugin list

# 从插件市场、远程直链 / GitHub 或本地目录一键安装插件
mydouyin plugin install xhs
mydouyin plugin install <URL或本地目录>

# 卸载已安装插件
mydouyin plugin remove xhs

# 校验插件清单、频道与生命周期（可选 --probe 探测首页）
mydouyin plugin verify xhs --probe

# 通过 CLI 直接切到小红书并搜索
mydouyin xhs 露营
```
