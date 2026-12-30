# EngineX OS 发版规则（Release Checklist）

任何人或 AI agent 发布 EngineX OS（包括新版本，以及同一版本的修复重发）都按这份清单做，不跳步。`<VERSION>` 指 `5.0.4.x` 这样的版本号，`<OLD>` 指上一个版本号。

## 0. 先确定发哪种

- **同一版本修复重发**（维护者默认做法：版本号固定，例如一直是 5.0.4.1）：不改版本号，跳过第 1 步，第 5 步用 `--clobber` 覆盖同一个 Release，再把 tag 移到新提交。
- **同一版本、要让已刷该版本的碟机收到的修复重发（`-rN` tag）**：`--clobber` 覆盖同一个 Release 时 tag 不变，已经刷了 `<VERSION>` 的碟机检测不到更新。需要它们收到时：
  - 版本号和 `version.txt` 保持 `<VERSION>`，不执行第 1 步；产物文件名带上两位数的重发序号（`...-JP07-r02-Update.img`、`EngineX-Installer-<VERSION>-r02-<platform>`，讨论 554，由 `RELEASE_TAG` 自动写入；两位数是因为原厂程序在同一版本的几个文件里取文件名排在最后的那个，`r9` 会排在 `r10` 后面）；Release 建好后立刻运行 `python3 tools/site/release_links.py v<VERSION>-rN`，把官网和三份 README 的 20 条下载链接换到这次发布，提交并推送；关于页与网页控制台在版本号后面显示 `rN`（取自 `release-tag`，5.4.0.5 r3 起），用户据此分辨装的是哪一次重发；
  - 新建 Release，tag 为 `v<VERSION>-rN`（N 从 2 开始，每次重发加 1），标题 `EngineX OS <VERSION> rN`，`--target` 为这次构建的提交，设为 `--latest`，上传 `SHA256SUMS.txt` 列出的全部产物和 `SHA256SUMS.txt`。碟机读 `releases/latest`，按 tag 里的数字逐段比较，段数多者更新，所以 `<VERSION>` 及更早版本的碟机都会收到；
  - 原来的 Release 都保留，tag 不移动，文件也不再替换（文件名已经不同；链接都指向各自的 Release，旧链接继续可用）：只在上一个 Release 的说明开头写明「<VERSION> rN 已发布，见 `v<VERSION>-rN`」。它不能再是 Latest：改说明时带 `gh release edit v<VERSION> --latest=false`，最后用 `gh api repos/Cd1s/EngineX-OS/releases/latest -q .tag_name` 确认输出是 `v<VERSION>-rN`；
  - 构建时把 `RELEASE_TAG=v<VERSION>-rN` 写在第 3 步 `remote-build` 单引号里的远端脚本内，紧贴 `build-release.sh`：`RELEASE_TAG=v<VERSION>-rN sh tools/az01-packer/build-release.sh ...`。写在 `remote-build` 命令前面不会传到编译机，产物会不报错地写成默认的 `v<VERSION>`。`build-release.sh` 把它写进镜像的 `/etc/enginex/release-tag` 和二代数据包的 `release-tag`，装上这次构建的碟机用它和 Release 的 tag 比较，不会反复提示同一个重发；不设时默认 `v<VERSION>`；
  - 门禁的旧镜像用同一版本的上一次构建（`release-<VERSION>/`），并加 `GATE_RELEASE_TAG=v<VERSION>-rN`（Gen-2 门禁 `release-gate-gen2.sh` 同样读它）：门禁会验证旧构建收到这个 tag、新镜像不再被提示同一个 tag、以及下一个版本仍会被提示；
  - `-rN` 和热修复的第五段（`<VERSION>.1`）占用同一段数字，同一个 `<VERSION>` 只用其中一种。
- **新版本**：只有维护者明确要求才升版本号。按全部步骤做，新建 `v<VERSION>` tag 与 Release。
- **热修复版本**：在已发布版本后加第五段（`5.3.0.1` → `5.3.0.1.1`，tag `v5.3.0.1.1`，标题 `EngineX OS <VERSION> (Hotfix)`），按「新版本」全部步骤做。碟机的 `newerVersion` 逐段比较，前四段相同时段数多者更新，所以已刷 `5.3.0.1` 的机器能收到推送，也不占用 `5.3.0.2`。`az01_packer.py` 的 `VERSION_RE` 最多接受五段，门禁的 `BASE` 取前三段作为官方底包号。

## 1. 必改文件（三语 README、官网与使用文档、实测截图、版本号）

| 文件 | 要改的地方 |
| --- | --- |
| `rootfs-overlay/etc/enginex/version.txt` | 整个文件内容就是 `<VERSION>` |
| `docs/site/intro.js`（官网首页与三份 README 共用的介绍，唯一来源） | 三语介绍、大功能、全部功能一览、机型对照表、「新内容」、安装三步、`recordings`（`docs/assets/videos/` 里有哪些录像）。改完运行 `python3 tools/site/readme_intro.py`：它把同一份文字写进三份 README 的 `<!-- intro:begin … -->` 区块、`docs/llms.txt`、`docs/llms-full.txt` 和 `docs/index.html` 的无脚本部分；版本号取自 `rootfs-overlay/etc/enginex/version.txt`，所以升版本后也要运行一次。这些区块不要手改，`tools/az01-packer/test_site_intro_sync.py` 会检查一致性、三语齐全、图片与录像存在、机型表与代码一致 |
| `README.md`、`README.zh-CN.md`、`README.zh-TW.md` | 区块以外的部分手写：全部更新内容与旧版本（折叠）、下载链接、赞助。由上一行的脚本写入的有：第 3 行 hero 图的 `alt="EngineX OS <VERSION>"`；简介里的 `**EngineX OS <VERSION>**`；性能对比表表头里的 `` `EngineX OS <VERSION>` ``；本版本新特性与使用教程章节；「如何安装与升级」里 4 个平台 `EngineX-Installer-<VERSION>`、8 款一代机 `*-Update.img` 与 8 款二代机主下载 `*-Update.img` 的文件名和下载链接（共 20 条主直链，三份 README 同步更新；`5.3.0.4` / `5.3.0.5` Release 资产中同时保留 8 个 `*-Data-Bundle.tar.gz` 供旧版二代机屏幕 OTA 平滑过渡，`5.3.0.6+` 起彻底退役，#215） |
| `docs/index.html`、`docs/site/{content.js,intro.js,home.js,app.js,style.css}` | 官网 `https://enginexdj.com`（独立全屏首页 `Home` + 三栏使用文档 `Docs`）：更新三语 `version: "<VERSION>"`、新功能章节与刷机/使用教程、全部 20 条下载链接（4 个安装器 + 16 个 `*-Update.img`：8 款一代 + 8 款二代），并递增 `docs/index.html`（及 `docs/site/content.js` 如有）里的静态资源缓存参数 `?v=N` |
| `docs/site/assets/shots/*.png`、`docs/assets/screenshots/{zh-CN,zh-TW,en}/*.png` | 凡涉及界面、菜单、控制中心磁贴或版本号变更，必须在编译机上基于 `<VERSION>` 底包通过 `QT_QPA_PLATFORM=eglfs`（`/dev/dri/card0` `virtio-gpu` + Mesa OpenGL，避免 `offscreen` 下 `ColoredImage` 图标空白）重新渲染三语实测截图并同步替换官网与 README 截图（实机硬件专属截图如 `07-bluetooth-audio.png` 保持不变） |
| `docs/assets/boot-splash-enginex.png`（开机画面，**必做**） | 固件开机画面分区和 Engine 启动画面（界面包 `img/SplashScreen.png`，一代和二代都用）由 `build-release.sh` 按 `<VERSION>` 从官方底包的原厂开机画面现场生成，不再读这张图；版本号里有画不出来的数字（目前只有 0、1、3、4、5、7 和点）时构建直接报错，要先在 `tools/splash/splash_tool.py` 补字形。仓库里这张图只是预览，升版本时在编译机上用 `splash_tool.py render --preset enginex --stock <官方 splash> --version <VERSION> --png docs/assets/boot-splash-enginex.png` 重新生成并提交（教训：5.3.0.4 的开机画面一直显示 5.3.0.3，#218） |
| `docs/assets/hero-banner.png` | 三份 README 共用一张 banner（标志加名称），不写版本号；换标志时才改 |
| `tools/az01-packer/README.md` | 示例命令里的版本号（可选，保持示例与现行版本一致） |

