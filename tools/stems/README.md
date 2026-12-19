# EngineX Stems Computer Service / 电脑高音质分轨服务 / 電腦高音質分軌服務

## English

The deck defaults to `Official (Engine)` after installation. On supported 64-bit models it uses Engine’s signed processor. On 32-bit models it falls back to `Auto` (`Server` → `LAN Computer` → `On Deck`). You can switch every model in `Settings → Services → Stems Processing` or the `:8080` WebUI. Run this service on a Mac or PC on the same Wi-Fi / LAN as your deck for high-quality neural Stems (`htdemucs`, GPU/MPS/CPU). Your deck discovers it automatically (UDP 17891 / mDNS) with no IP or password setup, and falls back to on-deck separation when the computer is turned off. On Apple Silicon macOS, the worker supports PyTorch HTDemucs and the MLX HTDemucs port.

1. Install **Python 3** (`python3` on macOS/Linux, or from <https://www.python.org> on Windows).
2. In the extracted installer folder, start the service:
   - **macOS**: double-click `stems/run-home-worker.command` in Finder (or run `./stems/run-home-worker.sh` in a terminal)
     - PyTorch HTDemucs: `./stems/run-home-worker.sh --engine torch`
     - MLX HTDemucs: `./stems/run-home-worker.sh --engine mlx`
     - Automatic selection: `./stems/run-home-worker.sh --engine auto`
   - **Linux**: `./stems/run-home-worker.sh`
   - **Windows (PowerShell)**: `powershell -ExecutionPolicy Bypass -File .\stems\run-home-worker.ps1`
   - *(Optional lightweight spectral mode without PyTorch)*: pass `hpss` at the end of the command. It is basic quality, not a neural network. Decks on EngineX OS 5.3.0.5 or later do not use it: their own separator scored higher in our tests, so they separate the track themselves and say so on the Stems status line.
3. A GPU is recommended for `htdemucs` (NVIDIA CUDA or Apple Silicon); without one it runs on the CPU and takes longer. `--engine mlx` requires Apple Silicon macOS and the `demucs-mlx` and `mlx` packages.

---

## 简体中文

安装后碟机默认使用 `官方引擎`。支持的 64 位机型使用 Engine 签名处理器，32 位机型回退到 `自动`（服务器 → 局域网电脑 → 本机分轨）。所有机型都可在 `设置 → 服务 → Stems 分轨方式` 或 `:8080` WebUI 切换后端。在与碟机同一 Wi-Fi / 局域网的电脑上运行本服务，即可使用高音质神经网络分轨（默认自动安装并启用 `htdemucs`，支持显卡 / Apple MPS / CPU）。Apple Silicon macOS 桌面 worker 同时支持 PyTorch HTDemucs 与 MLX HTDemucs。碟机会通过局域网自动发现电脑（UDP 17891 / mDNS），无需输入 IP 或密码；关掉电脑后自动切回碟机本机基础分轨。

1. 在电脑上安装 **Python 3**（macOS / Linux 自带或安装 `python3`，Windows 可从 <https://www.python.org> 下载）。
2. 在解压后的安装器目录启动服务：
   - **macOS**：在访达双击 `stems/run-home-worker.command`（或在终端运行 `./stems/run-home-worker.sh`）
     - PyTorch HTDemucs：`./stems/run-home-worker.sh --engine torch`
     - MLX HTDemucs：`./stems/run-home-worker.sh --engine mlx`
     - 自动选择：`./stems/run-home-worker.sh --engine auto`
   - **Linux**：`./stems/run-home-worker.sh`
   - **Windows（PowerShell）**：`powershell -ExecutionPolicy Bypass -File .\stems\run-home-worker.ps1`
   - *（可选轻量频谱模式，免装 PyTorch）*：在命令末尾加 `hpss`。它是基础音质，不是神经网络。EngineX OS 5.3.0.5 及以后的碟机不会使用它：碟机自己的分离在我们的测试里得分更高，所以改由碟机本机分轨，并在 Stems 状态行写明。
3. `htdemucs` 建议使用显卡（NVIDIA CUDA 或 Apple Silicon）；没有显卡时用 CPU 运行，耗时更长。`--engine mlx` 需要 Apple Silicon macOS 以及 `demucs-mlx`、`mlx` 软件包。

---

## 繁體中文

安裝後播放機預設使用 `官方引擎`。支援的 64 位元機型使用 Engine 簽名處理器，32 位元機型退回 `自動`（伺服器 → 區域網路電腦 → 本機分軌）。所有機型都可在 `設定 → 服務 → Stems 分軌方式` 或 `:8080` WebUI 切換後端。在與播放機同一 Wi-Fi / 區域網路的電腦上執行本服務，即可使用高音質神經網路分軌（預設自動安裝並啟用 `htdemucs`，支援顯示卡 / Apple MPS / CPU）。Apple Silicon macOS 桌面 worker 同時支援 PyTorch HTDemucs 與 MLX HTDemucs。播放機會透過區域網路自動探索電腦（UDP 17891 / mDNS），無需輸入 IP 或密碼；關閉電腦後自動切回播放機本機基礎分軌。

1. 在電腦上安裝 **Python 3**（macOS / Linux 內建或安裝 `python3`，Windows 可自 <https://www.python.org> 下載）。
2. 在解壓後的安裝器目錄啟動服務：
   - **macOS**：在 Finder 雙擊 `stems/run-home-worker.command`（或在終端機執行 `./stems/run-home-worker.sh`）
     - PyTorch HTDemucs：`./stems/run-home-worker.sh --engine torch`
     - MLX HTDemucs：`./stems/run-home-worker.sh --engine mlx`
     - 自動選擇：`./stems/run-home-worker.sh --engine auto`
   - **Linux**：`./stems/run-home-worker.sh`
   - **Windows（PowerShell）**：`powershell -ExecutionPolicy Bypass -File .\stems\run-home-worker.ps1`
   - *（可選輕量頻譜模式，免裝 PyTorch）*：在指令末尾加上 `hpss`。它是基礎音質，不是神經網路。EngineX OS 5.3.0.5 及以後的播放機不會使用它：播放機自己的分離在我們的測試裡得分更高，所以改由播放機本機分軌，並在 Stems 狀態列寫明。
3. `htdemucs` 建議使用顯示卡（NVIDIA CUDA 或 Apple Silicon）；沒有顯示卡時以 CPU 執行，耗時更長。`--engine mlx` 需要 Apple Silicon macOS 以及 `demucs-mlx`、`mlx` 套件。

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
