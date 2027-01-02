<!-- intro:begin prime-banner -->
<div align="center">
<img src="./docs/assets/hero-banner.png" alt="EngineX OS 5.4.0.6" width="100%">
<!-- intro:end prime-banner -->

# EngineX OS — Denon DJ PRIME 4+ 专属定制版

<p>
  <a href="./README.md"><img src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-00e676?style=for-the-badge" alt="简体中文"></a>
  <a href="./README.en.md"><img src="https://img.shields.io/badge/English-30363d?style=for-the-badge" alt="English"></a>
</p>

**[下载 PRIME 4+ 签名发布包](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest)** · [简体中文快速指南](./PRIME4PLUS.zh-CN.md) · [演出功能指南](./PRIME4PLUS-performance.zh-CN.md) · [English](./README.en.md) · [反馈问题](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/issues)

<p>
  <a href="https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/actions/workflows/build-prime4plus.yml"><img src="https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/actions/workflows/build-prime4plus.yml/badge.svg" alt="Build PRIME 4+"></a>
  <img src="https://img.shields.io/badge/Target-Denon%20DJ%20PRIME%204%2B%20(JC11S)-00b0ff?style=flat-square" alt="Denon DJ PRIME 4+ (JC11S)">
  <img src="https://img.shields.io/badge/Base-Engine%20OS%205.4.0%20%2F%20EngineX%205.4.0.6-1f6feb?style=flat-square" alt="Engine OS 5.4.0">
  <a href="https://github.com/Cd1s/EngineX-OS"><img src="https://img.shields.io/badge/Upstream-Cd1s%2FEngineX--OS-2ea043?style=flat-square" alt="Upstream Cd1s/EngineX-OS"></a>
</p>