下载链接格式（文件名带版本号，所以每次升版本都要改；全系 16 款一代与二代机型统一使用 `*-Update.img`）：

```
https://github.com/Cd1s/EngineX-OS/releases/download/v<VERSION>/EngineX-Installer-<VERSION>-<platform>.(zip|tar.gz)
https://github.com/Cd1s/EngineX-OS/releases/download/v<VERSION>/<PREFIX>-<VERSION>-EngineX-OS-<Model>-Update.img
https://github.com/Cd1s/EngineX-OS/releases/download/v<VERSION>-rN/<PREFIX>-<VERSION>-EngineX-OS-<Model>-rNN-Update.img   # 同版本重发
```

改完检查没有漏掉的旧版本号（测试夹具与历史版本对比章节里的旧版本号不用改）：

```sh
git grep -n "<OLD>" -- README.md README.zh-CN.md README.zh-TW.md rootfs-overlay docs/index.html docs/site/content.js docs/assets
```

`tests/`、`test_az01_packer.py` 里的版本号是测试数据，不要改。镜像里的 `/etc/enginex/version.txt` 由 `build-release.sh` 的 `--set-version` 写入，第 1 步改的仓库文件用于实机热部署和保持一致。

## 2. 测试（只在编译机上跑，本机不编译）

本项目的编译、单测、门禁、打包与组件实验分析都在**编译机**上做（aarch64，支持 32 位 EL0，碟机的 armhf 程序原生运行）。`remote-build` 默认连的是另一台机器，所以每次都写 `REMOTE_BUILD_HOST=<build host> remote-build ...`（主机别名和 `REMOTE_BUILD_HOST` 的取值见私有开发者手册）。实验与组件结构分析统一使用 **`craft-anything`**（`craft-anything` skill / `craft-anything-cli`）配合 **Gemini 3.8 Flash** 模型（2026-11-13 起，DeepSeek 已无额度）在编译机上进行。机器上的固定材料在 `<firmware-lab>/`：`fw/`（5.0.4 官方底包）、`fw-5.3.0/`、`fw-5.3.0-gen2/`、`5.0.4/qrc`、`5.3.0/qrc`、`5.0.4|5.3.0/tree/usr/Engine/Engine`、`systemone-analysis/`、`deps-sqlite/`（armhf `sqlite3.o`）、`sbin/fsck.hfsplus`、`release-<OLD>/`（上一版 3 个代表 `.img`，供门禁用）。Go 1.27.1 在 `/etc/profile.d/buildtools.sh`。

```sh
gofmt -l . && go vet ./... && go test -race ./...
bash tests/test_rootfs_overlay.sh                        # 必须用 bash
JC11S_ROOTFS="${JC11S_ROOTFS:?先设置为官方 PRIME4PLUS-5.3.0 的解包 rootfs}" \
  bash tools/az01-packer/test_sclive4_bootstrap.sh       # SC LIVE 4 + JC11S，两款均须 PASS
AZ04=1 bash tools/az01-packer/test_sclive4_bootstrap.sh  # 二代机 AZ04 (PRIME 4 G2 / SYSTEM ONE) 沙箱
python3 -m unittest discover -s tools/az01-packer
python3 -m unittest discover -s tools/stems
# C 单测：编译命令写在各文件头部
#   tools/ui-mod/test_dsp_smooth.c（另跑 ASan/UBSan 与 TSan 各一次）
#   tools/ui-mod/test_stems_feature.c（arm-linux-gnueabihf-gcc 编译，编译机上原生运行；参数给三个 32 位 5.4.0 底包的 Engine（SC5000、SC LIVE 4 与 PRIME 4+）；64 位 AZ04 的 Engine 不能给它（armhf 测试按 ELF32 读取会 abort），AZ04 由 test_az04_hook.c 覆盖；5.0.4 与 5.3.0 的 Engine 会被当前 hook 按设计拒绝并 abort，不要再用）
#   tools/edisksd-hook/test_edisksd_hook.c（--mounts 只在 unshare -m 里跑）
#   tools/ui-mod/test_az04_hook.c（AZ04 64 位 hook：编译机原生 gcc 编译，参数给 5.4.0-az04 的 Engine；三个 32 位 5.4.0 的 Engine 用于 test_stems_feature.c）
#   tools/ui-mod/test_rt_budget.c（#237 音频回调实时预算：编译机原生 gcc 与 arm-linux-gnueabihf-gcc 各编译运行一次，退出码须为 0）
#   tools/ui-mod/test_rt_callback.c（#237 钩子真实音频函数：不得调用分配、加锁、等待、I/O，且每块在预算内；原生与 armhf 各跑一次，再跑 `selftest`，两者退出码均须为 0）
#   tools/ui-mod/test_output_eq_mic_fx.c, test_mic_fx_hook.c (#511 / #493): native and armhf; test_mic_fx_hook.c on armhf takes the 5.4.0-sclive4 Engine as its argument
```

