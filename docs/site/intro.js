/* The introduction of EngineX OS: one text for the website and for GitHub.
 * The home page (app.js) draws itself from it; tools/site/readme_intro.py writes the same text into the three READMEs,
 * docs/llms.txt and the part of docs/index.html that search engines read. After a change here run
 *     python3 tools/site/readme_intro.py
 * tools/az01-packer/test_site_intro_sync.py fails when they differ. Everything after the "=" is strict JSON:
 * s = Simplified Chinese, t = Traditional Chinese, e = English; {v} = the version; `x` = a name as the unit shows it.
 * "behind": the laptop's picture behind an upright clip; "github": a README's picture instead of the clip's still.
 * "recordings" lists the clips that exist in docs/assets/videos (<name>.mp4, .jpg, .webp); a feature whose clip is not
 * listed shows its "shot" (docs/assets/screenshots/<language>/) instead. "small": a list of settings, not shown large.
 * "caption" stands under the clip, not under the screenshot. */
window.ENGINEX_INTRO = {
  "banner": "docs/assets/hero-banner.png",
  "prime4plus_edition": {
    "title": {"s": "PRIME 4+ 专版 · 仅适用于 JC11S", "t": "PRIME 4+ 專版 · 僅適用於 JC11S", "e": "PRIME 4+ edition · JC11S only"},
    "downloads": {"s": "下载本仓库的签名版本", "t": "下載本儲存庫的簽署版本", "e": "Download the signed PRIME 4+ release"},
    "warning": {"s": "请勿用于 PRIME 4 或 PRIME 4 G2。安装器和固件请从同一个专版发布页下载，不要混用上游文件。首次安装可能清空内置存储，请先备份音乐、曲库和设置。", "t": "請勿用於 PRIME 4 或 PRIME 4 G2。安裝程式與韌體請從同一個專版發行頁面下載，勿混用上游檔案。首次安裝可能清空內建儲存空間，請先備份音樂、曲庫與設定。", "e": "Not for PRIME 4 or PRIME 4 G2. Download the installer and firmware from the same PRIME 4+ release, not the upstream catalog. Back up your music, library and settings first: initial installation may erase internal storage."},
    "performance": {"s": "**PRIME 4+ 专版 5.4.0.6-r4：** 在 **配置 → 播放 → Roll** 选 **原版** 或 **Shift 二层**。按 Shift + ROLL 进入二层，松开 Shift 后上排人声、下排鼓组。再按住 Shift + 下排 5–8，分别自动加花 4、8、16、32 拍，松垫即停。无需改键，跟随量化。**配置 → 播放 → 双盘雷达** 可看播放中的原厂 Stems 当前人声强度；提前预览需节拍网格和人声分析。即时 Stems 和分轨方式在 **配置 → 曲库 → 分轨**。\n\n**开机影片：** 本分支默认使用初音未来主题（1280 × 800，20 fps，静音，9.4 秒），主界面就绪就切入。OTA 保留自定义画面或关闭状态。\n\n**电脑安装器：** 已装专版可直接 OTA。首次安装时，只连接一台 PRIME 4+，解压对应平台的安装包，核对窗口顶部的完整版本号。\n\nWindows: `EngineX-Installer-GUI.bat` · macOS: `EngineX-Installer-GUI.command` · Linux: `./enginex-installer-gui.sh`", "t": "**PRIME 4+ 專版 5.4.0.6-r4：** 在 **設定檔 → 播放 → Roll** 選 **原版** 或 **Shift 第二層**。按 Shift + ROLL 進入第二層，放開 Shift 後上排人聲、下排鼓組。再按住 Shift + 下排 5–8，分別自動加花 4、8、16、32 拍，放開打擊墊即停。不必改鍵，跟隨量化。**設定檔 → 播放 → 雙盤雷達** 可看播放中的原廠 Stems 目前人聲強度；提前預覽需節拍網格與人聲分析。即時 Stems 與分軌方式在 **設定檔 → 曲庫 → 分軌**。\n\n**開機影片：** 此分支預設使用初音未來主題（1280 × 800，20 fps，靜音，9.4 秒），主畫面就緒就切入。OTA 會保留自訂畫面或關閉狀態。\n\n**電腦安裝程式：** 已安裝專版可直接透過 OTA 更新。首次安裝時，只連接一台 PRIME 4+，解壓縮對應平台的安裝包，核對視窗頂端的完整版本號。\n\nWindows: `EngineX-Installer-GUI.bat` · macOS: `EngineX-Installer-GUI.command` · Linux: `./enginex-installer-gui.sh`", "e": "**PRIME 4+ edition 5.4.0.6-r4:** In **Profile → Playback → Roll**, keep **Original** or choose **Shift layer**. Press Shift + ROLL and release Shift for vocals above and drums below. Hold Shift + pad 5, 6, 7 or 8 to build up over 4, 8, 16 or 32 beats (AutoBuildUp). Release the pad to stop. Both follow Quantize. No remapping needed. **Profile → Playback → A/B Radar** shows the current vocal level during playback of original Engine DJ Stems. Previews require a beat grid and vocal analysis. Choose Instant Stems and processing options in **Profile → Library → Stems**.\n\n**Startup film:** This edition defaults to Hatsune Miku (1280 × 800, silent, 20 fps, 9.4 s). The main screen takes over when ready. OTA keeps your custom scene or disabled film.\n\n**Desktop installer:** Already on this edition? Use OTA. For a first install, connect one PRIME 4+ only, unpack the installer for your platform and check the full release tag in the header.\n\nWindows: `EngineX-Installer-GUI.bat` · macOS: `EngineX-Installer-GUI.command` · Linux: `./enginex-installer-gui.sh`"},
    "upstream": {"s": "下方是上游的多机型说明，并非本专版的支持机型列表。菜单路径可能不同：本版 DVS 在「设置 → 混音台 → DVS」，输出 EQ 在「设置 → 混音台 → 均衡器」。", "t": "下方為上游的多機型說明，並非本專版的支援機型清單。選單路徑可能不同：本版 DVS 在「設定 → 混音器 → DVS」，輸出 EQ 在「設定 → 混音器 → 等化器」。", "e": "The multi-model guide below describes upstream EngineX OS, not the devices supported by this edition. Paths may differ: on this edition use Settings → Mixer → DVS for timecode and Settings → Mixer → EQ for Output EQ."},
    "more": {"s": "上游通用安装说明与下载（非本专版）", "t": "上游通用安裝說明與下載（非本專版）", "e": "Upstream instructions and downloads (not the PRIME 4+ edition)"},
    "report": {"s": "反馈专版问题", "t": "回報專版問題", "e": "Report an issue with this edition"}
  },
  "recordings": {
    "fourdecks": {"w": 1280, "h": 800, "sound": true},
    "startup": {"w": 1280, "h": 800, "sound": false},
    "dvs": {"w": 1280, "h": 800, "sound": true},
    "stems": {"w": 1280, "h": 800, "sound": true},
    "rekordbox": {"w": 1280, "h": 800, "sound": true},
    "streaming": {"w": 1280, "h": 800, "sound": true},
    "settings": {"w": 1280, "h": 800, "sound": true},
    "console": {"w": 780, "h": 1688, "sound": false}
  },
  "moving_on_github": ["dvs", "stems", "streaming", "rekordbox", "settings"],
  "tagline": {
    "s": "用你手上的设备，玩转时间码唱机、Stems 分轨、流媒体和 rekordbox U 盘。",
    "t": "用你手上的設備，玩轉時間碼唱盤、Stems 分軌、串流和 rekordbox 隨身碟。",
    "e": "Timecode turntables, Stems, streaming and rekordbox sticks, on the DJ unit you already own."
  },
  "lead": {
    "s": "**EngineX OS {v}** 是一套免费的开源系统，支持 Denon DJ、Numark 与 Rane 的 16 款独立设备。它在官方 Engine OS 5.4.0 的基础上增加功能，不改动你的音乐和曲库。",
    "t": "**EngineX OS {v}** 是一套免費的開源系統，支援 Denon DJ、Numark 與 Rane 的 16 款獨立設備。它在官方 Engine OS 5.4.0 的基礎上增加功能，不更動你的音樂和曲庫。",
    "e": "**EngineX OS {v}** is a free, open-source system for 16 standalone units from Denon DJ, Numark and Rane. It adds to the official Engine OS 5.4.0 and leaves your music and library as they are."
  },
  "cta": {
    "download": { "s": "下载 {v}", "t": "下載 {v}", "e": "Download {v}" },
    "guide": { "s": "使用指南", "t": "使用指南", "e": "User guide" },
    "star": { "s": "在 GitHub 点 Star", "t": "在 GitHub 按 Star", "e": "Star on GitHub" }
  },
  "hero": {
    "video": "fourdecks",
    "shot": "12-4deck-shadow.png",
    "alt": {
      "s": "EngineX OS 演出画面：四条碟轨与四条波形",
      "t": "EngineX OS 演出畫面：四條碟軌與四條波形",
      "e": "EngineX OS on the unit's screen: four decks with their waveforms"
    }
  },
  "recorded": {
    "s": "视频是 EngineX 的真实屏幕画面，在测试台上录制。",
    "t": "影片是 EngineX 的真實螢幕畫面，在測試台上錄製。",
    "e": "The videos are recorded from EngineX's own screen on a test bench."
  },
  "what": {
    "title": { "s": "它是什么", "t": "它是什麼", "e": "What it is" },
    "items": [
      {
        "t": { "s": "免费、开源", "t": "免費、開源", "e": "Free and open source" },
        "d": {
          "s": "源代码、每个版本和每处改动都公开在 GitHub 上，采用 GPL-3.0-or-later 许可证。",
          "t": "原始碼、每個版本和每處更動都公開在 GitHub 上，採用 GPL-3.0-or-later 授權。",
          "e": "The code, every version and every change are public on GitHub, under GPL-3.0-or-later."
        }
      },
      {
        "t": { "s": "官方系统还在下面", "t": "官方系統還在底層", "e": "The official system stays underneath" },
        "d": {
          "s": "碟轨、打击垫、曲库和原厂菜单照旧工作，EngineX 的设置就放在它们旁边，新增的效果默认关闭。",
          "t": "碟軌、打擊墊、曲庫和原廠選單照舊運作，EngineX 的設定就放在它們旁邊，新增的效果預設關閉。",
          "e": "Decks, pads, library and the menus you know keep working. EngineX's settings sit next to them, and its effects are off until you switch them on."
        }
      },
      {
        "t": { "s": "音乐和曲库保持原样", "t": "音樂和曲庫保持原樣", "e": "Your music stays as it is" },
        "d": {
          "s": "升级会保留音乐、歌单、Cue 和设置。只有原厂二代机第一次解锁会清空内置存储，请先备份。",
          "t": "升級會保留音樂、歌單、Cue 和設定。只有原廠二代機第一次解鎖會清空內建儲存空間，請先備份。",
          "e": "Updates keep your music, playlists, cues and settings. Only the first unlock of a stock second-generation unit erases its internal storage, so back that up first."
        }
      },
      {
        "t": { "s": "随时可以换回官方系统", "t": "隨時可以換回官方系統", "e": "You can go back at any time" },
        "d": {
          "s": "二代机在网页控制台点一下即可，一代机用安装器附带的还原工具。",
          "t": "二代機在網頁主控台點一下即可，一代機用安裝器附帶的還原工具。",
          "e": "One click in the Web Console on second-generation units, the restore tool of the installer on first-generation ones."
        }
      }
    ]
  },
  "features_title": { "s": "它能做什么", "t": "它能做什麼", "e": "What it can do" },
  "works_on": { "s": "适用机型", "t": "適用機型", "e": "Works on" },
  "guide_link": { "s": "在指南中查看", "t": "在指南中查看", "e": "Read the guide" },
  "features": [
    {
      "id": "dvs",
      "href": "#dvs",
      "video": "dvs",
      "shot": "41-profile-playback-dvs.png",
      "caption": {
        "s": "PRIME 4，两台唱机：CH3 的唱片控制 Deck 3，CH4 的唱片控制 Deck 4；Deck 4 搓碟时，Deck 3 继续播放。",
        "t": "PRIME 4，兩台唱盤：CH3 的唱片控制 Deck 3，CH4 的唱片控制 Deck 4；Deck 4 搓碟時，Deck 3 繼續播放。",
        "e": "PRIME 4 with two turntables: the record on CH3 plays Deck 3, the one on CH4 plays Deck 4. While Deck 4 is scratched, Deck 3 plays on."
      },
      "nav": { "s": "DVS", "t": "DVS", "e": "DVS" },
      "t": { "s": "用时间码唱机打碟（DVS）", "t": "用時間碼唱盤打碟（DVS）", "e": "Turntables with timecode records (DVS)" },
      "d": {
        "s": "接上自己的唱机，放上时间码唱片，设备里的曲目就跟着唱片走：落针、变速、搓碟、停盘，手上怎么动，它就怎么走。",
        "t": "接上自己的唱盤，放上時間碼唱片，設備裡的曲目就跟著唱片走：落針、變速、搓碟、停盤，手上怎麼動，它就怎麼走。",
        "e": "Connect your own turntables, put on a timecode record, and the track in the unit follows it: needle down, pitch, scratch, stop."
      },
      "points": [
        {
          "s": "支持 Serato、Traktor 等时间码唱片和 CD，自己找到输入，也自己认出唱片种类。时间码的声音不会进入任何输出。",
          "t": "支援 Serato、Traktor 等時間碼唱片和 CD，自己找到輸入，也自己認出唱片種類。時間碼的聲音不會進入任何輸出。",
          "e": "Serato, Traktor and other timecode records and CDs. The unit finds the input and the kind of record by itself, and the timecode tone reaches no output."
        },
        {
          "s": "PRIME 4、PRIME 4+ 与 PRIME 4 G2 可接两台唱机（CH3 和 CH4），SC LIVE 4 与 SYSTEM ONE 也可接两台（AUX，以及两个麦克风输入）。",
          "t": "PRIME 4、PRIME 4+ 與 PRIME 4 G2 可接兩台唱盤（CH3 和 CH4），SC LIVE 4 與 SYSTEM ONE 也可接兩台（AUX，以及兩個麥克風輸入）。",
          "e": "Two turntables on PRIME 4, PRIME 4+ and PRIME 4 G2 (CH3 and CH4), and on SC LIVE 4 and SYSTEM ONE (AUX and the two microphone inputs)."
        },
        {
          "s": "SC LIVE 4 与 SYSTEM ONE：第一台唱机经唱头放大器接 AUX，控制碟轨 1；第二台不用放大器，直接接 MIC 1（左，白）和 MIC 2（右，红），控制碟轨 2。这时两支麦克风没有声音。",
          "t": "SC LIVE 4 與 SYSTEM ONE：第一台唱盤經唱頭放大器接 AUX，控制碟軌 1；第二台不用放大器，直接接 MIC 1（左，白）和 MIC 2（右，紅），控制碟軌 2。這時兩支麥克風沒有聲音。",
          "e": "SC LIVE 4 and SYSTEM ONE: the first turntable goes to AUX through a phono preamp and plays Deck 1. The second one goes straight to MIC 1 (left, white) and MIC 2 (right, red), without a preamp, and plays Deck 2. Both microphones are silent meanwhile."
        },
        {
          "s": "默认关闭，按碟轨开启：`配置 → 播放 → DVS 碟轨 1` 至 `4`（SC LIVE 4 与 SYSTEM ONE 为碟轨 1 和 2）。",
          "t": "預設關閉，按碟軌開啟：`設定檔 → 播放 → DVS 碟軌 1` 至 `4`（SC LIVE 4 與 SYSTEM ONE 為碟軌 1 和 2）。",
          "e": "Off by default, switched on per deck: `Profile → Playback → DVS Deck 1` to `4` (Deck 1 and 2 on SC LIVE 4 and SYSTEM ONE)."
        }
      ],
      "quote": {
        "q": "Tested & working perfectly on both decks.",
        "by": { "s": "一位 PRIME 4 用户，两台唱机", "t": "一位 PRIME 4 使用者，兩台唱盤", "e": "A PRIME 4 owner, two turntables" }
      },
      "note": {
        "s": "两台唱机已在真实的 PRIME 4 上确认可用；PRIME 4 G2、SC LIVE 4 与 SYSTEM ONE 还没有人在真机上试过。SC LIVE 4 背面的 `MIC 2 / AUX` 开关请放在 MIC 2：一位用户在真机上测过，AUX 输入此时照常工作。在 PRIME 4 与 PRIME 4+ 上，Deck 4 以外的碟轨使用 DVS 时，各碟轨会低 10 dB；ZONE 开启时 DVS 只用 CH4。",
        "t": "兩台唱盤已在真實的 PRIME 4 上確認可用；PRIME 4 G2、SC LIVE 4 與 SYSTEM ONE 還沒有人在實機上試過。SC LIVE 4 背面的 `MIC 2 / AUX` 開關請放在 MIC 2：一位使用者在實機上測過，AUX 輸入此時照常運作。在 PRIME 4 與 PRIME 4+ 上，Deck 4 以外的碟軌使用 DVS 時，各碟軌會低 10 dB；ZONE 開啟時 DVS 只用 CH4。",
        "e": "Two turntables are confirmed on a real PRIME 4; nobody has tried them on a real PRIME 4 G2, SC LIVE 4 or SYSTEM ONE yet. Leave the `MIC 2 / AUX` switch on the back of the SC LIVE 4 at MIC 2: an owner has measured on the real unit that AUX keeps working there. On PRIME 4 and PRIME 4+ the decks play 10 dB quieter while a deck other than Deck 4 uses DVS, and with ZONE on DVS uses CH4 only."
      },
      "on": { "s": "PRIME 4 · PRIME 4+ · PRIME 4 G2 · SC LIVE 4 · SYSTEM ONE", "t": "PRIME 4 · PRIME 4+ · PRIME 4 G2 · SC LIVE 4 · SYSTEM ONE", "e": "PRIME 4 · PRIME 4+ · PRIME 4 G2 · SC LIVE 4 · SYSTEM ONE" }
    },
    {
      "id": "stems",
      "href": "#stems",
      "video": "stems",
      "shot": "40-profile-playback-stems-fx.png",
      "caption": {
        "s": "PRIME 4，已开启 `分轨效果打击垫`：人声消失再回来，然后鼓组消失、留下回声。打开声音效果最好。分轨事先由电脑完成。",
        "t": "PRIME 4，已開啟 `分軌效果打擊墊`：人聲消失再回來，然後鼓組消失、留下回聲。開啟聲音效果最好。分軌事先由電腦完成。",
        "e": "PRIME 4 with `Stems FX Pads` on: the voice goes and comes back, then the drums go and leave their echo. Best with the sound on. A computer had separated the parts beforehand."
      },
      "nav": { "s": "Stems", "t": "Stems", "e": "Stems" },
      "t": { "s": "Stems 四轨分离", "t": "Stems 四軌分離", "e": "Stems in four parts" },
      "d": {
        "s": "把人声、旋律、贝斯或鼓组从曲目里拿掉，再放回来，用打击垫，或者用 EQ 旋钮。",
        "t": "把人聲、旋律、貝斯或鼓組從曲目裡拿掉，再放回來，用打擊墊，或者用 EQ 旋鈕。",
        "e": "Take the vocals, the melody, the bass or the drums out of a track and bring them back, on the pads or on the EQ knobs."
      },
      "points": [
        {
          "s": "在列表里把曲目向左滑，点 `Stems`。本地文件、rekordbox 曲目和流媒体曲目都可以；受保护的音频流除外。",
          "t": "在清單裡把曲目向左滑，點 `Stems`。本機檔案、rekordbox 曲目和串流曲目都可以；受保護的音訊串流除外。",
          "e": "Swipe a track to the left in any list and tap `Stems`: local files, rekordbox tracks and streaming tracks. Protected streams are left alone."
        },
        {
          "s": "可以在设备上直接分轨，也可以交给同一网络里的电脑或你自己的服务器，音质更高。",
          "t": "可以在設備上直接分軌，也可以交給同一網路裡的電腦或你自己的伺服器，音質更高。",
          "e": "The unit separates them itself, or a computer in your network or your own server does it in higher quality."
        },
        {
          "s": "`分轨效果打击垫` 去掉一个分轨，并留下按拍重复的回声（默认关闭；在 PRIME 4 G2 与 SYSTEM ONE 上，Stems FX 是官方系统自己的功能，EngineX 不改动它）。",
          "t": "`分軌效果打擊墊` 拿掉一個分軌，並留下按拍重複的回聲（預設關閉；在 PRIME 4 G2 與 SYSTEM ONE 上，Stems FX 是官方系統自己的功能，EngineX 不更動它）。",
          "e": "`Stems FX Pads` take a part out and leave its echo on the beat (off by default; on PRIME 4 G2 and SYSTEM ONE Stems FX is a function of the official system, which EngineX leaves alone)."
        }
      ],
      "on": { "s": "全部 16 款；EQ 旋钮控制适用于所有一体机", "t": "全部 16 款；EQ 旋鈕控制適用於所有一體機", "e": "All 16 models; on the EQ knobs on every all-in-one" }
    },
    {
      "id": "streaming",
      "href": "#streaming",
      "video": "streaming",
      "shot": "03-sources-5-streaming-platforms.png",
      "caption": {
        "s": "歌单、搜索、载入，都在设备的屏幕上完成。演示用的是测试账号和虚构的音乐；真机上下载和分析需要更久。",
        "t": "歌單、搜尋、載入，都在設備的螢幕上完成。示範用的是測試帳號和虛構的音樂；實機上下載和分析需要更久。",
        "e": "A playlist, a search and a load, all on the unit's screen. Shown with a test account and invented music; on a real unit downloading and analysing take longer."
      },
      "nav": { "s": "流媒体", "t": "串流", "e": "Streaming" },
      "t": { "s": "七个流媒体服务，加上你的网盘和 NAS", "t": "七個串流服務，加上你的雲端硬碟和 NAS", "e": "Seven streaming services, your cloud and your NAS" },
      "d": {
        "s": "TIDAL、网易云音乐、Spotify、Deezer、SoundCloud、Beatport 与 Apple Music 列在同一页，大多数用手机扫码就能登录。",
        "t": "TIDAL、網易雲音樂、Spotify、Deezer、SoundCloud、Beatport 與 Apple Music 列在同一頁，大多數用手機掃碼就能登入。",
        "e": "TIDAL, NetEase Cloud Music, Spotify, Deezer, SoundCloud, Beatport and Apple Music in one list. For most of them you sign in by scanning a code with your phone."
      },
      "points": [
        {
          "s": "歌单、收藏和搜索都在设备自己的浏览界面里。放过的曲目会留在设备上，没有网络也能再放。",
          "t": "歌單、收藏和搜尋都在設備自己的瀏覽畫面裡。播過的曲目會留在設備上，沒有網路也能再播。",
          "e": "Playlists, likes and search in the unit's own browser. Tracks you have played stay on the unit and play again without a network."
        },
        {
          "s": "Spotify 用来浏览和搜索；播放时，声音来自你已登录的另一个服务。一代机型上的 Apple Music 也是这样；二代机型用 Engine 自带的 Apple Music 播放。",
          "t": "Spotify 用來瀏覽和搜尋；播放時，聲音來自你已登入的另一個服務。一代機型上的 Apple Music 也是這樣；二代機型用 Engine 內建的 Apple Music 播放。",
          "e": "Spotify is there for browsing and searching; the sound comes from another service you are signed in to. So it is with Apple Music on the first-generation models; the second generation plays it through Engine's own Apple Music."
        },
        {
          "s": "WebDAV、NAS、OneDrive 与 Google Drive 就排在它们旁边。",
          "t": "WebDAV、NAS、OneDrive 與 Google Drive 就排在它們旁邊。",
          "e": "WebDAV, a NAS, OneDrive and Google Drive appear right next to them."
        }
      ],
      "on": { "s": "全部 16 款", "t": "全部 16 款", "e": "All 16 models" }
    },
    {
      "id": "rekordbox",
      "href": "#rekordbox",
      "video": "rekordbox",
      "shot": "30-profile-library-analysis-engine.png",
      "caption": {
        "s": "插入 rekordbox U 盘，打开歌单，载入曲目：封面、Cue 和 Loop 都在。真机第一次插入时需要先读一会儿，曲库越大越久。",
        "t": "插入 rekordbox 隨身碟，開啟歌單，載入曲目：封面、Cue 和 Loop 都在。實機第一次插入時需要先讀一會兒，曲庫越大越久。",
        "e": "A rekordbox stick goes in, a playlist opens, a track loads: covers, cues and the loop are there. A real unit needs a moment to read a new stick first, longer with a big library."
      },
      "nav": { "s": "rekordbox", "t": "rekordbox", "e": "rekordbox" },
      "t": { "s": "rekordbox U 盘与 Pro DJ Link", "t": "rekordbox 隨身碟與 Pro DJ Link", "e": "rekordbox sticks and Pro DJ Link" },
      "d": {
        "s": "插上用 rekordbox 5、6 或 7 准备好的 U 盘，歌单、Cue、Loop、网格、封面和波形都在，不用重新分析。",
        "t": "插上用 rekordbox 5、6 或 7 準備好的隨身碟，歌單、Cue、Loop、網格、封面和波形都在，不用重新分析。",
        "e": "Plug in a stick prepared in rekordbox 5, 6 or 7: playlists, cues, loops, grids, covers and waveforms are there, and nothing is analysed again."
      },
      "points": [
        {
          "s": "用网线连接 CDJ-3000、XDJ-AZ 或电脑上的 rekordbox：互相浏览磁盘、交接 MASTER。播放器、PRIME 4、PRIME 4+、PRIME 4 G2 与 SC LIVE 4 还会显示对方的波形。",
          "t": "用網路線連接 CDJ-3000、XDJ-AZ 或電腦上的 rekordbox：互相瀏覽磁碟、交接 MASTER。播放機、PRIME 4、PRIME 4+、PRIME 4 G2 與 SC LIVE 4 還會顯示對方的波形。",
          "e": "Connect a CDJ-3000, an XDJ-AZ or rekordbox on a computer with a network cable: browse each other's drives and hand over MASTER. The players, PRIME 4, PRIME 4+, PRIME 4 G2 and SC LIVE 4 also show the other side's waveforms."
        },
        {
          "s": "Pro DJ Link 默认关闭，在 `设置 → 服务 → Pro DJ Link` 开启。",
          "t": "Pro DJ Link 預設關閉，在 `設定 → 服務 → Pro DJ Link` 開啟。",
          "e": "Pro DJ Link is off by default: `Settings → Services → Pro DJ Link`."
        }
      ],
      "on": { "s": "全部 16 款", "t": "全部 16 款", "e": "All 16 models" }
    },
    {
      "id": "fourdecks",
      "href": "#views",
      "video": "fourdecks",
      "shot": "12-4deck-shadow.png",
      "caption": {
        "s": "PRIME 4 自己的四条碟轨：三条依次同步到第一条，然后是一个 Loop，再跳到一个 Hot Cue。",
        "t": "PRIME 4 自己的四條碟軌：三條依次同步到第一條，然後是一個 Loop，再跳到一個 Hot Cue。",
        "e": "The four decks of one PRIME 4: three are synced to the first one after the other, then a loop, then a jump to a hot cue."
      },
      "nav": { "s": "四轨", "t": "四軌", "e": "4 decks" },
      "t": { "s": "四条碟轨与联机碟机", "t": "四條碟軌與連線播放機", "e": "Four decks and linked players" },
      "d": {
        "s": "两台联机的播放器会在自己的屏幕上显示对方的曲目、波形、Cue 和 Loop，一直实时跟随。",
        "t": "兩台連線的播放機會在自己的螢幕上顯示對方的曲目、波形、Cue 和 Loop，一直即時跟隨。",
        "e": "Two linked players show each other's tracks, waveforms, cues and loops on their own screens, live."
      },
      "points": [
        {
          "s": "SC5000 与 SC6000 系列：`布局 → 显示联机碟机`，可选两轨或四轨、两条或四条波形。",
          "t": "SC5000 與 SC6000 系列：`版面 → 顯示聯機碟機`，可選兩軌或四軌、兩條或四條波形。",
          "e": "SC5000 and SC6000 models: `Layout → Show Linked Player`, with two or four decks and two or four waveforms."
        },
        {
          "s": "PRIME 4、PRIME 4+、PRIME 4 G2 与 SC LIVE 4 可以在设为 LINE 的通道上显示联机的播放器或 CDJ：`布局 → 联机视图 → 线路输入`。",
          "t": "PRIME 4、PRIME 4+、PRIME 4 G2 與 SC LIVE 4 可以在設為 LINE 的通道上顯示連線的播放機或 CDJ：`版面 → 聯機視圖 → 線路輸入`。",
          "e": "PRIME 4, PRIME 4+, PRIME 4 G2 and SC LIVE 4 show a linked player or CDJ on a channel set to LINE: `Layout → Linked View → Line In`."
        }
      ],
      "on": { "s": "SC5000 / SC5000M · SC6000 / SC6000M · PRIME 4 · PRIME 4+ · PRIME 4 G2 · SC LIVE 4", "t": "SC5000 / SC5000M · SC6000 / SC6000M · PRIME 4 · PRIME 4+ · PRIME 4 G2 · SC LIVE 4", "e": "SC5000 / SC5000M · SC6000 / SC6000M · PRIME 4 · PRIME 4+ · PRIME 4 G2 · SC LIVE 4" }
    },
    {
      "id": "effects",
      "href": "#fx",
      "small": true,
      "shot": "33-profile-playback-color-fx.png",
      "nav": { "s": "效果", "t": "效果", "e": "Effects" },
      "t": { "s": "旋钮和打击垫上的更多效果", "t": "旋鈕和打擊墊上的更多效果", "e": "More effects under your hands" },
      "d": {
        "s": "滤波旋钮有 17 种 Color FX 可选，从 `Dub Echo`、`Space` 到 `Mobius Saw`，可以全局使用，也可以给每个按键各配一种。",
        "t": "濾波旋鈕有 17 種 Color FX 可選，從 `Dub Echo`、`Space` 到 `Mobius Saw`，可以全域使用，也可以給每個按鍵各配一種。",
        "e": "17 Color FX for the filter knob, from `Dub Echo` and `Space` to `Mobius Saw`: one for everything, or a different one on each button."
      },
      "points": [
        {
          "s": "Beat FX 列表里多了六种 PX 效果：Spiral、Pitch Echo、Slip Roll、Dub Echo、Space 与 Jet Flanger。",
          "t": "Beat FX 清單裡多了六種 PX 效果：Spiral、Pitch Echo、Slip Roll、Dub Echo、Space 與 Jet Flanger。",
          "e": "Six PX effects in the Beat FX list: Spiral, Pitch Echo, Slip Roll, Dub Echo, Space and Jet Flanger."
        },
        {
          "s": "一体机的主输出有自己的三段 `输出 EQ`；SC LIVE 4、SC LIVE 2 与三款 Mixstream 的麦克风可加混响或跟拍回声。",
          "t": "一體機的主輸出有自己的三段 `輸出 EQ`；SC LIVE 4、SC LIVE 2 與三款 Mixstream 的麥克風可加殘響或跟拍回聲。",
          "e": "A three-band `Output EQ` for the main output of the all-in-ones; reverb or an echo in time for the microphone of SC LIVE 4, SC LIVE 2 and the three Mixstreams."
        },
        {
          "s": "Color FX、输出 EQ 与麦克风效果默认关闭。",
          "t": "Color FX、輸出 EQ 與麥克風效果預設關閉。",
          "e": "Color FX, Output EQ and Mic FX are off until you choose them."
        }
      ],
      "on": { "s": "所有一体机；各效果的适用机型见下表", "t": "所有一體機；各效果的適用機型見下表", "e": "Every all-in-one; which effect on which model is in the table below" }
    },
    {
      "id": "screen",
      "href": "#controls",
      "video": "settings",
      "shot": "08-control-center.png",
      "caption": {
        "s": "控制中心、界面缩放、中英文切换，最后是 RGB 波形，全程曲目不停。",
        "t": "控制中心、介面縮放、中英文切換，最後是 RGB 波形，全程曲目不停。",
        "e": "Control Center, screen scale, English to Chinese and back, then the decks in RGB, while the track plays on."
      },
      "nav": { "s": "屏幕", "t": "螢幕", "e": "Screen" },
      "t": { "s": "按你的习惯布置屏幕", "t": "依你的習慣佈置螢幕", "e": "A screen set up your way" },
      "d": {
        "s": "波形可选 Denon、RGB 或 3-Band 配色，界面可缩放 75–110%，五组视图随时切换，重启后仍是上次用的那一组。",
        "t": "波形可選 Denon、RGB 或 3-Band 配色，介面可縮放 75–110%，五組視圖隨時切換，重新啟動後仍是上次用的那一組。",
        "e": "Waveforms in Denon, RGB or 3-Band colours, a screen from 75 to 110 percent, and five views of your own that are still there after a restart."
      },
      "points": [
        {
          "s": "常用开关都在下拉的控制中心里。",
          "t": "常用開關都在下拉的控制中心裡。",
          "e": "What you need during a set is in the Control Center that you pull down."
        },
        {
          "s": "简体中文、繁體中文、English 与 Español，切换立即生效。",
          "t": "繁體中文、简体中文、English 與 Español，切換立即生效。",
          "e": "English, Simplified Chinese, Traditional Chinese and Spanish, switched at once."
        }
      ],
      "on": { "s": "全部 16 款", "t": "全部 16 款", "e": "All 16 models" }
    },
    {
      "id": "console",
      "href": "#webui",
      "video": "console",
      "behind": "14-webui-console.png",
      "github": "14-webui-console-front.webp",
      "shot": "14-webui-console-phone.png",
      "nav": { "s": "控制台", "t": "主控台", "e": "Console" },
      "t": { "s": "网页控制台：用手机就能打开", "t": "網頁主控台：用手機就能開啟", "e": "The Web Console, on your phone" },
      "d": {
        "s": "设备有自己的网页，同一网络里的手机或电脑输入访问码就能打开。它分为五个区域：音乐、曲库、碟机、直播和 Mod，首页上每个区域都显示当前状态。在这里可以无线传歌、管理 Stems、按名称查找设置，也可以下载日志。",
        "t": "設備有自己的網頁，同一網路裡的手機或電腦輸入存取碼就能開啟。它分為五個區域：音樂、曲庫、碟機、直播和 Mod，首頁上每個區域都顯示目前狀態。在這裡可以無線傳歌、管理 Stems、按名稱尋找設定，也可以下載日誌。",
        "e": "The unit has a page of its own, which a phone or computer in the same network opens with the access code. It has five areas, Music, Library, Deck, Live and Mods, and the first screen says how things stand in each. There you send songs over Wi-Fi, manage Stems, look up a setting by its name and download the logs."
      },
      "points": [],
      "on": { "s": "全部 16 款", "t": "全部 16 款", "e": "All 16 models" }
    },
    {
      "id": "safe",
      "href": "#readonly",
      "small": true,
      "shot": "25-profile-safety.png",
      "nav": { "s": "保护", "t": "保護", "e": "Safe & fast" },
      "t": { "s": "保护你的磁盘，演出时反应更快", "t": "保護你的磁碟，演出時反應更快", "e": "Careful with your drives, quick on stage" },
      "d": {
        "s": "借来的 U 盘可以用只读方式打开：照常播放，盘上什么都不会写入。想在每次插盘时被询问，请选 `配置 → 曲库 → 只读媒体 → 插入时询问`。",
        "t": "借來的隨身碟可以用唯讀方式開啟：照常播放，碟上什麼都不會寫入。想在每次插碟時被詢問，請選 `設定檔 → 曲庫 → 唯讀媒體 → 插入時詢問`。",
        "e": "Open a borrowed stick read-only: it plays as usual and nothing is written to it. To be asked for every stick, choose `Profile → Library → Read-only media → Ask when inserted`."
      },
      "points": [
        {
          "s": "`设备拔出保护`（默认开启）：U 盘被误拔，正在播放的曲目也会继续。",
          "t": "`儲存裝置拔除保護`（預設開啟）：隨身碟被誤拔，正在播放的曲目也會繼續。",
          "e": "`Drive Removal Protection`, on from the start, keeps the playing track going when a stick is pulled by mistake."
        },
        {
          "s": "`载入曲目增益` 让每首歌一样响，`0dB 防破音软限幅` 防止主输出破音（两者默认关闭）。",
          "t": "`載入曲目增益` 讓每首歌一樣響，`0dB 防破音軟限幅` 防止主輸出破音（兩者預設關閉）。",
          "e": "`Track Gain on Load` brings tracks to the same loudness and `Master Soft Clipper` keeps the main output from clipping (both off by default)."
        },
        {
          "s": "大文件夹打开快得多；`性能模式` 可以暂停演出时用不到的功能。",
          "t": "大資料夾開啟快得多；`效能模式` 可以暫停演出時用不到的功能。",
          "e": "Big folders open much faster, and `Performance Mode` pauses what you do not need during a set."
        }
      ],
      "on": { "s": "全部 16 款", "t": "全部 16 款", "e": "All 16 models" }
    }
  ],
  "measured": {
    "title": { "s": "实测", "t": "實測", "e": "Measured" },
    "head": [
      { "s": "测试项目", "t": "測試項目", "e": "In our tests" },
      { "s": "官方 Engine OS 5.4.0", "t": "官方 Engine OS 5.4.0", "e": "Official Engine OS 5.4.0" },
      { "s": "`EngineX OS {v}`", "t": "`EngineX OS {v}`", "e": "`EngineX OS {v}`" }
    ],
    "rows": [
      [
        { "s": "开机后第一次打开有 632 首曲目的文件夹（PRIME 4+ 软件，测试台）", "t": "開機後第一次開啟有 632 首曲目的資料夾（PRIME 4+ 軟體，測試台）", "e": "A folder with 632 tracks, first opening after a start (PRIME 4+ software, test bench)" },
        { "s": "等 56 秒", "t": "等 56 秒", "e": "a wait of 56 s" },
        { "s": "**等 5 秒**", "t": "**等 5 秒**", "e": "**a wait of 5 s**" }
      ],
      [
        { "s": "波形缩到最小时能看到的音乐长度（一体机）", "t": "波形縮到最小時能看到的音樂長度（一體機）", "e": "How much music the waveform shows, zoomed out all the way (all-in-ones)" },
        { "s": "10 秒的音乐", "t": "10 秒的音樂", "e": "10 seconds of it" },
        { "s": "**30 秒的音乐**", "t": "**30 秒的音樂**", "e": "**30 seconds of it**" }
      ]
    ]
  },
  "all": {
    "title": { "s": "全部功能一览", "t": "全部功能一覽", "e": "Everything at a glance" },
    "groups": [
      {
        "t": { "s": "打碟", "t": "打碟", "e": "Playing" },
        "items": [
          { "s": "用时间码唱片和 CD 控制碟轨（DVS）", "t": "用時間碼唱片和 CD 控制碟軌（DVS）", "e": "Decks controlled by timecode records and CDs (DVS)" },
          { "s": "智能同步：按小节、按拍或只按速度", "t": "智慧同步：按小節、按拍或只按速度", "e": "Smart Sync by bar, by beat or by tempo only" },
          { "s": "同步保护容差：速度差太大时不同步", "t": "同步保護容差：速度差太大時不同步", "e": "Sync Guard: no sync across too large a tempo gap" },
          { "s": "关闭 Sync 后回到曲目原来的 BPM", "t": "關閉 Sync 後回到曲目原來的 BPM", "e": "Back to the track's own BPM when Sync goes off" },
          { "s": "Loop 长度与跳拍长度联动", "t": "Loop 長度與跳拍長度連動", "e": "Loop size and beat jump size linked" },
          { "s": "四个打击垫模式键可自选，可隐藏 Roll 三连音", "t": "四個打擊墊模式鍵可自選，可隱藏 Roll 三連音", "e": "Pad mode buttons of your choice, Roll without triplets" },
          { "s": "用打击垫跳拍；Mixstream 可精细调速", "t": "用打擊墊跳拍；Mixstream 可精細調速", "e": "Beat jump on the pads, fine tempo on the Mixstreams" },
          { "s": "播放器：转盘微调曲线与最大弯音", "t": "播放機：轉盤微調曲線與最大彎音", "e": "Jog nudge curve and range on the players" },
          { "s": "PRIME 4 G2 可用 LC6000 控制 Deck 3 / 4", "t": "PRIME 4 G2 可用 LC6000 控制 Deck 3 / 4", "e": "LC6000 for Deck 3 and 4 on PRIME 4 G2" },
          { "s": "推子回音与交叉推子反转", "t": "推桿回音與交叉推桿反轉", "e": "Fader Echo and crossfader reverse" }
        ]
      },
      {
        "t": { "s": "屏幕", "t": "螢幕", "e": "Screen" },
        "items": [
          { "s": "联机视图：实时看到另一台播放器的碟轨", "t": "聯機視圖：即時看到另一台播放機的碟軌", "e": "Linked View: the other player's decks, live" },
          { "s": "播放器上也能显示联机一体机的碟轨", "t": "播放機上也能顯示連線一體機的碟軌", "e": "A linked all-in-one's decks on a player" },
          { "s": "五组自定义视图，界面缩放 75–110%", "t": "五組自訂視圖，介面縮放 75–110%", "e": "Five saved views, screen scale 75–110 %" },
          { "s": "Denon、RGB、3-Band 三种波形样式", "t": "Denon、RGB、3-Band 三種波形樣式", "e": "Waveforms in Denon, RGB or 3-Band style" },
          { "s": "双栏浏览：左歌单、右曲目", "t": "雙欄瀏覽：左歌單、右曲目", "e": "Browser in two columns: playlists and tracks" },
          { "s": "热标拍数倒数", "t": "熱標拍數倒數", "e": "Countdown in beats to the next hot cue" },
          { "s": "在曲目信息里编辑八个 Hot Cue 的备注", "t": "在曲目資訊裡編輯八個 Hot Cue 的備註", "e": "Comments for all eight hot cues, edited on screen" },
          { "s": "适配 SYSTEM ONE 的竖屏布局", "t": "適配 SYSTEM ONE 的直向版面", "e": "Upright layout for SYSTEM ONE" },
          { "s": "时钟旁的 SoundSwitch 灯光按钮", "t": "時鐘旁的 SoundSwitch 燈光按鈕", "e": "SoundSwitch lighting button next to the clock" },
          { "s": "四种语言实时切换", "t": "四種語言即時切換", "e": "Four languages, switched at once" }
        ]
      },
      {
        "t": { "s": "Stems", "t": "Stems", "e": "Stems" },
        "items": [
          { "s": "四轨分离，用打击垫控制（全部机型）", "t": "四軌分離，用打擊墊控制（全部機型）", "e": "Four parts on the pads, on every model" },
          { "s": "用 EQ 旋钮控制分轨（一体机）", "t": "用 EQ 旋鈕控制分軌（一體機）", "e": "Parts on the EQ knobs on the all-in-ones" },
          { "s": "分轨效果：去掉分轨并留下回声", "t": "分軌效果：拿掉分軌並留下回聲", "e": "Stems FX: a part goes, its echo stays" },
          { "s": "在设备、局域网电脑或自己的服务器上分轨", "t": "在設備、區域網路電腦或自己的伺服器上分軌", "e": "Separated on the unit, a computer or your server" },
          { "s": "即时 Stems：载入后马上可用（需要电脑或服务器）", "t": "即時 Stems：載入後馬上可用（需要電腦或伺服器）", "e": "Instant Stems while you load (with a computer or server)" },
          { "s": "流媒体曲目也能分轨，列表会标出已分轨的曲目", "t": "串流曲目也能分軌，清單會標出已分軌的曲目", "e": "Stems for streaming tracks, marked in the list" },
          { "s": "在设备或网页上管理、重做、删除 Stems", "t": "在設備或網頁上管理、重做、刪除 Stems", "e": "Manage, redo and delete Stems on the unit or in the browser" }
        ]
      },
      {
        "t": { "s": "音乐来源", "t": "音樂來源", "e": "Music sources" },
        "items": [
          { "s": "TIDAL、网易云音乐、Spotify、Deezer、SoundCloud、Beatport、Apple Music", "t": "TIDAL、網易雲音樂、Spotify、Deezer、SoundCloud、Beatport、Apple Music", "e": "TIDAL, NetEase Cloud Music, Spotify, Deezer, SoundCloud, Beatport, Apple Music" },
          { "s": "原厂自带的流媒体仍可使用：全部机型有 SoundCloud，二代机型还有 Apple Music 与 Amazon Music", "t": "原廠內建的串流仍可使用：全部機型有 SoundCloud，二代機型還有 Apple Music 與 Amazon Music", "e": "Engine's own streaming stays: SoundCloud on all models, Apple Music and Amazon Music on the second generation" },
          { "s": "WebDAV、NAS、OneDrive、Google Drive", "t": "WebDAV、NAS、OneDrive、Google Drive", "e": "WebDAV, NAS, OneDrive, Google Drive" },
          { "s": "离线曲库：放过的曲目断网也能放", "t": "離線曲庫：播過的曲目斷網也能播", "e": "Offline Library: played tracks without a network" },
          { "s": "音质可选 FLAC 或 320 kbps", "t": "音質可選 FLAC 或 320 kbps", "e": "FLAC or 320 kbps" },
          { "s": "一次搜索同时查 U 盘和流媒体（OmniSource）", "t": "一次搜尋同時查隨身碟和串流（OmniSource）", "e": "One search over drives and streaming (OmniSource)" },
          { "s": "把登录信息复制到第二台设备", "t": "把登入資訊複製到第二台設備", "e": "Sign-ins copied to a second unit" },
          { "s": "蓝牙输入与输出", "t": "藍牙輸入與輸出", "e": "Bluetooth audio in and out" }
        ]
      },
      {
        "t": { "s": "曲库与磁盘", "t": "曲庫與磁碟", "e": "Library and drives" },
        "items": [
          { "s": "直接使用 rekordbox 5、6、7 的 U 盘", "t": "直接使用 rekordbox 5、6、7 的隨身碟", "e": "rekordbox 5, 6 and 7 sticks as they are" },
          { "s": "通过 Pro DJ Link 连接 CDJ、XDJ-AZ 与电脑上的 rekordbox", "t": "透過 Pro DJ Link 連接 CDJ、XDJ-AZ 與電腦上的 rekordbox", "e": "Pro DJ Link with CDJs, XDJ-AZ and rekordbox on a computer" },
          {
            "s": "导入 Traktor 写在 MP3 里的 Cue、Loop、网格与调性，以及 Serato 的 Hot Cue 和 Loop",
            "t": "匯入 Traktor 寫在 MP3 裡的 Cue、Loop、網格與調性，以及 Serato 的 Hot Cue 和 Loop",
            "e": "Cues, loops, grid and key that Traktor saved in MP3 files, hot cues and loops from Serato"
          },
          { "s": "只读媒体：插入时询问、始终只读或始终正常", "t": "唯讀媒體：插入時詢問、始終唯讀或始終正常", "e": "Read-only media: ask, always or never" },
          { "s": "FAT32、exFAT、NTFS、Mac HFS+；APFS 只读（PRIME 4 G2 与 SYSTEM ONE 需先开启）", "t": "FAT32、exFAT、NTFS、Mac HFS+；APFS 唯讀（PRIME 4 G2 與 SYSTEM ONE 需先開啟）", "e": "FAT32, exFAT, NTFS, Mac HFS+; APFS read-only (a switch on PRIME 4 G2 and SYSTEM ONE)" },
          { "s": "曲目列表显示波形，点击波形即可试听", "t": "曲目清單顯示波形，點擊波形即可試聽", "e": "Waveforms in the track list, tap one to preview" },
          { "s": "分析引擎可选 Engine 或 BeatGridX", "t": "分析引擎可選 Engine 或 BeatGridX", "e": "Track analysis by Engine or BeatGridX" },
          { "s": "找回被移动或改名的曲目文件", "t": "找回被移動或改名的曲目檔案", "e": "Finds tracks whose files were moved or renamed" }
        ]
      },
      {
        "t": { "s": "声音与效果", "t": "聲音與效果", "e": "Sound and effects" },
        "items": [
          { "s": "17 种 Color FX，可按键分别指定", "t": "17 種 Color FX，可按鍵分別指定", "e": "17 Color FX, one for all buttons or one each" },
          { "s": "六种 PX Beat FX，时间可用拍或毫秒设定", "t": "六種 PX Beat FX，時間可用拍或毫秒設定", "e": "Six PX Beat FX, timed in beats or milliseconds" },
          { "s": "Mixstream：全部 26 种 Beat FX、10 种 Touch FX 与 Reverb", "t": "Mixstream：全部 26 種 Beat FX、10 種 Touch FX 與 Reverb", "e": "All 26 Beat FX, 10 Touch FX and Reverb on the Mixstreams" },
          { "s": "隐藏从来不用的 Beat FX", "t": "隱藏從來不用的 Beat FX", "e": "Beat FX you never use can be hidden" },
          { "s": "主输出的输出 EQ，麦克风效果", "t": "主輸出的輸出 EQ，麥克風效果", "e": "Output EQ for the main output, Mic FX" },
          { "s": "混响关闭后的尾音长度可选", "t": "殘響關閉後的尾音長度可選", "e": "Length of the reverb tail after it goes off" },
          { "s": "载入曲目增益，提前分析响度", "t": "載入曲目增益，提前分析響度", "e": "Track Gain on Load, loudness measured in advance" },
          { "s": "自动增益与主输出软限幅", "t": "自動增益與主輸出軟限幅", "e": "Auto-Gain and a soft clipper for the main output" },
          { "s": "播放器：固定线路电平、重采样方式与 48 kHz 直出", "t": "播放機：固定線路電平、重取樣方式與 48 kHz 直出", "e": "Players: fixed line levels, resampler, 48 kHz direct" }
        ]
      },
      {
        "t": { "s": "网页控制台与网络", "t": "網頁主控台與網路", "e": "Web Console and network" },
        "items": [
          { "s": "手机或电脑打开的控制页面，用访问码保护", "t": "手機或電腦開啟的控制頁面，用存取碼保護", "e": "The unit's page on phone or computer, with an access code" },
          { "s": "Wi-Fi 传歌：拖进来就存到 U 盘", "t": "Wi-Fi 傳歌：拖進來就存到隨身碟", "e": "Wi-Fi Music Drop onto a stick or the internal drive" },
          { "s": "一体机直播：局域网收听，或推到 Icecast、Shoutcast", "t": "一體機直播：區域網路收聽，或推到 Icecast、Shoutcast", "e": "Live stream from the all-in-ones: your network, Icecast or Shoutcast" },
          { "s": "录音或直播时自动生成歌单", "t": "錄音或直播時自動產生歌單", "e": "Tracklist written while you record or stream" },
          { "s": "局域网远程加载曲目（需先开启）", "t": "區域網路遠端載入曲目（需先開啟）", "e": "Load tracks from your network (off by default)" },
          { "s": "复制设置到第二台设备，下载日志，SSH", "t": "複製設定到第二台設備，下載日誌，SSH", "e": "Settings copied to a second unit, logs, SSH" },
          { "s": "Mod：DMX 灯光、远程访问、键盘、主题等", "t": "Mod：DMX 燈光、遠端存取、鍵盤、主題等", "e": "Mods: DMX lighting, remote access, keyboards, themes" }
        ]
      },
      {
        "t": { "s": "系统", "t": "系統", "e": "System" },
        "items": [
          { "s": "在屏幕上联网升级，更新包经过签名校验", "t": "在螢幕上連網升級，更新檔經過簽章驗證", "e": "Updates on the screen, with a checked signature" },
          { "s": "性能模式：标准、俱乐部、精简、极速", "t": "效能模式：標準、俱樂部、精簡、極速", "e": "Performance Mode: Standard, Club, Minimal, Ultra" },
          { "s": "设备拔出保护", "t": "儲存裝置拔除保護", "e": "Drive Removal Protection" },
          { "s": "切换 U 盘不重启", "t": "切換隨身碟不重新啟動", "e": "No restart when you change drives" },
          { "s": "加载配置前先询问，或固定选择是 / 否", "t": "載入設定檔前先詢問，或固定選擇是 / 否", "e": "Profile of a drive: ask, always or never" },
          { "s": "开机动画，可关闭", "t": "開機動畫，可關閉", "e": "Start-up film, can be switched off" },
          { "s": "连续启动失败时自动回到原厂界面", "t": "連續啟動失敗時自動回到原廠介面", "e": "Back to the official screens after repeated failed starts" },
          { "s": "可换回官方系统", "t": "可換回官方系統", "e": "The way back to the official system" }
        ]
      }
    ]
  },
  "models": {
    "title": { "s": "哪款机型有什么", "t": "哪款機型有什麼", "e": "Which model can do what" },
    "text": {
      "s": "全部 16 款都有：打击垫 Stems、流媒体、rekordbox U 盘、Pro DJ Link、只读媒体、载入曲目增益、网页控制台与 Mod。下表是各机型不同的地方。",
      "t": "全部 16 款都有：打擊墊 Stems、串流、rekordbox 隨身碟、Pro DJ Link、唯讀媒體、載入曲目增益、網頁主控台與 Mod。下表是各機型不同的地方。",
      "e": "All 16 have Stems on the pads, streaming, rekordbox sticks, Pro DJ Link, read-only media, Track Gain, the Web Console and Mods. The table shows where they differ."
    },
    "model": { "s": "机型", "t": "機型", "e": "Model" },
    "cols": [
      { "id": "dvs", "t": { "s": "DVS 唱机", "t": "DVS 唱盤", "e": "DVS turntables" } },
      { "id": "decks", "t": { "s": "碟轨", "t": "碟軌", "e": "Decks" } },
      { "id": "linked", "t": { "s": "联机视图", "t": "聯機視圖", "e": "Linked View" } },
      { "id": "stemseq", "t": { "s": "EQ 旋钮控制 Stems", "t": "EQ 旋鈕控制 Stems", "e": "Stems on EQ knobs" } },
      { "id": "stemsfx", "t": { "s": "Stems 效果", "t": "Stems 效果", "e": "Stems FX" } },
      { "id": "colorfx", "t": { "s": "Color FX", "t": "Color FX", "e": "Color FX" } },
      { "id": "px", "t": { "s": "PX Beat FX", "t": "PX Beat FX", "e": "PX Beat FX" } },
      { "id": "outeq", "t": { "s": "输出 EQ", "t": "輸出 EQ", "e": "Output EQ" } },
      { "id": "micfx", "t": { "s": "麦克风效果", "t": "麥克風效果", "e": "Mic FX" } }
    ],
    "rows": [
      { "m": ["PRIME 4", "PRIME 4+"], "c": { "dvs": 2, "decks": 4, "linked": "line", "stemseq": true, "stemsfx": true, "colorfx": true, "px": true, "outeq": true, "micfx": false } },
      { "m": ["PRIME 4 G2"], "c": { "dvs": 2, "decks": 4, "linked": "line", "stemseq": true, "stemsfx": "engine", "colorfx": true, "px": false, "outeq": "engine", "micfx": "engine" } },
      { "m": ["SC LIVE 4"], "c": { "dvs": 2, "decks": 4, "linked": "line", "stemseq": true, "stemsfx": true, "colorfx": true, "px": true, "outeq": true, "micfx": true } },
      { "m": ["SYSTEM ONE"], "c": { "dvs": 2, "decks": 2, "linked": false, "stemseq": true, "stemsfx": "engine", "colorfx": true, "px": false, "outeq": "engine", "micfx": "engine" } },
      { "m": ["SC LIVE 2"], "c": { "dvs": 0, "decks": 2, "linked": false, "stemseq": true, "stemsfx": true, "colorfx": true, "px": true, "outeq": true, "micfx": true } },
      { "m": ["PRIME 2", "PRIME GO", "PRIME GO+"], "c": { "dvs": 0, "decks": 2, "linked": false, "stemseq": true, "stemsfx": true, "colorfx": true, "px": true, "outeq": true, "micfx": false } },
      { "m": ["Mixstream Pro", "Mixstream Pro+", "Mixstream Pro Go"], "c": { "dvs": 0, "decks": 2, "linked": false, "stemseq": true, "stemsfx": true, "colorfx": true, "px": false, "outeq": true, "micfx": true } },
      { "m": ["SC5000", "SC5000M", "SC6000", "SC6000M"], "c": { "dvs": 0, "decks": "2+2", "linked": "full", "stemseq": false, "stemsfx": true, "colorfx": false, "px": false, "outeq": false, "micfx": false } }
    ],
    "words": {
      "yes": { "s": "有", "t": "有", "e": "Yes" },
      "no": { "s": "无", "t": "無", "e": "No" },
      "line": { "s": "LINE 通道", "t": "LINE 通道", "e": "On LINE" },
      "full": { "s": "两轨或四轨", "t": "兩軌或四軌", "e": "2 or 4 decks" },
      "engine": { "s": "官方功能", "t": "官方功能", "e": "Official" }
    },
    "note": {
      "s": "DVS：PRIME 4、PRIME 4+ 与 PRIME 4 G2 的唱机接 CH3 和 CH4；SC LIVE 4 与 SYSTEM ONE 的第一台接 AUX（碟轨 1），第二台接 MIC 1 和 MIC 2（碟轨 2）。2+2：自己的两条碟轨，加上联机播放器的两条。“LINE 通道”：联机的播放器或 CDJ 显示在设为 LINE 的通道上。“官方功能”：由官方系统提供，EngineX 不改动。没有列出 DVS 的机型，唱机信号到不了它们的软件，所以那里没有这项设置。",
      "t": "DVS：PRIME 4、PRIME 4+ 與 PRIME 4 G2 的唱盤接 CH3 和 CH4；SC LIVE 4 與 SYSTEM ONE 的第一台接 AUX（碟軌 1），第二台接 MIC 1 和 MIC 2（碟軌 2）。2+2：自己的兩條碟軌，加上連線播放機的兩條。「LINE 通道」：連線的播放機或 CDJ 顯示在設為 LINE 的通道上。「官方功能」：由官方系統提供，EngineX 不更動。沒有列出 DVS 的機型，唱盤訊號到不了它們的軟體，所以那裡沒有這項設定。",
      "e": "DVS: turntables go on CH3 and CH4 of PRIME 4, PRIME 4+ and PRIME 4 G2; on SC LIVE 4 and SYSTEM ONE the first one goes on AUX (Deck 1), the second one on MIC 1 and MIC 2 (Deck 2). 2+2: the player's own two decks plus two of a linked player. On LINE: a linked player or CDJ is shown on a channel set to LINE. Official: a function of the official system, left alone by EngineX. On models without DVS no turntable signal reaches the software, so the setting is not there."
    }
  },
  "news": {
    "title": { "s": "{v} 的新内容", "t": "{v} 的新內容", "e": "New in {v}" },
    "items": [
      {
        "s": "**Key Lock 每个速度都在调上**：打开 Key Lock 后歌曲不再偏低，高音旁边的杂音也小得多（`曲目声音` 为 `纯净`，默认）。",
        "t": "**Key Lock 每個速度都在調上**：打開 Key Lock 後歌曲不再偏低，高音旁邊的雜音也小得多（`曲目聲音` 為 `純淨`，預設）。",
        "e": "**Key Lock in tune at every tempo**: your songs are no longer a little flat with Key Lock on, and the false tones beside the high notes are far quieter (`Track Sound` on `Clean`, the default)."
      },
      {
        "s": "**自动混音更像你自己在混**：你在空闲碟轨上备好的歌从你停的位置进，还可以用 EQ 来混（`自动混音方式`）。所有机型都有。",
        "t": "**自動混音更像你自己在混**：你在空閒碟軌上備好的歌從你停的位置進，還可以用 EQ 來混（`自動混音方式`）。所有機型都有。",
        "e": "**Auto Mix works more like you do**: the song you have ready comes in from where you left it, and it can mix with the EQ (`Auto Mix Style`). On every model."
      },
      {
        "s": "**歌曲边下载边播放**：SoundCloud、网易云和你自己服务器上的歌曲，载入一两秒后就能播放，网络慢时也一样。",
        "t": "**歌曲邊下載邊播放**：SoundCloud、網易雲和你自己伺服器上的歌曲，載入一兩秒後就能播放，網路慢時也一樣。",
        "e": "**Songs play while they come in**: songs of SoundCloud, NetEase and your own server play a second or two after LOAD, on a slow line, too."
      },
      {
        "s": "**SYNC 可以跟随 CDJ-3000**：CDJ 是 MASTER 时，在碟机上按 SYNC，碟轨就跟上它的速度和拍子。",
        "t": "**SYNC 可以跟隨 CDJ-3000**：CDJ 是 MASTER 時，在播放機上按 SYNC，碟軌就跟上它的速度和拍子。",
        "e": "**SYNC follows a CDJ-3000**: when the CDJ is MASTER, press SYNC on your unit, and your deck takes its tempo and beat."
      }
    ],
    "before": {
      "title": { "s": "5.4.0.5（含 r2 至 r10）的新内容", "t": "5.4.0.5（含 r2 至 r10）的新內容", "e": "New in 5.4.0.5 with r2 to r10" },
      "items": [
        {
          "s": "**CDJ-3000 与碟机联机**：CDJ 打开碟机里的 rekordbox U 盘时，分类和顺序与插在它自己的接口上一样；碟机上的流媒体歌曲会作为一张 SD 卡出现在 CDJ 上。",
          "t": "**CDJ-3000 與播放機連線**：CDJ 開啟播放機裡的 rekordbox 隨身碟時，分類和順序與插在它自己的連接埠上一樣；播放機上的串流歌曲會作為一張 SD 卡出現在 CDJ 上。",
          "e": "**A CDJ-3000 beside your unit**: it opens the rekordbox stick in your unit the way it does in its own port, and finds your streaming songs on an SD card."
        },
        {
          "s": "**自动混音，所有机型**：在控制中心的 `连续播放` 旁边选择它，下一首就会对着拍子进歌。碰一下通道推子或转盘，就由你接管。",
          "t": "**自動混音，所有機型**：在控制中心的 `連續播放` 旁邊選擇它，下一首就會對著拍子進歌。碰一下聲道推桿或轉盤，就由你接管。",
          "e": "**Auto Mix on every model**: choose it beside `Continue` in the Control Center, and the next song comes in on the beat. Touch a channel fader or the jog wheel, and the decks are yours."
        },
        {
          "s": "**rekordbox 的星级和封面**：U 盘里歌曲的星级会显示在列表中，新歌的封面不再丢失。",
          "t": "**rekordbox 的星級和封面**：隨身碟裡歌曲的星級會顯示在清單中，新歌的封面不再遺失。",
          "e": "**Stars and covers**: the ratings of your rekordbox stick show in the list, and a new song keeps its cover."
        },
        {
          "s": "**SYSTEM ONE 与 SC LIVE 4：两台唱机**：第一台接 AUX，第二台接两个麦克风输入。",
          "t": "**SYSTEM ONE 與 SC LIVE 4：兩台唱盤**：第一台接 AUX，第二台接兩個麥克風輸入。",
          "e": "**Two turntables on SYSTEM ONE and SC LIVE 4**: the first one on AUX, the second one on the two microphone inputs."
        },
        {
          "s": "**唱机也能用 SLIP 和 Loop Roll**：松手后，歌曲就在它本来该到的位置，和没有唱片的碟轨一样。",
          "t": "**唱盤也能用 SLIP 和 Loop Roll**：放手後，歌曲就在它本來該到的位置，和沒有唱片的碟軌一樣。",
          "e": "**SLIP and loop rolls work with your turntables**: let go, and the song is where it would have been without them, as on a deck without a record."
        },
        {
          "s": "**网页控制台记得你的手机**：保持登录，可以用自己的 PIN 打开，还能把碟机的设置存成手机上的一个文件。",
          "t": "**網頁主控台記得你的手機**：保持登入，可以用自己的 PIN 開啟，還能把播放機的設定存成手機上的一個檔案。",
          "e": "**The Web Console remembers your phone**: it stays signed in, opens with a PIN of your own, and can save the unit's settings as a file on your phone."
        },
        {
          "s": "**唱机变速，音调不变**：用时间码唱片控制碟轨时，Key Lock 现在也有效：推动唱机的变速推子，歌曲的音调保持不变。",
          "t": "**唱盤變速，音調不變**：用時間碼唱片控制碟軌時，Key Lock 現在也有效：推動唱盤的變速推桿，歌曲的音調保持不變。",
          "e": "**Key Lock works with your turntables**: a deck that follows a timecode record keeps the key of the song when you move the pitch slider of the turntable."
        },
        {
          "s": "**电脑给整个曲库制作 Stems**：把 U 盘插到电脑上，不需要碟机；或让网络里的所有电脑同时工作。",
          "t": "**電腦為整個曲庫製作 Stems**：把隨身碟插到電腦上，不需要播放機；或讓網路裡的所有電腦同時工作。",
          "e": "**Your computers make the Stems of a whole library**: plug the stick into one, without the unit, or let all computers in your network work at the same time."
        },
        {
          "s": "**自定义打击垫模式**：每个打击垫都有自己的功能，例如 Cue、循环、Roll、跳拍或某个分轨，在手机上设置。",
          "t": "**自訂打擊墊模式**：每個打擊墊都有自己的功能，例如 Cue、循環、Roll、跳拍或某個分軌，在手機上設定。",
          "e": "**A pad mode of your own**: every pad gets its own job, a hot cue, a loop, a roll, a beat jump or a Stems part, set up on your phone."
        }
      ]
    },
    "more": { "s": "全部更新内容", "t": "全部更新內容", "e": "All changes" }
  },
  "install": {
    "title": { "s": "三步安装", "t": "三步安裝", "e": "Install in three steps" },
    "steps": [
      {
        "t": { "s": "下载适合你机型的文件", "t": "下載適合你機型的檔案", "e": "Download the file for your model" },
        "d": {
          "s": "每款机型一个 `*-Update.img`，文件名不要改。原厂二代机还需要电脑上的 EngineX 桌面安装器；它打开图形界面，自动找机、显示进度，不用命令行。",
          "t": "每款機型一個 `*-Update.img`，檔名不要改。原廠二代機還需要電腦上的 EngineX 桌面安裝器；它開啟圖形介面，自動找機、顯示進度，不用命令列。",
          "e": "One `*-Update.img` per model; keep its name. A stock second-generation unit also needs the EngineX Desktop Installer: it opens a guided GUI, finds the deck and shows progress, with no command line needed."
        }
      },
      {
        "t": { "s": "写入设备", "t": "寫入設備", "e": "Put it on the unit" },
        "d": {
          "s": "一代机：复制到 U 盘，打开 `设置 → 关于 / 更新 → 固件更新模式 → 选项 → USB/SD`。二代机：先升级到官方 Engine OS 5.4.0，拔掉 U 盘和 SD 卡，再连接电脑运行安装器，它会解锁并写入。第一次解锁会清空内置存储，请先备份。",
          "t": "一代機：複製到隨身碟，開啟 `設定 → 關於 / 更新 → 韌體更新模式 → 選項 → USB/SD`。二代機：先升級到官方 Engine OS 5.4.0，拔掉隨身碟和 SD 卡，再連接電腦執行安裝器，它會解鎖並寫入。第一次解鎖會清空內建儲存空間，請先備份。",
          "e": "First generation: copy it to a USB stick and open `Settings → About / Update → Firmware Update Mode → Options → USB/SD`. Second generation: update it to the official Engine OS 5.4.0 first, take out USB sticks and SD cards, connect it to a computer and run the installer, which unlocks it and writes the file. The first unlock erases the internal storage, so back it up."
        }
      },
      {
        "t": { "s": "以后在屏幕上升级", "t": "以後在螢幕上升級", "e": "Update on the screen from then on" },
        "d": {
          "s": "连上网络，点 `设置 → 关于 / 更新 → 更新`。音乐、曲库和设置都会保留。",
          "t": "連上網路，點 `設定 → 關於 / 更新 → 更新`。音樂、曲庫和設定都會保留。",
          "e": "Connect the unit to the network and tap `Settings → About / Update → Update`. Music, library and settings are kept."
        }
      }
    ],
    "pick": { "s": "选择你的机型", "t": "選擇你的機型", "e": "Choose your model" },
    "gen1": { "s": "一代机：U 盘直接安装", "t": "一代機：隨身碟直接安裝", "e": "First generation: installs from a USB stick" },
    "gen2": { "s": "二代机：第一次用安装器，之后用 U 盘或屏幕升级", "t": "二代機：第一次用安裝器，之後用隨身碟或螢幕升級", "e": "Second generation: the installer once, then USB stick or screen" },
    "installer": { "s": "EngineX 桌面安装器（图形界面）", "t": "EngineX 桌面安裝器（圖形介面）", "e": "EngineX Desktop Installer (GUI)" },
    "film": {
      "s": "PRIME 4+ 的内置默认开机动画（初音未来）。可以关闭或换成自己的动画。",
      "t": "PRIME 4+ 的內建預設開機動畫（初音未來）。可以關閉或換成自己的動畫。",
      "e": "The default PRIME 4+ start-up film (Hatsune Miku). You can turn it off or choose your own."
    },
    "every": { "s": "全部下载", "t": "全部下載", "e": "All downloads" },
    "back_title": { "s": "换回官方系统", "t": "換回官方系統", "e": "Going back to the official system" },
    "back": {
      "s": "二代机：在网页控制台点 **卸载恢复原厂**，音乐和设置都会保留。一代机：用图形安装器恢复，或运行安装器文件夹里的 `Restore-Official-Firmware`。",
      "t": "二代機：在網頁主控台點 **解除安裝恢復原廠**，音樂和設定都會保留。一代機：用圖形安裝器恢復，或執行安裝器資料夾裡的 `Restore-Official-Firmware`。",
      "e": "Second generation: click **Revert to Stock** in the Web Console; music and settings are kept. First generation: use the graphical installer's restore action or run `Restore-Official-Firmware` from the installer folder."
    }
  },
  "support": {
    "title": { "s": "帮助与支持", "t": "協助與支持", "e": "Help and support" },
    "text": {
      "s": "遇到问题，请在 GitHub Issues 写明机型和版本，并附上网页控制台里的日志。小问题和使用感受：每款机型在 Discussions 都有一个帖子，直接留言即可。如果 EngineX 对你有用，也欢迎支持它的开发。",
      "t": "遇到問題，請在 GitHub Issues 寫明機型和版本，並附上網頁主控台裡的日誌。小問題和使用感受：每款機型在 Discussions 都有一個貼文，直接留言即可。如果 EngineX 對你有用，也歡迎支持它的開發。",
      "e": "If something does not work, open an issue on GitHub with your model and version and the logs from the Web Console. For questions and small observations, every model has a thread of its own in Discussions: just write a comment. If EngineX is useful to you, you can support its development."
    },
    "issues": { "s": "报告问题", "t": "回報問題", "e": "Report a problem" },
    "talk": { "s": "按机型交流", "t": "按機型交流", "e": "Talk about your model" },
    "sponsor": { "s": "支持开发", "t": "支持開發", "e": "Support EngineX" },
    "give": {
      "nav": { "s": "支持", "t": "支持", "e": "Support" },
      "title": { "s": "支持 EngineX", "t": "支持 EngineX", "e": "Support EngineX" },
      "text": {
        "s": "EngineX 免费、开源。如果你用得开心，欢迎支持它的开发，多少都是心意。",
        "t": "EngineX 免費、開源。如果你用得開心，歡迎支持它的開發，多少都是心意。",
        "e": "EngineX is free and open source. If you enjoy using it, you can support its development. Any amount helps."
      },
      "button": { "s": "在 Ko-fi 上支持", "t": "在 Ko-fi 上支持", "e": "Support on Ko-fi" },
      "fine": {
        "s": "Ko-fi 支持银行卡和 PayPal。没有任何功能需要付费：每个人用的都是同一个 EngineX。",
        "t": "Ko-fi 支援信用卡和 PayPal。沒有任何功能需要付費：每個人用的都是同一個 EngineX。",
        "e": "Ko-fi takes cards and PayPal. Nothing is locked behind it: everyone gets the same EngineX."
      },
      "line": {
        "s": "EngineX OS 免费、开源。如果你用得开心，欢迎支持它的开发。",
        "t": "EngineX OS 免費、開源。如果你用得開心，歡迎支持它的開發。",
        "e": "EngineX OS is free and open source. If you enjoy using it, consider supporting its development."
      },
      "star": {
        "s": "不花钱也能帮忙：在 GitHub 点一颗 Star，其他 DJ 会更容易找到 EngineX。",
        "t": "不花錢也能幫忙：在 GitHub 按一顆 Star，其他 DJ 會更容易找到 EngineX。",
        "e": "Helping costs nothing, too: a star on GitHub makes it easier for other DJs to find EngineX."
      },
      "panel": {
        "form": { "s": "Ko-fi 支持表单", "t": "Ko-fi 支持表單", "e": "Ko-fi form" },
        "wait": { "s": "正在打开 Ko-fi…", "t": "正在開啟 Ko-fi…", "e": "Opening Ko-fi…" },
        "fine": { "s": "银行卡或 PayPal，由 Ko-fi 处理。", "t": "信用卡或 PayPal，由 Ko-fi 處理。", "e": "Card or PayPal, handled by Ko-fi." },
        "page": { "s": "没有显示？打开 Ko-fi 页面", "t": "沒有顯示？開啟 Ko-fi 頁面", "e": "Nothing there? Open Ko-fi's page" },
        "check": { "s": "Ko-fi 正在做安全检查，表单暂时不能显示在这里。Ko-fi 的页面会单独打开，这个页面不会关闭。", "t": "Ko-fi 正在進行安全檢查，表單暫時不能顯示在這裡。Ko-fi 的頁面會另外開啟，這個頁面不會關閉。", "e": "Ko-fi is running a security check right now, so its form can't be shown in here. Ko-fi's page opens separately, and this one stays open." },
        "window": { "s": "打开 Ko-fi", "t": "開啟 Ko-fi", "e": "Open Ko-fi" },
        "wechat": { "s": "用微信扫一扫，金额由你决定。", "t": "用微信掃一掃，金額由你決定。", "e": "Scan it with WeChat. You choose the amount." },
        "binance": { "s": "用币安 App 扫一扫，或者转到这个 ID。", "t": "用幣安 App 掃一掃，或者轉到這個 ID。", "e": "Scan it with the Binance app, or send to this ID." },
        "binance_open": { "s": "打开币安", "t": "開啟幣安", "e": "Open Binance" },
        "copy": { "s": "复制", "t": "複製", "e": "Copy" },
        "copied": { "s": "已复制", "t": "已複製", "e": "Copied" },
        "close": { "s": "关闭", "t": "關閉", "e": "Close" }
      },
      "ways": [
        {
          "id": "kofi", "href": "https://ko-fi.com/enginex", "code": "kofi.svg",
          "t": { "s": "Ko-fi", "t": "Ko-fi", "e": "Ko-fi" },
          "d": { "s": "立即支持", "t": "立即支持", "e": "Support now" }
        },
        {
          "id": "wechat", "code": "wechat.png",
          "t": { "s": "微信赞赏", "t": "微信讚賞", "e": "WeChat Pay" },
          "short": { "s": "微信", "t": "微信", "e": "WeChat" },
          "d": { "s": "用微信扫一扫", "t": "用微信掃一掃", "e": "Scan with WeChat" }
        },
        {
          "id": "binance", "href": "https://app.binance.com/uni-qr/6gRTcGX9", "code": "binance.svg", "id_text": "565380652",
          "t": { "s": "币安支付", "t": "幣安支付", "e": "Binance Pay" },
          "short": { "s": "币安", "t": "幣安", "e": "Binance" },
          "d": { "s": "ID 565380652", "t": "ID 565380652", "e": "ID 565380652" }
        }
      ]
    },
    "licence": {
      "s": "GPL-3.0-or-later。EngineX OS 是独立的开源项目，与 inMusic Brands、Denon DJ、Numark 或 Rane 没有关联。本仓库不包含任何官方固件。",
      "t": "GPL-3.0-or-later。EngineX OS 是獨立的開源專案，與 inMusic Brands、Denon DJ、Numark 或 Rane 沒有關聯。本儲存庫不包含任何官方韌體。",
      "e": "GPL-3.0-or-later. EngineX OS is an independent open-source project and is not affiliated with inMusic Brands, Denon DJ, Numark or Rane. This repository contains no official firmware."
    }
  }
};