**[实机预览](#showcase)** · **[版本更新](#prime-news)** · **[专属特性](#prime-features)** · **[问题修复](#fixes)** · **[安装与更新](#prime-install)** · **[安全模式与恢复](#recovery)** · **[从源码构建](#build)** · **[致谢上游](#credits)**

</div>

> [!WARNING]
> **仅适用于 Denon DJ PRIME 4+（JC11S / PRIME4PLUS），不适用于 PRIME 4 或 PRIME 4 G2。** 首次安装可能清空内置存储中的音乐、曲库和设置。请先备份到另一台设备并确认可读，再使用本分支同一发布版的安装器和固件。

本专版基于原厂 **Engine OS 5.4.0** 和 [Cd1s/EngineX-OS](https://github.com/Cd1s/EngineX-OS)，已同步上游 **5.4.0.6** 至 [`675c6bca`](https://github.com/Cd1s/EngineX-OS/commit/675c6bca0fb1d2a8905179371458d91f12c1de89)。在四轨 Stems、流媒体、rekordbox U 盘、Pro DJ Link 和个人曲库功能之上，针对 PRIME 4+ 增加中文搜歌、界面定制、八键打击垫和播放优先调度。

上游通用功能与历史版本：[简体中文](./README.zh-CN.md) · [繁體中文](./README.zh-TW.md) · [English catalog](#upstream-catalog)。上游多机型下载不属于本专版。

---

<a id="showcase"></a>

## 实机界面预览（PRIME 4+ · Engine OS 5.4.0）

> 原版实机截图（1280×800）。示例壁纸提取的主色为 `#fca887`、辅色为 `#eedc13`，玻璃与画作比例分别设为 60% 和 70%。截图展示的是专版界面，并非本次发布的真机验收记录。

| DreamSkin 2.0 全屏曲库、贴纸 & DJ 台签名 | 原生键盘中文拼音首字母实搜（`yng → 越南鼓`） |
| :---: | :---: |
| ![DreamSkin 全屏中文曲库](./docs/assets/prime4plus-dreamskin-library.jpg) | ![原生键盘拼音首字母检索](./docs/assets/prime4plus-pinyin-search.jpg) |
| **26 键中文拼音输入法 + 实时中文检索（`电音`）** | **解锁高端机型原生 10 段 Main / Booth / Zone Output EQ** |
| ![26 键中文输入法与中文搜歌](./docs/assets/prime4plus-chinese-ime-search.jpg) | ![原生 10 段 Output EQ](./docs/assets/prime4plus-output-eq.jpg) |
| **控制中心顶栏图标 & 关于页 PRIME 4+ 专版名片** | **Web 在线 DreamSkin Studio 2.0（1:1 实机 5 视图预览）** |
| ![控制中心与关于页](./docs/assets/prime4plus-dreamskin-about.jpg) | ![Web 在线 DreamSkin 皮肤工坊](./docs/assets/prime4plus-dreamskin-studio.jpg) |

---

<a id="prime-news"></a>

## 5.4.0.6-r4 · 原厂 Stems、自动加花与 Shift + ROLL

[r4 专版发布页](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/tag/v5.4.0.6-r4) · [完整操作指南与示例](./PRIME4PLUS-performance.zh-CN.md) · [旧设置搬到哪里了？](./PRIME4PLUS-performance.zh-CN.md#menu-map) · [English guide](./PRIME4PLUS-performance.en.md)

从 **控制中心** 进入 **配置 → 播放**，顶部直接选分组，不用再打开单独的面板。原来的键位、垫映射和 Echo 设置都保留。

**先试人声 Roll：** 在 **配置 → 播放 → Roll** 选 **Shift 二层**，播放一首已分轨且人声未静音的歌。按 **Shift + 实体 ROLL**，放开 Shift，再按住 2 号垫听人声每 1/4 拍重复。松开后按住 6 号垫，同样拍长就只循环鼓组。单按 ROLL 不变，不必配置自定义垫。

**再试自动加花（AutoBuildUp）：** 留在二层，确保鼓组未静音。按住 **Shift**，再按住下排 **6 号垫**，听 8 拍加花。**松垫即停**，先松 Shift 不会变成鼓组 Roll。不用改自定义垫或开启 Echo。

![配置 → 播放 → Roll：第三行是按住 Shift 时的下排功能，不是额外的垫（ARM 模拟器截图）](./docs/assets/screenshots/zh-CN/prime4plus-performance-tools.png)

**原厂 Stems：** 可以直接用碟机已经载入、解码的 Engine DJ 分轨文件。目标声部须在播放且未静音。没有可用声部时不改用整轨。暂停时垫上不再显示“请播放曲目”，也不会触发声音。

| 想做什么 | 去哪里 |
| --- | --- |
| 看人声与双盘重叠 | **配置 → 播放 → 双盘雷达**。打开 Vocal Radar，选盘并保持人声未静音。原厂分轨没有预览分析时，播放中可看**当前人声强度（0–100）**。空白并非 0，读数不预测未来。预览须有节拍网格和人声分析；单盘暂停也能预览，双盘只比较已分析的区间。双 Drop 引导和雷达共用原 Cue 位置，默认关闭。 |
| 设置变调、加花和回抓 | **配置 → 播放 → Key Play** 选音阶、滑音与变调方式；**分轨效果** 调整 AutoBuildUp 的加速曲线、空间渐进和 Last Word（尾词音高、渐弱）。 |
| 改键位或单个垫 | **布局 → 模式键**、**布局 → 自定义垫**，可分配加花、回抓或 Stem Relay（两盘交接声部）。 |
| 自动记录转场与选歌 | **配置 → 播放 → 混音记录**。Mix Memory 自动记转场，全场选歌记忆用封面角标提示重复。网页 **碟机 → 人声雷达与记录** 可查记录、用 Next Track 找本地曲目，或停播后切换场景。 |
| 选择分轨方式与质量 | **配置 → 曲库 → 分轨**。用即时 Stems 时选自动、局域网电脑或服务器，配对实时分轨电脑并保持在线，再开启即时 Stems。完整缓存后自动分析符合条件的个人流媒体曲目，可单独关闭。 |
| 切回标准模式 | 停播后进入 **设置 → 设备 → 性能**。极速模式下直接点 **设置 → 设备** 首行的 **性能模式**，选 **标准**，按提示重启。 |

- **开机与菜单**：PRIME 4+ 内置默认使用 **初音未来** 影片（1280 × 800、20 fps、静音、9.4 秒）。主界面就绪就切入。OTA 保留已选的自定义画面和关闭状态，影片接管失败时显示同款静帧，不回到麦田。标准模式下拖动控制中心仍跟手，松开或反向时按剩余距离调整过渡时间。
- **电脑安装器**：专版只显示 PRIME 4+（JC11S），Windows、macOS 和 Linux 都带图形界面。自动匹配安装器旁的签名包时会核对完整修订号。已装专版可直接 OTA，无需重装。
- **播放优先**：后台调度在播放或加载开始时及时让路，实时分轨分块解码。
- **rekordbox U 盘**：修复短时间内反复改星或清空星级时，因两次编辑落在同一秒而漏写最后一次评分的问题。

> 演出前请用备份曲库试用，确认量化、打击垫松手和双盘状态。CI 和模拟器不能代替 PRIME 4+ 实机试听。

## 5.4.0.6 专版更新

[5.4.0.6 基线发布说明](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/tag/v5.4.0.6) · [历次专版发布](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases)

<a id="key-shift"></a>

### Key Shift：CUE 回原调，打击垫升 1–8 个半音

在机身 **配置 → 播放 → Key Play** 启用 **Shift + HOT CUE 键位变调**，按 **Shift + HOT CUE** 进入 Key Shift，用 **Parameter** 左右键或屏幕上的箭头选档。原来的 `−7…0`、`−3…+4` 和 `0…+7` 三档仍可选。在 `0…+7` 档再向右切一次，即可进入新档 `0..+8`：

| 按键 | 实体 CUE | 垫 1 | 垫 2 | 垫 3 | 垫 4 | 垫 5 | 垫 6 | 垫 7 | 垫 8 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 半音 | 0 | +1 | +2 | +3 | +4 | +5 | +6 | +7 | +8 |

- **实体 CUE 仍会执行原有的 CUE 操作。** 如果只想回到原调，不想改变播放位置，请点新档屏幕上的 **CUE 0**。
- **Key Shift 指定 Hot Cue** 控制的是按打击垫时是否跳转，与实体 CUE 不同。选 **关闭（仅变调）** 只改变音高；选 **Cue 1–8** 中已保存的一个，按垫时会同时触发该 Hot Cue。

### 人声 Roll 与鼓组 Roll

1. 在 **配置 → 播放 → Roll** 选 **原版**（默认，保留原组合键）或 **Shift 二层**（用 Shift + ROLL 进入分轨 Roll）。单按 ROLL 始终使用原映射。二层不依赖「分轨效果打击垫」开关。
2. 使用标准模式，启用分轨、保持 DSP Guards 开启。播放已有可用分轨的曲目，确保目标声部未静音。按 **Shift + 实体 ROLL** 进入二层，松开 Shift。
3. 按住下表中的一个垫，只重复该声部，其他声部继续播放。松手后该声部回到歌曲的**当前进度**。再按 **Shift + ROLL** 或按其他模式键退出。

| 每次重复 | 1/8 拍 | 1/4 拍 | 1/2 拍 | 1 拍 |
| --- | --- | --- | --- | --- |
| 上排 · 人声 Roll（Vocal Roll） | 垫 1 | 垫 2 | 垫 3 | 垫 4 |
| 下排 · 鼓组 Roll（Drum Roll） | 垫 5 | 垫 6 | 垫 7 | 垫 8 |

**二层内按住 Shift + 下排**：垫 5 → 4 拍、垫 6 → 8 拍、垫 7 → 16 拍、垫 8 → 32 拍自动加花。拍数是加速时长，到 1/32 拍后继续按住会保持该速度。屏幕第三行对应这四个实体垫。

**可选：自定义拍长。** 仍可在 **布局 → 模式键** 和 **布局 → 自定义垫** 给自定义垫分配人声或鼓组 Roll，拍长可选 `1/32`、`1/16`、`1/8`、`1/4`、`1/2`、`1` 拍。自定义分轨效果、Echo 与仅人声变调需要在 **配置 → 播放 → 分轨效果** 开启 **分轨效果打击垫**。网页设置在 **碟机 → 打击垫、转盘与速度**。

- **触发时机**：Roll 页直接显示全局 **量化（Quantize）** 状态和 **Cue/Loop 量化精度**。量化开启且网格有效时，Roll 和自动加花按该精度对齐起点，不改变垫上标的拍长。刚过格点时可吸附到上一格，否则对齐下一格；关闭量化或没有有效网格时，按下即触发。
- **循环长度**：这六种长度不受 **Roll 打击垫：隐藏三连音** 影响。速度极慢或采样率极高时，一次循环可能超过 96,000 个原始采样帧。此时保留原声，不会自动改用其他拍长；可手动选择更短的长度。
- **作用范围**：没有可用分轨时，分轨 Roll 不生效。现成组合 **分轨与 Roll** 中的普通 **Roll** 仍作用于整轨，需手动改为人声或鼓组 Roll 才能单独循环该声部。

> 本版尚未在 PRIME 4+ 真机上验收。请先用非演出曲目确认 CUE 行为、分轨和量化时机。

### 调度、曲库与安装器

- **后台调度：** 调度轮询只解析风扇、性能模式、自动回收和自动调度四项设置，不再加载整套界面配置。固定性能模式跳过不必要的 CPU 负载和任务队列查询，仍监测温度和播放状态。
- **浏览缓存：** 读取热门歌单时，直接生成所需的曲目列表，省去一次整页复制。解码缓存空间紧张时，优先释放久未访问的页面视图；清理时保留失败请求的短暂重试间隔，避免连续请求离线服务。
- **djay 导入：** 先检查所有候选路径的精确匹配，找不到时才查目录索引并处理大小写和 Unicode 差异。精确查找和索引查找都只接受位于当前挂载目录内的普通文件。
- **本地安装：** 安装器会对照同目录的校验清单选择更新镜像或 Data Bundle，避免因目录中留有旧镜像而跳过清单里的数据包。两种文件都在清单中时仍优先用镜像，选中后还要验签和校验。建议每个版本单独放一个目录。

**DVS 提示：** 如果开机时接有 USB 声卡或 MIDI 设备，DVS 显示“未使用任何输入”，先断开外接设备再开机，待主界面出现后重新连接。

### 本次还合入了哪些上游更新？

- **Key Lock**：在默认的「纯净」曲目声音下，修正变速时的音调偏差，减少高音附近的杂音。
- **自动混音**：可以从空闲碟轨上预先停好的位置进歌，并在「自动混音方式」中选用 EQ 混音。手动操作通道推子或转盘即可接管。
- **边下载边播放**：SoundCloud、网易云及个人服务器中支持的曲目可以在缓冲足够后开始播放，无需等整首下载完成。
- **CDJ-3000 联动**：CDJ 作为 MASTER 时可用 SYNC 跟随速度和拍子。另有 rekordbox 星级与封面、电脑批量制作 Stems、控制台设置备份等改进，详见[通用更新记录](./README.zh-CN.md#whats-new)。

<a id="runtime"></a>

## 专版历史更新： [5.4.0.5-r14](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/tag/v5.4.0.5-r14)

### 效果器与八键打击垫

- **Color FX：** 在控制中心选择 **Per Sweep FX**，可按 **Filter → Echo → Wash → Noise** 的实体键顺序逐键指定效果。四键面板和样式选择器使用同一组分配。仍可读取旧版 `cfx_slots` 设置；如果已有明确的逐键设置，则优先使用逐键设置。
- **打击垫：** 八键布局不再使用四键分页逻辑。修复了在 Cues 与 Stems 间快速切换时，因延时而漏掉 HOT CUE 按键的问题。切换碟机层时也会保留 Beat Jump 打击垫模式。
- **Key Shift：** 启用后，按 **Shift + HOT CUE** 可让 1–8 号打击垫按半音变调。可选范围为 `−3…+4`、`−7…0`、`0…+7`。选择 **Off** 只变调，选择 **Cue 1–8** 可同时触发已保存的 Hot Cue。设备端的 **Pad LED Brightness** 提供 20%、40%、60%、80%、100% 五档亮度。

### 曲库浏览、播放与启动

- **浏览缓存：** 每个浏览缓存最多保留 64 份磁盘快照（合计不超过 64 MiB），常驻数据预算为 4 MiB，包含解码后的常用页面。首次浏览时，后台在 512 KiB 内读取最多 8 份近期快照，优先满足前台读取。并发请求共用结果。这里只缓存曲目和歌单信息，不缓存音频；预算不等于整个进程的内存上限。
- **动态调度：** 在 `balanced` 模式下启用自动调度后，播放中或无法确认空闲时，后台服务的 CPU 配额为 30%。确认未播放时，常规配额为 75%，短时加速期间为 60%。温度达到 82 °C 时暂停加速，达到 85 °C 时进入温控档。这些配额只针对后台服务，不限制音频引擎。固定性能模式也会在温度跨档时重新检查频率限制，无需每次轮询都运行调频脚本。
- **内存回收：** 清理浏览缓存不再强制立即执行垃圾回收。清理未修改的文件缓存页前，系统会复查播放状态和音频活动。主音频回调停止后，不再持续上报空闲。
- **曲库索引：** 导入 djay 曲库时，若原路径未命中，会按需建立并复用目录索引，匹配大小写和 Unicode 写法不同的文件。修正已核实的本地路径时，可恢复曲目的可用状态，并保留编辑时间。
- **开机画面：** 只加载选中的场景。选择 **内置默认 · 初音未来**（设置值 `stock`）时，是否播放影片由 **屏幕与语言 → 开机动画** 控制。选择 Cyber Pulse、Vinyl Spin、Minimal Dark 或自定义图片时，开机界面不会在这些场景背后加载影片层。自定义图片缺失或加载失败时，回退到静态开机图。屏幕预览按需加载，轻触可关闭，也可等待 4.5 秒自动关闭。

---

<a id="prime-features"></a>

## PRIME 4+ 专属增强特性

### 1. JC11S 硬件深度专精与实时音频保护
- **面向 JC11S 的构建**：本仓库的专版只发布 PRIME 4+ 的固件和数据包。设备端目标为 RK3288 四核 Cortex-A17（32 位 ARMv7 / armhf，NEON + VFPv4）；仓库中仍保留上游共享代码和多机型资料。
- **解锁高端机型原生 Main / Booth / Zone Output EQ**：原生开启 Engine OS 5.4.0 内建的高端机型 10 段 **Main Out EQ**、**Booth Out EQ** 与 **Zone Out EQ** 真实音频 DSP 与触控均衡曲线界面（位于 `设置 → 混音台 → 均衡器 → 输出 EQ`，支持独立开关与重置，可在 `output-eq` 特性开关控制）。
- **后台隔离与内存保护**：把曲库、同步等后台服务放入 `enginex-background.slice`，限制内存和 CPU 用量。内存紧张时优先保护播放进程，保留原厂内核的音频中断调度。
- **内置 2.5" SATA SSD / USB / SD**：识别内置盘后才启用对应的 SQLite 内存映射。可热拔的外接盘不沿用内置盘策略，避免拔盘时继续访问已失效的映射。

### 2. 26 键中文拼音输入法与原生键盘中文首字母搜索
- **键盘底部一键切换 26 键中文拼音输入法**：接入原厂 `Keyboard.qml` 屏幕键盘，直接在**输入法底部栏**提供 **原生键盘 ↔ 26 键中文输入法** 切换（无需进入系统设置，密码输入框自动强制切回原生键盘并隐藏底部切换栏，密码输入不经过拼音词库）；支持：
  - **全拼与整句组词 / 简拼与混拼**：内嵌 7.4 万+ 常用词库与中文 DJ 现场高频词（`电音`、`抖音`、`热搜`、`独家`、`车载`、`热歌`、`舞曲`、`原乡鼓`、`越南鼓`、`司凤`、`串烧`、`慢摇` 等），例如输入 `yng`→`越南鼓`、`yxg`→`原乡鼓`、`dyrg`→`抖音热歌`、`zjl`→`周杰伦`。
  - **智能联想与高频词记忆（自造词学习）**：提交选词后即时推送下一词联想，并在 `/data/enginex/state/ime-user-dict.json` 持久记录用户的选词频次与自定义组合短语——选择次数越多的词语自动优先排在候选栏最前面，重启不丢失。
  - **智能纠错与可开关模糊音**：支持邻键错按、换位与漏/多键纠错（如 `nihoa → nihao` 提示），以及全套 12 组模糊音（`zh↔z`、`ch↔c`、`sh↔s`、`n↔l`、`f↔h`、`r↔l`、`in↔ing`、`en↔eng`、`an↔ang`、`ian↔iang`、`uan↔uang`、`v↔u`），可在输入法顶部栏、设备设置及 Web 控制台随时切换。
- **原生键盘中文歌名拼音首字母检索**：在 Engine OS 内部 SQLite `LIKE` 层（支持 `pinyin-search` 开关）及 OmniSource 曲库搜索全面接入 Unihan 多音字拼音匹配——直接使用**原生英文键盘**输入拼音首字母、全拼、混拼、多词或模糊音（如 `yng`、`yxg`、`zjl qhc`、`yyj`/`ylj`）即可检索内置 SATA、U 盘、SD 卡、Rekordbox、OneLibrary 与离线曲库中的中文歌曲。

### 3. DreamSkin 2.0 梦幻 DIY 皮肤引擎 / 双色自动提取与 WCAG 防冲突反色 / 自定义开机动画
- **DreamSkin 2.0 多场景 DIY + 通透烟熏玻璃原生界面（基于 Engine 5.4.0 原生 `EngineOS.UI.Style`）**：告别生硬纯色换皮，且不再局限于单图壁纸——支持 **主舞台（四碟波形） / 曲库浏览（Browser） / 控制中心（Control Center）三场景独立背景画作**、**5 种氛围遮罩**（`balanced` 均衡 / `cinema` 影院暗幕 / `neon-top` 霓虹顶光 / `duotone` 双色流光 / `clear` 极清通透）、**水平影院暗角 (`Vignette`)**、**双色极光泛光 (`Ambient Glow`)**、**搜索框与玻璃高光描边 (`Border Glow`)**、**透明 PNG/WebP DJ Logo 贴纸自由拖拽定位与缩放**、**自定义 DJ 台签名徽章 (`Booth Tag`)**，以及 **4 碟指示色与三频 RGB 波形一键配方与逐项 DIY**；内置 **4 套原创画作 DreamSkin 预设**（`虚空圣殿 Gothic Void`、`赛博夜城 Cyber Booth`、`极光星海 Aurora Nebula`、`夜樱微光 Sakura Midnight`）+ **一键还原原厂 (`Denon Stock`)** + **`梦幻皮肤工坊 (Custom)`**：
  - **自动壁纸双色提取 + WCAG 2.1 防冲突反色引擎（Go 后端 + 在线工坊双端一致）**：上传或拖入任意 JPG/PNG/WebP 壁纸时自动执行 36 扇区 HSV 色相聚类，提取 **主高亮色 (`Accent 1`) + 差异色相 ≥ 32° 的次高亮色 (`Accent 2`)**（单色壁纸自动补全分裂互补次色）；同时测量全局、顶部状态栏区域（上 18%）与 90 分位高光亮度，遇到亮天空/高光壁纸自动平衡烟熏玻璃浓度与焦晕去浊保护（避免搜索框/筛选项变脏黄或叠出黑块），在半透明 Alpha 合成背景上强制执行 **WCAG 2.1 防冲突守护**（主文字 ≥ 7.0:1 AAA、辅助文字 ≥ 4.8:1、双高亮色 ≥ 4.5:1）与 **自动反色（`fontInverted02Color` / `activePadFontColor` / 26 键确认键自动切换 `#090b12` 深墨或 `#ffffff` 亮白，保障 ≥ 6.2:1）**。
  - 设备端 `设置 → 设备 → 外观` 与 `:8080` Web 控制台均可一键实时切换，无需重启，零 GPU 模糊着色器开销；26 键中文输入法配色与反色自动联动，且中文界面完整保留 `Stems`、`Output EQ`、`Main`/`Booth`/`Zone`、`Key`、`Loop`、`Hot Cue` 等专业术语。
  - **DreamSkin Studio 2.0 在线工作台（`http://<打碟机IP>:8080/skin-editor`）**：配备 **1:1 还原 PRIME 4+ Engine OS 5.4.0 实机界面的 1280×800 五视图交互画布**（`曲库搜索` / `四碟波形` / `控制中心` / `Output EQ` / `26键输入法`）与 **4 标签分段专业检查器**（`场景画作` / `氛围贴纸` / `色彩四碟` / `50 令牌`）；支持直接在屏幕上拖拽调整背景构图焦点或贴纸坐标、1-Click `双色提取 + 反色护眼`、WCAG 实时对比度遥测、按住对比原厂、撤销/重做、多套已保存皮肤库（`/data/enginex/ui/skins/`），以及含全素材 SHA-256 校验的 **`.dreamskin.zip`（v2 多场景格式，向下兼容 v1）** 便携皮肤包导入/导出。
- **自定义开机动画**：接入原厂 `SplashScreen.qml`（完整保留安全提示确认与安全模式原厂回退，并通过零警告本地 `boot-splash-config.qml` + 回环接口实现 冷启动时读取设置）：
  - 内置 **4 套预设**（`内置默认 · 初音未来`、`赛博脉冲`：扫描线 + 音频频谱灯条 + 星轨HUD；`黑胶唱盘`：光泽唱片沟槽 + 动态唱臂 + 频闪环；`极简暗夜`：呼吸极光光晕 + 进度流光），并支持上传 **自定义动态 GIF / 动态 WebP / PNG / JPG**（≤ 12 MiB，硬件加速解码）。
  - 支持 Web 控制台及皮肤工坊一键 **实机即时预览开机动画**（无需重启，点击屏幕任意处关闭）。

### 4. StageLinQ 增强、自动 BBR 与低延迟网络栈
- **StageLinQ 实时观测、跨网卡发现桥接与即时唤醒**：
  - 被动监听 UDP `51337`（`SO_REUSEADDR`/`SO_REUSEPORT`，与原厂 StageLinQ 零冲突），在 Web 控制台实时展示局域网内所有 StageLinQ 设备（SoundSwitch、Resolume、Engine DJ、姊妹机等）的名称、软件、版本、IP、端口与自广播健康度。
  - 新增可选 **StageLinQ 跨网卡发现桥接**（`stagelinq_relay`，默认关闭，可在设备端或 Web 控制台一键开启），采用跨子网定向转发 + 1.5 秒防环去重，解决 `eth0` 有线与 `wlan0` 无线并存时灯光/VJ 软件互相搜不到的问题；内置一键 **Ping 唤醒** 与 **一键优化网络与路由**。
  - 双网卡自动强制 `rp_filter=2`（宽松反向路径校验）配合 `arp_announce=2`/`arp_ignore=1` 与 `igmp_max_memberships=64`，避免双网卡环境下 StageLinQ / Pro DJ Link / Ableton Link 丢包。
- **自动 TCP BBR 检测与低缓冲膨胀（Low-Bufferbloat）调优**：
  - 启动时检查内核支持的拥塞控制算法。有 BBR 时使用 `fq` + `bbr`，不支持时回退到 `fq_codel` + `cubic`。在 Web 控制台可查看当前生效的算法。

### 5. 硬件 PWM 风扇管理与打击垫 LED 亮度修复
- **PWM 风扇控制与温控安全**：
  - 在设备端与 Web 控制台支持 `auto`（原厂温控）/ `cool`（低温积极）/ `quiet`（静音）/ `max`（全速）四档风扇模式，并实时展示 SoC 温度与风扇状态遥测。
  - **硬件级故障安全**：不禁用内核 `thermal_zone*/mode`；一旦温度传感器读数异常，强制故障安全回退原厂 `step_wise` 策略并拉满风速；进入安全模式、关机或卸载时自动恢复原厂温控。
- **打击垫 Pad LED 亮度修复**：设备端的 **Pad LED Brightness** 支持 20%、40%、60%、80%、100% 五档，开机时同步。

### 6. 播放感知内存回收与自动动态调度（Auto Dynamic Scheduling）
- **自动动态调度（`auto_sched`）**：均衡模式（`balanced`）根据曲库加载、播放和温度，在 `boost`、`active`、`idle` 和 `thermal` 之间切换。详见[后台 CPU 配额与温控](#runtime)。
- **偶然卡顿专项调优**：清零原厂极低的 `vm.dirty_background_bytes=51200`/`vm.dirty_bytes` 避免频繁同步刷盘抖动；将 SQLite 启动预热移离音频 DMA IRQ 核心（CPU 3 → CPU 2）并加入实时音频忙闲分块让路；精简控制器 `GlobalAssignmentConfig` 轮询开销。
- **播放感知安全回收（Fail-Closed）**：支持 Web 控制台一键内存回收与按需开启自动 GC（`auto_gc`），监测 `MemAvailable` 与 `LowFree` 并严格校验 `/run/enginex/audio-activity`，正在播放或状态未知时绝不触发 `drop_caches` 或设备重绑。

### 7. 先锋 DJM/rekordbox 扩展效果器、Color FX 与先锋 Key Shift 打击垫
- **先锋 DJM / rekordbox 风格实时 DSP 效果器**：
  - **Beat FX（FX1/FX2 旋钮直选 + 实体 FX OLED 小屏显示）**：新增 **`Crush (PX)`**、**`Low Cut Echo (PX)`**（支持 10–4000 ms 毫秒延时模式）、**`Mobius Saw (PX)`**（4 倍频程 Shepard-Risset 无限上升/下降锯齿波）、**`Pitch (PX)`**（双读头平滑颗粒移调 `-12..+12` 半音），与既有 `Spiral` / `Pitch Echo` / `Slip Roll` / `Dub Echo` / `Space` / `Jet Flanger` 组成 10 款先锋扩展 Beat FX。
  - **Sound Color FX（通道双极旋钮 + 4 键矩阵）**：开放 **`Jet`**、**`Crush`**、**`Low Cut Echo`**（推子后自然尾音）、**`Mobius Saw`**、**`Pitch`**（共 11 款先锋风格），支持在控制中心圆角弹窗、4 键 Color FX 矩阵与 Web 控制台自由分配。
- **先锋风格 Key Shift 打击垫（`Shift + HOT CUE`，屏幕上可直接更改指定 Hot Cue）**：
  - 启用后，按 **Shift + HOT CUE** 进入当前碟轨的 Key Shift。用实体 **Parameter ◄/►** 或触屏切换 `−7…0`、`−3…+4`、`0…+7` 和 `0…+8` 四档。新档的实体 CUE 对应 0，八个垫对应 +1 至 +8；[查看按键表和 CUE 注意事项](#key-shift)。
  - **屏幕快捷控制条与指定 Hot Cue 选择器**：开启 Key Shift 后，屏幕 Pads 区顶部直接显示当前调性/半音偏移、`[Cue N ▾]` 九宫格内嵌选择器（一键切换 `仅变调 Off` 或 `Cue 1–8`，自动高亮已标记的 Hot Cue 点）、`Key 0` 一键回原调、范围切换与可点击的 8 个屏幕变调打击垫。
- **更顺手的 Color FX 与控制器映射**：
  - 控制中心的 **Per Sweep FX** 可按面板从左到右为 **Filter、Echo、Wash、Noise** 单独选效果。兼容旧版 `cfx_slots`，优先使用已指定的独立按键设置。

### 8. 国内网络加速、国内 NTP 接管与本仓库 OTA
- **GitHub 下载加速**：可选择 `auto`、`gh-proxy` 或 `off`。代理不可用或返回异常内容时回退直连。无论下载途径，都应核对本分支发布的签名和清单。
- **国内多节点 NTP 接管**：优先配置阿里云、腾讯云、国家授时中心、中国 NTP 池、清华大学等国内授时节点（`ntp.aliyun.com`、`ntp1.aliyun.com`、`ntp.tencent.com`、`ntp.ntsc.ac.cn`、`cn.ntp.org.cn`、`ntp.tuna.tsinghua.edu.cn`），国际回退服务器设为 `time.apple.com`；安全模式与卸载时自动还原原厂配置。
- **独立 OTA 更新源**：本机在线检查更新与 `EngineX-Installer` 默认更新源已切换至本仓库 **[LaokeQwQ/EngineX-OS-Prime4Plus](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus)**。

---

<a id="fixes"></a>

## 重点问题修复清单

| 实际问题 | 根因与修复方案 |
| :--- | :--- |
| **OTA 在线检查更新失败 / 限流 / 错把 `Up to date` 当安装完成 / 国内探测卡顿** | 并发竞速探测 GeoIP 消除顺序超时阻塞；新增空 `/releases/latest` 时回退 `/releases?per_page=10` 及 HTTP `403`/`429` GitHub 网页解析回退，确保 `gh-proxy` 返回空 `{}` 时继续回退；修复 `boot-activate.sh` 叠挂绑定与 `Update.qml` 完成提示文案。 |
| **CJK / 日韩文 / 拉丁文 / 特殊字符曲目文件名读写异常** | 全链路统一 UTF-8 与 NFC/NFD 规范化（SQLite 双形态查询、DeviceSQL CP1252/UTF-8 兼容）；FAT32/exFAT 挂载支持 `utf8=1`/`iocharset=utf8` 带 `mnt_reset_context` 回退并容忍 `Chmod` `EPERM`/`EOPNOTSUPP`；修补 255 字节 UTF-8 截断（含标签写入临时文件）、QML `scFileUrl` 编码与 RFC 5987 下载文件名头。 |
| **U 盘存在固件 `.img` 文件时 OneLibrary 列表无法识别** | 放宽 `rb-bridge` 按需模式空间预留判断、跳过 staging 冗余容量计入、空间紧张时支持分块就地回退，并修复 `swapNext()` 基准状态同步（`h.Base`），U 盘同时存放固件 `.img` 时 OneLibrary 列表与导入可用。 |
| **打开量化（Q）后 djay 移植 OneLibrary Hot Cue 无法触发** | 修复非单调/单锚点/2–15 拍截断节拍网格前后外推，为亚毫秒占位 `outUsec` 添加预取整过滤防止普通 Hot Cue 被误判为 Loop，修正 `fastSR` 解码与 `LoopRegionOutPosition` 判定，并支持无波形 djay OneLibrary 轨迹合成。 |
| **刷机后 FX 失效、部分 UI 溢出、歌曲标红（`isAvailable=0`），重置后才恢复** | 启动时按 `.pack-id` 与 `.warm` 自动清理陈旧 `qml-cache` / `browse-v1` / `fx-selector.*` 缓存并净化异常 `settings.conf` 与 `PlanckGuiState.json`；修复 NTP 时间跳变导致 FX 选择器轮询失灵；`dbhealer` 增量零额外扫表恢复可用歌曲的 `isAvailable` 标志；修复 1280×800 屏幕及 Web 控制台多处文本/控件溢出。 |
| **同一目录有旧镜像和新 Data Bundle** | 安装器先按签名清单选取文件，再验签、校验，避免旧镜像盖过本次发布的数据包。 |

---

<a id="prime-install"></a>

## 安装与更新（PRIME 4+）


### 获取构建产物

前往本仓库 **[Releases](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest)**，核对完整发布标签（包括可能存在的 `-rN` 修订号）。设备显示的版本号可能相同；不要混用不同修订版的文件，也不要把 Actions 测试产物当作正式包。

- `PRIME4PLUS-<版本>-EngineX-OS-Denon-PRIME-4-Plus-JC11S[-rNN]-Update.img`（更新镜像，修订版文件名可能含修订号）
- `PRIME4PLUS-<版本>-EngineX-OS-Data-Bundle.tar.gz`（不带修订号的数据归档包）
- `EngineX-Installer-<版本>[-rNN]-<平台>`（Windows / macOS Intel & Apple Silicon / Linux 安装器）
- `SHA256SUMS.txt` 与 `SHA256SUMS.txt.sig`（完整校验清单与本仓库 Ed25519 发布签名）
- `RELEASE-TAG.txt`（完整发布标签，例如 `v5.4.0.6-r4` 在镜像和安装器文件名中使用 `-r04-`，Data Bundle 不带修订号）

### 安装步骤

1. **准备**：确认已完成异机备份，PRIME 4+ 运行原厂 Engine OS **5.4.0 或更高版本**，并核对所选发布版的具体要求。
2. **首次安装或迁移**：从原厂系统首次安装时，先移除 U 盘和 SD 卡，按安装器提示进入 Firmware Update Mode 并连接 USB-B。选择适合电脑系统的 EngineX-Installer，按该发布版说明连接设备。确认识别结果为 **PRIME 4+ / JC11S**，校验清单和签名均通过再继续。机型或校验不符时停止安装。
3. **后续更新**：通过碟机 `设置 → 关于 / 更新`，进入「更新」分组，或通过 `:8080` Web 控制台检查本分支更新，也可使用同一发布版的本地安装包。离线安装时每个版本单独放一个目录，保留原文件名和签名清单。镜像与数据包的用途不同，按发布说明选择。

---

<a id="recovery"></a>

## 安全模式与恢复原厂

- **自动安全模式回退**：`engine-ui-guard` 检测启动失败、超时或数据分区空间不足等异常，必要时以安全模式启动。安全模式停用定制功能，便于排查；它不是曲库备份。
- **恢复原厂固件**：先确认备份可读，再按本机 PRIME 4+ 手册和对应版本说明执行卸载或恢复。只用与机型匹配的官方固件，曲库和设置另从备份还原。

---

<a id="build"></a>

## 从源码本地构建与 CI

[PRIME 4+ 构建工作流](./.github/workflows/build-prime4plus.yml) 对 `main`、发布标签和手动构建执行验证。**构建主机与运行目标不同**：项目约定的开发构建主机为支持 32 位 EL0 的 AArch64 Linux；PRIME 4+ 运行的是 32 位 ARMv7（`GOOS=linux GOARCH=arm GOARM=7`）。

以下命令供配好交叉编译工具链、文件系统依赖和官方底包的构建主机使用。完整依赖及验证步骤见工作流；自行构建的文件不带本仓库正式发布签名。

```sh
sh tools/az01-packer/build-prime4plus.sh \
  --build-fs-helpers \
  --require-aacenc \
  --out out/prime4plus

sh tools/az01-packer/check-release-manifest.sh --prime4plus out/prime4plus
```

---

<a id="credits"></a>

## 致谢与免责声明

- 衷心感谢原项目 **[Cd1s/EngineX-OS](https://github.com/Cd1s/EngineX-OS)** 作者及社区贡献者奠定的卓越架构与全部核心特性。
- 拼音数据来自 [mozillazg/go-pinyin](https://github.com/mozillazg/go-pinyin) 和 [mozillazg/pinyin-data](https://github.com/mozillazg/pinyin-data)（MIT）；词库来自 [rime-pinyin-simp](https://github.com/rime/rime-pinyin-simp) 与 AOSP PinyinIME（Apache-2.0）。
- 本项目为社区开源定制固件，与 Denon DJ / inMusic Brands 无任何官方关联；刷机前请务必备份重要演出曲库与数据库。

---

<a id="upstream-catalog"></a>

<details>
<summary><strong>EngineX OS · 上游完整功能、版本历史与多机型对照（English）</strong> — 点击展开，非本专版安装入口</summary>

<!-- intro:begin readme -->
<div align="center">
<img src="./docs/assets/hero-banner.png" alt="EngineX OS 5.4.0.6" width="100%">

### PRIME 4+ edition · JC11S only

**[Download the signed PRIME 4+ release](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest)** · [简体中文](./PRIME4PLUS.zh-CN.md) · [English](./README.en.md) · [Report an issue with this edition](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/issues)

Not for PRIME 4 or PRIME 4 G2. Download the installer and firmware from the same PRIME 4+ release, not the upstream catalog. Back up your music, library and settings first: initial installation may erase internal storage.

**PRIME 4+ edition 5.4.0.6-r4:** In **Profile → Playback → Roll**, keep **Original** or choose **Shift layer**. Press Shift + ROLL and release Shift for vocals above and drums below. Hold Shift + pad 5, 6, 7 or 8 to build up over 4, 8, 16 or 32 beats (AutoBuildUp). Release the pad to stop. Both follow Quantize. No remapping needed. **Profile → Playback → A/B Radar** shows the current vocal level during playback of original Engine DJ Stems. Previews require a beat grid and vocal analysis. Choose Instant Stems and processing options in **Profile → Library → Stems**.

**Startup film:** This edition defaults to Hatsune Miku (1280 × 800, silent, 20 fps, 9.4 s). The main screen takes over when ready. OTA keeps your custom scene or disabled film.

**Desktop installer:** Already on this edition? Use OTA. For a first install, connect one PRIME 4+ only, unpack the installer for your platform and check the full release tag in the header.

Windows: `EngineX-Installer-GUI.bat` · macOS: `EngineX-Installer-GUI.command` · Linux: `./enginex-installer-gui.sh`

<sub>The multi-model guide below describes upstream EngineX OS, not the devices supported by this edition. Paths may differ: on this edition use Settings → Mixer → DVS for timecode and Settings → Mixer → EQ for Output EQ.</sub>

**English** · [简体中文](./README.zh-CN.md) · [繁體中文](./README.zh-TW.md)

### Timecode turntables, Stems, streaming and rekordbox sticks, on the DJ unit you already own.

[Features](#features) · [Models](#models) · [What's new](#whats-new) · **[Download & install](#install)** · [Website and guide](https://enginexdj.com/?lang=e) · [Mod Hub](https://enginexdj.com/?lang=e#mods)

<a href="https://enginexdj.com/?lang=e#support"><img src="./docs/assets/support/button-en.png" height="42" alt="Support EngineX"></a>

</div>

**EngineX OS 5.4.0.6** is a free, open-source system for 16 standalone units from Denon DJ, Numark and Rane. It adds to the official Engine OS 5.4.0 and leaves your music and library as they are.

- **Free and open source.** The code, every version and every change are public on GitHub, under GPL-3.0-or-later.
- **The official system stays underneath.** Decks, pads, library and the menus you know keep working. EngineX's settings sit next to them, and its effects are off until you switch them on.
- **Your music stays as it is.** Updates keep your music, playlists, cues and settings. Only the first unlock of a stock second-generation unit erases its internal storage, so back that up first.
- **You can go back at any time.** One click in the Web Console on second-generation units, the restore tool of the installer on first-generation ones.

<a id="features"></a>
<a id="gallery"></a>

## What it can do

The videos are recorded from EngineX's own screen on a test bench. Click a picture to see the clip on the website, with sound where it has some.

### Turntables with timecode records (DVS)

<a href="https://enginexdj.com/?lang=e#h-dvs"><img src="./docs/assets/videos/dvs.webp" width="100%" alt="Turntables with timecode records (DVS)"></a>

<sub>PRIME 4 with two turntables: the record on CH3 plays Deck 3, the one on CH4 plays Deck 4. While Deck 4 is scratched, Deck 3 plays on.</sub>

Connect your own turntables, put on a timecode record, and the track in the unit follows it: needle down, pitch, scratch, stop.

> “Tested & working perfectly on both decks.”<br>
> <sub>A PRIME 4 owner, two turntables</sub>

- Serato, Traktor and other timecode records and CDs. The unit finds the input and the kind of record by itself, and the timecode tone reaches no output.
- Two turntables on PRIME 4, PRIME 4+ and PRIME 4 G2 (CH3 and CH4), and on SC LIVE 4 and SYSTEM ONE (AUX and the two microphone inputs).
- SC LIVE 4 and SYSTEM ONE: the first turntable goes to AUX through a phono preamp and plays Deck 1. The second one goes straight to MIC 1 (left, white) and MIC 2 (right, red), without a preamp, and plays Deck 2. Both microphones are silent meanwhile.
- Off by default, switched on per deck: `Profile → Playback → DVS Deck 1` to `4` (Deck 1 and 2 on SC LIVE 4 and SYSTEM ONE).

Two turntables are confirmed on a real PRIME 4; nobody has tried them on a real PRIME 4 G2, SC LIVE 4 or SYSTEM ONE yet. Leave the `MIC 2 / AUX` switch on the back of the SC LIVE 4 at MIC 2: an owner has measured on the real unit that AUX keeps working there. On PRIME 4 and PRIME 4+ the decks play 10 dB quieter while a deck other than Deck 4 uses DVS, and with ZONE on DVS uses CH4 only.

**Works on**: PRIME 4 · PRIME 4+ · PRIME 4 G2 · SC LIVE 4 · SYSTEM ONE · [Read the guide](https://enginexdj.com/?lang=e#dvs)

### Stems in four parts

<a href="https://enginexdj.com/?lang=e#h-stems"><img src="./docs/assets/videos/stems.webp" align="right" width="400" alt="Stems in four parts"></a>

Take the vocals, the melody, the bass or the drums out of a track and bring them back, on the pads or on the EQ knobs.

- Swipe a track to the left in any list and tap `Stems`: local files, rekordbox tracks and streaming tracks. Protected streams are left alone.
- The unit separates them itself, or a computer in your network or your own server does it in higher quality.
- `Stems FX Pads` take a part out and leave its echo on the beat (off by default; on PRIME 4 G2 and SYSTEM ONE Stems FX is a function of the official system, which EngineX leaves alone).

**Works on**: All 16 models; on the EQ knobs on every all-in-one · [Read the guide](https://enginexdj.com/?lang=e#stems)

<sub>► PRIME 4 with `Stems FX Pads` on: the voice goes and comes back, then the drums go and leave their echo. Best with the sound on. A computer had separated the parts beforehand.</sub>

<br clear="both">

### Seven streaming services, your cloud and your NAS

<a href="https://enginexdj.com/?lang=e#h-streaming"><img src="./docs/assets/videos/streaming.webp" align="right" width="400" alt="Seven streaming services, your cloud and your NAS"></a>

TIDAL, NetEase Cloud Music, Spotify, Deezer, SoundCloud, Beatport and Apple Music in one list. For most of them you sign in by scanning a code with your phone.

- Playlists, likes and search in the unit's own browser. Tracks you have played stay on the unit and play again without a network.
- Spotify is there for browsing and searching; the sound comes from another service you are signed in to. So it is with Apple Music on the first-generation models; the second generation plays it through Engine's own Apple Music.
- WebDAV, a NAS, OneDrive and Google Drive appear right next to them.

**Works on**: All 16 models · [Read the guide](https://enginexdj.com/?lang=e#streaming)

<sub>► A playlist, a search and a load, all on the unit's screen. Shown with a test account and invented music; on a real unit downloading and analysing take longer.</sub>

<br clear="both">

### rekordbox sticks and Pro DJ Link

<a href="https://enginexdj.com/?lang=e#h-rekordbox"><img src="./docs/assets/videos/rekordbox.webp" align="right" width="400" alt="rekordbox sticks and Pro DJ Link"></a>

Plug in a stick prepared in rekordbox 5, 6 or 7: playlists, cues, loops, grids, covers and waveforms are there, and nothing is analysed again.

- Connect a CDJ-3000, an XDJ-AZ or rekordbox on a computer with a network cable: browse each other's drives and hand over MASTER. The players, PRIME 4, PRIME 4+, PRIME 4 G2 and SC LIVE 4 also show the other side's waveforms.
- Pro DJ Link is off by default: `Settings → Services → Pro DJ Link`.

**Works on**: All 16 models · [Read the guide](https://enginexdj.com/?lang=e#rekordbox)

<sub>► A rekordbox stick goes in, a playlist opens, a track loads: covers, cues and the loop are there. A real unit needs a moment to read a new stick first, longer with a big library.</sub>

<br clear="both">

### Four decks and linked players

<a href="https://enginexdj.com/?lang=e#h-fourdecks"><img src="./docs/assets/videos/fourdecks.jpg" align="right" width="400" alt="Four decks and linked players"></a>

Two linked players show each other's tracks, waveforms, cues and loops on their own screens, live.

- SC5000 and SC6000 models: `Layout → Show Linked Player`, with two or four decks and two or four waveforms.
- PRIME 4, PRIME 4+, PRIME 4 G2 and SC LIVE 4 show a linked player or CDJ on a channel set to LINE: `Layout → Linked View → Line In`.

**Works on**: SC5000 / SC5000M · SC6000 / SC6000M · PRIME 4 · PRIME 4+ · PRIME 4 G2 · SC LIVE 4 · [Read the guide](https://enginexdj.com/?lang=e#views)

<sub>► The four decks of one PRIME 4: three are synced to the first one after the other, then a loop, then a jump to a hot cue.</sub>

<br clear="both">

### More effects under your hands

<a href="https://enginexdj.com/?lang=e#h-effects"><img src="./docs/assets/screenshots/en/33-profile-playback-color-fx.png" align="right" width="400" alt="More effects under your hands"></a>

17 Color FX for the filter knob, from `Dub Echo` and `Space` to `Mobius Saw`: one for everything, or a different one on each button.

- Six PX effects in the Beat FX list: Spiral, Pitch Echo, Slip Roll, Dub Echo, Space and Jet Flanger.
- A three-band `Output EQ` for the main output of the all-in-ones; reverb or an echo in time for the microphone of SC LIVE 4, SC LIVE 2 and the three Mixstreams.
- Color FX, Output EQ and Mic FX are off until you choose them.

**Works on**: Every all-in-one; which effect on which model is in the table below · [Read the guide](https://enginexdj.com/?lang=e#fx)

<br clear="both">

### A screen set up your way

<a href="https://enginexdj.com/?lang=e#h-screen"><img src="./docs/assets/videos/settings.webp" align="right" width="400" alt="A screen set up your way"></a>

Waveforms in Denon, RGB or 3-Band colours, a screen from 75 to 110 percent, and five views of your own that are still there after a restart.

- What you need during a set is in the Control Center that you pull down.
- English, Simplified Chinese, Traditional Chinese and Spanish, switched at once.

**Works on**: All 16 models · [Read the guide](https://enginexdj.com/?lang=e#controls)

<sub>► Control Center, screen scale, English to Chinese and back, then the decks in RGB, while the track plays on.</sub>

<br clear="both">

### The Web Console, on your phone

<a href="https://enginexdj.com/?lang=e#h-console"><img src="./docs/assets/screenshots/en/14-webui-console-front.webp" align="right" width="400" alt="The Web Console, on your phone"></a>

The unit has a page of its own, which a phone or computer in the same network opens with the access code. It has five areas, Music, Library, Deck, Live and Mods, and the first screen says how things stand in each. There you send songs over Wi-Fi, manage Stems, look up a setting by its name and download the logs.

**Works on**: All 16 models · [Read the guide](https://enginexdj.com/?lang=e#webui)

<br clear="both">

### Careful with your drives, quick on stage

<a href="https://enginexdj.com/?lang=e#h-safe"><img src="./docs/assets/screenshots/en/25-profile-safety.png" align="right" width="400" alt="Careful with your drives, quick on stage"></a>

Open a borrowed stick read-only: it plays as usual and nothing is written to it. To be asked for every stick, choose `Profile → Library → Read-only media → Ask when inserted`.

- `Drive Removal Protection`, on from the start, keeps the playing track going when a stick is pulled by mistake.
- `Track Gain on Load` brings tracks to the same loudness and `Master Soft Clipper` keeps the main output from clipping (both off by default).
- Big folders open much faster, and `Performance Mode` pauses what you do not need during a set.

**Works on**: All 16 models · [Read the guide](https://enginexdj.com/?lang=e#readonly)

<br clear="both">

<a id="benchmarks"></a>

### Measured

| In our tests | Official Engine OS 5.4.0 | `EngineX OS 5.4.0.6` |
| :--- | :--- | :--- |
| A folder with 632 tracks, first opening after a start (PRIME 4+ software, test bench) | a wait of 56 s | **a wait of 5 s** |
| How much music the waveform shows, zoomed out all the way (all-in-ones) | 10 seconds of it | **30 seconds of it** |

## Everything at a glance

<table>
<tr>
<td width="50%" valign="top">

**Playing**

- Decks controlled by timecode records and CDs (DVS)
- Smart Sync by bar, by beat or by tempo only
- Sync Guard: no sync across too large a tempo gap
- Back to the track's own BPM when Sync goes off
- Loop size and beat jump size linked
- Pad mode buttons of your choice, Roll without triplets
- Beat jump on the pads, fine tempo on the Mixstreams
- Jog nudge curve and range on the players
- LC6000 for Deck 3 and 4 on PRIME 4 G2
- Fader Echo and crossfader reverse

</td>
<td width="50%" valign="top">

**Screen**

- Linked View: the other player's decks, live
- A linked all-in-one's decks on a player
- Five saved views, screen scale 75–110 %
- Waveforms in Denon, RGB or 3-Band style
- Browser in two columns: playlists and tracks
- Countdown in beats to the next hot cue
- Comments for all eight hot cues, edited on screen
- Upright layout for SYSTEM ONE
- SoundSwitch lighting button next to the clock
- Four languages, switched at once

</td>
</tr>
<tr>
<td width="50%" valign="top">

**Stems**

- Four parts on the pads, on every model
- Parts on the EQ knobs on the all-in-ones
- Stems FX: a part goes, its echo stays
- Separated on the unit, a computer or your server
- Instant Stems while you load (with a computer or server)
- Stems for streaming tracks, marked in the list
- Manage, redo and delete Stems on the unit or in the browser

</td>
<td width="50%" valign="top">

**Music sources**

- TIDAL, NetEase Cloud Music, Spotify, Deezer, SoundCloud, Beatport, Apple Music
- Engine's own streaming stays: SoundCloud on all models, Apple Music and Amazon Music on the second generation
- WebDAV, NAS, OneDrive, Google Drive
- Offline Library: played tracks without a network
- FLAC or 320 kbps
- One search over drives and streaming (OmniSource)
- Sign-ins copied to a second unit
- Bluetooth audio in and out

</td>
</tr>
<tr>
<td width="50%" valign="top">

**Library and drives**

- rekordbox 5, 6 and 7 sticks as they are
- Pro DJ Link with CDJs, XDJ-AZ and rekordbox on a computer
- Cues, loops, grid and key that Traktor saved in MP3 files, hot cues and loops from Serato
- Read-only media: ask, always or never
- FAT32, exFAT, NTFS, Mac HFS+; APFS read-only (a switch on PRIME 4 G2 and SYSTEM ONE)
- Waveforms in the track list, tap one to preview
- Track analysis by Engine or BeatGridX
- Finds tracks whose files were moved or renamed

</td>
<td width="50%" valign="top">

**Sound and effects**

- 17 Color FX, one for all buttons or one each
- Six PX Beat FX, timed in beats or milliseconds
- All 26 Beat FX, 10 Touch FX and Reverb on the Mixstreams
- Beat FX you never use can be hidden
- Output EQ for the main output, Mic FX
- Length of the reverb tail after it goes off
- Track Gain on Load, loudness measured in advance
- Auto-Gain and a soft clipper for the main output
- Players: fixed line levels, resampler, 48 kHz direct

</td>
</tr>
<tr>
<td width="50%" valign="top">

**Web Console and network**

- The unit's page on phone or computer, with an access code
- Wi-Fi Music Drop onto a stick or the internal drive
- Live stream from the all-in-ones: your network, Icecast or Shoutcast
- Tracklist written while you record or stream
- Load tracks from your network (off by default)
- Settings copied to a second unit, logs, SSH
- Mods: DMX lighting, remote access, keyboards, themes

</td>
<td width="50%" valign="top">

**System**

- Updates on the screen, with a checked signature
- Performance Mode: Standard, Club, Minimal, Ultra
- Drive Removal Protection
- No restart when you change drives
- Profile of a drive: ask, always or never
- Start-up film, can be switched off
- Back to the official screens after repeated failed starts
- The way back to the official system

</td>
</tr>
</table>

<a id="models"></a>

## Which model can do what

All 16 have Stems on the pads, streaming, rekordbox sticks, Pro DJ Link, read-only media, Track Gain, the Web Console and Mods. The table shows where they differ.

| Model | DVS turntables | Decks | Linked View | Stems on EQ knobs | Stems FX | Color FX | PX Beat FX | Output EQ | Mic FX |
| :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **PRIME 4<br>PRIME 4+** | **2** | 4 | On LINE | ● | ● | ● | ● | ● | – |
| **PRIME 4 G2** | **2** | 4 | On LINE | ● | Official | ● | – | Official | Official |
| **SC LIVE 4** | **2** | 4 | On LINE | ● | ● | ● | ● | ● | ● |
| **SYSTEM ONE** | **2** | 2 | – | ● | Official | ● | – | Official | Official |
| **SC LIVE 2** | – | 2 | – | ● | ● | ● | ● | ● | ● |
| **PRIME 2<br>PRIME GO<br>PRIME GO+** | – | 2 | – | ● | ● | ● | ● | ● | – |
| **Mixstream Pro<br>Mixstream Pro+<br>Mixstream Pro Go** | – | 2 | – | ● | ● | ● | – | ● | ● |
| **SC5000<br>SC5000M<br>SC6000<br>SC6000M** | – | 2+2 | 2 or 4 decks | – | ● | – | – | – | – |

<sub>DVS: turntables go on CH3 and CH4 of PRIME 4, PRIME 4+ and PRIME 4 G2; on SC LIVE 4 and SYSTEM ONE the first one goes on AUX (Deck 1), the second one on MIC 1 and MIC 2 (Deck 2). 2+2: the player's own two decks plus two of a linked player. On LINE: a linked player or CDJ is shown on a channel set to LINE. Official: a function of the official system, left alone by EngineX. On models without DVS no turntable signal reaches the software, so the setting is not there.</sub>

<a id="whats-new"></a>

## New in 5.4.0.6

- **Key Lock in tune at every tempo**: your songs are no longer a little flat with Key Lock on, and the false tones beside the high notes are far quieter (`Track Sound` on `Clean`, the default).
- **Auto Mix works more like you do**: the song you have ready comes in from where you left it, and it can mix with the EQ (`Auto Mix Style`). On every model.
- **Songs play while they come in**: songs of SoundCloud, NetEase and your own server play a second or two after LOAD, on a slow line, too.
- **SYNC follows a CDJ-3000**: when the CDJ is MASTER, press SYNC on your unit, and your deck takes its tempo and beat.

### New in 5.4.0.5 with r2 to r10

- **A CDJ-3000 beside your unit**: it opens the rekordbox stick in your unit the way it does in its own port, and finds your streaming songs on an SD card.
- **Auto Mix on every model**: choose it beside `Continue` in the Control Center, and the next song comes in on the beat. Touch a channel fader or the jog wheel, and the decks are yours.
- **Stars and covers**: the ratings of your rekordbox stick show in the list, and a new song keeps its cover.
- **Two turntables on SYSTEM ONE and SC LIVE 4**: the first one on AUX, the second one on the two microphone inputs.
- **SLIP and loop rolls work with your turntables**: let go, and the song is where it would have been without them, as on a deck without a record.
- **The Web Console remembers your phone**: it stays signed in, opens with a PIN of your own, and can save the unit's settings as a file on your phone.
- **Key Lock works with your turntables**: a deck that follows a timecode record keeps the key of the song when you move the pitch slider of the turntable.
- **Your computers make the Stems of a whole library**: plug the stick into one, without the unit, or let all computers in your network work at the same time.
- **A pad mode of your own**: every pad gets its own job, a hot cue, a loop, a roll, a beat jump or a Stems part, set up on your phone.
<!-- intro:end readme -->

<details>
<summary><b>All changes in 5.4.0.6 and in 5.4.0.5 with r2 to r10</b></summary>

### 5.4.0.6

Decks on 5.4.0.5 (any r) or older update in `Settings → About / Update → Update`; your music, library and settings are kept. Update linked players together. The changes of 5.4.0.6 were tested with the real Engine software on our test bench, not on a real unit yet.

<!-- NEW-IN-5.4.0.6: written by one list for the guide and the READMEs -->
- **Songs of SoundCloud, NetEase and your own server play while they come in**: a song you load is on the deck after a second or two, also on a slow line, and the rest arrives while it plays. Before, the deck waited for the whole song. Hot cues and jumps work from the start, and the beat grid follows when the whole song is here. If the connection breaks off, the deck plays what it has and goes on by itself when the line is back; if the network is slower than the song, the deck says so.
- **`Apple Music (EngineX)` plays**: it opened your lists and found songs, but played none of them unless you ran a helper program of your own, and the first generation has no Apple Music in the official system either. Now it works like Spotify: the same song comes from another service you are signed in to, Deezer, NetEase, Beatport or SoundCloud.
- **SYNC on your unit follows a CDJ**: when a CDJ on `Pro DJ Link` is MASTER, press SYNC on your deck. It takes the CDJ's tempo and beat and stays with it, also when the CDJ's tempo slider moves. Where the deck shows LEAD otherwise, you read who leads, for example "CDJ 1". Turn SYNC off, or switch the CDJ off, and the deck keeps the tempo it has. The beat a CDJ gets from your unit is more exact, too: it was up to about 20 ms late, now it is within about 4 ms of the sound. Tried on the test bench with the CDJ-3000's own software (3.22).
- **Key Lock is in tune at every tempo**: with Key Lock on, the official software plays every song a little flat, up to 3.4 cents, by another amount at every tempo, with false tones beside the high notes. With `Track Sound` on `Clean`, the default, the song is in its key at every tempo now, and those false tones are 40 dB or more quieter, also with Stems and when a record drives the deck. Within 0.05 % of tempo 0 the song is not stretched at all. `Stock` stays the official sound. Thanks to DJ-Reticuli for measuring a real SC5000M.
- **Auto-Gain really balances your songs**: on PRIME 4, PRIME 4+, PRIME 2, PRIME GO, PRIME GO+ and SYSTEM ONE, `Auto-Gain` took every song for a quiet one and raised them all by up to 9 dB, so loud and quiet ones stayed as far apart as before. It now goes by each model's own full level. The end of a song that fades out isn't pulled up any more, and when you turn down MASTER, Booth, the headphones or the built-in speakers of an SC LIVE 2 or SC LIVE 4, Auto-Gain no longer makes up for it.
- **Auto Mix does more**: the song you have ready on a free deck is the next one, from the place where you left it. `Auto Mix Style` also has `EQ`, where the highs of the new song come in first and the basses change over in the middle, and `EQ Light`, a fade with one bass turned down. With `Auto Mix Range`, songs further apart than your pitch range come in on the beat, too. The Sweep FX and the crossfader no longer end it, a mix can be 16 bars long, and `Back to Own BPM` also takes `2 Bars` or `Auto`. Thanks to piatekdamian08-lang for the wishes and to LoxlC for the order of the EQ mix. How it all works is in the [guide's Auto Mix chapter](https://enginexdj.com/?lang=e#automix).
- **DVS: a deck that doesn't follow its record says why**: only the left or only the right side of the record arrives (look at the needle, the headshell and the plug), the control record is not recognised, or there is ordinary music on the input and no control record. The screen says it in one sentence, and again with the next song you load; **Profile → Playback** and the Web Console show the same words.
- **DVS: Key Lock holds when there is dust on the record**: a grain of dust or a small scratch in the control record could take Key Lock away for up to a second, which sounded like a quick jump in pitch. It no longer does, not even while the record runs down with the motor off, and your hand on it is felt at once as before. On PRIME 4 and PRIME 4+ with DVS on Deck 1, 2 or 3 the level stays, instead of going down with every mix and every hard beat. For that, a song on its own is 4 dB quieter than before: turn MASTER up a little, once. With `Headphone Gain` above +4 the headphones are louder than before.
- **DVS: Traktor MK2 control records run evenly**: with a Traktor control record of the second generation a deck wavered by up to 9 %, like wow and flutter, and its place was read wrongly. The unit now reads such a record the way it is really made. Thanks to mazyngaz for the recordings.
- **Hot cues and loops from Serato**: in the Web Console, **Library → Import Traktor or Serato cues from MP3 files** has a `Serato` button now. It reads the hot cues, with their names and colours, and the saved loops that Serato wrote into your MP3 files, shows you a preview first, and never changes the music files. MP3s of 44.1 and 48 kHz; Serato's beat grid and key are not taken over. Thanks to solitpapa for the idea and the test files.
- **Choose the folder for the Traktor / Serato import**: a `Browse` button beside the folder field in the Web Console shows the folders of the drive, one level at a time, so you no longer type the path. Thanks to solitpapa for the idea.
- **An answer in the Web Console belongs to the drive you saw**: if a drive was changed while a question was open, your answer could go to the new one. Now it's refused, and the page says so. Files you drop together go to one drive and playlist, `Relocate` corrects only the drives in its preview, and an import of one folder stays in that folder.
- **Stars go back to your rekordbox stick**: stars you give or change on the unit are written to the stick when you eject it, as your cues are. In rekordbox, right-click the drive under `Devices` and choose `Update Collection` to take them into your collection. If you changed the same song's stars in rekordbox, too, rekordbox's count. Thanks to Kadokss for the idea.
- **A streamed song keeps your cues when you load it with its Stems**: hot cues with their names and colours, the cue point, saved loops and your corrected beat grid are there the first time, also for Stems you made before. After that your changes follow the song: what you set on the copy with Stems is on the streamed song again after **Delete Stems**, and what you set there comes to the copy when you make Stems again. Only if you changed both in between does each keep its own. Thanks to djslmft for the report.
- **Delete Stems for streamed songs, too**: hold a song of a streaming service that has Stems, and `Delete Stems` stands beside its stars; in that service's own `Stems` list you can swipe right. It asks first and leaves a song that is on a deck alone. The song then plays from the service as before, and you can make its Stems again at any time. Thanks to apiccione76 for the idea.
- **`Sync Guard Tolerance` also stops songs at half and double tempo**: Engine's SYNC never matches them that way, so beside a 130 BPM song it runs a 65 BPM song at double speed. The guard let such pairs through before. Thanks to DJ Kavika.
- **Mic FX on the three Mixstreams**: the microphone of the Mixstream Pro, Pro+ and Pro Go gets a reverb, or an echo in time with the lead deck. Switch it on under `Settings → Mic → Mic FX` or in the Web Console; it is off until you do, and your voice itself always passes unchanged. Thanks to cinetheatre2-cpu for the idea.
- **Auto Mix says which fader it is waiting for**: if the fader of the deck for the next song is down, or the crossfader stands on the other side, the screen says so about half a minute before the transition. Move it, and the next song still comes in on the beat. Before, Auto Mix just went on without a transition and without a word.
- **A song that has just started is never replaced**: when you send a song to a deck from the Web Console and press PLAY there in the second before it arrives, the song that plays goes on playing now. The same when a streamed song is exchanged for its version with Stems.
- **Auto Mix in the middle of a set**: a deck whose song you have played is free for the next song, also when you played it before you switched Auto Mix on. On units with two decks there was no free deck then, and Auto Mix went on without a transition. When you light SYNC yourself, the song now goes back to its own tempo after the transition, too. Thanks to cinetheatre2-cpu for the report.
- **Auto Mix leaves your hand alone**: a tempo you set with the fader right after a mix used to be taken back; now it stays. A song you had cued before you switched Auto Mix on comes in from there. A song you only listen to in the headphones doesn't count as played after a minute any more. And when you break a mix off, the waiting deck goes back to its own tempo.
- **Auto Mix stays on the beat with new streamed songs**: while a unit loads and analyses a stream, its screen can stand still for a second or two. If that happened just as Auto Mix pressed SYNC, the two songs were only faded into each other, and afterwards two songs could even go on playing over each other. Every transition goes through such a pause now. Thanks to apiccione76 for the report.
- **Songs with a cover from a rekordbox stick are in History again**: since 5.3.0.5 r2, a song with cover art that you played from a rekordbox stick was missing from History. It's written now, with its cover, also when a linked player plays it from that stick. Songs you played before the update can't be added afterwards. This was EngineX's own mistake, sorry.
- **A rekordbox stick that is full shows its songs, too**: with no room on it for the library Engine needs, it looked empty. That library is kept on the unit now: your playlists, songs and the cues you set are there, and the stick stays as it is. Once it has room, the library moves onto it by itself. The Source page says "Full: library on this unit".
- **rekordbox songs without a beat grid bring their hot cues and loops**: such a song came with empty pads. Now its hot cues, saved loops and CUE point are there at LOAD. The unit still makes the beat grid itself, and what you change goes back to the stick.
- **rekordbox 7 sticks: no memory cue that you didn't set**: when you loaded a song without a beat grid and ejected the stick, its memory cue had a second one right behind it afterwards, in rekordbox, too. That no longer happens. One that is there already can be deleted in rekordbox.
- **The vocal and instrumental arrows: with the echo straight away, or with SHIFT**: with `Stems FX Pads` on, the other models with arrow buttons have the official choice of PRIME 4 G2 and SYSTEM ONE, too, under **Profile → Playback → Acapella/Instrumental FX**: `Shift`, as before, or `Primary`, the arrow alone. Thanks to piatekdamian08-lang for the idea.
- **The echo of the Stems FX pads and arrows is a little shorter**: it dies away in about five beats instead of seven, and the first repeat is as loud as before. Thanks to apiccione76 for listening closely.
- **A PX delay in milliseconds is the time you hear**: with `PX Delay Time Mode` on milliseconds, the echoes of Spiral and Pitch Echo came up to 45 ms early, for example after 257 ms instead of 300. Now they come at the time you set.
- **Color FX come and go without a click**: `Slip Roll` could click when you switched it on in the middle of a song, and `Dub Echo` and the other echo and reverb styles when the knob jumped back to the middle. Both are clean now.
- **Two sound faults of the official software are repaired**: the beat effect `Hold Echo` went on after you switched it off, and the deck stayed up to 17 dB louder until you chose another effect. Now it stops, and switched on again it holds as before. And without EngineX's Color FX, the official filter knob clicked when it jumped out of the middle after it had stood fully right. That's gone, too.
- **Color FX come in without a click**: when you turned up a Color FX that repeats its sound, such as `Slip Roll` or `Dub Echo`, in the middle of a song, the first repeat could begin with a click that came back with every further one. Now it starts cleanly.
- **Stems from the Folder view**: `Stems` on a song in a folder did nothing and said nothing. Now the unit finds the song in its drive's library, and brings it in first when it isn't there yet. If it can't be done, the screen says why. Thanks to solitpapa for the report.
- **Stems that play while they're still being made are clean**: with Key Lock on there was a thump every four seconds, and a click when you took out a second part or brought one back. In a loop, on the way back of a scratch and with REVERSE, a part you had taken out came back for a moment. All of that is gone.
- **You can hide the label beside the Stems icon**: the track lists say there what made the Stems, such as `HTDemucs ft`. Turn `Show Stems Source` off in the Web Console under **Deck → Stems**, and only the icon stays, with more room for the title. On as before until you do. Thanks to adamekvladimir88-commits for the idea.
- **`Recalculate` works with the Stems list open on the unit**: when that list was on the unit's screen, or had been since the start, `Recalculate` in the Web Console failed with "the deck did not answer". That was our own mistake, and it's repaired. Your old Stems are kept until the new ones are there, as before.
- **The window with the stars says how good a song's Stems are**: hold a song in the list, or tap its title on the deck, and above the stars you read what made its Stems and in which quality, such as `HTDemucs, high quality` or `Deck, basic quality (HPSS)`, also with `Show Stems Source` off. Thanks to apiccione76 for the idea.
- **Playlist Buttons A, B, C on the screen**: switch on `Profile → Library → Playlist Buttons (A B C)`, and three buttons at the top of the library do what PRIME 4 G2 and SYSTEM ONE have as hardware buttons. A tap opens a saved list, a hold saves the open one, SHIFT + tap saves to an empty button or clears a full one. Off as delivered, on the other 14 models. Thanks to mazyngaz for the idea.
- **New in the Mod list: `Track Tags` by xBlain**: it colours your track list from tags in each song's comment, lets you tag songs and find them by tag on the unit, and remembers pairs of songs that mix well. For all models except SYSTEM ONE.
- **Loudness values come back after a new export**: when Engine DJ had written a card or stick anew, `Track Gain on Load` took every song for a new one and measured it again, a day and more with a large library. The unit now knows a song by its file as well: after three measured songs all the others have their old values back, each checked once more when you first load it. The same for a FAT32 drive when the unit's time zone changes. Thanks to apiccione76 for the report.
- **Drives are ready sooner, and edits from the Web Console get into very large libraries**: at every insertion every song of the library was checked anew. That nearly always took the full 14 seconds, and because the time ran out the result was never kept. What has been checked and hasn't changed is left alone now: with 5,700 songs it's about 3 seconds instead of 14. On a drive with a very large library, cues, comments, stars and playlists that you changed in the Web Console were never written; now they are, at the second insertion at the latest.
- **A genre, comment or label typed on the unit is on the drive once you eject it**: before, it waited until the drive went into a unit with EngineX again, and Engine DJ on the computer showed the old text until then. The same goes for cues you edit in the Web Console while the drive is in. If you pull a drive without ejecting it, the edits still wait for the next time it is inserted.
- **A library that was cut off while it was being saved is repaired**: if you pull a drive, or the power goes, just as the unit writes to it, the library can be damaged. A song is missing from a sorted list, or its cues, grid and waveform are gone. The official software has this too. When you put the drive in again, the unit now finds the damage and repairs it. If the library on a rekordbox stick can't be read at all, it's made again from rekordbox's own export, and the damaged file stays on the stick. Still eject a drive before you pull it out.
- **A recording that was lost isn't called saved**: if you pull the drive out while you record onto it, the official software shows an error, but the Record screen behind it says `Your recording was saved to the destination`. Now it says `Recording was not saved.`, and only when that's certain.
- **The song you pick stays the song you picked, however often you change drives**: from about the fifth time a drive was put in without a restart, dragging ticked songs into a playlist could add their neighbours in the list, and swiping `Stems` could make the Stems of another song. The official software has the first of the two as well. Now it's always the song you picked.
- **Linked players: the other player's waveform stays**: with `Show Linked Player` on, a song playing on the other unit could vanish from your screen and come back when that unit's screen was busy for more than two seconds. Its waveform stays now and runs on. Both players need this version.
- **Linked players: both screens show the same waveform**: for some songs the other player's lane looked different from the waveform on that player itself, although the beat grid was right. The second player had asked for it while the first one was still drawing, got nothing, and drew one from an estimate. Now it waits until the first one is ready and shows exactly that waveform.
- **Linked players: OFFLINE doesn't stay when the other player is there**: while one player loaded and analysed a new song, a resting deck of the other one could be marked OFFLINE, and it stayed that way until you left the view and came back. The mark goes away by itself now.
- **Linked players: a hot cue set while the cable was out stays**: with the same song on both players, from a drive in one of them, a hot cue that you set there while the network cable was out disappeared when the link came back, from the deck and from the drive. It stays now.
- **Linked players stay together after a short network hiccup**: since 5.4.0.3 EngineX had set a time limit of 30 seconds on the connections between players. A cable that was loose for a few seconds could end just the one for the beat or for SYNC, and Engine doesn't build single ones again: both players showed MASTER, pressing MASTER did nothing, and SYNC between them was dead. The limit is gone. An X1800 or X1850 mixer uses the same kind of connection.
- **The knob and BACK work on every page**: on a player (SC5000, SC6000), two quick presses of the knob on the deck view open the INSTANT DOUBLE page, almost all black when there is no song to double. The knob and BACK did nothing there until you tapped the X, pressed VIEW or restarted, with the official software, too. Now you turn the knob to choose a song, press it to take that one, and BACK closes the page. BACK also closes the pages for recording, lighting and streaming sign-in, and the sort menu.
- **First generation: the start-up film plays to its end**: it used to begin with Engine's first picture, in the middle, and you saw five or six seconds of it. Now it runs while the unit loads. If some of it is left when the unit is ready, that still plays, four seconds at most, and a touch ends it. For SC5000, SC5000M, SC6000, SC6000M, PRIME 4, PRIME 2, PRIME GO and Mixstream Pro.
- **On-screen keyboard: every Czech letter**: press and hold `E` for ě and `U` for ů; the others were there already. Thanks to adamekvladimir88-commits for the idea and the test.
- **Stems for a drive, question by question**: the `stems` folder of the installer has a new `start-stems.sh` for Linux and macOS. It asks for the drive, the quality and the playlists, and starts when you say yes, so there's no long command to type. Made by jacekruf, thank you!
- **A rekordbox song from the linked player has its large waveform at once**: the unit now really uses the waveform and the analysis from the stick in the other player. On real units it never got them, because a player names its drives with the USB socket on the network: the whole song was read once more over the network and drawn anew, which took some seconds, and some songs were analysed again for up to a minute.
- **Two linked players, two decks: `Deck Role` 1 and 2 keep the Layer button**: with `Show Linked Player` on and `2 Decks`, choosing 1 or 2 took the Layer button away. Now 1 is the same as 1+3 and 2 the same as 2+4, with both layers. Thanks to Diamonddoge2142 for the report.
- **Linked players: SHIFT + Eject and the knob work**: with `Show Linked Player` on, SHIFT + Eject didn't unload the song of the active layer. And when the other player was switched off or restarted while you were browsing its drive, the knob could be stuck in an empty list. Both work now.
- **X1800 and X1850: the mixer's effects keep the tempo after you restart the players**: the official software announces a player on the network some twenty seconds before it can answer. A mixer that was on already asked at once, got no tempo and no beat, and didn't ask again until it was restarted itself. Now a player announces itself when it's ready. Thanks to Diamonddoge2142 for the report.
- **A rekordbox stick in the other player: its list has the small waveforms, too**: with two linked players and one rekordbox stick, the player without the stick never had waveforms in the song list. It gets the same ones from the player with the stick now, in every `Waveform Style` but `RGB`. Both players need this version. Thanks to Kadokss for the report.
- **A loaded song keeps its small waveform in the list**: on a rekordbox stick your unit had never seen before, a song on a deck could lose its small waveform in the list about half a minute into playing, although the deck showed it. It stays now.
- **One damaged song no longer stops the unit**: when a song's beat grid or waveform in the library was damaged (written by other software, or by a bad card), the official software could crash at LOAD, or load no more songs at all afterwards. The unit now uses what can still be read: the song keeps its hot cues and loops, and the others play on.
- **A stick you plug back in no longer goes missing from Source**: when a song was sent to a deck in the second or two while its stick was out or just being plugged in (from the Web Console, for example), the official software made up an empty library for it inside the unit, and the stick was missing from Source the next time. That no longer happens. The stick itself was never damaged.
- **The search finds every song of a large NAS**: with more than 5,000 songs on a NAS (SMB), the search on the unit knew only the last 5,000 it had seen. Now it finds them all.
- **The search ignores capitals in every alphabet**: the official software does so from A to Z only, so `über` didn't find `Über den Wolken`, and `кино` didn't find `Кино`. Now it works for accented, Greek, Cyrillic, Armenian and full-width letters, too, and in the Smartlist rule "contains".
- **History gets the BPM and key it missed**: a song whose analysis was not ready when you played it (a new one on a slow line, for example) no longer stays in History without BPM, key and waveform; they are added the next time you plug in the drive, or at the unit's next start when you played without one.
- **Stems on a Mac with one double-click**: the `stems` folder of the installer package has three new files. `STEMS-LAN` makes High quality Stems for the units in your network, `STEMS-SD` the Stems of the songs on an SD card or USB drive, and `STEMS-REMOTE` serves a unit that is somewhere else. The Mac stays awake meanwhile. Made and shared by Andrea Piccione, thank you!
- **Files of a re-release carry its number**: if a version is released again, its update files and installers say so in their names, for example `…-JP07-r02-Update.img`, so you can tell which one is newer. With several files on one stick the unit takes the newest. Thanks to apiccione76 for the idea.
- **Second generation, straight into Computer Mode: VIEW is heard for longer**: with `Start in Computer Mode` on `With the VIEW button` the unit listens from the moment the EngineX picture appears, not only in the last three seconds before the DJ software starts.
- **The second generation is in EngineX sooner**: these eight models always start the official software first, and EngineX takes over from it. That step is 0.8 to 1 second shorter now.
- **The newer 32-bit models run at full speed on mains again**: since 5.3.0.5 r2, SC LIVE 2, SC LIVE 4, PRIME 4+, PRIME GO+, Mixstream Pro+ and Mixstream Pro Go slowed their processor down when there was little to do, which the official system doesn't. On mains they run at full speed now, as with the official system, so the sound has more room. On battery they save power as before.
- **Memory no longer grows for nothing while the unit is on**: EngineX doesn't let the crash reporter of the official software start, but the unit went on writing notes for it and kept them until it was turned off. On a PRIME 4, for example, that was up to 5 MB an hour. It doesn't write them any more.
- **Performance Mode: Mods stay paused**: in `Club`, `Minimal` and `Ultra`, a Mod that you switched on in the meantime started all the same. It waits now until you go back to `Standard`.
- **`Silent Cue` really mutes the deck**: with the Censor button set to `Silent Cue` (`Profile → Playback → Censor Button Behavior`), a press takes the sound away while the song runs on, until you press a hot cue or the button again. The choice was there on every model, but only SYSTEM ONE went silent. It works on every model with a Censor button now, and models without that button no longer show it.
- **The installer finds your unit, on the way back to the official firmware, too**: a unit announces itself in two ways. When the installer heard only the one that doesn't name the model, it passed the unit over and said that no deck answered, and where a router gives out one large network it searched only a part of it. Both are repaired.
- **Imports from Serato and Traktor find more cues**: when another program had written a second tag into a song's file, or had written the sizes in the tag in an unusual way, as can happen with a cover, the cues of that song were missed. They are read now.
- **Auto Mix leaves a song alone that you put on at the last moment**: loaded onto the free deck right before a mix, it was moved and faded in as if it were the planned one. A channel that you had just switched to `LINE` was still faded, too. Neither happens any more.
- **Every changed line was read again before this release**: everything that had changed since r10, by AI models of several makers, and a find counted only when a test showed it. 155 faults are repaired, most of them in code that had never been on a unit. The whole list, with the code of every repair, is public on GitHub.

### 5.4.0.5 r10

Decks that already show 5.4.0.5 update in `Settings → About / Update → Update`, too. The version and the file names still read 5.4.0.5; your music, library and settings are kept. The changes of r10 were tested with the real Engine software on our test bench, not on a real unit yet.

<!-- NEW-IN-5.4.0.5-r10: written by one list for the guide and the READMEs -->
- **A CDJ-3000 beside your unit**: with `Pro DJ Link` on, a CDJ-3000 shows the rekordbox stick in your unit with the same categories, in the same order, as in its own port. New are KEY with the matching keys, GENRE, BPM, RATING, COLOR, LABEL, YEAR and HISTORY, and SEARCH takes several words. An Engine drive shows its stars, years and dates there. Your screen has the right length for the song on the CDJ's deck, and a large library on the CDJ is read only once; before, it could be read again and again while title and waveform never came. Tried on the test bench with the CDJ-3000's own software (3.22). Still missing on the CDJ: FOLDER, DATE ADDED and MATCHING. MASTER goes over both ways when you press the button, and BEAT SYNC on the CDJ follows your deck. Since 5.4.0.6, SYNC on your unit follows a CDJ too.
- **DVS: hold the record, let it go, and the first beat is whole**: after a hold of more than two seconds the start of the song used to be hurried. Now it goes with the record from the very first moment, and with SLIP on the song goes on underneath, however long you hold it. Songs loaded in quick succession are all heard at once, too, and `Track start` no longer begins too early when the needle slides over the first grooves.
- **Stems: Shift + arrow, one press, one echo**: with `Stems FX Pads` on, `Shift` + left arrow in the Stems pad mode leaves only the vocals, and the whole instrumental rings out in one echo on the beat; `Shift` + right arrow does the opposite. Press again to bring everything back. On the 32-bit models with arrow buttons beside the pads; PRIME 4 G2 and SYSTEM ONE have it from the official software. Thanks to apiccione76 for the idea.
- **On Air Mode comes on earlier**: with the official `On Air Mode` on, the platter takes the deck's colour at about 2 out of 10 on the channel fader; the official software waits until about 4. On PRIME 4, PRIME 4+, PRIME 4 G2 and the SC5000 and SC6000 series. The players follow the X1800 or X1850 you have connected; where its fader changes the colour depends on its CONTOUR knob.
- **A new song keeps its cover**: a song loaded for the first time from the Folder view sometimes lost its cover in the library, and from the second LOAD on neither the screen nor the jog wheel had it. That was a fault of the official software. Songs that have lost theirs already get it back by themselves. Covers of NetEase songs show on the jog wheel now, too.
- **The stars of your rekordbox stick are there**: the star ratings show in the list and on the track's page now. rekordbox counts to 5 and Engine to 100, and we had copied the number as it was, so no star was ever shown. Sticks you already use get theirs the next time you plug them in, and ratings you give on the unit stay. Thanks to Kadokss for the hint.
- **X1800 and X1850: channels and tempo with `Show Linked Player` on, too**: the mixer asks a player some questions first, and it seems to hand out its channels only when all of them are answered; two of them we had left unanswered. Its effects could also run at the tempo of the other player's song; now it always gets tempo and beat of this player's own two layers. Tested with a simulated mixer, not on a real one yet.
- **Less work for the processor, the same sound**: the official software calculates a few things in a roundabout way, for example the place in the song for every single sample. These take fewer steps now. On a PRIME 4 with two records we expect this to free about 2 per cent of the time there is for each block of sound. What you hear doesn't change. For all models except PRIME 4 G2 and SYSTEM ONE.
- **Back to the song's own tempo faster**: `Glide to Original Tempo` also runs at 10 and 15 BPM per bar, and after an `Auto Mix` you choose whether the song takes 4, 8 or 16 bars to come back to its own BPM. Thanks to piatekdamian08-lang for the ideas.
- **The computer makes the Stems of a stick or card for only some playlists**: after you choose the drive, the Stems helper asks whether you want all songs or only some playlists. Type their numbers (`1,3-5`), or a part of a name to find them; a playlist takes those below it along. The rest can follow at any other time. Thanks to apiccione76 for the idea.

### 5.4.0.5 r9

Quick repairs after r8. Decks that already show 5.4.0.5 update in `Settings → About / Update → Update`, too. The version and the file names still read 5.4.0.5; your music, library and settings are kept. The changes of r9 were tested with the real Engine software on our test bench, not on a real unit yet.

<!-- NEW-IN-5.4.0.5-r9: written by one list for the guide and the READMEs -->
- **DVS: a song you load while the record turns plays at once**: r8 looked for the needle's place first, and sometimes asked for it too late. Right after the needle came down, when you changed the songs on both decks, or with a hand on the record, the new song could stay silent for up to two seconds. Repaired on every model with DVS.
- **A protection against drop-outs, on all 16 models**: the official software writes "Flush to zero not applied. This may lead to audio dropouts and/or freezes." into its log at every start, but never switches this protection on. When a deck falls silent, its filters and effects go on calculating with numbers far too small to hear. EngineX switches it on now; the sound is the same.
- **The preview on two linked players**: with `Show Linked Player` on, Player 2's preview was silent, because it went to a silent copy of the other player's deck. It now comes out of the channel of the layer you're browsing on, Layer B too. The official software always sends it to Layer A when nothing plays.
- **The sampler on two linked players**: with `Show Linked Player` on, Layer A or Layer B under `Sampler Output` could mean a deck of the other player, and the sampler stayed silent. Both now always mean this player's own layers.
- **X1800 and X1850: channels can be assigned again**: the official player asks the mixer for its channels only once, and when the mixer isn't ready at that moment, the assignment page stays on `None` until a restart. Now the player asks until it gets an answer.
- **DVS: a needle put down close to where it was** counts as put down there. Now and then it was taken for one that had skipped, and the song went on from somewhere else. And on Deck 2 of SYSTEM ONE and SC LIVE 4 (the microphone inputs) a quick change to another maker's record is recognised every time.

### 5.4.0.5 r8

New functions and repairs after r7. Decks that already show 5.4.0.5 update in `Settings → About / Update → Update`, too. The version and the file names still read 5.4.0.5; your music, library and settings are kept. The changes of r8 were tested with the real Engine software on our test bench, not on a real unit yet.

<!-- NEW-IN-5.4.0.5-r8: written by one list for the guide and the READMEs -->
- **A CDJ-3000 opens the drive in your unit**: it used to show `Waiting..` for ever, because it introduces itself a little differently from older players and the unit hung up on it. Playlists, folders, artists, albums, sorting and the search work now, for a rekordbox stick and for a drive with an Engine library.
- **A CDJ shows what your unit plays**: title, cover, waveform, beat grid, cues, tempo, beat and MASTER, in every layout and on every model. Before, only the `4 Decks` layout of the players said anything at all. The beat arrives when you hear it, and MASTER stays where you gave it.
- **Your streaming songs play on a CDJ**: they stand on the CDJ as an SD card of your unit, "EngineX Streaming", with title, cover, waveforms and beat grid. One list has everything that is on the unit already (saved for offline, or played there before), and each service has a list of its own. The lists of SoundCloud, NetEase and your own music server (WebDAV, SMB, Subsonic or Plex) are complete there: a song that isn't on the unit yet is fetched when the CDJ loads it and plays while it comes in; load it once more a few seconds later, and its waveform and beat grid are there too. A SoundCloud song has to come in completely first: if the CDJ says that it can't be loaded, wait a moment and press LOAD again.
- **A CDJ's library on your unit**: the sort menu has `Date Added`, `Genre`, `Comment` and `Year` too, and the search finds songs there by title, artist, album, label and genre, in any order and without capitals and accents. With rekordbox on a computer both work as well, except for the year.
- **Auto Mix**: `Continue` in the Control Center has a third choice now. The next song of your list comes in on a free deck while the last one ends, over 2, 4 or 8 bars. In time it takes the tempo of the song that plays, comes in on the first beat of a bar and glides back to its own BPM afterwards; both can be switched off. Touch a channel fader, an EQ or Trim knob, the pitch fader, the jog wheel, a pad, PLAY, CUE, SYNC or LOAD, and it lets go at once: both decks are at their full level and nothing stops. It needs a free deck with its fader up, and a song you loaded yourself stays where it is (since 5.4.0.6 it is the next one). Off until you choose it. Thanks to LoxlC, whose Automix DJ for the PRIME GO showed how well this works.
- **Mods survive an update**: the unit knows the screens of every version we ever released, sees what the author of a Mod changed, and lays what is new in EngineX into it. Until now a theme made for an older version took new things away again, or the unit did not come up with it. Two Mods can change the same screen; where both want the same place one of them wins, and the Web Console says so. The first start after an update takes a few seconds more when such a Mod is on.
- **Two turntables on SYSTEM ONE and SC LIVE 4**: `DVS Deck 2` is there now. Deck 1's turntable goes to AUX as before, Deck 2's to the two microphone inputs: left to MIC 1, right to MIC 2, straight from the turntable, without a phono preamp. While Deck 2 uses DVS both microphones are silent everywhere; switch it off, and they are microphones again. Two different records play independently of each other, with Key Lock, SLIP, loop rolls and scratches. Leave the MIC 2 / AUX switch on the back of an SC LIVE 4 at MIC 2: an owner has measured on the real unit that AUX keeps working there.
- **DVS: a fast backspin ends where your hand let go**: a real needle leaves the groove when the record spins back three to four times as fast as normal. The deck now goes on at the speed it had, and no longer jumps by several bars afterwards. A very loud record is recognised as well: above 99 % of what the input takes, the unit read nothing at all.
- **`Track start` does what its name says**, on every model with DVS: the track begins where the record is 5, 10, 20 or 30 seconds in, and waits at its beginning when the needle is nearer to the edge. Until now every choice started it at once there. PLAY or a hot cue starts it without waiting. If you never chose anything it stands at 10 seconds; set it to 0 if the track should start as soon as the needle is down.
- **More room for the sound with two records at once**: the part that reads the records shared a processor core with the sound output. With two records, above all with `Auto` chosen and one that isn't recognised for a moment, the sound could stop for up to 58 milliseconds, once a second. The reader now works on other cores, on every model with DVS.
- **PRIME 4 and PRIME 4+**: with `DVS Deck 3` on, the mix stays clean when you turn the gain up; it was distorted from about 2 o'clock on. The CUE light of a channel on LINE goes with what you hear. `Track Sound` no longer goes back and forth. And on every model a deck with a record and Key Lock on stays clean in the highs.
- **`Waveform Style` has a fourth look, `Blue`**: the classic colours of Pioneer players, bass in deep blue, highs nearly white. The large waveforms, the overviews, the lists and linked players change together. Choose it in the Control Center or under `Profile → Display → Waveform Style`.
- **Sharper covers from a rekordbox stick**: the unit shows the larger of the two pictures rekordbox saves, on the deck, in the lists and on the jog wheels. Nothing to set, and no new export.
- **Glide to Original Tempo**: hold the pitch % of a deck for about a second, and it glides back to its own tempo, at 0.5, 1, 2 or 5 BPM per bar. Sync lets go first. A tap, the pitch fader or another song stops it where it is, and a deck that others follow stays where it is. `Profile → Playback → Glide to Original Tempo`, off until you switch it on. Built by sklempert, thank you!
- **A Mod can play into your headphones, and only there**: listen to a track in a browser or player Mod before you look for it. Main, Booth, Zone, the recording and the live stream do not have it. It is off until you allow it: one switch and one level on the Mod's card in the Web Console, and it follows the headphone knob. Players have no headphone output. Thanks to Djpd66 for the idea.
- **Your computer at home makes the Stems while you play somewhere else**: the `stems` helper in this version's installer package has a choice for it, on Windows, Mac and Linux. Its window shows an address and a password; enter both in the Web Console and choose `Server`. The unit only needs internet, and a phone's hotspot is enough. `Instant Stems` and `Stems Quality` work with `Server` now, too, and a computer that is switched off is no longer shown as online.
- **The Web Console no longer asks for the code after every QR scan**: a phone that opens it from the QR code on the unit holds its sign-in back for the first page, and the console took it for a stranger. Once you have signed in you go straight on, for 30 days after the last use. A browser that had used the HTTPS address can sign in at the usual one again.
- **Stems your computer makes for an iTunes song (`.m4a`) lie exactly on the song**: they were 48 ms beside it, and the beat jumped at the first Stems pad. This concerns Stems made for a stick or card, or by several computers together; make them again for such songs with the new Stems helper.
- **Smaller things**: hold a track in the list, and `Delete Stems` stands beside its stars; it asks first, and refuses a track that is on a deck. With High installed on the computer, the Stems helper makes High Stems for a stick or card, too; until now a drive always got Standard ones. On a slow Mac it tries a song again in smaller pieces. With `Stems FX Pads` on, only the pad you press blinks on the screen. The screen of the DJM-450 Mod opens again (USB 4-Channel Mixer 1.2.1).

### 5.4.0.5 r7

New functions and repairs after r6. Decks that already show 5.4.0.5 update in `Settings → About / Update → Update`, too. The version and the file names still read 5.4.0.5; your music, library and settings are kept. The changes of r7 were tested with the real Engine software on our test bench, not on a real unit yet.

<!-- NEW-IN-5.4.0.5-r7: written by one list for the guide and the READMEs -->
- **DVS: SLIP and loop rolls work**: while a deck follows a record, let go of a loop roll or slicer pad and the song is where it would have been, still in time. With SLIP on the same goes for a held hot cue, a scratch, or a hand that holds the record: about a tenth of a second after the record runs steadily again, the song is back. Pushing the record to match two songs still counts, and with SLIP off a scratch does what it always did.
- **Eject works after a set**: with songs that have Stems on the decks, ejecting the drive ended in an error, because the decks played on from a copy while the Stems file on the drive stayed open. Now the drive can come out after about a second, and the decks play on, Stems included.
- **Windows no longer offers to repair your card**: when you turn the unit off it lets go of its drives at once, and about ten seconds after the last write the "in use" mark is gone from an exFAT card or stick. Both took longer than with the official system. Ejecting a drive before you pull it out is still the safest way.
- **The Web Console stays signed in, and takes a PIN of your own**: type the access code once, and a phone stays signed in until it hasn't been used for 30 days. Under **Live → Open this console on a phone** you can set a PIN of 4 to 12 digits to type instead of the access code, and sign out all other phones and computers.
- **Your settings as a file on your phone**: in the Web Console tap **?**, then **Save and load my settings**. The file holds the EngineX settings of the unit, your `Custom` pads, saved views and MIDI presets. Load it again after a factory reset, or on a second unit. Passwords, sign-ins and the PIN are not in it.
- **PRIME 4 G2 and SYSTEM ONE: the official microphone echo can follow the beat**: its repeats always counted at 120 BPM, whatever you played. Press **MIXER** and open **Microphone**: the new row `Echo Beats` sets them to 1/4, 1/2, 3/4 or 1 beat of the deck that leads, and they follow a change of tempo. The three official speeds are still there, and nothing changes until you choose.
- **A sorted list stays at its top**: sort by another column or turn the order round at the top of a list, and you see the new first songs. Before, the list jumped to wherever the old song had gone. Further down, it still follows the song you are on.
- **Playlists of a CDJ, of rekordbox and of streaming services follow the sort menu**: a CDJ's playlists did not change at all, and the others showed the order of the choice before. Now every tap counts. TIDAL's playlists and your favourites there sort by title, artist, length and date added.
- **The Stems FX pads have a colour of their own**: with `Stems FX Pads` on, the pads that leave an echo are orange as on the PRIME 4 G2, dim while they wait and bright while they hold a part out. The plain Stems pads stay blue. On models whose pad lights have one colour only, the screen shows it.
- **Two smaller things**: a needle that hops twice within a moment on a busy unit no longer leaves the song beside its record, and while the unit reads a rekordbox card it says `Loading…` instead of calling the card a USB drive.

### 5.4.0.5 r6

New functions and repairs after r5. Decks that already show 5.4.0.5 update in `Settings → About / Update → Update`, too. The version and the file names still read 5.4.0.5; your music, library and settings are kept. The changes of r6 were tested with the real Engine software on our test bench, not on a real unit yet.

<!-- NEW-IN-5.4.0.5-r6: written by one list for the guide and the READMEs -->
- **DVS: Key Lock works**: while a deck follows a record, Key Lock keeps the key of the song when you move the pitch slider of the turntable. Scratches and spins still sound like a record, and PLAY, CUE, hot cues, loops and SYNC do the same as without Key Lock.
- **Stems for a stick or card that is plugged into your computer**: with the drive in the computer, start the `stems` helper of this version's installer package, and it asks whether to make the Stems of that drive here. It needs neither the unit nor the network. Stop it with Ctrl+C whenever you like, the next start goes on from there; two computers can share the work. **Update your units first**: these Stems play on units with r6 or newer, not with an older EngineX, the official system or Engine DJ.
- **All your computers make Stems at the same time**: Web Console, **Deck → Stems → A list of the Stems Manager → All computers at once**. Every computer in your network that runs this version's `stems` helper takes a song of its own from the list of the Stems Manager; the unit only hands over the song files and saves the finished Stems. The Stems Manager shows what each computer is making and how long the whole list still takes. If one drops out, another takes over its song, and one that comes later joins in; while you play, the list takes only a small part of the drive's time. `One song at a time` stays the default. These Stems, too, play only on units with r6 or newer.
- **A pad mode of your own**: set one `Pad mode slot` in the Web Console to `Custom`, then tap a pad in the picture and choose its job: a hot cue, a loop, a roll or a beat jump of the length you like, a Stems part on and off, `Vocal only`, `No vocal`, a Stems FX, or nothing. Three ready-made sets to begin with. Lights and SHIFT are those of the job's own mode, units with four pads a deck have a second page, and left and right can be different. Until you choose it, all other pad modes stay as they are.
- **The unit can start straight in Computer Mode**: Web Console, **Deck → Screen and language → Start in Computer Mode**: `Next start only`, `Always`, or `With the VIEW button` (press VIEW on the unit about once a second while it starts, until the EngineX picture has been there for a moment; one press in the three seconds before the DJ software starts is enough, holding it down does not count). Off by default. **Standalone** in Computer Mode brings the DJ software as before. For every model that has Computer Mode, which is all but PRIME 4 G2 and SYSTEM ONE.
- **A network adapter in a USB socket counts like a built-in one**: the unit announced itself for Pro DJ Link on Wi-Fi only, because the adapter was plugged in later, and a computer on the cable that waited for a player never found it. Now the cable goes first. A cable straight to a computer or a CDJ no longer takes the internet away from Wi-Fi, and on one router linked players send their songs by the cable. The SC LIVE 2 has the **StageLinQ Timeout**, too.
- **Without internet, a CDJ, rekordbox, a NAS and WebDAV open at the first tap after the start**: the repair in r5 only worked once the unit had been online since it was switched on; before that, a tap did nothing. Now they open and play from the first tap on.
- **`Mic FX Amount` can be set exactly**: there is a − and a + on either side of the number. A tap is one step, holding it goes on counting, and the slider is almost twice as long. `Headphone Gain` and our Output EQ have them too, on the unit and in the Web Console.
- **Smaller and faster updates**: the screens stand on the unit once instead of once for every language. An update writes about 17 MB less, and seven in ten files fewer.
- **`Stems Quality` is on the unit's screen, too**: right under `Stems Processing`, as soon as a computer that can make the better ones (`High`) is there.
- **One Output EQ on PRIME 4 G2 and SYSTEM ONE**: their software has an official one, and the Web Console offered ours as well, so both could run. Ours is gone there now, and one that is still on switches itself off. Use **Settings → Mixer → Output EQ** on the unit.
- **Two Mods that change the same screen**: the card in the Web Console says which other Mod hides this one.

### 5.4.0.5 r5

Repairs after r4. Decks that already show 5.4.0.5 update in `Settings → About / Update → Update`, too. The version and the file names still read 5.4.0.5; your music, library and settings are kept. The changes of r5 were tested with the real Engine software on our test bench, not on a real unit yet.

<!-- NEW-IN-5.4.0.5-r5: written by one list for the guide and the READMEs -->
- **A big folder opens in seconds, also right after a start**: on a large exFAT or FAT32 card with many folders, a folder with 600 songs could take almost two minutes the first time. Engine looks through the whole card by itself, the unit read every folder in up to 256 small pieces, and each song had to wait behind that. Now all folders are read ahead when the drive comes in, one read each. In our test, 632 songs on a slow card took about 3 seconds instead of 43 to 50.
- **CDJ, rekordbox, NAS and WebDAV work without internet**: with only a network cable to the CDJ, or on Wi-Fi without internet, Engine 5.4.0 refused to open them and the screen stayed empty. Now they open and play. TIDAL, Deezer and the other services still need the internet, and say so again when you tap them.
- **WAV, AIFF, ALAC and Ogg songs from the network load**: on 5.4.0 these kinds of files from a CDJ, a computer with rekordbox, a NAS, WebDAV or a cloud drive never did, not even with internet.
- **Deezer on weak Wi-Fi**: a song goes on where the connection broke instead of starting from zero, and a LOAD no longer begins with a sign-in.
- **DVS: a fast backspin no longer makes the song jump**: spun back fast, the tone of the record becomes too high to hear, and the deck lost its place by several seconds, above all with Traktor records. Now it stays with the record.
- **DVS: BPM and waveform are steadier**: about half a second after you let go of the pitch slider the number is right, also when the hole of the record is a little off centre, and the waveform glides to its new width. When a record runs out, the BPM goes down with it to 0.00.
- **Short songs with Stems from a computer are complete**: songs of up to a minute were silent after three seconds, although they counted as done. The Stems Manager marks them **Incomplete** and lists them under **Better quality available**: please make their Stems again.
- **Your Stems computer no longer goes to sleep in the middle of a song, and a list waits for it**: the `stems` helper keeps the computer awake while it works (use the one in this version's installer package). If the computer is away all the same, the songs of a Stems Manager list wait for it and go on where they stopped, and the Web Console says what they wait for. Choose **On Deck** and the deck makes the rest itself at once.
- **The Stems Manager shows how far it is**: how many songs are made, how many are left and about how long that takes. While it still looks for the songs, it says that, too.
- **`SHIFT` + tap on the small waveform moves a playing deck, too**: `Profile → Safety → Needle Lock` still protects you from a tap by mistake; with `SHIFT` held, the tap counts.
- **Waiting edits are written first**: cues, grids, tags and a Traktor import that you changed while a drive was away are the first thing written when it comes in, they no longer wait for ever. **Library** in the Web Console shows for each drive what waits and why, and lets you discard it. The Traktor import names the songs it leaves out, with the reason.

### 5.4.0.5 r4

Small repairs after r3. Decks that already show 5.4.0.5 update in `Settings → About / Update → Update`, too. The version and the file names still read 5.4.0.5; your music, library and settings are kept. The changes of r4 were tested with the real Engine software on our test bench, not on a real unit yet.

<!-- NEW-IN-5.4.0.5-r4: written by one list for the guide and the READMEs -->
- **LOAD pressed twice (Instant Double): one sound, without SYNC too**: with SYNC off, the second deck began one sample (0.02 milliseconds) behind, in the official 5.0.4, 5.3.0 and 5.4.0 alike. The beats were together, but the highs of the two together were thinner. Now it begins on the very same sample, also out of a loop, in slip and after a beat jump, with Key Lock on and off.
- **A song played from its very first moment no longer ticks**: with Key Lock on and the tempo changed, the official software leaves out or repeats a single sample a few times in the first ten seconds, a faint tick.
- **`Only this part`: a second part comes back gradually**: in Stems EQ Mode with **Only this part**, a second knob only just past 12 o'clock brought its part back at full level. Now it comes back by how far you turn the knob; at the far right both parts are equally loud.
- **A song with Stems no longer keeps the EQ of the song before it**: in Stems EQ Mode, if you had cut the highs of a song without Stems, the next song with Stems came in without its highs, and no knob could bring them back. Now its EQ goes to the middle when it is loaded. A turntable on that channel (LINE) keeps its EQ.
- **`Stems List` off now clears the rekordbox folders, too**: the switch is in `Profile → Library`. Until now it only took Engine's own Stems row away; ours stayed at the top of the rekordbox folders.
- **Automix on the PRIME GO: the community Mod `Automix DJ`** by LoxlC. It mixes from song to song, in sync or as a plain crossfade, and finds the place by itself or takes your own hot cues. Get it in the [Mod Hub](https://enginexdj.com/#mods) and install it under **Mods** in the Web Console.

### 5.4.0.5 r3

Mostly about the sound. Decks that already show 5.4.0.5 update in `Settings → About / Update → Update`, too. The version and the file names still read 5.4.0.5; your music, library and settings are kept. Update linked players together. The changes of r3 were tested with the real Engine software on our test bench, not on a real unit yet.

<!-- NEW-IN-5.4.0.5-r3: written by one list for the guide and the READMEs -->
- **The same song on two synced decks no longer sounds like a flanger**: the beats were together, but the treble came and went. The causes are all in the official software, above all these two: SYNC stopped correcting as soon as the second deck was within about 5 samples (0.1 ms), and with Key Lock on each deck cut the song at different places. Now SYNC holds both decks on the same sample, and Key Lock cuts at the same places, after SYNC, a hot cue or a beat jump alike. On our test bench the two together are exactly twice one deck, from bass to treble. The Key Lock part needs `Track Sound` on `Clean`, the default. Two linked players each have a clock of their own, so a small difference stays between them.
- **Songs stay clean when you change the tempo**: an old fault of the official software (we measured it in 5.0.4, 5.3.0 and 5.4.0), repaired on all 16 models. With Key Lock off every high note had a false tone only 14 dB below it and lost some level; on SC5000 and SC6000 that happened to 44.1 kHz songs even at 0 %. With Key Lock on, high notes fluttered at every tempo but 0 %. Now the false tones are more than 90 dB down and the treble is complete; beats and attacks stay exactly where they were.
- **`Track Sound`: compare for yourself**: `Profile → Playback → Track Sound`, or **Deck → Sound** in the Web Console. `Clean` is on by default, `Stock` is the official sound, and the change counts at once, also while a song plays. If a unit ever has too much to do, it goes back to the lighter official way by itself until the next song is loaded.
- **Linked players: a new song shows its real waveform at once**: until now the shadow of a song that nobody had analysed said "Waiting for source analysis" for 15 to 30 seconds, or showed a drawing that looked different. Now it has the waveform that the source's own Engine draws, two to four seconds after the load, and it stays that picture. Both players need r3.
- **Recalculating many songs no longer costs the old Stems**: until now the deck deleted the old Stems of all chosen songs within a few minutes, but made the new ones one after the other, for hours. A deck that was switched off in between had lost the Stems of every song still waiting. Now a song keeps its old Stems until its turn comes, and gets them back if the new ones fail or the deck goes off.
- **The Stems Manager finds the songs without Stems**: choose `Without Stems` in its source filter, check some or all of them, and tap `Make Stems`. The deck makes them one after the other, and the Web Console says of each song how it ended.
- **Stems made on the deck survive "Export Stems"**: when Engine DJ on the computer syncs a drive with **Export Stems** on, it deletes all Stems it has not made itself. With **Deck → Stems → Keep new Stems in → EngineX folder** in the Web Console, the Stems that the deck, your computer or your server make go into a folder of our own on the drive, out of that sync's reach. The deck plays them as usual. It is off by default, because decks without this version cannot play them. Stems made earlier stay where they are. We could only imitate that sync on our test bench, so please keep a copy of the drive before the first real one.
- **Better Stems for a whole library**: choose **Better quality available** in **Library → Stems Manager**, check all tracks shown with one tap, and recalculate them.

### 5.4.0.5 r2

Decks that already show 5.4.0.5 update in `Settings → About / Update → Update`, too. The version and the file names still read 5.4.0.5; your music, library and settings are kept. Update linked players together. The changes of r2 were tested with the real Engine software on our test bench; the new start has also run on a real SC LIVE 4.

<!-- NEW-IN-5.4.0.5-r2: written by one list for the guide and the READMEs -->
- **Synced decks stay exactly together**: an old bug of the official software (all versions we tested from 5.0.3 to 5.4.0 have it), repaired on all 16 models. After a beat jump, a hot cue or a loop on the leading deck the synced deck, also on a linked player, played about 10 milliseconds late, which sounds hollow, until SYNC was pressed again; a plain press of SYNC did it about one time in fifteen. Now it lands within half a millisecond. Measured with the real software of five models on a test bench, not heard on a real unit yet.
- **The loudest hits stay in the large waveform**: from the second load on the official 5.4.0 could leave them out, so one song looked different on two linked players. Now both draw the same picture.
- **A new Web Console**: five areas, Music, Library, Deck, Live and Mods, and the first screen says how things stand in each. The magnifier on the first screen finds a setting by its name (**Find a setting**). The Traktor import and the track analysis are under **Library**, SSH and the private network under **Live**, and the logs, EngineX features and **Revert to Stock** behind the **?** at the top. The address and the access code stay the same.
- **On the newer units the film plays while the unit loads**: on SC LIVE 2, SC LIVE 4, PRIME 4+, PRIME GO+, Mixstream Pro+, Mixstream Pro GO, PRIME 4 G2 and SYSTEM ONE our picture is there as soon as EngineX gets control, and the film ends when the unit is ready. It used to come after the loading and made the wait longer. EngineX also takes over at once instead of waiting two to four seconds for the official software to close, and the first tap on the decks works. On a real SC LIVE 4, from the power button: our picture came after 36.5 seconds and the unit was ready after 41; now it is 14.5 and 34 (film switched off).
- **SC5000, SC6000, PRIME 4, PRIME 2, PRIME GO and Mixstream Pro** show a short piece of the film that stays no longer than the official start picture. A touch ends it.
- **The decks are ready sooner**: about five seconds on PRIME 4, PRIME 4+, PRIME 2, PRIME GO and PRIME GO+, because the start no longer stands still for the recorder's sound input. On every model each waveform is built once, and what nobody sees yet is built in the first seconds after the start.
- **DVS: BPM and % follow your record**: while a control record drives a deck, the numbers show what you hear, the song's tempo at the speed of the record. Until now they stayed at the deck's own pitch fader. The beats in the waveform stand as far apart as they sound. `SYNC` still goes by that fader, so match the record by hand.
- **DVS: the waveforms no longer stop every few seconds**: while a deck used DVS, every waveform stood still for a moment every few seconds, although the sound went on.
- **DVS: `Track start`**: the first seconds of a control vinyl are the start of the track. Put the needle down anywhere in them and the track goes to its beginning, with room to scrub the first beat. 0 to 30 seconds for each deck, usually 10; 0 is how 5.4.0.5 did it. Further in, the track is that many seconds behind the record. Control CDs stay as they were.
- **DVS: steadier under the hand**: a record held or rocked slowly at the cue no longer makes the deck stop or jump, a needle that skips a groove moves the track by just that much, brushing the unit's own platter no longer lets go of the record, and on PRIME 4 and PRIME 4+ the level comes up over four seconds when you switch DVS off instead of doubling at once.
- **USB drives and SD cards are there at once again**: since 5.4.0.3 r5 every drive took ten seconds longer, because the unit asked whether to use it read-only, and on every model except SYSTEM ONE the question was outside the screen. A drive now goes in at once. If you want to be asked, choose `Profile → Library → Read-only media → Ask when inserted` once more: the question is at the top of the screen, and the unit remembers your answer for each drive, also when it is already in at power-on.
- **`Track Gain on Load` works for streamed tracks**: we had said it did, and it did not. Tracks of Deezer, SoundCloud and the other EngineX services are measured while their small waveform is drawn: the value flashes, then it stands. Tracks of your own TIDAL login take the level TIDAL sends with them. A deck that already plays keeps its level; the next load has the gain.
- **SC LIVE 4: each microphone has its own Mic FX**: `Settings → Mic / Aux → Mic 2 FX`, or in the Web Console. It is `Same as Mic 1` until you choose `Off`, `Reverb` or `Echo` with an amount of its own: the singer has reverb, the presenter stays dry.
- **Older rekordbox sticks show a steady tempo again**: since 5.4.0.4 a steady track of 128.00 showed 127.93 and 128.21 in turn, and that was our fault. Tracks you had loaded with 5.4.0.4 or 5.4.0.5 keep the old number until you export them from rekordbox again. Cues, loops and rekordbox's own files stay as they are. New cues also reach rekordbox again on tracks you had worked on with 5.4.0.3 or older.
- **A song you have just analysed keeps its key**: after an analysis the key could be missing in every list, and the unit analysed the song again. The official Engine 5.4.0 does that too.
- **Streaming lists are there after a restart**: your lists of SoundCloud, Beatport, NetEase and Apple Music are kept on the deck for a day, and the deck now finds them again after a restart, also where the Wi-Fi is bad. Only the login that fetched them sees them.
- **WebDAV shows folders inside folders**: music kept as Genre / Artist / Song has a list for every folder with songs, and a search finds songs in folders you have never opened. A song you load goes first.
- **The Stems Manager works on every drive**: **Delete** and **Recalculate** no longer need the drive's songs to have been on the deck's screen first. Left-over Stems files that no song in a library uses can be deleted too; when the page is not sure, the file stays and it says why.
- **Mods can add their own tiles to the Control Center**: they come after ours, and a Mod no longer has to replace the whole page for it, so several Mods work side by side. A tile that cannot be loaded is left out, and the rest of the page stays as it is.
- **The XDJ-AZ theme 3.1.3** (PRIME 4, PRIME 4+, PRIME 4 G2) is in the unit's own list of Mods. Please update 3.1.0 to 3.1.2: their older Offline Library page loads over a deck that is playing.
- **Linked players have less to do**: drawing the other player's decks takes about half the work at rest and a good third less while a deck plays. And a track that was never analysed no longer leaves its lane empty on the other player.
- **Stems on the EQ knobs: keep one part, fade the rest.** With **Stems EQ Mode** on, a knob past 12 o'clock only made its part louder. Now the Web Console has a choice, **Deck → Stems → Stems EQ past 12 o'clock → Only this part**: the part stays as loud as it is and the others fade the further you turn, until only this part is left; turn a second knob right and its part comes back by how far you turn it. **Louder** is still the default.
- **Headphone Gain on more models**: the official software of PRIME 4 and PRIME 4+ can make the headphones up to 10 dB louder or quieter. Now SC LIVE 2 and 4, PRIME 2, PRIME GO, PRIME GO+, the Mixstreams, PRIME 4 G2 and SYSTEM ONE have it too: **Settings → Mixer → Headphone Gain**, or **Deck → Sound** in the Web Console. Above 0 dB a limiter holds loud passages. Start low.
- **PRIME GO, PRIME GO+ and the Mixstreams: the track name has the whole line while a deck plays.** The previous / next arrows beside it step aside and come back when the deck stops. The Web Console takes them away for good: **Deck → Screen and language → Previous / next arrows beside the track name**.
- **TIDAL stays signed in on second-generation units** also when TIDAL is busy at the moment the unit takes over Engine's sign-in. Until now that could end in a sign-out after a restart.
- **Settings Copy sends only settings the first unit really uses**: an old value that a PRIME 4 G2 does not even show could switch on `Fader Echo` on a PRIME 4. And the notice of a streaming source that failed is in the deck's language.

### 5.4.0.5

New functions and fixes, and everything that came with 5.4.0.4 r2 to r5. Decks on 5.4.0.4 or older update in `Settings → About / Update → Update`; music, library and settings are kept.

<!-- NEW-IN-5.4.0.5: add one "- **...**: ..." line per new fix directly below this comment, in all three READMEs -->
- **DVS works on PRIME 4 G2 and SYSTEM ONE**: PRIME 4 G2 takes two turntables, on CH3 and CH4, SYSTEM ONE takes one, on AUX (two since r8). Until now DVS listened to the microphone inputs on these two, so it could not work. Not yet tried on a real unit.
- **DVS on CH3 of PRIME 4 and PRIME 4+ has far fewer limits**: a deck that follows a record goes on when you switch DVS on or off for another deck, and `Auto-Gain` can stay on. **ZONE** works too: while it is on, DVS uses CH4 only. While a deck other than Deck 4 uses DVS, the decks still play 6 dB quieter (10 dB since 5.4.0.6).
- **DVS only where it can work**: the setting is gone on PRIME GO, PRIME GO+, PRIME 2, SC LIVE 2 and the Mixstreams. No turntable signal reaches their software by itself, and on PRIME GO, PRIME GO+ and PRIME 2 a switched-on DVS silenced recordings and the live stream. We had said it works there, and that was wrong. A setting that is still on is ignored. SC LIVE 4 and SYSTEM ONE offer it for Deck 1 only (since r8 for Deck 2, too).
- **48 kHz straight out on SC5000 and SC6000**: `Profile → Playback → Output Resampler` has a third choice, `48 kHz Direct`. Engine works at 48 kHz inside, and with this choice nothing is converted on the way to the outputs. It is off by default and restarts Engine. On a real SC5000M a recorder locks to the digital output at 48 kHz without a glitch. If the sound is missing, slow or noisy, choose `5.4 Sinc` again.
- **Echo on the EQ knobs**: with `Profile → Playback → Stems EQ Mode` and `Stems FX Pads` both on, an EQ knob turned down quickly takes its part out and leaves its echo on the beat, as the pads do: high for the vocals, mid for melody and bass, low for the drums. A slow turn is a plain fade. Turn it up and the part is back at once (32-bit models with a mixer).
- **Stems pads in time on PRIME 4 G2 and SYSTEM ONE too**: when Stems loaded slowly from a stick or card, a pad could go dark while its part was still heard. r5 fixed this on the other models.
- **`Stems EQ Mode`**: the three EQ knobs work on the Stems after every load; now and then they stayed a normal EQ until the next song.
- **SoundCloud, Beatport and Spotify stay signed in**: when you left a list or loaded another track on a slow line at the moment the sign-in was being renewed, the sign-in was lost and you had to pair again.
- **TIDAL stays signed in** when its login server is busy for a moment. Until now every TIDAL list failed until you signed out and in again.
- **A track goes on loading after a moment without Wi-Fi**: SoundCloud, Beatport, NetEase and your own server wait up to seven seconds for the network and go on where they were, instead of failing.
- **Your own server over WebDAV**: the invisible files a Mac leaves beside your songs, and the server's own folders, no longer show up as songs and playlists.
- **A failed search says so**: when a streaming service is too slow or busy, the search shows `Search failed` and asks you to try again, instead of an empty list as if the song did not exist.
- **A tap in the Offline Library no longer replaces the playing song**: with `Profile → Safety → Lock Playing Deck` on, the buttons `D1` to `D4` leave a playing deck alone and show the hint of the official software. Until now they ignored the lock, and the music stopped. A tap on a song's row takes the first deck that is not playing.
- **Streaming lists**: songs of SoundCloud, Spotify and the other services show their own mark, tempo and key in the list again (missing since Engine 5.4.0), and lists such as your liked songs have their name in your language.
- **Hot cue changes reach every rekordbox track**: on tracks with a loop or cue that ends a moment past the end of the song, later hot cue changes made on the deck were not written back to the stick.
- **Long cue comments** (in Korean or Chinese, for example) are no longer cut in rekordbox when you change another cue of the track on the deck.
- **A full rekordbox stick** no longer collects hidden copies when your changes cannot be saved to it.
- **Apple Lossless on rekordbox sticks**: ALAC (.m4a) tracks show rekordbox's own waveform too. Until now the deck calculated it anew at every load.
- **Loading a song that is analysed again**: its small waveform is no longer drawn anew about a thousand times during the load.
- **Smoother lists under your finger**: while you flick through a list on the touch screen, background work on the drive waits, as it already did for the knob.
- **Less work for the screen** while decks play and while you move the pitch fader.
- **Songs you have just loaded are analysed as fast as on the official software**: until now every analysis ran in the background, and on a busy deck a song took twice as long. The song a deck waits for comes first now.
- **Linked players keep a streamed track loaded** when you set or delete a hot cue on it; until now the other player loaded it again and drew its waveform anew each time.
- **TIDAL tracks on linked players**: a track of your own TIDAL account now shows on the other player too, with title, small waveform, beats and position. Since Engine 5.4.0 that deck stayed empty.
- **Pad mode buttons on PRIME 4 G2 and SYSTEM ONE** reach their second mode again (saved loops, filter roll) after you have given one of the buttons another job.
- **PRIME 4 G2 and SYSTEM ONE**: Fader FX is off after a start, as in the official software, instead of armed with the button dark; and the pad displays of SYSTEM ONE read `x1/2` and `x2` in the Beat Jump mode instead of `?1/2` and `?2`.
- **Beat Jump pads**: the lit pad mode button brings you back from Beat Jump to its own mode, not on to its second one.
- **`Swap Loop / Beat Jump` and `Pitch Bend → Beat Jump`** work at once after you switch them, not up to ten seconds later.
- **`FX Off on Track Load`** is no longer offered on PRIME 4, PRIME 4+ and PRIME 4 G2, where it could not do anything (their two effect units are shared by all channels).
- **`Track Gain on Load` with big libraries**: a load no longer searches through the whole library on the drive.
- **The start-up film can be switched off**: Web Console → **Deck → Screen and language → Start-up film**. Off, the deck shows the still start picture and goes on as soon as Engine is ready. It is on by default and counts from the next start.
- **Live stream on SC LIVE 2 and the Mixstreams**: while somebody spoke into the microphone, listeners heard the voice without the music. Now they hear both.
- **rekordbox drives under `Always read-only`**: hot cue comments can be saved (they are kept on the deck), and Mac (APFS) drives now show their tracks, cues and waveforms. The drive itself is never written.
- **Two small faults of the original Engine fixed**: a list sorted by Comment gives the comment the room it needs, and on second-generation models a button A / B / C with a drive on it no longer stays on the Prepare list.
- **Wi-Fi Music Drop**: switching the deck off or restarting it while a file is still uploading no longer leaves a hidden, half-written file on the drive.

Included from 5.4.0.4 r2 to r5:

- **Folders open much faster**: in our tests a folder of 632 tracks needs 5 seconds the first time after a start; the official version needs 56.
- **No more restart when you switch USB drives**, also after a filter in Search or when a drive is pulled while its folder is open.
- **rekordbox sticks come as you made them**: waveforms, grid, cues and hot cues are there with the first load and nothing is analysed again, also on linked players and from write-protected cards.
- **rekordbox 7.3 on Windows over Pro DJ Link** loads tracks instead of showing "Track download failed".
- **Linked players follow without delay**, also in loops, scratches and reverse. Update linked players together.
- **DVS follows the record**: every timecode record is recognised, the input is found by itself, and PRIME 4 and PRIME 4+ take two turntables.
- **Stems for streaming tracks**: TIDAL (your own login), SoundCloud, Apple Music and Amazon Music, and the list shows which tracks already have them. Protected streams are left alone.
- **PX effects work again**: they are audible on SC LIVE 4 and follow the Beats, Feedback and Frequency knobs.
- **Traktor import**: hot cues, loops, grid and key that Traktor saved inside your MP3 files (off by default, in the Web Console under **Library**).
- **New, off by default**: `Settings → Mixer → Output EQ` on all-in-ones, `Settings → Mic / Aux → Mic FX` on SC LIVE 4 / SC LIVE 2, and `Profile → Playback → Stems FX Pads` on the 32-bit models.

</details>

<details>
<summary><b>Earlier versions: 5.4.0.4 and 5.4.0.3</b></summary>

### 5.4.0.4 r5

Decks already on any 5.4.0.4 update in `Settings → About / Update → Update`; the version still reads 5.4.0.4, and music, library and settings are kept.

- **Folders open much faster**: the first opening of a folder after a start took up to a minute, longer still in the official version; in our tests 632 tracks now need 5 seconds instead of 33.
- **DVS recognises every timecode record**, however you begin and after a change of record; r4 took first-generation Traktor records for second-generation ones and the deck stood still.
- **DVS on PRIME 4 / PRIME 4+ takes two turntables, on CH3 and CH4**; until now only CH4 worked. While a deck other than Deck 4 has DVS on, the decks play 6 dB quieter (10 dB since 5.4.0.6).
- **The Traktor import reads real files**: hot cues, loops and grids that Traktor stored in your MP3 files are imported instead of being skipped.
- **The browser stays where you are** after a start on second-generation models that are signed in to a streaming service.
- **PRIME 4 / PRIME 4+**: a channel's level meter no longer keeps its last lights when you switch the channel from LINE back to USB.
- **Streaming tracks show their Stems** in the list, with what made them and the right title; a Stems pad takes its part out in time when they load slowly (not yet on PRIME 4 G2 and SYSTEM ONE).
- **A Mac as the Stems computer** downloads its models also with Python from python.org.

### 5.4.0.4 r4

Decks already on any 5.4.0.4 update in `Settings → About / Update → Update`; the version still reads 5.4.0.4, and music, library and settings are kept. Update linked players together.

- **No more restart when you switch USB drives**: Engine could restart after a filter in Search, or when a drive was ejected or pulled while its folder was open (since 5.4.0.3 r5). Fixed with every similar fault we found; the library lists work exactly as in the official version again.
- **rekordbox sticks are never analysed again**: waveforms, grid, cues and loops come from the stick with the first load, also on linked players and from write-protected cards; faults that could remove cues from a stick are fixed.
- **Linked players follow without delay**, also in loops, scratches and reverse; tracks appear there sooner.
- **Stems on official streaming rows**: TIDAL (your own login), SoundCloud, Apple Music and Amazon Music, with any `Stems Processing` choice; protected streams are left alone.
- **Settings are tap buttons again**; where `- / +` is left, `+` always means more.
- **New, off by default**: `Settings → Mixer → Output EQ` on all-in-ones, `Settings → Mic / Aux → Mic FX` on SC LIVE 4 / SC LIVE 2, and `Profile → Playback → Stems FX Pads` on the 32-bit models.
- **Effects and DVS**: Beats, Feedback and Frequency change every PX effect again, Space (PX) is audible; DVS decks follow the record directly and find their input by themselves.
- **More**: faster lists, about 100 MB more free memory, `Profile → Library → Analyze Playlist` is off by default and uses Engine's own analysis, Track Info opens the keyboard again, a touch skips the opening film, and theme Mods no longer hang the deck.

### 5.4.0.4 r3

Decks already on 5.4.0.4 or 5.4.0.4 r2 update in `Settings → About / Update → Update`; the version still reads 5.4.0.4, and music, library and settings are kept.

- **PX effects are audible again** on SC LIVE 4 and the other boards that share one FX unit (in r2 they were nearly silent).
- **rekordbox 7.3 on Windows over Pro DJ Link**: tracks load instead of "Track download failed"; the **rekordbox music folder** field takes several folders separated by `;`.
- **Stems**: on **Official (Engine)**, the swipe-left **Stems** on stock streaming rows (SoundCloud for Go+, Apple Music, Amazon Music) and real TIDAL rows runs Engine's own Stems again; Web Console **Deck → Stems → Stems quality** adds **High** (`htdemucs_ft`) for a LAN Computer or Server that has it.
- **FX lists**: all 10 Touch FX on Mixstream Pro / Pro+ / Pro Go; hide the Beat FX you never use in Web Console **Deck → Effects → Beat FX in the effects list**.
- **Library**: Track Gain readings are also kept on the library's USB drive or SD card; Web Console **Library → Import Traktor or Serato cues from MP3 files** imports the hot cues, loops, grid and key Traktor saved inside MP3 files (off by default).
- **More**: the screen rests while the deck view is covered and still, **Deck language** in the Web Console switches without restarting Engine (except in `Ultra`), and the installer asks again after a blank stock-version answer.

### 5.4.0.4 r2

Decks already on 5.4.0.4 update in `Settings → About / Update → Update`; the version still reads 5.4.0.4, and music, library and settings are kept.

- **rekordbox hot cues are back**: tracks from a freshly plugged rekordbox stick load with their hot cues again, and the overview waveform comes from the stick's rekordbox data again (fixes a 5.4.0.4 regression).
- **Access code and QR code hidden**: `Settings → About / Update` shows the console access code and QR code only after a tap on **Tap to show**; they hide again on a second tap, when you leave the page, when the screen saver starts, or after a minute.
- **SSH password on first-gen decks**: set a root password (only its hash is kept) or add a public key in the Web Console under **Live → SSH access**; **Remove password** takes it away. A fresh install keeps SSH off until you add one.
- **Big folders list at once again**, on decks signed in to no EngineX streaming service.
- **4-deck view, deck header and screen saver**: stock text sizes for the 4-deck title and artist, no cut-off header text at `UI Scale` above 100 %, and the stock screen saver dims the whole screen.
- **EQ/Stems badges are optional**: off by default; turn them on in `Profile → Playback → Show EQ/Stems Mode Badges`.
- **A LINE switch keeps the deck's track** on PRIME 4 / PRIME 4+ (and `Line In` on SC LIVE 4 / PRIME 4 G2); **DVS on the all-in-ones** takes the right input, and the Web Console shows it and its level.
- **PX effects on SC LIVE 4** play the selected effect, and a held Beat FX `Reverb` no longer crackles.
- **More**: the opening film plays in full (touch the screen to skip, works since r4), the deck language changes at once, the Web Console says when a setting applies in safe mode or on full storage, crash logs are kept, and Factory Reset on second-gen decks matches the stock reset.

### 5.4.0.4

- **Tap waveform to preview**: turn on `Profile → Library → Tap waveform to preview` (off by default), then tap a track's waveform in any list to hear it from that point, even when the row is not selected.
- **SoundSwitch quick access**: turn on `Settings → Services → SoundSwitch Quick Access` (off by default) for a lighting button next to the clock while Lighting is on; one tap opens SoundSwitch.
- **Performance Mode asks first**: `Club`, `Minimal` and `Ultra` now show what they pause before switching (deck and Web Console), and paused features say why; `Layer A Output` / `Layer B Output` use the `- / +` stepper on players.
- **rekordbox grids & B2B sticks**: rekordbox Dynamic grids no longer make the BPM change on almost every beat, and constant-tempo grids load as one straight grid you can shift; while a freshly plugged rekordbox stick is being prepared, only that stick waits and the other drives and streaming stay usable.
- **rekordbox playlists added after a re-export appear again**: a playlist you add in rekordbox (at the top level or inside a folder) and re-export now shows up on the deck in its original folders, instead of the old tree coming back as duplicate `Folder (rekordbox)` branches (fixes a 5.4.0.3 r5 regression).
- **Track title and artist are back in the deck header**: fixes the 5.4.0.3 r5 bug that left only time, key and BPM in the header, often seen after changing `UI Scale` (fix by `@sklempert`).
- **DVS decks without timecode leave the platter to you**: with a `DVS Deck` row on and no timecode coming in, the platter scratches and lets go as on stock again, and the MIXSTREAM PRO level meters follow their own decks (fixes a 5.4.0.3 r5 bug on all-in-ones).
- **New startup animation**: a short film plays while the deck starts, ending on the EngineX logo.
- **Color FX takes over at once**: on every mixer model the chosen Color FX starts the moment the knob leaves the centre, with no stock filter cutting in first; per-button rows now read `Filter Button`, `Echo Button` and so on.
- **FX LED and pad brightness on SC LIVE**: `FX Off on Track Load` now switches the effect off exactly like the FX button, so the LED stops flashing (SC LIVE 4, SC LIVE 2, PRIME GO); on SC LIVE 4 every `Pad LED Brightness` step is visibly different.
- **Beatport after a cold start & fuller logs (PRIME 4 G2, SYSTEM ONE)**: Beatport and the other EngineX services stay signed in when the deck starts with the network already up, and **Download logs** in the Web Console now keeps the whole session plus the previous one.
- **Second-gen updates need less space**: on-screen updates keep unchanged files instead of copying them, and the PC installer sizes its USB transfer image to the update, so it can no longer run out of room on PRIME 4 G2 and SYSTEM ONE.

### 5.4.0.3 r5 (beta of 5.4.0.4)

- **Performance Mode (`Settings → Device → Performance Mode`)**: built-in `Standard`, `Club`, `Minimal`, and `Ultra` modes (replacing the Minimal Club Mode Mod) alongside faster default browsing on Gen-1 decks.
- **Instant Stems on every deck & Track Gain on Load**: turn on `Settings → Services → Instant Stems` (and Web Console) with multi-deck buffer sizing across all 16 models; balance loudness on load via `Profile → Playback → Track Gain on Load` and `Analyze loudness`.
- **On-deck Read-only media, AZ04 APFS & Load Profile Prompt**: `Profile → Library → Read-only media` (`Ask when inserted` with a 10 s insert popup, `Always read-only`, `Always normal`), `Profile → Library → APFS drives (read-only, experimental)` on `PRIME 4 G2` / `SYSTEM ONE`, and `Settings → Device → Load Profile Prompt` (`Ask Every Time`, `Always Yes`, `Always No`).
- **DVS timecode, player audio & jog tuning**: `Profile → Playback → DVS Deck 1–4` on PRIME 4, PRIME 4+, PRIME 4 G2, SC LIVE 4 and SYSTEM ONE; `Profile → Playback → Layer A Output` / `Layer B Output` (`Line 1.228 V`, `Line 0.316 V`), `Output Resampler` (`5.4 Sinc` / `5.3 Cubic`), and `Settings → Device → Jog Nudge Curve` / `Jog Max Bend` on players; `Profile → Playback → Reverb Off Tail` and wired PX Beat FX knobs on 32-bit consoles; smoother `±8%` pitch-fader steps.
- **Hot Cue comments, 5% steppers, SoundCloud Go+ & live tracklist**: edit **Hot Cue Comments** (`Hot Cue 1`–`8`) directly in **Track Info**; 5% `- / +` steppers for Sampler and Bluetooth volume in **Control Center**; stock Engine `SoundCloud` restored for Go+ beside `SoundCloud (EngineX)`; `Settings → Services → Auto Tracklist on Record` (plus shared set tracklist on linked players); RGB → 3-Band overview fix, SC LIVE 4 FX LED alignment, and `LC6000` Deck 3/4 on `PRIME 4 G2`.
- **New official Mods**: **Dual OS Switch** (`dual-os-switch`), **Russian Keyboard** & **Hebrew Keyboard** (`Settings → Device → Keyboard Layout`), and opt-in **Akai LPD8** control (`rmx-lpd8`).

### 5.4.0.3

- **Faster startup & safe slow-USB recording**: quicker boot and smooth stop, eject, and power-off when recording to slower USB drives.
- **Optional BeatGridX analyzer**: choose `Engine` (default) or `BeatGridX` under `Profile → Library → Analysis Engine`, plus batch `Analyze` for folders and playlists.
- **Stems Manager & on-deck actions**: manage all `.stems` files in the Web Console, or swipe left to re-analyze and right to delete Stems in the on-deck Stems list.
- **17 Color FX styles & Mixstream Reverb**: choose from 17 Pioneer-style Color FX under `Profile → Playback → Global Color FX Style`, assign per Sweep FX button, and use `Reverb` on Mixstream Pro models.
- **Read-only USB & Mac APFS**: protect borrowed sticks in Web Console (**Deck → Drives and library → Read-only media**) or per rekordbox drive with an empty `ENGINEX-RB-OFF` folder beside `PIONEER` (an on-deck setting and insert prompt arrive in 5.4.0.3 r5); 32-bit Gen-2 decks now read Mac `APFS` drives too.
- **More controls & streaming**: `Hide Roll Triplets`, enforced `Sync Guard Tolerance`, OneDrive / Google Drive / Deezer Family support, portrait layout fit on `SYSTEM ONE`, and `LC6000` over a USB hub.

---

</details>

Full changelog and release assets: [GitHub Releases](https://github.com/Cd1s/EngineX-OS/releases)

<!-- intro:begin install -->
<a id="install"></a>

## Install in three steps

### PRIME 4+ edition · JC11S only

**[Download the signed PRIME 4+ release](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest)** · [简体中文](./PRIME4PLUS.zh-CN.md) · [English](./README.en.md) · [Report an issue with this edition](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/issues)

Not for PRIME 4 or PRIME 4 G2. Download the installer and firmware from the same PRIME 4+ release, not the upstream catalog. Back up your music, library and settings first: initial installation may erase internal storage.

<details><summary>Upstream instructions and downloads (not the PRIME 4+ edition)</summary>

1. **Download the file for your model.** One `*-Update.img` per model; keep its name. A stock second-generation unit also needs the EngineX Desktop Installer: it opens a guided GUI, finds the deck and shows progress, with no command line needed.
2. **Put it on the unit.** First generation: copy it to a USB stick and open `Settings → About / Update → Firmware Update Mode → Options → USB/SD`. Second generation: update it to the official Engine OS 5.4.0 first, take out USB sticks and SD cards, connect it to a computer and run the installer, which unlocks it and writes the file. The first unlock erases the internal storage, so back it up.
3. **Update on the screen from then on.** Connect the unit to the network and tap `Settings → About / Update → Update`. Music, library and settings are kept.
<!-- intro:end install -->

### Downloads

#### 1. Desktop Installer (required once on stock Gen-2 decks)

- [Windows 10/11 x64](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/EngineX-Installer-5.4.0.6-windows-amd64.zip)
- [macOS Apple Silicon](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/EngineX-Installer-5.4.0.6-macos-arm64.zip)
- [macOS Intel](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/EngineX-Installer-5.4.0.6-macos-amd64.zip)
- [Linux x86_64](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/EngineX-Installer-5.4.0.6-linux-amd64.tar.gz)

Update stock Gen-2 decks to official Engine OS `5.4.0+` first, unplug USB/SD drives, and back up internal music (first-time USB unlock erases internal storage). Unzip and double-click `Install-EngineX.bat` / `EngineX-Installer-GUI.bat` / `.command`, or `./install-enginex.sh` / `./enginex-installer-gui.sh`, for the guided graphical installer: it finds the deck over USB or Wi-Fi/LAN and needs no command line. Use `--cli` for terminal mode. On `PRIME 4 G2` and `SYSTEM ONE`, power off and back on when writing finishes.

#### 2. First-Generation Models — Direct USB Stick (`*-Update.img`)

Copy the matching file unrenamed to the root of a FAT32/exFAT USB stick and open **Settings → About / Update → Firmware Update Mode → Options → USB/SD**:

- **Denon DJ SC5000 Prime**: [`SC5000-5.4.0.6-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/SC5000-5.4.0.6-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img)
- **Denon DJ SC5000M Prime**: [`SC5000M-5.4.0.6-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/SC5000M-5.4.0.6-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img)
- **Denon DJ SC6000 Prime**: [`SC6000-5.4.0.6-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/SC6000-5.4.0.6-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img)
- **Denon DJ SC6000M Prime**: [`SC6000M-5.4.0.6-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/SC6000M-5.4.0.6-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img)
- **Denon DJ PRIME 4**: [`PRIME4-5.4.0.6-EngineX-OS-Denon-PRIME-4-JC11-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/PRIME4-5.4.0.6-EngineX-OS-Denon-PRIME-4-JC11-Update.img)
- **Denon DJ PRIME 2**: [`PRIME2-5.4.0.6-EngineX-OS-Denon-PRIME-2-JC16-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/PRIME2-5.4.0.6-EngineX-OS-Denon-PRIME-2-JC16-Update.img)
- **Denon DJ PRIME GO**: [`PRIMEGO-5.4.0.6-EngineX-OS-Denon-PRIME-GO-JP11-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/PRIMEGO-5.4.0.6-EngineX-OS-Denon-PRIME-GO-JP11-Update.img)
- **Numark Mixstream Pro**: [`MIXSTREAMPRO-5.4.0.6-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/MIXSTREAMPRO-5.4.0.6-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img)

#### 3. Second-Generation Models — USB Stick or On-Screen Update (`*-Update.img`)

Once unlocked with `EngineX-Installer`, update from a USB stick below or tap **Settings → About / Update → Update** on the deck:

- **Denon DJ SC LIVE 4**: [`SCLIVE4-5.4.0.6-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/SCLIVE4-5.4.0.6-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img)
- **Denon DJ SC LIVE 2**: [`SCLIVE2-5.4.0.6-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/SCLIVE2-5.4.0.6-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img)
- **Denon DJ PRIME 4+**: [`PRIME4PLUS-5.4.0.6-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/PRIME4PLUS-5.4.0.6-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img)
- **Denon DJ PRIME GO+**: [`PRIMEGOPLUS-5.4.0.6-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/PRIMEGOPLUS-5.4.0.6-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img)
- **Numark Mixstream Pro+**: [`MIXSTREAMPROPLUS-5.4.0.6-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/MIXSTREAMPROPLUS-5.4.0.6-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img)
- **Numark Mixstream Pro Go**: [`MIXSTREAMPROGO-5.4.0.6-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/MIXSTREAMPROGO-5.4.0.6-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img)
- **Denon DJ PRIME 4 G2**: [`PRIME4G2-5.4.0.6-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/PRIME4G2-5.4.0.6-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img)
- **Rane SYSTEM ONE**: [`SYSTEMONE-5.4.0.6-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img`](https://github.com/Cd1s/EngineX-OS/releases/download/v5.4.0.6/SYSTEMONE-5.4.0.6-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img)

<!-- intro:begin support -->
</details>

### Going back to the official system

Second generation: click **Revert to Stock** in the Web Console; music and settings are kept. First generation: use the graphical installer's restore action or run `Restore-Official-Firmware` from the installer folder.

## Help and support

If something does not work, open an issue on GitHub with your model and version and the logs from the Web Console. For questions and small observations, every model has a thread of its own in Discussions: just write a comment. If EngineX is useful to you, you can support its development.

[Report a problem](https://github.com/Cd1s/EngineX-OS/issues) · [Talk about your model](https://github.com/Cd1s/EngineX-OS/discussions) · [Read the guide](https://enginexdj.com/?lang=e#faq)
<!-- intro:end support -->

<!-- intro:begin give -->
<a id="sponsor"></a>

<div align="center">

## Support EngineX

EngineX is free and open source. If you enjoy using it, you can support its development. Any amount helps.

Helping costs nothing, too: a star on GitHub makes it easier for other DJs to find EngineX.

<a href="https://enginexdj.com/?lang=e#support"><img src="./docs/assets/support/en/kofi.png" width="250" alt="Ko-fi: Support now"></a>
<a href="https://enginexdj.com/?lang=e#support/wechat"><img src="./docs/assets/support/en/wechat.png" width="250" alt="WeChat Pay: Scan with WeChat"></a>
<a href="https://app.binance.com/uni-qr/6gRTcGX9"><img src="./docs/assets/support/en/binance.png" width="250" alt="Binance Pay: ID 565380652"></a>

<sub>Binance Pay: ID 565380652 · Ko-fi takes cards and PayPal. Nothing is locked behind it: everyone gets the same EngineX.</sub>

</div>
<!-- intro:end give -->

<!-- intro:begin licence -->
<div align="center">
<sub>GPL-3.0-or-later. EngineX OS is an independent open-source project and is not affiliated with inMusic Brands, Denon DJ, Numark or Rane. This repository contains no official firmware.</sub>
</div>
<!-- intro:end licence -->

</details>