JC11S fixture 是独立的官方 PRIME4PLUS rootfs，不能用 SC LIVE 4 或 PRIME 4 G2 代替。
准备与校验摘要见 `docs/issue169-prime4plus-investigation.md`。把镜像解包到本次任务
自建的目录后设置 `JC11S_ROOTFS`；不要写入只读的固定实验材料目录。普通 SC LIVE 4
单独检查不设置此变量时会明确 WARN 跳过 JC11S，**发版不得跳过**。若要同时回归真实
发布包的安装器回读，设置 `JC11S_RELEASE_BUNDLE` 为已校验 SHA-256 的 PRIME4PLUS
`*-Update.img`（二代数据包 `Data-Bundle.tar.gz` 自 5.4.0.1 起已退役，仅旧 fixture 可能仍用到）后运行 Go 测试；该 fixture 测试覆盖新目录与旧数据目录。

涉及 Factory Reset、`az01-update --erase-data`、空白 `/data` 首次启动的改动，只在编译机的 `unshare -m` + chroot 沙箱里用解包出的 rootfs 测，**绝不在实机触发**。

## 3. 提交与构建（16 款机型 `*-Update.img` + 4 平台一键安装器，共 20 个产物；`*-Data-Bundle.tar.gz` 自 5.4.0.1 起已退役）

Deck-push comes first, or use `ONLY_GROUP=SC5000` for one image when an image is required; the full package and gates are for a release candidate.

> **二代机分阶段统一迁移规则（#215，维护者确认）**：
> - **`5.3.0.4`**：同时发布 8 款二代 `*-Update.img` 与 8 款二代 `*-Data-Bundle.tar.gz`（共 28 个产物，连同 `SHA256SUMS.txt` 共上传 29 个文件），`pkg/webui/update.go` 同时识别两者。
> - **`5.3.0.5`（过渡桥接版本）**：Release 资产最后一次同时保留 `*-Data-Bundle.tar.gz`（供 `5.3.0.2` / `5.3.0.3` / 早期 `5.3.0.4` 二代机一键 OTA 升到 `5.3.0.5`），`5.3.0.5` 自身的 `pkg/webui/update.go` 仅检测 `*-Update.img`。
> - **`5.4.0.1` 起（当前状态）**：`build-release.sh` 与 GitHub Release 已彻底退役 `*-Data-Bundle.tar.gz`（#215），全系 16 款机型在 U 盘、屏幕 OTA 与 `EngineX-Installer` 中统一仅使用 `*-Update.img`：**20 个产物**（16 个 `*-Update.img` + 4 个 `EngineX-Installer`），连同 `RELEASE-TAG.txt`、`SHA256SUMS.txt`、`SHA256SUMS.txt.sig` 共上传 **23 个文件**（`check-release-manifest.sh` 默认 16 + 0 + 4，v5.4.0.2 Release 即如此）。

1. 改动先提交并推送到 `origin/main`，构建必须对应一个已推送的提交。
2. 用干净目录构建（`remote-build` 同步不会删除远端已删除的文件，旧目录会带上残留）：

```sh
REMOTE_BUILD_HOST=<build host> remote-build --name enginex-release-<短说明> --clean -- \
  '. /etc/profile.d/buildtools.sh
   OUT=/var/tmp/enginex-release-<VERSION>
   rm -rf "$OUT"
   sh tools/az01-packer/build-release.sh <VERSION> <firmware-lab>/fw-5.3.0 none <firmware-lab>/sbin/fsck.hfsplus "$OUT"
   sh tools/az01-packer/build-installer.sh <VERSION> "$OUT"
   sh tools/az01-packer/sign-release.sh "$OUT"'
```

**HFS+ 读写模块（5.3.0.5 起）**：一代机的 LoadPin 只从 rootfs 加载内核模块，所以每个一代镜像都要带 `hfsplusx.ko`。`build-release.sh` 自己编：没设 `HFSPLUSX_KO` 时调用 `kernel-modules/build-release-module.sh`，用固定版本的源码（Linux 6.18.57 tarball 与 RT 补丁，按 sha256 校验）、官方 SC5000 底包内核自带的配置和 GCC 13 编出模块（编译机要装 `flex bison bc libssl-dev libelf-dev gcc-13-arm-linux-gnueabihf`）。第一次要联网下载约 150 MB、编译约 10 分钟，结果按全部输入的 sha256 缓存在编译机的 `~/.cache/enginex-hfsplusx/`（不在 固定实验材料目录，也不在发布输出目录），之后的构建直接复用，第 9 步的清理不要删它。要用现成的模块就设 `HFSPLUSX_KO`（写在远端脚本里，紧贴 `build-release.sh`）。每个一代 rootfs 打包后都会跑 `check-hfsplusx.sh`：模块必须在 `/usr/lib/modules/<镜像内核>/extra/hfsplusx.ko`，且 vermagic 与镜像自带模块一致；门禁的静态审计也会检查同一项。

**APFS 只读（下一版起）**：一代内核没有 APFS，但内置 FUSE。`build-release.sh` 把静态 armhf `apfs-fuse` 装进每个一代 rootfs 的 `/usr/bin/apfs-fuse`，由 edisksd hook 以只读方式挂载 `APFS` 盘。没设 `APFS_FUSE` 时它调用 `tools/apfs-fuse/build_apfs_fuse.sh`，从固定版本的 apfs-fuse、lzfse 与 libfuse 3.17.2 源码加 `tools/apfs-fuse/patches/` 现场编译（编译机要装 `cmake meson ninja-build g++-arm-linux-gnueabihf zlib1g-dev:armhf libbz2-dev:armhf`，需联网）；产物按全部输入的 sha256 缓存在编译机的 `~/.cache/enginex-apfs-fuse/`，第 9 步的清理不要删它。要用现成的就设 `APFS_FUSE`（写在远端脚本里，紧贴 `build-release.sh`）。门禁的静态审计检查它是静态 ARM 程序。没有编译机的贡献者可用 `tools/buildhost/` 的 Docker 容器做本地编译与测试（限制见其 README）。

**HFS+ on second-generation models (`lklfuse`)**: `build-release.sh` calls `prototypes/hfs-lkl/build_lklfuse.sh`, which fetches a pinned Linux source tree and builds a 32-bit ARM program from it. The finished program is kept in `~/.cache/enginex-lklfuse/` on the build host, by the sha256 of everything it is made of (sources, patches, configuration, compiler), so only the first build takes the eight minutes. Do not delete that folder in step 9. `LKLFUSE` names a ready-made program instead.

**The screens of the released versions (from `5.4.0.5-r8` on)**: a Mod that changes a screen brings a copy made from the version its author had; the unit lays what changed since then into that copy, so it keeps working in every later version. For this every interface pack carries `packs/pages.json.gz`, made by `build_packs.py --history` out of `<firmware-lab>/page-history.tar.xz` (set `PAGE_HISTORY` for another place; a public build stops without it). Both gates check that the new version knows every screen of the one before. **After every release, also a same-version one, add its screens** on each build host, then copy the file into the private repository (`page-history/`); it holds Engine's own pages and never goes into this one:

