# EngineX OS 5.4.0.5 — Denon DJ PRIME 4+ 专版

**简体中文** · [English](./README.en.md) · [最新发布](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest) · [全部版本](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases)

**仅适用于 Denon DJ PRIME 4+**（`JC11S` / `inmusic,jc11s`，32 位 ARM `armhf`）。请勿将本专版安装到 PRIME 4、PRIME 4 G2 或其他机型上。

这是社区维护的 `LaokeQwQ/EngineX-OS-Prime4Plus` 分支。专版以原厂 **Engine OS 5.4.0** 镜像为基础，合并了上游 `Cd1s/EngineX-OS` 的 **EngineX OS 5.4.0.5** 系列改动。仓库中仍有上游共享代码和多机型文档，本页仅介绍 PRIME 4+ 专版。

> [!WARNING]
> **安装或更新前务必先备份。** 首次安装可能清空**内置存储中的全部音乐、曲库数据和设置**。请将备份保存到另一台设备上，并确认能正常读取。不要假定安装器会自动备份。

## 选择正确的发布包

- 只使用**本分支发布页**提供的已签名发布包。核对完整发布标签，包括可能存在的 `-rN` 修订后缀。不同修订版在设备上显示的版本号可能相同。
- 首次安装前，设备必须已运行原厂 Engine OS **5.4.0 或更高版本**。请核对所选发布版的要求，并确认安装器识别出的机型是 PRIME 4+。
- 安装器和 `PRIME4PLUS` 文件应来自同一发布版。核对校验清单 `SHA256SUMS.txt` 及其签名 `SHA256SUMS.txt.sig`。如果验证失败或机型不符，请停止安装。
- 安装或更新请遵循所选发布版的说明。需要恢复时，以**本机的 PRIME 4+ 手册**为准。恢复固件不能替代从备份恢复曲库。

## 本次专版改动

### 效果器与八键打击垫

- **Color FX：** 在控制中心选择 **Per Sweep FX**，可按 **Filter → Echo → Wash → Noise** 的实体键顺序逐键指定效果。四键面板和样式选择器使用同一组分配。仍可读取旧版 `cfx_slots` 设置；如果已有明确的逐键设置，则优先使用逐键设置。
- **打击垫：** 八键布局不再使用四键分页逻辑。修复了在 Cues 与 Stems 间快速切换时，因延时而漏掉 HOT CUE 按键的问题。切换碟机层时也会保留 Beat Jump 打击垫模式。
- **Key Shift：** 启用后，按 **Shift + HOT CUE** 可让 1–8 号打击垫按半音变调。可选范围为 `−3…+4`、`−7…0`、`0…+7`。选择 **Off** 只变调，选择 **Cue 1–8** 可同时触发已保存的 Hot Cue。设备端的 **Pad LED Brightness** 提供 20%、40%、60%、80%、100% 五档亮度。

### 曲库浏览、播放与启动

- **浏览缓存：** 每个元数据缓存的内存预算为 4 MiB，磁盘预算为 64 MiB。首次浏览时，可以在 512 KiB 的预算内预读最多 8 个已保存的缓存条目。后台读取会为前台请求让路。这里缓存的是曲目和歌单信息，不是音频。
- **动态调度：** 在 `balanced` 模式下启用自动调度后，播放中或无法确认空闲时，后台服务的 CPU 配额为 30%。确认未播放时，常规配额为 75%，短时加速期间为 60%。温度达到 82 °C 时暂停加速，达到 85 °C 时进入温控档。这些配额只针对后台服务，不限制音频引擎。
- **内存回收：** 清理浏览缓存不再强制立即执行垃圾回收。回收未修改的文件缓存页之前，系统会再次确认没有正在播放的碟机。
- **开机画面：** 只加载选中的场景。选择 **Stock** 时，影片是否播放由独立的 **Start-up film** 开关控制。选择 Cyber Pulse、Vinyl Spin、Minimal Dark 或自定义图片时，开机界面不会在这些场景背后加载影片层。自定义图片缺失或加载失败时，回退到静态开机图。屏幕预览按需加载，轻触可关闭，也可等待 4.5 秒自动关闭。

## 其他 PRIME 4+ 专版功能

- **中文输入与检索：** 可在原生键盘和 26 键拼音键盘之间切换。支持全拼和首字母检索，例如输入 `yng` 查找“越南鼓”。
- **DreamSkin：** 可为碟机视图、曲库浏览和控制中心分别设置背景，在 Web 控制台调整波形配色、摆放标志和添加 DJ 台签名。
- **音频与设备控制：** 包括原生 Main / Booth / Zone 三路 10 段 Output EQ 控制、StageLinQ 桥接，以及 `auto`、`cool`、`quiet`、`max` 四种风扇模式。

## 界面示例

以下图片展示 PRIME 4+ 专版界面。不同修订版的文字和布局可能有所变化，图片不代表本次发布版的真机验证结果。

| DreamSkin 曲库 | 拼音首字母检索 |
| :---: | :---: |
| ![DreamSkin 曲库](./docs/assets/prime4plus-dreamskin-library.jpg) | ![拼音首字母检索](./docs/assets/prime4plus-pinyin-search.jpg) |
| **中文键盘与搜歌** | **Main 输出均衡器** |
| ![中文键盘与搜歌](./docs/assets/prime4plus-chinese-ime-search.jpg) | ![Main 输出均衡器](./docs/assets/prime4plus-output-eq.jpg) |
| **控制中心与关于页** | **DreamSkin 皮肤工坊** |
| ![控制中心与关于页](./docs/assets/prime4plus-dreamskin-about.jpg) | ![DreamSkin 皮肤工坊](./docs/assets/prime4plus-dreamskin-studio.jpg) |

## 致谢

感谢上游 `Cd1s/EngineX-OS` 的维护者和社区贡献者。拼音数据源自 `mozillazg/go-pinyin` 和 `mozillazg/pinyin-data`（MIT），词库数据源自 `rime-pinyin-simp` 与 AOSP PinyinIME（Apache-2.0）。

本项目由社区独立维护，与 Denon DJ 或 inMusic Brands 无官方关联。
