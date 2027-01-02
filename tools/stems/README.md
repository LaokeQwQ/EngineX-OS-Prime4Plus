# EngineX Stems Computer Service / 电脑高音质分轨服务 / 電腦高音質分軌服務

## English

Run this service on a Mac or PC on the same Wi-Fi / LAN as your deck for high-quality neural Stems (`htdemucs`, GPU/MPS/CPU). Your deck discovers it automatically (UDP 17891 / mDNS) with no IP or password setup, and falls back to on-deck separation when the computer is turned off.

1. Install **Python 3** (`python3` on macOS/Linux, or from <https://www.python.org> on Windows).
2. In the extracted installer folder, start the service:
   - **macOS**: double-click `stems/run-home-worker.command` in Finder (or run `./stems/run-home-worker.sh` in a terminal)
     - Or one of the three files that start without a question (made by Andrea Piccione): `STEMS-LAN.command` for High quality with the units in your own network, `STEMS-SD.command` for the songs on an SD card or USB drive, `STEMS-REMOTE.command` for a unit that is somewhere else. A copy on the Desktop works too: it takes the newest installer in Downloads, on the Desktop or in Documents. There is a picture for each in `stems/icons`: open it, press Cmd+A and Cmd+C, select the file, press Cmd+I, click the small picture at the top left and press Cmd+V.
     - PyTorch HTDemucs: `./stems/run-home-worker.sh --engine torch`
     - MLX HTDemucs: `./stems/run-home-worker.sh --engine mlx`
     - Automatic selection: `./stems/run-home-worker.sh --engine auto`
   - **Linux**: `./stems/run-home-worker.sh`
   - **macOS or Linux, step by step for a drive** (made by jacekruf): `./stems/start-stems.sh` in a terminal. It asks for the drive, the quality, the playlists and the part, shows a summary and starts only when you say yes. It also lists what is missing and copies Stems from another drive.
   - **Windows**: double-click `stems\run-home-worker.bat` (or run `powershell -ExecutionPolicy Bypass -File .\stems\run-home-worker.ps1` in PowerShell)
   - *(Optional lightweight spectral mode without PyTorch)*: pass `hpss` at the end of the command. It is basic quality, not a neural network. Decks on EngineX OS 5.3.0.5 or later do not use it: their own separator scored higher in our tests, so they separate the track themselves and say so on the Stems status line.
3. A GPU is recommended for `htdemucs` (NVIDIA CUDA or Apple Silicon); without one it runs on the CPU and takes longer. `--engine mlx` requires Apple Silicon macOS and the `demucs-mlx` and `mlx` packages.
4. While it makes Stems the computer does not go to sleep by itself; the screen may go dark. A closed lid, an empty battery and your own *Sleep* still stop it. The songs of a list from the Stems Manager then wait for it, up to 12 hours, and go on where they stopped: with `LAN Computer` or `Server` chosen, or with High quality. With `Auto` and standard quality the deck makes them itself after three minutes. To have the deck make the rest at once, choose `On Deck`.
5. **A stick or card in the computer:** plug the drive into this computer and start the service. It asks whether to make the Stems of that drive here. This needs neither the deck nor the network, and is the fastest way for a whole library. Stop with Ctrl+C whenever you like; the next start goes on from there. Eject the drive before you unplug it. **Update your decks first:** these Stems play on decks with the EngineX version of this service or a newer one, not with an older EngineX, the official software or Engine DJ.
   - Only some playlists: after the first question it asks which songs. Choose `2` and type the numbers of the playlists (`1,3-5`), or a part of a name to find them. A playlist takes those below it along. The rest of the drive can follow at any other time.
   - Two computers: copy the drive, start one with `--drive <drive> --part 1/2` and the other with `--part 2/2`, then bring them together with `--drive <first> --join <second>` (Windows: `-Drive`, `-Part`, `-Join`).
   - **PRIME 4+ Vocal Radar, older EngineX renders only:** New desktop renders already carry the analysis. Live separation measures each ready section on the deck. To add missing analysis to older plain EngineX files, back up the drive, connect it to the computer and close Engine DJ. In the extracted installer directory, use the helper's Python (PyAV and NumPy, no separation model). Replace the drive path below:
     - macOS / Linux: `"$HOME/.enginex-stems/venv/bin/python3" stems/drive_stems.py --drive "/Volumes/STICK" --radar`
     - Windows PowerShell: `& "$env:USERPROFILE\.enginex-stems\venv\Scripts\python.exe" .\stems\drive_stems.py --drive E:\ --radar`
     - This only adds a small `.stems.exvr` file beside each eligible render. It never rewrites the audio or the library; native Stems take priority and are skipped. Eject the drive before reconnecting it to the deck.
6. **You play somewhere else and the computer stays at home:** start the service and choose `4` (or add `--with-tunnel`, Windows: `-WithTunnel`). When all is ready the window shows an address and a password. Enter both in the unit's Web Console under **Live → Cloud login relay**, then choose `Settings → Services → Stems Processing → Server` on the unit, and try one song before you leave. Leave the computer on and the window open; the address is a new one at every start. At the event the unit needs internet, a phone's hotspot is enough: a five-minute song is about 80 MB of data, most of it upload. The way goes through Cloudflare without an account, and only who has the password gets in. Units in the computer's own network find it as always, without a password.

---

## 简体中文

在与碟机同一 Wi-Fi / 局域网的电脑上运行本服务，即可使用高音质神经网络分轨（默认自动安装并启用 `htdemucs`，支持显卡 / Apple MPS / CPU）。碟机会通过局域网自动发现电脑（UDP 17891 / mDNS），无需输入 IP 或密码；关掉电脑后自动切回碟机本机基础分轨。

1. 在电脑上安装 **Python 3**（macOS / Linux 自带或安装 `python3`，Windows 可从 <https://www.python.org> 下载）。
2. 在解压后的安装器目录启动服务：
   - **macOS**：在访达双击 `stems/run-home-worker.command`（或在终端运行 `./stems/run-home-worker.sh`）
     - 或者双击三个直接启动的文件之一（由 Andrea Piccione 制作）：`STEMS-LAN.command` 为同一网络里的碟机做高音质分轨，`STEMS-SD.command` 处理 SD 卡或 U 盘里的歌曲，`STEMS-REMOTE.command` 用于不在同一地点的碟机。复制到桌面也能用：它会使用“下载”、桌面或“文稿”里最新的安装器。`stems/icons` 里有对应的图标：打开图片，按 Cmd+A 和 Cmd+C，选中文件后按 Cmd+I，点左上角的小图标，再按 Cmd+V。
     - PyTorch HTDemucs：`./stems/run-home-worker.sh --engine torch`
     - MLX HTDemucs：`./stems/run-home-worker.sh --engine mlx`
     - 自动选择：`./stems/run-home-worker.sh --engine auto`
   - **Linux**：`./stems/run-home-worker.sh`
   - **macOS 或 Linux，按提示一步步处理磁盘**（由 jacekruf 制作）：在终端运行 `./stems/start-stems.sh`。它会依次询问磁盘、音质、歌单和要处理的部分，列出汇总，确认后才开始。它也能列出还缺哪些分轨，以及从另一个磁盘复制分轨。
   - **Windows**：双击 `stems\run-home-worker.bat`（或在 PowerShell 运行 `powershell -ExecutionPolicy Bypass -File .\stems\run-home-worker.ps1`）
   - *（可选轻量频谱模式，免装 PyTorch）*：在命令末尾加 `hpss`。它是基础音质，不是神经网络。EngineX OS 5.3.0.5 及以后的碟机不会使用它：碟机自己的分离在我们的测试里得分更高，所以改由碟机本机分轨，并在 Stems 状态行写明。
3. `htdemucs` 建议使用显卡（NVIDIA CUDA 或 Apple Silicon）；没有显卡时用 CPU 运行，耗时更长。`--engine mlx` 需要 Apple Silicon macOS 以及 `demucs-mlx`、`mlx` 软件包。
4. 制作 Stems 时电脑不会自动睡眠，屏幕可以变暗。合上盖子、电量耗尽或手动选择睡眠仍会中断。选择了 `局域网电脑` 或 `服务器`，或使用高音质时，Stems 管理器列表里的歌曲会等它恢复，最长 12 小时，并从中断处继续。选择 `自动` 且为标准音质时，三分钟后由碟机自己制作。想让碟机立即完成剩下的歌曲，请选择 `本机分轨`。
5. **把 U 盘或 SD 卡插在电脑上：** 插好磁盘再启动本服务，它会询问是否在这里为该磁盘制作 Stems。这不需要碟机，也不需要网络，整理整个曲库时最快。随时可以按 Ctrl+C 停止，下次从中断处继续。拔出前请先弹出磁盘。**请先升级碟机：** 这些 Stems 只能在装有与本服务相同或更新版本 EngineX 的碟机上播放，旧版 EngineX、官方系统和 Engine DJ 都不能播放。
   - 只做几个歌单：第一个问题之后会问要做哪些歌曲。选 `2`，输入歌单前面的编号（如 `1,3-5`），或输入名称的一部分来查找。歌单会带上它下面的歌单。其余歌曲以后随时可以再做。
   - 两台电脑：先复制磁盘，一台用 `--drive <磁盘> --part 1/2`，另一台用 `--part 2/2`，再用 `--drive <第一个> --join <第二个>` 合并（Windows 上是 `-Drive`、`-Part`、`-Join`）。
   - **PRIME 4+ 人声雷达，仅旧版 EngineX 分轨需要补分析。** 电脑新生成的离线分轨已含分析；实时分轨会在碟机上按已就绪的片段计算。旧文件无需重新分轨。请先备份磁盘，连接电脑，退出 Engine DJ，在解压后的安装器目录中用分轨助手的 Python 运行（需要 PyAV 和 NumPy，不调用分轨模型）。请替换实际盘符或挂载路径：
     - macOS / Linux：`"$HOME/.enginex-stems/venv/bin/python3" stems/drive_stems.py --drive "/Volumes/STICK" --radar`
     - Windows PowerShell：`& "$env:USERPROFILE\.enginex-stems\venv\Scripts\python.exe" .\stems\drive_stems.py --drive E:\ --radar`
     - 工具仅在兼容的旧版明文分轨旁生成 `.stems.exvr` 小文件，不改音频或曲库；同名原厂分轨优先，工具会跳过。完成后安全弹出，再接回碟机。
6. **在外演出，电脑留在家里：** 启动本服务并选择 `4`（或加上 `--with-tunnel`，Windows 上是 `-WithTunnel`）。准备好之后，窗口会显示一个地址和一个密码。在碟机的网页控制台 **直播 → 云端登录服务** 填入两者，再在碟机上选择 `设置 → 服务 → Stems 分轨方式 → 服务器`，出门前先用一首歌试一下。电脑要开着，窗口也要开着；每次启动，地址都会变。现场碟机需要网络，手机热点就够用：一首五分钟的歌曲约 80 MB 流量，大部分是上传。连接经过 Cloudflare，不需要账号，只有知道密码才能使用。电脑所在网络里的碟机照旧自动找到它，不需要密码。

---

## 繁體中文

在與播放機同一 Wi-Fi / 區域網路的電腦上執行本服務，即可使用高音質神經網路分軌（預設自動安裝並啟用 `htdemucs`，支援顯示卡 / Apple MPS / CPU）。播放機會透過區域網路自動探索電腦（UDP 17891 / mDNS），無需輸入 IP 或密碼；關閉電腦後自動切回播放機本機基礎分軌。

1. 在電腦上安裝 **Python 3**（macOS / Linux 內建或安裝 `python3`，Windows 可自 <https://www.python.org> 下載）。
2. 在解壓後的安裝器目錄啟動服務：
   - **macOS**：在 Finder 雙擊 `stems/run-home-worker.command`（或在終端機執行 `./stems/run-home-worker.sh`）
     - 或者雙擊三個直接啟動的檔案之一（由 Andrea Piccione 製作）：`STEMS-LAN.command` 為同一網路裡的播放機做高音質分軌，`STEMS-SD.command` 處理 SD 卡或隨身碟裡的歌曲，`STEMS-REMOTE.command` 用於不在同一地點的播放機。複製到桌面也能用：它會使用「下載項目」、桌面或「文件」裡最新的安裝器。`stems/icons` 裡有對應的圖示：打開圖片，按 Cmd+A 和 Cmd+C，選取檔案後按 Cmd+I，點左上角的小圖示，再按 Cmd+V。
     - PyTorch HTDemucs：`./stems/run-home-worker.sh --engine torch`
     - MLX HTDemucs：`./stems/run-home-worker.sh --engine mlx`
     - 自動選擇：`./stems/run-home-worker.sh --engine auto`
   - **Linux**：`./stems/run-home-worker.sh`
   - **macOS 或 Linux，按提示一步步處理磁碟**（由 jacekruf 製作）：在終端機執行 `./stems/start-stems.sh`。它會依次詢問磁碟、音質、歌單和要處理的部分，列出摘要，確認後才開始。它也能列出還缺哪些分軌，以及從另一個磁碟複製分軌。
   - **Windows**：雙擊 `stems\run-home-worker.bat`（或在 PowerShell 執行 `powershell -ExecutionPolicy Bypass -File .\stems\run-home-worker.ps1`）
   - *（可選輕量頻譜模式，免裝 PyTorch）*：在指令末尾加上 `hpss`。它是基礎音質，不是神經網路。EngineX OS 5.3.0.5 及以後的播放機不會使用它：播放機自己的分離在我們的測試裡得分更高，所以改由播放機本機分軌，並在 Stems 狀態列寫明。
3. `htdemucs` 建議使用顯示卡（NVIDIA CUDA 或 Apple Silicon）；沒有顯示卡時以 CPU 執行，耗時更長。`--engine mlx` 需要 Apple Silicon macOS 以及 `demucs-mlx`、`mlx` 套件。
4. 製作 Stems 時電腦不會自動睡眠，螢幕可以變暗。闔上上蓋、電量耗盡或手動選擇睡眠仍會中斷。選擇了 `區域網路電腦` 或 `伺服器`，或使用高音質時，Stems 管理器清單裡的歌曲會等它恢復，最長 12 小時，並從中斷處繼續。選擇 `自動` 且為標準音質時，三分鐘後由播放機自己製作。想讓播放機立即完成剩下的歌曲，請選擇 `本機分軌`。
5. **把隨身碟或 SD 卡插在電腦上：** 插好磁碟再啟動本服務，它會詢問是否在這裡為該磁碟製作 Stems。這不需要播放機，也不需要網路，整理整個曲庫時最快。隨時可以按 Ctrl+C 停止，下次從中斷處繼續。拔出前請先退出磁碟。**請先升級播放機：** 這些 Stems 只能在裝有與本服務相同或更新版本 EngineX 的播放機上播放，舊版 EngineX、官方系統和 Engine DJ 都不能播放。
   - 只做幾個播放清單：第一個問題之後會問要做哪些歌曲。選 `2`，輸入播放清單前面的編號（如 `1,3-5`），或輸入名稱的一部分來尋找。播放清單會帶上它下面的播放清單。其餘歌曲以後隨時可以再做。
   - 兩台電腦：先複製磁碟，一台用 `--drive <磁碟> --part 1/2`，另一台用 `--part 2/2`，再用 `--drive <第一個> --join <第二個>` 合併（Windows 上是 `-Drive`、`-Part`、`-Join`）。
   - **PRIME 4+ 人聲雷達，僅舊版 EngineX 分軌需要補分析。** 電腦新產生的離線分軌已含分析；即時分軌會在碟機上按已就緒的片段計算。舊檔案不必重新分軌。請先備份磁碟，連接電腦，結束 Engine DJ，在解壓後的安裝程式目錄中用分軌助手的 Python 執行（需要 PyAV 和 NumPy，不呼叫分軌模型）。請替換實際磁碟機代號或掛載路徑：
     - macOS / Linux：`"$HOME/.enginex-stems/venv/bin/python3" stems/drive_stems.py --drive "/Volumes/STICK" --radar`
     - Windows PowerShell：`& "$env:USERPROFILE\.enginex-stems\venv\Scripts\python.exe" .\stems\drive_stems.py --drive E:\ --radar`
     - 工具僅在相容的舊版明文分軌旁產生 `.stems.exvr` 小檔案，不改音訊或曲庫；同名原廠分軌優先，工具會略過。完成後安全退出磁碟，再接回碟機。
6. **在外演出，電腦留在家裡：** 啟動本服務並選擇 `4`（或加上 `--with-tunnel`，Windows 上是 `-WithTunnel`）。準備好之後，視窗會顯示一個位址和一個密碼。在播放機的網頁主控台 **直播 → 雲端登入服務** 填入兩者，再在播放機上選擇 `設定 → 服務 → Stems 分軌方式 → 伺服器`，出門前先用一首歌試一下。電腦要開著，視窗也要開著；每次啟動，位址都會變。現場播放機需要網路，手機熱點就夠用：一首五分鐘的歌曲約 80 MB 流量，大部分是上傳。連線經過 Cloudflare，不需要帳號，只有知道密碼才能使用。電腦所在網路裡的播放機照舊自動找到它，不需要密碼。

## Official Engine DJ Stems (bring your own)

EngineX OS can relay your own official Engine DJ Desktop / Engine OS `stems-processor` in `engine` (alias `official`) mode. EngineX never bundles proprietary inMusic or zplane binaries, model weights, or hardcoded proprietary download URLs in this repository.

When `engine` mode starts, it first auto-discovers locally installed official processors:
- **macOS**: `~/Library/Application Support/AIR Music Technology/EnginePrime/bin/stems-processor` (plus `EnginePrime/stems-processor`, `AIR Music Technology/bin/stems-processor`, `/Library/...`, `/Applications/Engine DJ.app/...`, and `~/.enginex-stems/official/stems-processor`).
- **Windows**: `%LOCALAPPDATA%\AIR Music Technology\EnginePrime\bin\stems-processor.exe` (plus `EnginePrime\stems-processor.exe`, `%APPDATA%\...`, `%ProgramFiles%\Engine DJ\...`, and `%USERPROFILE%\.enginex-stems\official\stems-processor.exe`).
- **Linux**: `~/.enginex-stems/official/stems-processor`, `/opt/enginex-stems/engine-native/bin/stems-processor`, `/opt/enginex-stems/official/stems-processor`, `/usr/local/lib/enginex-stems/official/stems-processor`.

If Engine DJ Desktop is not installed locally, you can extract a user-supplied official package, installer, firmware image, or runtime-supplied download URL into your machine-local runtime directory (`~/.enginex-stems/official/` on macOS/Linux, `%USERPROFILE%\.enginex-stems\official\` on Windows; always outside the repository):
- **macOS / Linux**: `./run-home-worker.sh engine --engine-stems-package /path/or/url` (aliases: `--from-engine-installer`, `--from-engine-img`, `--engine-url`), or choose Official Engine DJ Stems in `./run-home-worker.sh --switch`.
- **Windows (PowerShell)**: `powershell -ExecutionPolicy Bypass -File .\run-home-worker.ps1 -Backend engine -EngineStemsPackage C:\path\or\url` (aliases: `-FromEngineInstaller`, `-EngineUrl`), or use `-Switch`.
- Supported user-supplied formats: `.tar.zst`/`.tar.zstd`, `.zip`, `.tar.*`, `.sqsh.signed` (`AZSI` + SquashFS at 1024-byte offset), `.sqsh`, macOS `.dmg`/`.pkg`, Windows `.msi`/`.exe` (with local unpacker), Engine OS `.img` (when bundled inside rootfs), or a directory/binary.

`engine` skips PyTorch/Demucs installation, forwards the deck's unmodified `session` handshake and `-hv`/`-pv` protocol versions transparently, and preserves all 4 official stems intact (`X-Stems-Packed-Stems: 4`, plus optional local PyAV `aac2` encoding). Set `ENGINEX_ENGINE_STEMS_THREADS=0` to leave the official processor's thread setting untouched. Non-interactive invocation with no arguments remains `demucs` for compatibility.

### LAN and remote switching

On a LAN, the worker advertises `backend: engine` over UDP 17891 and mDNS. On a remote Linux server, use `sudo bash deploy/one-click-backend.sh --stems engine --engine-stems-bin /path/to/stems-processor` or `--engine-stems-package /path/or/url` (including `--engine-stems-sqsh /path/to/local.sqsh.signed`). Switch back with `--stems demucs`, `--stems hpss`, or `--stems none`; `/opt/enginex-stems/engine-native` stays installed for a later switch back.

On the deck, choose `Settings → Services → Stems Processing` or use the `:8080` WebUI (`Official (Engine)`, `Auto`, `LAN Computer`, `Server`, `On Deck`).

## 官方 Engine DJ Stems（自带文件 / 自动发现与本地提取）

EngineX OS 支持在 `engine`（别名 `official`）模式透传用户自有官方 Engine DJ Desktop / Engine OS `stems-processor`。本仓库从不打包任何 inMusic / zplane 专有二进制、模型权重或硬编码专有下载链接。

启动 `engine` 模式时会按平台自动查找本机已安装的官方 `stems-processor`（macOS / Windows 的 Engine DJ Desktop 默认目录，以及 `~/.enginex-stems/official/`、`/opt/enginex-stems/engine-native/bin/` 等）。若本机未安装 Engine DJ Desktop，也可通过用户运行时自行提供的官方安装包/压缩包/镜像路径或下载链接自动提取到本机运行目录（仓库外部的 `~/.enginex-stems/official/` 或 `%USERPROFILE%\.enginex-stems\official\`）：
- **macOS / Linux**：`./run-home-worker.sh engine`（自动发现），或 `./run-home-worker.sh engine --engine-stems-package <本地文件或URL>`（别名 `--from-engine-installer`、`--from-engine-img`、`--engine-url`），或 `./run-home-worker.sh --switch` 进入交互菜单。
- **Windows（PowerShell）**：`-Backend engine`（自动发现），或加 `-EngineStemsPackage <本地文件或URL>`（别名 `-FromEngineInstaller`、`-EngineUrl`）或 `-Switch`。
- **远程 Linux 服务器**：`sudo bash deploy/one-click-backend.sh --stems engine --engine-stems-bin <路径>` 或 `--engine-stems-package <本地文件或URL>`（兼容 `--engine-stems-sqsh`），并可用 `--stems demucs|hpss|none` 随时切换。

`engine` 模式免装 PyTorch / Demucs，原样透传碟机与官方处理器的 `session` 握手与 `-hv`/`-pv` 版本，并完整保留 4 轨官方输出（支持本机 PyAV `aac2` 编码）。碟机端可在 `设置 → 服务 → Stems Processing` 或 `:8080` 网页控制台切换。

## 官方 Engine DJ Stems（自備檔案 / 自動探索與本機擷取）

EngineX OS 支援在 `engine`（別名 `official`）模式透傳使用者自有的官方 Engine DJ Desktop / Engine OS `stems-processor`。本儲存庫絕不打包任何 inMusic / zplane 專有二進位檔、模型權重或硬編碼專有下載連結。

啟動 `engine` 模式時會依平台自動探索本機已安裝的官方 `stems-processor`（macOS / Windows 的 Engine DJ Desktop 預設目錄，以及 `~/.enginex-stems/official/`、`/opt/enginex-stems/engine-native/bin/` 等）。若本機未安裝 Engine DJ Desktop，亦可透過使用者於執行期自行提供的官方安裝包/壓縮檔/映像路徑或下載連結自動擷取至本機執行目錄（儲存庫外部的 `~/.enginex-stems/official/` 或 `%USERPROFILE%\.enginex-stems\official\`）：
- **macOS / Linux**：`./run-home-worker.sh engine`（自動探索），或 `./run-home-worker.sh engine --engine-stems-package <本機檔案或URL>`（別名 `--from-engine-installer`、`--from-engine-img`、`--engine-url`），或 `./run-home-worker.sh --switch` 進入切換選單。
- **Windows（PowerShell）**：`-Backend engine`（自動探索），或加 `-EngineStemsPackage <本機檔案或URL>`（別名 `-FromEngineInstaller`、`-EngineUrl`）或 `-Switch`。
- **遠端 Linux 伺服器**：`sudo bash deploy/one-click-backend.sh --stems engine --engine-stems-bin <路徑>` 或 `--engine-stems-package <本機檔案或URL>`（相容 `--engine-stems-sqsh`），並可用 `--stems demucs|hpss|none` 隨時切換。

`engine` 模式免裝 PyTorch / Demucs，原樣透傳播放機與官方處理器的 `session` 握手與 `-hv`/`-pv` 版本，並完整保留 4 軌官方輸出（支援本機 PyAV `aac2` 編碼）。播放機端可在 `設定 → 服務 → Stems Processing` 或 `:8080` 網頁控制台切換。