```sh
python3 tools/ui-mod/page_history.py add <firmware-lab>/page-history.tar.xz v<VERSION>-rN <ui-packs.tar of that build, or its packs/en>
python3 tools/ui-mod/page_history.py list <firmware-lab>/page-history.tar.xz
```

**签名（#239，5.3.0.5 起）**：每个 Release 的 `SHA256SUMS.txt` 都用发布密钥（Ed25519）签名，签名文件是 `SHA256SUMS.txt.sig`（对 `SHA256SUMS.txt` 原字节的签名，64 字节的标准 base64 加换行）。

- 签名一定是最后一步：`build-installer.sh` 会重写 `SHA256SUMS.txt`（加入 4 个安装器），所以 `sign-release.sh` 必须在它之后跑。它先跑 `check-release-manifest.sh`：`sha256sum -c` 校验清单；清单每一行都是 `<sha256>  <单个文件名>`，名字完整比对（`X-Update.img.bak` 不算 `X-Update.img`），只允许 `*-Update.img`、`*-Data-Bundle.tar.gz`、`EngineX-Installer-*`、`RELEASE-TAG.txt`，不许重复；目录里每个这类文件都必须在清单里；数量必须是 16 个 `*-Update.img`、8 个 `*-Data-Bundle.tar.gz`、4 个安装器（5.3.0.6 起退役数据包：`ENGINEX_EXPECT_BUNDLES=0`）；文件名里的版本和重发序号必须与发布 tag 一致。然后拒绝仓库里没有内置公钥的密钥、签名，再用内置公钥并按发布 tag 验一遍。
- 发布 tag 绑定：文件名证明不了什么（5.4.0.6 之前也不带 `-rN`），而 tag 来自没有签名的发布页面，所以清单里有一行 `RELEASE-TAG.txt`，内容是 tag 加换行（`build-release.sh` 写出这个文件，并列入 `SHA256SUMS.txt`）。碟机和安装器核对它看到的 tag 的哈希与清单里这一行是否一致：一份真实签名的 r1 清单放在 r3 的标签下会被拒绝（#239 复核）。碟机还要求这个 tag 比已装版本新，不会回退。
- 私钥只在编译机上，root 专用（`0600`，PKCS#8 PEM，生成命令 `umask 077 && openssl genpkey -algorithm ed25519 -out /root/.config/enginex/release.key`）；工具从环境变量 `ENGINEX_RELEASE_KEY` 读路径，从不打印密钥内容；不写进仓库、聊天、日志。agent 不接触私钥。
- 公钥（`openssl pkey -in <私钥> -pubout`）写在 `internal/releasesig/keys.go` 的 `TrustedPublicKeysPEM` 列表里，构建进碟机和安装器（2026-11-13 起已内置发布公钥）。**没有内置公钥时 `build-release.sh`（公开发布，第 3 个参数 `none`）直接停止，门禁也会失败**：否则每台碟机都会拒绝这个版本。
- 换密钥（轮换）：第 N 版把新旧两个公钥都放进列表，仍用旧密钥签名；旧密钥签名的版本能装上新列表的碟机后，第 N+1 版起改用新密钥签名，再从列表去掉旧公钥。密钥泄漏时：立即发一个带新公钥的新版本（见 `SECURITY.md`），并在 Release Notes 说明升级办法。
- 过渡：5.3.0.4 及更早的碟机不验签，照旧安装；Release 里多出的 `SHA256SUMS.txt`、`SHA256SUMS.txt.sig` 不影响它们（门禁的旧版本阶段验证这一点）。5.3.0.5 及以后的碟机和安装器要求签名有效。
- 5.3.0.5 起屏幕在线更新不再把下载地址交给原厂更新器（`UpdateFromUrl`）：碟机自己下载、按已验签清单核对 SHA-256 后再应用（一代机 `az01-update --file`，二代机数据包安装）。原因：原厂更新器自己重新下载文件，只检查镜像里自带的完整性字段，签名绑不到真正刷入的字节。

`build-release.sh` 抽 qrc 时用 `qemu-arm -L <rootfs>` 跑 Engine 的静态初始化，编译机装了不带 binfmt 的 `qemu-user`（`--no-install-recommends`）。不要装 `qemu-user-binfmt`：注册了 `qemu-arm` 的 binfmt 会盖过原生执行，门禁会退回软模拟。

第 3 个参数在公开发布时**必须是 `none`**：公开镜像不能内置任何人的 SSH 公钥（#46）。只有维护者自用的私有镜像才传公钥文件，且私有镜像不能上传到 Release。

输出目录必须不存在、且不在任何 git 工作区里。当前版本产出 **8 个一代 `*-Update.img`、8 个二代 `*-Update.img`、4 个平台 `EngineX-Installer-<VERSION>-*`、汇总全部 20 个产物的 `SHA256SUMS.txt`，以及它的签名 `SHA256SUMS.txt.sig`**，加上 `RELEASE-TAG.txt`（也在清单里）。上传共 23 个文件：20 个产物 + `RELEASE-TAG.txt` + `SHA256SUMS.txt` + `SHA256SUMS.txt.sig`。

For 5.3.0.5, run all three build steps in that order: firmware, installer archives, then signing. `sign-release.sh` pins the root-only key path itself; callers do not select another key. `RELEASE-TAG.txt` is written by `build-release.sh` and included in the final signed manifest.

## 4. 校验镜像

- 三个镜像组各抽一个，`python3 tools/az01-packer/az01_packer.py unpack <img> --output <新目录>` 要输出 `"verified": true`。
- 在解包出的 `rootfs.ext2` 里用 `debugfs -R "cat <路径>"` 核对：`/etc/enginex/version.txt` 是 `<VERSION>`，本次修改的文件确实在镜像里。
- **开机画面（必做）**：三个一代镜像组（`SC5000`、`SC6000`、`PRIME4`）各跑 `python3 -I tools/splash/splash_tool.py decode --input <解包目录>/splash.payload --stock <同组官方解包目录>/splash.payload --output /tmp/splash-<组>.png`，逐个打开核对画面正立且右下角版本号是 `<VERSION>`（#226）；二代镜像核对界面包里的 `img/SplashScreen.png` 也是 `<VERSION>`。
- 同一组的机型 sha256 应相同：

| 镜像组 | 机型（前缀，板号） |
| --- | --- |
| SC5000 | `SC5000` JP07、`SC5000M` JP08、`PRIMEGO` JP11 |
| SC6000 | `SC6000` JP13、`SC6000M` JP14 |
| PRIME 4 | `PRIME4` JC11、`PRIME2` JC16、`MIXSTREAMPRO` NH08 |

