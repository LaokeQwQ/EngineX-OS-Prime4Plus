<div align="center">

# EngineX OS — Denon DJ PRIME 4+ 专属定制版

<p>
  <a href="./README.md"><img src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-00e676?style=for-the-badge" alt="简体中文"></a>
  <a href="./README.en.md"><img src="https://img.shields.io/badge/English-30363d?style=for-the-badge" alt="English"></a>
</p>

<p>
  <a href="https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/actions/workflows/build-prime4plus.yml"><img src="https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/actions/workflows/build-prime4plus.yml/badge.svg" alt="Build PRIME 4+"></a>
  <img src="https://img.shields.io/badge/Target-Denon%20DJ%20PRIME%204%2B%20(JC11S)-00b0ff?style=flat-square" alt="Denon DJ PRIME 4+ (JC11S)">
  <img src="https://img.shields.io/badge/Base-Engine%20OS%205.4.0%20%2F%20EngineX%205.4.0.2-1f6feb?style=flat-square" alt="Engine OS 5.4.0">
  <a href="https://github.com/Cd1s/EngineX-OS"><img src="https://img.shields.io/badge/Upstream-Cd1s%2FEngineX--OS-2ea043?style=flat-square" alt="Upstream Cd1s/EngineX-OS"></a>
</p>

**[简体中文](./README.md)** · **[English](./README.en.md)**