## 4b. 发版门禁：上一版在线升级 → 新版开机全功能验收（硬性，不过不发）

教训（5.3.0.1）：官方 5.3.0 删掉了 `etc.mount` / `var.mount`，`enginex-prepare.service` 上的 `Requires=` 因此失败。从 5.0.4.2 在线升级后，UI 包、版本号和 SSH 全部失效，而单测和镜像抽查都没发现。碟机多在俱乐部现场用，这类问题不能留给用户自己去踩。

教训（5.3.0.1 重发）：Engine 5.3.0 强制打开 Qt 的 QML 磁盘缓存（`QML_FORCE_DISK_CACHE` 盖过我们的 `QML_DISABLE_DISK_CACHE`），缓存放在 `/data/AppDataUser/AIR Music Technology/Engine/.cache/qml`，只按源文件时间戳判断是否过期。实机曾经在没有 UI 包的情况下跑过一次 Engine，留下了原厂缓存；之后 hook 日志照样显示「48 files」，界面却一直是原厂的。门禁以前只数 hook 日志，没看渲染结果，所以没发现。现在 hook 按内容给替换的 qrc 文件打时间戳，门禁先种下原厂旧缓存，再读实际渲染出的节点。

5.3.0.5 development: EngineX bytecode belongs in `ui/qml-cache`; the guard clears the legacy shared cache before stock handback. The gate must find private `.qmlc` files and no shared ones, and seed both caches for its power-cut reboot. See `docs/stock-handback-investigation.md`.

教训（5.3.0.4 候选）：`f6b87f8` 新增 `0x16fbc38` hook 站点排除静音影子槽参与 `MASTER` 选举后，只验了「影子副本不抢 MASTER」，没验早已修好的「两台真碟机之间手动切换 MASTER」，结果双机同时显示 `LEAD` 且按 `MASTER` 键无效。任何对共享机制（`MASTER`/Sync 选举、hook 站点、header 布局、patch 字典）的修改必须同时回归相邻既有行为，不得只测本次单点目标。

Lesson (`v5.4.0.3-r5` to `v5.4.0.4-r3`, #451): every deck mounts `/` read-only, but both gates and nearly every Engine sandbox had a writable root. A hook that judged `/` by its mount refused the deck's own library, so no streamed track got its Stems on any deck, and everything was green. Both gates now source `tools/az01-packer/deck-root.sh` and call `deck_root_readonly "$R"` as the last step before the deck's first program; only the paths a deck can write stay writable. Both also import a file from the streamed-Stems folder under `/data` and require its row in the deck's own `m.db`. A new script that runs Engine does the same: `test_deck_root.py` fails on one without it, and lists the older sandboxes that still have a writable root. If something breaks in a sandbox because of the read-only root, first find out whether it is broken on a deck too; do not make the root writable again.

- 自定义 unit **不得对官方单元用硬依赖**（`Requires=` / `BindsTo=` / `Requisite=`），因为新底包可能删掉它。挂载用 `RequiresMountsFor=<路径>`（只对底包真有的挂载单元生效），其余用 `Wants=` + `After=`。`rootfs_audit.py` 把违反的写法记为 FAIL。
- **适配新官方底包时先过一遍 [`docs/OFFICIAL-BUGS.md`](../../docs/OFFICIAL-BUGS.md)**：里面是我们替官方修的 bug。逐条在官方原版程序上跑它的检查：bug 还在，才把我们的修复移植过去；官方已修好，就不给这个版本填地址，并在表里写上官方从哪个版本修好的。同一个 bug 修两遍会变成新 bug。
- **适配新官方底包时，以及每次发版（含同版本重发）**，都在第 4 步之后跑门禁。三个镜像组各跑一次，旧镜像用同一机型的**上一个已发布版本**：

```sh
# 编译机上以 root 运行，在 remote-build 同步过来的仓库根目录
bash tools/az01-packer/release-gate.sh \
  <上一版目录>/SC5000-<OLD>-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img \
  <新输出目录>/SC5000-<VERSION>-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img <VERSION> /var/tmp/enginex-gate-<短说明>
# SC6000 组用 SC6000 JP13，PRIME 4 组用 PRIME4 JC11；工作目录每次用新的
```

退出码为 0、`results.txt` 里没有 `FAIL`，才能进第 5 步。

- **Second-generation gate (`tools/az01-packer/release-gate-gen2.sh`, required, same pass rule: exit 0 and no `FAIL`)**. The Gen-1 gate above unpacks the image's own rootfs; a Gen-2 deck keeps the official read-only rootfs and its `*-Update.img` is a 128-byte header plus a `/data` bundle, so it has its own script (a `GEN2=1` mode of `release-gate.sh` would have put a conditional into every phase). Run it for one armhf model (SC LIVE 4, `SCLIVE4` JP21; add PRIME 4+, `PRIME4PLUS` JC11S, when it is cheap) and one AZ04 model (`SYSTEMONE` RMZ2 or `PRIME4G2` JP24), every release and every same-version re-release, after step 4 and next to the three Gen-1 runs:

```sh
# On the build host as root, from the repo root (needs the firmware lab: ENGINEX_LAB, default <firmware-lab>)
flock /var/lock/enginex-heavy.lock bash tools/az01-packer/release-gate-gen2.sh \
  <lab>/release-<OLD>/SCLIVE4-<OLD>-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img \
  <new output dir>/SCLIVE4-<VERSION>-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img <VERSION> /var/tmp/enginex-gate2-<short name>
# SYSTEMONE (RMZ2) or PRIME4G2 (JP24) for AZ04, PRIME4PLUS (JC11S) as the second armhf model; a new work directory each time
```

  - **Stock base**: the model's official 5.4.0 rootfs is cut out of the lab's stock image (`<lab>/fw-<BASE>-gen2/<PREFIX>-<BASE>-Update.img`, else `<lab>/fw-<BASE>/`; override with `GATE_STOCK_IMG`), mounted read-only, with a real ext4 `/data`. The lab is never written to.
  - **Baselines**: `<lab>/release-<OLD>/` holds the previous release's Gen-2 images `SCLIVE4`, `PRIME4PLUS`, `PRIME4G2` and `SYSTEMONE` next to the three Gen-1 images. They are the public Release assets, downloaded with `gh release download v<OLD> --repo Cd1s/EngineX-OS -p '<PREFIX>-*'`, checked against that Release's `SHA256SUMS.txt`; the checked lines are kept in `<lab>/release-<OLD>/SHA256SUMS.gen2.txt`.
  - **Phases**: (0) static: image header, payload digest, `SHA256SUMS`, model, version, release tag and ELF machine of every program of both images; the new bundle is installed on a scratch `/data` and activated, and the units it generates are audited with `rootfs_audit.py`'s rules (no hard `Requires=`/`BindsTo=` on a stock unit, `Wants`/`After` targets and `Exec*` commands exist, script tools exist), `systemd-analyze verify --root` is empty, every dynamic program resolves its libraries in the stock rootfs, `sh -n` of the scripts and of the activated engine script. (1) old: the previous release's `install.sh` on a blank `/data`, activation, boot (stream-sync, guardian, Engine plus hook); a local TLS GitHub mock offers the new release signed by a throwaway key; the previous deck verifies the signature, downloads the image, compares the signed SHA-256 and installs the bundle itself (Gen-2 never hands the file to the stock updater), keeping the SSH key, settings, state and music. (2) new: reboot on the same `/data`, activation, a stock Engine run that plants the stale QML cache, Engine plus hook under the `5.4.0-sclive4` (armhf family) or `5.4.0-az04` table, patch and DSP counts, the QML probe's rendered nodes (About version, Streaming rows, Control Center tiles), daemons, WebUI endpoints, Stems, rb-bridge, the next online update (version +1) offered, then the unsigned, wrong-key, edited-list, tampered-image and old-list-under-new-tag releases (#239), each refused with `install.sh` never run and the bundle unchanged, then a hard power cut. (3) boot2: second boot after the power cut (dirty QML cache purged, no false safe mode, settings and library persist, hooks, daemons, clean stop).
  - **Expected values**: `GATE_EXPECT_APPLIED` defaults per model in `release-gate-gen2.sh` (36 for SC LIVE 4, 28 for AZ04, 33 for PRIME 4+ since #360 added one Engine Link site to every table; 5.4.0.4 measured 35, 27 and 32), with `GATE_EXPECT_DSP` at 21. Change them only when the base or the hook site table changes, and record why.
  - **Limits, not bugs**: every Gen-2 model gets the live-UI checks. The sandbox-only identity fixture supplies the one deck answer the stock Engine needs before starting its UI; if the fixture does not match, the Engine stays at `TestApp` and the rendered-screen, Engine-liveness, QML-bytecode and safe-mode checks FAIL. Hook, patches, daemons and endpoints remain checked as before; the ALSA one-shot activation hook itself stays in `test_sclive4_bootstrap.sh` stage 1 (the gate runs `boot-activate.sh` directly); eMMC flashing, the stock USB/installer flow, a real reboot and the stock updater's own verification are never exercised (real-deck pass, step 8).
  - **Identity fixture (all Gen-2 models, sandbox only)**: the stock armhf and AZ04 Engines exit with `TestApp` before their UI when they cannot read the deck's SoC identity. The gate builds `tools/az01-packer/cc-fit-identity.c` on the host, preloads it for every Gen-2 model and never ships it: it turns that one predicate into "true" at a per-build site (5.3.0-sclive4 `0x3a6794`, 5.4.0 `0x3d6df4`, 5.4.0-az04 `0x5814e0`), only when the Build ID and the original first two instructions both match; any other Engine exits 127. A new base Engine needs its own site (match the predicate's prologue and its single caller against the previous build) and a row in `IdentityFixtureTests`; the guard test checks the bytes, refusal paths and architecture-specific replacement against synthetic PIEs.
  - **Same-version `-rN` dry run**: `python3 tools/az01-packer/gen2_gate_tool.py retag-image <img> <out> v<VERSION>-rN` makes a well-formed copy of an image whose bundle `release-tag` is the `-rN` tag (same version, same programs). Feed it as `<new .img>` with the original image as `<previous .img>` and `GATE_RELEASE_TAG=v<VERSION>-rN` (SYSTEM ONE is the quick model, about 6 minutes). The online-update step waits for the new version, the new release tag and a changed `SHA256SUMS`, not for the version alone, which both images already carry.
  - **Guard tests**: `python3 -m unittest tools/az01-packer/test_gen2_gate_guards.py` cuts the gate's guard functions out of the script and runs them with the situation each exists for, applies a table of mutants (guard inverted, deleted, commented out) that must each fail a scenario, and runs the identity fixture natively on a test PIE (needs gcc; checks the unknown-build exit, the original-instruction check, the page restored to read+execute and that other executables are left alone). Run it after every change to the gate.
  - **Broken-input control**: `python3 tools/az01-packer/gen2_gate_tool.py break-image <img> <out> requires|corrupt` makes a well-formed image whose generated unit hard-requires `var.mount` (the 5.3.0.1 failure) or an image with one payload byte flipped. Feeding either as `<new .img>` must end in `FAIL`; run it after changing the gate itself.

运行位置：门禁在编译机上原生跑（armhf 直接执行，不经 `qemu-arm`）。旧的 x86 编译机上 Engine 每次启动要 60–90 秒，ARM 编译机上约 2 秒。`release-gate.sh` 在没有注册 `qemu-arm` binfmt 且 `uname -m` 是 `aarch64`/`arm*` 时原生执行；在 x86 上仍要求带 F 标志的 `qemu-arm` binfmt。门禁全部在 `unshare -m -n -p` + chroot 里运行，挂载的是两个镜像解包出的**真实 `rootfs.ext2`**，宿主的 `/proc`、`/sys` 不会被写到：

| 阶段 | 检查 |
| --- | --- |
| 静态审计 | 新 rootfs 里所有自定义 unit 的 `Requires/BindsTo/Wants/After/Slice` 目标、`Exec*` 与 `EnvironmentFile`、脚本解释器和脚本里的绝对路径工具、suite 直接调用的工具（`exec.Command`）是否真实存在；`command -v` 可选工具缺失记为 WARN（例如 `iw` 缺失时，关闭 Wi-Fi 省电的分支从不执行）；宿主 systemd 再用 `systemd-analyze verify --root` 把所有自定义 unit 和带 drop-in 的官方 unit 解析一遍（5.3.0.1 第一次构建时它报出了 `Unit var.mount not found`），输出必须为空；overlay 里每个动态 ELF 跑 `ld.so --list`；engine 脚本不再强制 100 Mbps；所有 Engine 脚本过 `sh -n` |
| 上一版在线升级 | 旧 rootfs + 空 `/data`：etc-reset → prepare → stream-sync + Engine（带 UI hook）；本地 TLS GitHub mock 发布新版；`/v1/enginex/update` 发现新版 → `?apply=1` → Engine 以 `UpdateFromUrl` 退出 → 官方 engine 脚本 → `az01-update --net` 下载并校验新镜像，并进入 Applying；作为对照，翻转一个字节的镜像必须在 Verifying 阶段被拒绝 |
| 新版开机 | 同一个 `/data` 换成新 rootfs：etc-reset → prepare（检查版本号、UI 包、SSH host key 保留）→ `enginex-debloat --apply-runtime` → `enginex-perf-tune` → `sshd -t` → safe-mode 下先跑一次原厂 Engine，在 `/data` 留下原厂 QML 缓存（复现 5.3.0.1 实机故障）→ stream-sync / deemixd / rb-bridge / engine-guardian / storage-discover / edisksd + hook → Engine + UI hook |
| 签名（#239） | 门禁按上一版镜像是否带验签（二进制里有 `SHA256SUMS.txt.sig`）选择它的更新方式：5.3.0.4 及更早走原厂更新器，5.3.0.5 及以后走签名路径并在沙箱里换上一次性公钥。镜像里的 `enginex-suite` 内嵌了仓库里的发布公钥（门禁在沙箱的二进制副本里把它换成一次性公钥，其余字节不变，所以测的是真实发布的二进制）；`build-release.sh` 后的清单由 `enginex-sign` 用一次性私钥签名，模拟发布的 Release 带 `SHA256SUMS.txt` 和 `.sig`：上一版（不验签）照旧装得上带签名文件的 Release；新版下一次在线更新验签通过、下载并按签名清单核对后进入 `az01-update --file`；无签名、他人签名、签名后改过的清单、镜像被改一个字节、真实签名的 r1 清单放在 r3 标签下，这五种发布各自被拒绝，屏幕给出对应提示，`az01-update` 一次也没被调用 |
| 新版功能 | QML 替换数等于 UI 包文件数 + 1（门禁探针）；探针 `tools/az01-packer/gate-ui-probe.qml`（只在沙箱里替换原厂 `QmlWarnings.qml`，不进镜像）读取 Engine 实际渲染的节点：Settings → Services → Streaming 显示包里的 Deezer、SoundCloud 和 Beatport 各一行、原厂 Tidal 隐藏，About 显示 `EngineX OS <VERSION>`，控制中心有波形磁贴；Engine 补丁 16 处（TidalAPI 网关、Stems 等），21 个 DSP guard（含 Flanger 补偿 #54、主输出软限幅 #58），SQLite hook 已装，无 QML 加载错误、无崩溃，各守护进程存活；`/v1/enginex/ui`、`POST /au/oauth2/token`、deemixd `/healthz` 正常；stems-probe 与 `stems-processor` 完成握手和分轨；rb-bridge 转换 Rekordbox 导出；fsck.hfsplus 可执行；下一次在线升级（mock 发布 `<VERSION>` 末位 +1）同样走通 |

- 预期值随底包变：`GATE_EXPECT_APPLIED`（默认见 `release-gate.sh`：独立播放器 JP07/JP08/JP13/JP14 为 24，一体机为 31，NH08 Mixstream Pro 为 33（#360 给每张表加了一处 Engine Link 站点）；一体机多出的是 #206 录音补丁和 #207 Reverb 衰减补丁等。`v5.4.0.3-r5` 三组门禁实测 23/23/30（r4 为 22/22/31，#480 换掉了旧的只读站点，并加入了播放器专用的 jog 与输出重采样站点））、`GATE_EXPECT_DSP`（默认 21）、`GATE_LANG`（默认 `zh-Hans`）。一代 5.3.0 的常驻 hook 站点表增加到 20 项，因此同步更新补丁数默认值。只有底包或 hook 站点表变了才改，并写进变更记录。
- 沙箱里不真正执行、而是由记录 shim 代替的命令：`kexec`、`systemctl`、`reboot`、`encrypt-fs.sh`（对 `/data` 做 fscrypt，失败时会触发 Factory Reset）、`az01-update --erase-data`。`planck-remote-screen` 在沙箱里没有显示，它的 shim 改调 `az01-update --net`，两者用的是同一个 libaz01-prog 下载与校验代码。沙箱里没有 eMMC，`Applying` 之后会报 `unsupported operation`，这是预期结果，记为 INFO。真实刷写和重启仍需按第 8 步在实机上抽查。
- 另外两处是沙箱本身的限制，不是 bug：qemu-user 下 `/proc/PID/cmdline` 前面多出解释器路径，所以门禁在 `/usr/local/sbin` 放了一个去掉这个前缀的 `pkill`（原生运行时没有前缀，shim 原样匹配）；Engine 会把伪造的 ttyS0（IRQ 41）绑到 CPU 0，门禁用 tmpfs 盖住沙箱里的 `/proc/irq`，否则会改到宿主的 IRQ，宿主没有这个 IRQ 时 Engine 直接 abort；没有 udev 时 edisksd 会自行退出，所以门禁只验证 hook 能在 `LD_BIND_NOW=1` 下预加载，挂载流程由 `test_edisksd_hook.c --mounts` 覆盖。
- 证据在工作目录：`results.txt`、`audit.txt`、`old-*.log` / `new-*.log`、`*-shim.log`。二代门禁的证据同名（另有 `*-image.json`、`systemd-verify.txt`）。摘要写进 `docs/ISSUE-FIXES-*.md`。
- **无回归检查（必做）**：三组一代门禁和二代门禁（`release-gate-gen2.sh`）通过后、进入第 5 步发布前，必须逐项对照 [`docs/REGRESSION-CHECKLIST.md`](../../docs/REGRESSION-CHECKLIST.md) 核验全部自动化项与沙箱/实机项，并把结果写入 `docs/ISSUE-FIXES-<VERSION>.md`。任何新修复不得破坏旧修复或弱化既有单测；在实机上新发现的 bug 必须在同一轮向 `docs/REGRESSION-CHECKLIST.md` 追加一行。

## 5. Tag 与 GitHub Release

在编译机上直接上传全部 23 个文件（20 个产物 + `RELEASE-TAG.txt` + `SHA256SUMS.txt` + `SHA256SUMS.txt.sig`；那边 `gh` 已登录 `Cd1s`，不用把镜像拉回本机）：

```sh
# 资产清单以 SHA256SUMS.txt 为准（5.4.0.1 起共 20 个：16 个 *-Update.img + 4 个 EngineX-Installer-*）
# 新版本
gh release create v<VERSION> --repo Cd1s/EngineX-OS --title "EngineX OS <VERSION>" \
  --notes-file notes.md --target <提交> --latest \
  $(awk '{print $2}' SHA256SUMS.txt) SHA256SUMS.txt SHA256SUMS.txt.sig
# 同一版本修复重发（注意：--clobber 只覆盖同名文件；清单里已没有 *-Data-Bundle.tar.gz，若覆盖的旧 Release 仍带它们，需用 gh release delete-asset 清理残留资产）
gh release upload v<VERSION> --repo Cd1s/EngineX-OS \
  $(awk '{print $2}' SHA256SUMS.txt) SHA256SUMS.txt SHA256SUMS.txt.sig --clobber
```

- Release Notes 必须包含完整的 **20 个产物 SHA-256 对照表**（8 款一代 `*-Update.img`、8 款二代 `*-Update.img`、4 平台 `EngineX-Installer`；`*-Data-Bundle.tar.gz` 自 5.4.0.1 起退役），每次重发都要换成新值。
- tag 指向记录这次发布的提交：`git tag -f v<VERSION> <提交> && git push -f origin v<VERSION>`（同一版本重发时移动 tag）。
- 新版本要设为 `--latest`，碟机与安装器读的 `releases/latest` 才会指向它。README 与官网的链接写明了 tag，由 `python3 tools/site/release_links.py <tag>` 写入，`--check` 核对。

## 6. 发布后核对与 Issue 通知

```sh
gh release view v<VERSION> --repo Cd1s/EngineX-OS --json assets -q '.assets[] | "\(.digest) \(.name)"'
```

- 上传后在别处下载 `SHA256SUMS.txt` 和 `.sig`，用 `go run ./cmd/enginex-sign --verify SHA256SUMS.txt` 验一遍（`5.3.0.5` 起）。
- 每个资产的 digest 与 `SHA256SUMS.txt`、Release Notes 表格、`docs/ISSUE-FIXES-<VERSION>.md` 完全一致（`5.4.0.1` 起共 23 个资产：20 个产物 + `RELEASE-TAG.txt`、`SHA256SUMS.txt`、`SHA256SUMS.txt.sig`）。
- 新版本时，抽查 README 与官网 `enginexdj.com` 里的下载链接：`curl -sIL <链接> | grep -i "^HTTP"` 最终是 200。
- 在 `docs/ISSUE-FIXES-<VERSION>.md` 记录：日期、范围、原因、验证、构建提交、全部 20 个产物 sha256、门禁结果、回滚点（上一次构建的提交）、实机影响。
- 在本次发布解决或包含的所有关联 GitHub Issues 下逐条留言告知 `v<VERSION>` 已发布、修复点摘要与下载/升级方式。

## 7. 隐私与版权

- 提交、Release Notes、日志里不出现私钥、Token、Deezer ARL、密码、维护者的私有域名和内网主机名。私有域名清单不写进仓库，发版前向维护者确认并 `git grep` 为 0 命中。
- 不提交官方固件、解包的 rootfs、原厂二进制（`.gitignore` 已拦截 `*.img`、`*.ext2`、`*.payload` 等）。

## 8. 实机（可选）

- 实机只做热部署和只读核对；部署前先备份被替换的文件。
- 实机验收时必须跑完 [`docs/REGRESSION-CHECKLIST.md`](../../docs/REGRESSION-CHECKLIST.md) 中的实机必检项（包括标有 `[NO AUTOMATED TEST]` 的跨机手动 `MASTER` 互切、原厂 `LOAD` 流媒体播放、按键灯目测等），并将结果写入 `docs/ISSUE-FIXES-<VERSION>.md`。
- 测碟机端在线更新时，要把实机两个 `version.txt`（`/data/enginex/version.txt` 和 `/etc/enginex/version.txt`）临时改成比 `<VERSION>` 旧的版本才会出现更新提示；`/etc` 那份用 bind mount 临时文件，重启即恢复。

## 9. 发版后与日常编译垃圾清理（必做，防磁盘与 tmpfs 爆满）

每次发版上传完成后（或大规模沙箱/门禁测试结束后），**必须立即清理编译机（及 x86 编译机、本机 `/tmp`）上的编译、门禁、解包临时目录与 Go 缓存**，只保留 `<firmware-lab>/` 固定实验材料、`~/.cache/enginex-hfsplusx/`、`~/.cache/enginex-apfs-fuse/`、`~/.cache/enginex-lklfuse/` 与当前最新版的 3 个门禁基准 `.img`：

```sh
sshctl run "${BUILD_HOST:?set BUILD_HOST to the build host alias}" --no-stdin --argv sh -c '
set -eu
# 1. 将本次发布的 3 个代表镜像（JP07、JP13、JC11）存入 enginex-lab/release-<VERSION> 供下次门禁作 <OLD> 基准，并删除旧版 release-* / databundle-*
mkdir -p <firmware-lab>/release-<VERSION>
cp -f <新输出目录>/SC5000-<VERSION>-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img \
      <新输出目录>/SC6000-<VERSION>-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img \
      <新输出目录>/PRIME4-<VERSION>-EngineX-OS-Denon-PRIME-4-JC11-Update.img \
      <新输出目录>/SHA256SUMS.txt \
      <firmware-lab>/release-<VERSION>/
# The Gen-2 gate baselines (SCLIVE4, PRIME4PLUS, PRIME4G2, SYSTEMONE) are kept the same way, with their own checksum file.
cp -f <新输出目录>/SCLIVE4-<VERSION>-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img \
      <新输出目录>/PRIME4PLUS-<VERSION>-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img \
      <新输出目录>/PRIME4G2-<VERSION>-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img \
      <新输出目录>/SYSTEMONE-<VERSION>-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img \
      <firmware-lab>/release-<VERSION>/
grep -E ' (SCLIVE4|PRIME4PLUS|PRIME4G2|SYSTEMONE)-' <新输出目录>/SHA256SUMS.txt > <firmware-lab>/release-<VERSION>/SHA256SUMS.gen2.txt
for r in <firmware-lab>/release-* <firmware-lab>/databundle-*; do
  [ "$r" = "<firmware-lab>/release-<VERSION>" ] && continue
  rm -rf "$r"
done

# 2. 清理 /root/build 下除 enginex-lab 外的所有 remote-build 临时工作区
for d in /root/build/*; do
  [ "$d" = "<firmware-lab>" ] && continue
  rm -rf "$d"
done

# 3. 清理 /var/tmp 与 /tmp 下的所有门禁、沙箱、解包临时目录（保留 systemd-private-* 与活跃会话）
for p in /var/tmp/*; do
  case "$(basename "$p")" in
    systemd-private-*) continue ;;
    *) rm -rf "$p" ;;
  esac
done
for p in /tmp/*; do
  case "$(basename "$p")" in
    systemd-private-*|tmux-*|ssh-*) continue ;;
    *) rm -rf "$p" ;;
  esac
done

# 4. 清理 Go 编译与测试缓存并核对剩余空间（根分区可用空间应 >140G，/tmp 接近 0%）
. /etc/profile.d/buildtools.sh && go clean -cache -testcache
df -h / /tmp /var/tmp
'
```

- **禁止删除的固定实验目录（`<firmware-lab>/`）**：`fw/`、`fw-5.3.0/`、`fw-5.3.0-gen2/`、`5.0.4/`、`5.3.0/`、`sclive-5.0.4/`、`sclive4-rea61-followup/`、`systemone-analysis/`（含已解包的 `rootfs/`）、`deps-sqlite/`、`sbin/`、`page-history.tar.xz`、`deep-symmetry-archive/` 以及当前最新版的 `release-<VERSION>/`。