**[实机预览](#showcase)** · **[专属特性](#features)** · **[问题修复](#fixes)** · **[安装与更新](#install)** · **[安全模式与恢复](#recovery)** · **[从源码构建](#build)** · **[致谢上游](#credits)**

</div>

---

> **项目说明与上游引用**  
> 本仓库是基于优秀开源项目 **[Cd1s/EngineX-OS](https://github.com/Cd1s/EngineX-OS)**（当前基于 EngineX OS `5.4.0.2` / 官方 Engine OS `5.4.0` 底座深度定制）维护的 **Denon DJ PRIME 4+（`inmusic,jc11s` / `PRIME4PLUS`）单机型专属分支**。  
> EngineX OS 原生核心能力（4 轨 Stems 分离、7 大流媒体与离线曲库、Rekordbox USB 即插直读与 Pro DJ Link、WebDAV/NAS、`:8080` Web 控制台、四语言界面、21 项实时音频保护等）的完整功能介绍与使用手册，请参阅原项目仓库 **[Cd1s/EngineX-OS](https://github.com/Cd1s/EngineX-OS)** 及官方文档 **[enginexdj.com](https://enginexdj.com)**。
>
> **⚠️ 仅适用于 Denon DJ PRIME 4+（JC11S，32-bit ARMv7 / RK3288）**：本分支已精简其他 15 款机型的专用逻辑与打包目标，请勿将本仓库产出的固件刷入非 PRIME 4+ 机型。

---

## PRIME 4+ 开发版 · 5.4.0.4

本分支同步 [Cd1s 的 v5.4.0.4](https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.4)，仅面向 JC11S。上面的版本徽标和下载说明对应已发布的稳定版。开发中的固件尚未发布。

- 在网页控制台顶部查看当前版本与可用更新。请在设备上的“设置 → 关于 / 更新”确认安装。更新来源或目标版本变动后需要重新检查。
- 更新仍以本仓库发布的签名镜像为准。请勿把上游多机型镜像作为本分支的 OTA 包。
- 保留拼音输入、DreamSkin、自定义开机动画、StageLinQ、风扇控制与自动调度。首次升级前先备份曲库，演出期间请勿安装更新。

<a id="showcase"></a>

## 实机界面预览（PRIME 4+ · Engine OS 5.4.0）

> 以下 1280×800 截图均在真实 PRIME 4+（JC11S）Engine OS 5.4.0 固件环境中实测抓取：上传自定义壁纸后，**DreamSkin 2.0 自动走背景壁纸双色提取（主高亮 `#fca887` + 次高亮 `#eedc13`）+ 通透亮天空自适应烟熏玻璃（`60%` 玻璃 / `70%` 画作）+ WCAG 2.1 防冲突反色（`AAA 8.85:1`，按钮反色 `#090b12` `10.38:1`）**，并叠加双色极光、边缘暗角、透明 DJ 徽章贴纸与自定义 DJ 台签名；中文界面完整保留 `Stems`、`Output EQ`、`Main`/`Booth`/`Zone`、`Key`、`Loop`、`Hot Cue` 等 DJ 专有名词。

| DreamSkin 2.0 全屏曲库、贴纸 & DJ 台签名 | 原生键盘中文拼音首字母实搜（`yng → 越南鼓`） |
| :---: | :---: |
| ![DreamSkin 全屏中文曲库](./docs/assets/prime4plus-dreamskin-library.jpg) | ![原生键盘拼音首字母检索](./docs/assets/prime4plus-pinyin-search.jpg) |
| **26 键中文拼音输入法 + 实时中文检索（`电音`）** | **解锁高端机型原生 10 段 Main / Booth / Zone Output EQ** |
| ![26 键中文输入法与中文搜歌](./docs/assets/prime4plus-chinese-ime-search.jpg) | ![原生 10 段 Output EQ](./docs/assets/prime4plus-output-eq.jpg) |
| **控制中心顶栏图标 & 关于页 PRIME 4+ 专版名片** | **Web 在线 DreamSkin Studio 2.0（1:1 实机 5 视图预览）** |
| ![控制中心与关于页](./docs/assets/prime4plus-dreamskin-about.jpg) | ![Web 在线 DreamSkin 皮肤工坊](./docs/assets/prime4plus-dreamskin-studio.jpg) |

---

<a id="features"></a>

## PRIME 4+ 专属增强特性

### 1. JC11S 硬件深度专精与实时音频保护
- **单机型精简与 Cortex-A17 调优**：移除非 PRIME 4+（独立播放器、双盘机、Mixstream、64 位 AZ04、电池机型）专用逻辑；原生 C 音频 Hook 与 DSP 代码针对 RK3288 四核 Cortex-A17（`NEON + VFPv4`、2 GB RAM、10.1" 1280×800 四盘一体机）定向编译与优化。
- **解锁高端机型原生 Main / Booth / Zone Output EQ**：原生开启 Engine OS 5.4.0 内建的高端机型 10 段 **Main Out EQ**、**Booth Out EQ** 与 **Zone Out EQ** 真实音频 DSP 与触控均衡曲线界面（位于 `设置 → 混音台 → Output EQ`，支持独立开关与重置，可在 `output-eq` 特性开关控制）。
- **后台隔离、内存 cgroup 护栏与 OOM 优先级保护**：EngineX 后台服务严格绑定 **CPU 2**，并在 `enginex-background.slice` 施加 `MemoryHigh=160M` / `MemoryMax=240M` 与 `rb-bridge` / `stream-sync` `GOMEMLIMIT=48MiB` + `OOMScoreAdjust=800..900`，同时赋予 `engine.service` `OOMScoreAdjust=-900`，配合 32 位 ARM `ZONE_NORMAL` 低内存预留（`min_free_kbytes=32768`、`watermark_scale_factor=100`）与 `LowFree` 压力感知回收，彻底杜绝演出中 OOM 恐慌与内存抢占；完整保留原厂内核与音频中断调度（遵循 `#298`，绝不篡改原厂 IRQ 与 CPU 3 音频 I2S DMA）。
- **内置 2.5" SATA SSD / USB / SD 深度 I/O 与网络栈调优**：严格校验 PRIME 4+ 内置硬盘位路径（`ff500000.usb` 端口 `1-1.4` + JMS578 `152d:0578` + `removable=0`）安全启用 SQLite `mmap_size`（外接盘禁用 `mmap` 防热拔 `SIGBUS`）；块队列开启 `add_random=0`、`rq_affinity=2`，对非旋转盘（SSD/U 盘/SD 卡，`rotational=0`）自动启用 BFQ `low_latency=1` / `slice_idle=0`（机械硬盘保持原状）；同步优化 Pro DJ Link 与流媒体低延迟网络栈（`fq_codel`、`tcp_fastopen=3`、`tcp_slow_start_after_idle=0`、`tcp_mtu_probing=1`、`netdev_max_backlog=4096`）。

### 2. 26 键中文拼音输入法与原生键盘中文首字母搜索
- **键盘底部一键切换 26 键中文拼音输入法**：劫持原厂 `Keyboard.qml` 屏幕键盘，直接在**输入法底部栏**提供 **原生键盘 ↔ 26 键中文输入法** 一键无感切换（无需进入系统设置，密码输入框自动强制切回原生键盘并隐藏底部切换栏，绝不劫持密码）；支持：
  - **全拼与整句组词 / 简拼与混拼**：内嵌 7.4 万+ 常用词库与中文 DJ 现场高频词（`电音`、`抖音`、`热搜`、`独家`、`车载`、`热歌`、`舞曲`、`原乡鼓`、`越南鼓`、`司凤`、`串烧`、`慢摇` 等），例如输入 `yng`→`越南鼓`、`yxg`→`原乡鼓`、`dyrg`→`抖音热歌`、`zjl`→`周杰伦`。
  - **智能联想与高频词记忆（自造词学习）**：提交选词后即时推送下一词联想，并在 `/data/enginex/state/ime-user-dict.json` 持久记录用户的选词频次与自定义组合短语——选择次数越多的词语自动优先排在候选栏最前面，重启不丢失。
  - **智能纠错与可开关模糊音**：支持邻键错按、换位与漏/多键纠错（如 `nihoa → nihao` 提示），以及全套 12 组模糊音（`zh↔z`、`ch↔c`、`sh↔s`、`n↔l`、`f↔h`、`r↔l`、`in↔ing`、`en↔eng`、`an↔ang`、`ian↔iang`、`uan↔uang`、`v↔u`），可在输入法顶部栏、设备设置及 Web 控制台随时切换。
- **原生键盘中文歌名拼音首字母检索**：在 Engine OS 内部 SQLite `LIKE` 层（零堆分配、零 RT 阻塞，支持 `pinyin-search` 开关）及 OmniSource 曲库搜索全面接入 Unihan 多音字拼音匹配——直接使用**原生英文键盘**输入拼音首字母、全拼、混拼、多词或模糊音（如 `yng`、`yxg`、`zjl qhc`、`yyj`/`ylj`）即可秒搜内置 SATA、U 盘、SD 卡、Rekordbox、OneLibrary 与离线曲库中的中文歌曲。

### 3. DreamSkin 2.0 梦幻 DIY 皮肤引擎 / 双色自动提取与 WCAG 防冲突反色 / 自定义开机动画
- **DreamSkin 2.0 多场景 DIY + 通透烟熏玻璃原生界面（基于 Engine 5.4.0 原生 `EngineOS.UI.Style`）**：告别生硬纯色换皮，且不再局限于单图壁纸——支持 **主舞台（四碟波形） / 曲库浏览（Browser） / 控制中心（Control Center）三场景独立背景画作**、**5 种氛围遮罩**（`balanced` 均衡 / `cinema` 影院暗幕 / `neon-top` 霓虹顶光 / `duotone` 双色流光 / `clear` 极清通透）、**水平影院暗角 (`Vignette`)**、**双色极光泛光 (`Ambient Glow`)**、**搜索框与玻璃高光描边 (`Border Glow`)**、**透明 PNG/WebP DJ Logo 贴纸自由拖拽定位与缩放**、**自定义 DJ 台签名徽章 (`Booth Tag`)**，以及 **4 碟指示色与三频 RGB 波形一键配方与逐项 DIY**；内置 **4 套原创画作 DreamSkin 预设**（`虚空圣殿 Gothic Void`、`赛博夜城 Cyber Booth`、`极光星海 Aurora Nebula`、`夜樱微光 Sakura Midnight`）+ **一键还原原厂 (`Denon Stock`)** + **`梦幻皮肤工坊 (Custom)`**：
  - **自动壁纸双色提取 + WCAG 2.1 防冲突反色引擎（Go 后端 + 在线工坊双端一致）**：上传或拖入任意 JPG/PNG/WebP 壁纸时自动执行 36 扇区 HSV 色相聚类，提取 **主高亮色 (`Accent 1`) + 差异色相 ≥ 32° 的次高亮色 (`Accent 2`)**（单色壁纸自动补全分裂互补次色）；同时测量全局、顶部状态栏区域（上 18%）与 90 分位高光亮度，遇到亮天空/高光壁纸自动平衡烟熏玻璃浓度与焦晕去浊保护（避免搜索框/筛选项变脏黄或叠出黑块），在半透明 Alpha 合成背景上强制执行 **WCAG 2.1 防冲突守护**（主文字 ≥ 7.0:1 AAA、辅助文字 ≥ 4.8:1、双高亮色 ≥ 4.5:1）与 **自动反色（`fontInverted02Color` / `activePadFontColor` / 26 键确认键自动切换 `#090b12` 深墨或 `#ffffff` 亮白，保障 ≥ 6.2:1）**。
  - 设备端 `Settings → Device` 与 `:8080` Web 控制台均可一键实时切换，无需重启，零 GPU 模糊着色器开销，完全不影响实时音频；26 键中文输入法配色与反色自动联动，且中文界面完整保留 `Stems`、`Output EQ`、`Main`/`Booth`/`Zone`、`Key`、`Loop`、`Hot Cue` 等专业术语。
  - **DreamSkin Studio 2.0 在线工作台（`http://<打碟机IP>:8080/skin-editor`）**：配备 **1:1 还原 PRIME 4+ Engine OS 5.4.0 实机界面的 1280×800 五视图交互画布**（`曲库搜索` / `四碟波形` / `控制中心` / `Output EQ` / `26键输入法`）与 **4 标签分段专业检查器**（`场景画作` / `氛围贴纸` / `色彩四碟` / `50 令牌`）；支持直接在屏幕上拖拽调整背景构图焦点或贴纸坐标、1-Click `双色提取 + 反色护眼`、WCAG 实时对比度遥测、按住对比原厂、撤销/重做、多套已保存皮肤库（`/data/enginex/ui/skins/`），以及含全素材 SHA-256 校验的 **`.dreamskin.zip`（v2 多场景格式，向下兼容 v1）** 便携皮肤包导入/导出。
- **自定义开机动画（60fps GPU 加速）**：劫持原厂 `SplashScreen.qml`（完整保留安全提示确认与安全模式原厂回退，并通过零警告本地 `boot-splash-config.qml` + 回环接口实现 0ms 冷启动读取）：
  - 内置 **4 套升级版 60fps 纯净多图层预设**（`原厂`、`赛博脉冲`：扫描线 + 音频频谱灯条 + 星轨HUD；`黑胶唱盘`：光泽唱片沟槽 + 动态唱臂 + 频闪环；`极简暗夜`：呼吸极光光晕 + 进度流光），并支持上传 **自定义动态 GIF / 动态 WebP / PNG / JPG**（≤ 12 MiB，硬件加速解码）。
  - 支持 Web 控制台及皮肤工坊一键 **实机即时预览开机动画**（无需重启，点击屏幕任意处关闭）。

### 4. StageLinQ 增强、自动 BBR 与低延迟网络栈
- **StageLinQ 实时观测、跨网卡发现桥接与即时唤醒**：
  - 被动监听 UDP `51337`（`SO_REUSEADDR`/`SO_REUSEPORT`，与原厂 StageLinQ 零冲突），在 Web 控制台实时展示局域网内所有 StageLinQ 设备（SoundSwitch、Resolume、Engine DJ、姊妹机等）的名称、软件、版本、IP、端口与自广播健康度。
  - 新增可选 **StageLinQ 跨网卡发现桥接**（`stagelinq_relay`，默认关闭，可在设备端或 Web 控制台一键开启），采用跨子网定向转发 + 1.5 秒防环去重，解决 `eth0` 有线与 `wlan0` 无线并存时灯光/VJ 软件互相搜不到的问题；内置一键 **Ping 唤醒** 与 **一键优化网络与路由**。
  - 双网卡自动强制 `rp_filter=2`（宽松反向路径校验）配合 `arp_announce=2`/`arp_ignore=1` 与 `igmp_max_memberships=64`，避免双网卡环境下 StageLinQ / Pro DJ Link / Ableton Link 丢包。
- **自动 TCP BBR 检测与低缓冲膨胀（Low-Bufferbloat）调优**：
  - 启动时自动探测 `/proc/sys/net/ipv4/tcp_available_congestion_control`：当内核支持 `bbr` 时自动启用 `fq` + `bbr`；在**原厂签名 LoadPin 5.4.0 内核**（官方内核仅内置 `tcp_cubic`，不开放加载未签名第三方 `tcp_bbr.ko`）下，自动启用 `fq_codel` + `cubic` + `tcp_notsent_lowat=16384` + `tcp_autocorking=0` + `rmem/wmem_default=262144` + `tcp_fastopen=3` + `tcp_slow_start_after_idle=0` + 保活/SACK 全套低延迟调优，并在 Web 控制台透明展示当前生效算法。

### 5. 硬件 PWM 风扇管理与打击垫 LED 亮度修复
- **PWM 风扇控制与温控安全**：
  - 在设备端与 Web 控制台支持 `auto`（原厂温控）/ `cool`（低温积极）/ `quiet`（静音）/ `max`（全速）四档风扇模式，并实时展示 SoC 温度与风扇状态遥测。
  - **硬件级故障安全**：绝不禁用内核 `thermal_zone*/mode`；一旦温度传感器读数异常，强制故障安全回退原厂 `step_wise` 策略并拉满风速；进入安全模式、关机或卸载时自动恢复原厂温控。
- **打击垫 Pad LED 亮度修复**：修复原版 Pad LED 亮度调节失效问题，支持 10%–100% 平滑亮度曲线、开机自动同步与并发无锁安全更新。

### 6. 播放感知自动 GC / 自动动态调度（`Auto Dynamic Scheduling`）/ 卡顿根除
- **自动动态调度（`auto_sched`，默认开启）**：在均衡模式（`balanced`）下自动感应曲库加载、多轨播放与 SoC 温度，在 `boost`（极速加载）、`active`（现场低扰，后台 cgroup 配额压低至 `CPUQuota=30%`）、`idle`（省电回稳 `75%`）与 `thermal`（≥82°C 温控保护）之间无感切换，并在设备设置与 Web 控制台实时显示当前调度档位与后台限额。
- **偶然卡顿专项调优**：清零原厂极低的 `vm.dirty_background_bytes=51200`/`vm.dirty_bytes` 避免频繁同步刷盘抖动；将 SQLite 启动预热移离音频 DMA IRQ 核心（CPU 3 → CPU 2）并加入实时音频忙闲分块让路；精简控制器 `GlobalAssignmentConfig` 轮询开销。
- **播放感知安全回收（Fail-Closed）**：支持 Web 控制台一键内存回收与按需开启自动 GC（`auto_gc`），监测 `MemAvailable` 与 `LowFree` 并严格校验 `/run/enginex/audio-activity`，正在播放或状态未知时绝不触发 `drop_caches` 或设备重绑。

### 7. 先锋 DJM/rekordbox 扩展效果器、Color FX 与先锋 Key Shift 打击垫
- **新增 5 款先锋 DJM / rekordbox 风格实时 DSP 效果器（零堆分配、零锁、零 `libm`）**：
  - **Beat FX（FX1/FX2 旋钮直选 + 实体 FX OLED 小屏显示）**：新增 **`Crush (PX)`**、**`Low Cut Echo (PX)`**（支持 10–4000 ms 毫秒延时模式）、**`Mobius Saw (PX)`**（4 倍频程 Shepard-Risset 无限上升/下降锯齿波）、**`Pitch (PX)`**（双读头平滑颗粒移调 `-12..+12` 半音），与既有 `Spiral` / `Pitch Echo` / `Slip Roll` / `Dub Echo` / `Space` / `Jet Flanger` 组成 10 款先锋扩展 Beat FX。
  - **Sound Color FX（通道双极旋钮 + 4 键矩阵）**：开放 **`Jet`**、**`Crush`**、**`Low Cut Echo`**（推子后自然尾音）、**`Mobius Saw`**、**`Pitch`**（共 11 款先锋风格），支持在控制中心圆角弹窗、4 键 Color FX 矩阵与 Web 控制台自由分配。
- **先锋风格 Key Shift 打击垫（`Shift + HOT CUE`，屏幕上可直接更改指定 Hot Cue）**：
  - 按下 **`Shift + HOT CUE`**（每路碟机独立状态，默认开启，可在设置中开关）进入 Key Shift 模式，1–8 打击垫映射半音升降（`Mid -3..+4` / `Down -7..0` / `Up 0..+7`，可用实体 `Parameter ◄/►` 或触控切换），自动启用 `KeyLock` 并同步触发指定的热点记忆（默认 `Cue 1`，存在时跳转触发）。
  - **屏幕快捷控制条与指定 Hot Cue 选择器**：开启 Key Shift 后，屏幕 Pads 区顶部直接显示当前调性/半音偏移、`[Cue N ▾]` 九宫格内嵌选择器（一键切换 `仅变调 Off` 或 `Cue 1–8`，自动高亮已标记的 Hot Cue 点）、`Key 0` 一键回原调、范围切换与可点击的 8 个屏幕变调打击垫。
- **更顺手的 Color FX 与控制器映射**：
  - 控制中心提供圆角 `Color FX` 快捷磁贴与 **4 键 DJM 矩阵槽位**（`cfx_slots`，支持 `SHIFT + Sweep FX 按键` 快捷循环）；修复首切 Layer 时 Beat Jump 模式意外取消、Hot Cue Loop 指示灯同步问题。

### 8. 国内网络加速、国内 NTP 接管与本仓库 OTA
- **GH-Proxy 国内 GitHub 加速**：参考 [GH-Proxy 使用指南](https://gh-proxy.com/docs/github-accelerator)，自动识别中国大陆 IP 设备（支持并发生存竞争探测与时区回退），通过 `https://gh-proxy.org/<url>` 加速拉取 OTA 固件、`SHA256SUMS.txt`、安装器与远程隧道组件。当镜像返回异常状态、空响应、HTML 拦截页或哈希/签名校验失败时自动无感回退直连 GitHub；支持在设置或环境变量手动切换 `auto` / `gh-proxy` / `off`。
- **国内多节点 NTP 接管**：优先配置阿里云、腾讯云、国家授时中心、中国 NTP 池、清华大学等国内授时节点（`ntp.aliyun.com`、`ntp1.aliyun.com`、`ntp.tencent.com`、`ntp.ntsc.ac.cn`、`cn.ntp.org.cn`、`ntp.tuna.tsinghua.edu.cn`），国际回退服务器设为 `time.apple.com`；安全模式与卸载时自动还原原厂配置。
- **独立 OTA 更新源**：本机在线检查更新与 `EngineX-Installer` 默认更新源已切换至本仓库 **[LaokeQwQ/EngineX-OS-Prime4Plus](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus)**。

---

<a id="fixes"></a>

## 重点问题修复清单

| 实际问题 | 根因与修复方案 |
| :--- | :--- |
| **OTA 在线检查更新失败 / 限流 / 错把 `Up to date` 当安装完成 / 国内探测卡顿** | 并发竞速探测 GeoIP 消除顺序超时阻塞；新增空 `/releases/latest` 时回退 `/releases?per_page=10` 及 HTTP `403`/`429` GitHub 网页解析回退，确保 `gh-proxy` 返回空 `{}` 时继续回退；修复 `boot-activate.sh` 叠挂绑定与 `Update.qml` 完成提示文案。 |
| **CJK / 日韩文 / 拉丁文 / 特殊字符曲目文件名读写异常** | 全链路统一 UTF-8 与 NFC/NFD 规范化（SQLite 双形态查询、DeviceSQL CP1252/UTF-8 兼容）；FAT32/exFAT 挂载支持 `utf8=1`/`iocharset=utf8` 带 `mnt_reset_context` 回退并容忍 `Chmod` `EPERM`/`EOPNOTSUPP`；修补 255 字节 UTF-8 截断（含标签写入临时文件）、QML `scFileUrl` 编码与 RFC 5987 下载文件名头。 |
| **U 盘存在固件 `.img` 文件时 OneLibrary 列表无法识别** | 放宽 `rb-bridge` 按需模式空间预留判断、跳过 staging 冗余容量计入、空间紧张时支持分块就地回退，并修复 `swapNext()` 基准状态同步（`h.Base`），U 盘同时存放固件 `.img` 时 OneLibrary 列表与导入完全正常。 |
| **打开量化（Q）后 djay 移植 OneLibrary Hot Cue 无法触发** | 修复非单调/单锚点/2–15 拍截断节拍网格前后外推，为亚毫秒占位 `outUsec` 添加预取整过滤防止普通 Hot Cue 被误判为 Loop，修正 `fastSR` 解码与 `LoopRegionOutPosition` 判定，并支持无波形 djay OneLibrary 轨迹合成。 |
| **刷机后 FX 失效、部分 UI 溢出、歌曲标红（`isAvailable=0`），重置后才恢复** | 启动时按 `.pack-id` 与 `.warm` 自动清理陈旧 `qml-cache` / `browse-v1` / `fx-selector.*` 缓存并净化异常 `settings.conf` 与 `PlanckGuiState.json`；修复 NTP 时间跳变导致 FX 选择器轮询失灵；`dbhealer` 增量零额外扫表恢复可用歌曲的 `isAvailable` 标志；修复 1280×800 屏幕及 Web 控制台多处文本/控件溢出。 |
| **三轮全仓库代码审计与安全加固** | 完成三轮全栈代码审查（Go / C 实时音频与 NEON DSP / QML / systemd 与开机守护脚本 / 打包链路），覆盖竞态检测（`-race`）、ASan/UBSan/TSan、RT 零阻塞校验（`banned=0`）与真实 Engine 5.4.0 QRC 回归测试。 |

---

<a id="install"></a>

## 安装与更新（PRIME 4+）

### 获取构建产物
前往本仓库的 **[Releases](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases)** 或 **[GitHub Actions](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/actions/workflows/build-prime4plus.yml)** 下载最新 PRIME 4+ 产物：
- `PRIME4PLUS-<版本>-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img`（U 盘/OTA 统一更新包）
- `PRIME4PLUS-<版本>-EngineX-OS-Data-Bundle.tar.gz`（数据归档包）
- `EngineX-Installer-<版本>-<平台>`（Windows / macOS Intel & Apple Silicon / Linux 安装器）
- `SHA256SUMS.txt` 与 `SHA256SUMS.txt.sig`（完整校验清单与本仓库 Ed25519 发布签名）

### 安装步骤
1. **前提要求**：请先将 PRIME 4+ 升级至官方 **Engine OS 5.4.0**。
2. **首次安装 / 从原项目迁移**：确保 PRIME 4+ 与电脑在同一局域网（或通过 USB-B 进入 Firmware Update Mode），直接运行本仓库发布的 `EngineX-Installer` 即可自动验证 Ed25519 签名并完成安装/升级（不清空用户音乐与曲库）。
3. **后续更新**：
   - **本机在线 OTA**：在设备上打开“设置 → 关于 / 更新”，核对版本后确认安装。网页控制台仅用于查看状态。
   - **U 盘更新**：将 `PRIME4PLUS-*-Update.img` 拷入 U 盘根目录，在设备端 `Settings → Update → Reboot` 或安装器中触发更新。

---

<a id="recovery"></a>

## 安全模式与恢复原厂

- **自动安全模式回退**：内置 `engine-ui-guard` 开机守护，若连续三次启动异常、超时或 `/data` 空间耗尽（ENOSPC），下一次开机将自动以**纯净原厂 Engine OS**启动，同时恢复原厂风扇温控与 NTP 配置，确保演出不断音。
- **恢复原厂固件**：可随时在 Web 控制台/安装器选择卸载，或直接刷入官方 Denon DJ `PRIME4PLUS-5.4.0-Update.img` 完整还原原厂系统。

---

<a id="build"></a>

## 从源码本地构建与 CI

本仓库配置了自动化 GitHub Actions 工作流（[`.github/workflows/build-prime4plus.yml`](./.github/workflows/build-prime4plus.yml)），每次推送到 `main`、打 `v*` 标签或手动触发时自动完成全套验证并打包所有 PRIME 4+ 产物。

在 Ubuntu 24.04（已安装 `gcc-arm-linux-gnueabihf`、`g++-arm-linux-gnueabihf`、`qemu-user`、`e2fsprogs`、`cmake`、`meson`、`ninja-build`、armhf `zlib1g-dev:armhf` / `libbz2-dev:armhf` 及 Go 1.26+）本地构建完整产物：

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
- 中文拼音单字与词库数据基于开源项目 **[mozillazg/pinyin-data](https://github.com/mozillazg/pinyin-data)**（MIT 协议）与 **[rime-pinyin-simp / AOSP PinyinIME](https://github.com/rime/rime-pinyin-simp)**（Apache-2.0 协议）生成。
- 本项目为社区开源定制固件，与 Denon DJ / inMusic Brands 无任何官方关联；刷机前请务必备份重要演出曲库与数据库。
