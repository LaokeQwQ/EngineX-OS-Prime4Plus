# AZ01 离线工具

Python 3 标准库实现容器解析；文件系统操作需要 `debugfs`、`e2fsck`（e2fsprogs），公钥检查需要 `ssh-keygen`，生成不可知随机密码哈希需要 `openssl`。不挂载文件系统、不运行固件程序、不刷机、不访问块设备。所有二进制输出必须在 git 工作树外，输出已存在时拒绝覆盖。

已实测的输入是 SC5000 5.0.4，SHA-256 为 `52e8526bbfd273e5185b5d8c2a9cbe32436c3acd1c77dcfde97e40a34c5b24d7`。实现只接受已核实的 **AZ01 wire version 1** 及 `splash → recoverysplash → rootfs → EOF` 布局（最后一条记录可按 8 字节补零后接 EOF）；更新器内部将此类称为 v2。4.3.4 是 FIT/FDT，未知 wire version、签名格式及其他分区布局全部拒绝，不能用此工具重打包。

官方 5.0.4 底包分三组，组内逐字节相同，Engine 都是同一构建（BuildID `af073865…`，ARMv7），`info` 的 `models` 字段列出型号：

| 底包 | compatible | 型号 | 建议发布文件名 |
|---|---|---|---|
| `SC5000` / `SC5000M` / `PRIMEGO-5.0.4-Update.img` | `jp07` `jp08` `jp11` | SC5000、SC5000M、PRIME GO | `EngineX-OS-5.0.4.1-SC5000-SC5000M-PRIMEGO-Update.img` |
| `SC6000` / `SC6000M-5.0.4-Update.img` | `jp13` `jp14` | SC6000、SC6000M | `EngineX-OS-5.0.4.1-SC6000-SC6000M-Update.img` |
| `PRIME4` / `PRIME2` / `MIXSTREAMPRO-5.0.4-Update.img` | `jc11` `jc16` `nh08` | PRIME 4、PRIME 2、MIXSTREAM PRO | `EngineX-OS-5.0.4.1-PRIME4-PRIME2-MIXSTREAMPRO-Update.img` |

每个包只能从同组的官方底包生成，compatible 列表原样保留，工具不提供改写目标型号的功能：把一组的 rootfs 刷到另一组硬件上可能变砖。SC LIVE 2（`SCLIVE2-5.0.4-Update.img`）是带软件签名的 `AZ0x` 容器（无硬件 eFuse 熔断，原厂升级程序在软件层先校验 `denon-1` / `rane-1` 容器签名，改过的无签名镜像在 `Verifying` 阶段即被软件拒绝、不会写入），因此 `az01_packer.py` 明确拒绝（`AZ0x` 容器解析见 `az0x_packer.py` / `az04_packer.py`）。

整套发布镜像用 `build-release.sh` 生成（在编译机上、仓库根目录执行）：它把五个工具编成一个 ARMv7 静态 `enginex-suite.xz`（rb-bridge、stream-sync、engine-guardian、stems-processor、enginex-deemixd），把 UI 包打成 `ui-packs.tar.xz`，与 `rootfs-overlay` 和 `fsck.hfsplus` 组成 overlay。每组底包只打一次，然后按 `<型号前缀>-<版本>-EngineX-OS-<品牌型号>-Update.img` 复制成各型号的文件名（Engine 在 U 盘上按 `<前缀>-<数字和点>-…Update.img` 找包）。最后逐个 `info` 校验，并生成 `SHA256SUMS.txt`。

```bash
sh tools/az01-packer/build-release.sh 5.4.0.6 <firmware-lab>/fw-5.4.0 \
  /path/to/one_key.pub /path/to/fsck.hfsplus <firmware-lab>/release-5.4.0.6
```

公开发布的最后两步：`build-installer.sh <版本> <输出目录>` 把 4 个安装器加进 `SHA256SUMS.txt`，然后 `ENGINEX_RELEASE_KEY=<发布私钥文件> sh tools/az01-packer/sign-release.sh <输出目录>` 用 Ed25519 发布密钥签名，写出 `SHA256SUMS.txt.sig`（#239，5.3.0.5 起碟机和安装器都要求签名有效；必须在 `build-installer.sh` 之后，因为它会重写清单）。仓库里没有内置发布公钥时 `build-release.sh`（第 3 个参数 `none`）直接停止。

镜像首次启动（以及每次换版本）时，`enginex-prepare` 会把 `ui-packs.tar.xz` 解到 `/data/enginex/ui/{packs,icons}`，清除 safe-mode 和启动计数，并写入 `.pack-version` 和 `/data/enginex/version.txt`。`engine.service` 排在它之后启动。版本号和 UI 包归档（`.pack-id` 记录其 sha256）都没变时不会覆盖手工部署的 UI 包；同版本号重打包的镜像会重新安装。

`patch-rootfs --set-version 5.4.0.6` 写入 `/etc/enginex/version.txt`（碟机「检查更新」读取它，与 Release tag 比较）。`/etc` 刷新 epoch 由版本号和 overlay 中 `/etc` 文件内容的哈希组成：升级后首次启动会删除 `/data/system/etc/overlay` 上层里这些文件的旧副本（如现场部署过的 guard、hook、drop-in），避免旧文件遮住新镜像。overlay 带有 `usr/local/bin/enginex-debloat` 时，打包会对镜像离线执行它（`--root`），网口千兆、IRQ 亲和、禁用自动擦除和遥测屏蔽在出厂镜像里就生效。

辅助研究入口：`inspect_fit.py <4.3.4.img> [--extract-rootfs <外部新文件>]` 仅解析、校验和提取旧 FIT；`probe_performance.py <Database2/m.db>` 用只读 SQLite URI 解析随包 Demo 的 PerformanceData，输出字段/未知尾部与 blob 哈希，不修改数据库。

```bash
set -o pipefail
python3 tools/az01-packer/az01_packer.py info \
  <firmware-lab>/fw/SC5000-5.0.4-Update.img \
  | cut -c1-200 | head -40

python3 tools/az01-packer/az01_packer.py unpack \
  <firmware-lab>/fw/SC5000-5.0.4-Update.img \
  --output <firmware-lab>/unpacked-5.0.4 \
  | cut -c1-200 | head -40

# 首先将官方原包存入远端备份库，并确认返回完整 backup id。
agent-backup put <firmware-lab>/fw/SC5000-5.0.4-Update.img \
  --label enginex-before-offline-customization | cut -c1-200 | head -40

# 使用你自己的公钥路径；不传入私钥。所有操作产生新文件。
python3 tools/az01-packer/az01_packer.py patch-rootfs \
  <firmware-lab>/fw/SC5000-5.0.4-Update.img \
  --ssh-public-key /path/to/id_ed25519.pub \
  --output <firmware-lab>/custom-rootfs.ext2 \
  | cut -c1-200 | head -40

python3 tools/az01-packer/az01_packer.py repack \
  <firmware-lab>/fw/SC5000-5.0.4-Update.img \
  --rootfs <firmware-lab>/custom-rootfs.ext2 \
  --output <firmware-lab>/SC5000-custom-test.img \
  | cut -c1-200 | head -40
```

`unpack` 产生三个原始 `.payload`、解压后的 `rootfs.ext2` 和已校验的 `manifest.json`。`repack` 总是重新读取并验证官方原包；不信任外部 manifest。未修改 rootfs 的重打包逐字节返回官方原包；修改后保留所有非 rootfs 字节，只重算 rootfs 长度和 SHA-1，再解析验证输出。XZ 自带的校验由 liblzma 验证，限制单流、解压大小 2 GiB、字典内存 256 MiB。

重新压缩保留原 XZ integrity check（5.0.4 为 CRC32），采用 preset 6 / LZMA2 8 MiB 字典。block 数和压缩字节不要求等同官方；设备更新器接受性需要另行验证。标准库压缩是单线程，500 MiB rootfs 在此机上需要数分钟。

`patch-rootfs` 从原包提取新 rootfs，注入公钥、独立公钥 sshd 配置、准备服务与 `enginex.target`，不修改厂商 sshd 配置。根账号以新生成且不保留明文的随机 SHA-512 密码哈希解除账号锁定，SSH 的密码和交互认证均关闭。下层 `/usr/lib/systemd/system/multi-user.target.wants/` 启用自定义 target；准备服务等待 `/etc`、`/var`、`/data`，持久化目录为 `/data/enginex/`。公钥种子位于 `/usr/share/enginex/authorized_keys`，仅在持久化公钥文件不存在时复制；已有设备更换公钥需有意更新持久化文件。主机密钥在设备首次启动时生成，不打包共享主机私钥。

准备服务拒绝持久化目录/密钥中的符号链接；先在同分区私有临时目录复制公钥、生成主机密钥，再 rename 到持久化位置。生成失败不会发布半成品主机密钥；已有主机密钥会检查可读性，不自动更换设备身份。单元测试在 lab 重定位目录中实际运行此脚本，验证失败重试、身份保持和拒绝链接。

可以添加 `--overlay /path/to/tree` 注入普通文件，或者重复 `--service /path/to/enginex-name.service` 注册服务。后者自动创建依赖准备服务的排序 drop-in 和 target wants 链接。overlay 禁止符号链接、硬链接、特殊文件及任何受保护路径；目标文件系统中的父目录也必须是真实目录，现有符号链接和多链接文件拒绝修改。自定义服务的业务行为由调用者负责审查。

安全边界：容器只能替换最后的 rootfs；`/boot/`、任何 `uboot*`/`u-boot*`、`spl`/`spl.*`、`env`/`*.env` 路径以及 `/usr/Engine/Firmware/` 都受保护。修改前后递归比较其内容、身份/权限/所有者以及父目录身份，且检查文件系统一致性。外部编辑过的 rootfs 也经过同一比较。工具不提供绕过选项。SHA-1 一致性不等于厂商真实性；官方原包的来源和 SHA-256 必须独立核对。离线重打包通过不代表实机启动或厂商更新器接受性已经验证。

保护快照还覆盖 inode flags、链接数、时间戳、ACL/扩展属性；长属性通过 `ea_get` 读取完整值计算 SHA-256，不依赖 `ea_list` 省略值后的显示。父目录允许因新增普通子项导致大小/时间变化，其身份、权限、flags、ACL仍须保持。

重包还必须保持官方 rootfs 的镜像长度、block/inode/group 几何、UUID、features、journal/descriptor/checksum身份。禁止对外部候选做扩容、换UUID或转换文件系统特性后重包；2 GiB上限只是资源限制，不是设备分区容量。唯一的例外是发版构建用的 `--grow`（`patch-rootfs` 和 `repack` 都要传）：文件系统扩到 `GEN1_ROOTFS_KIB`（499712 KiB，61 个 8 MiB 块组），低于每台一代机 rootfs 分区已证实的容量（官方 5.0.4 的 rootfs 为 503937–504278 KiB，JP07 实机分区 512000 KiB；原厂更新器只拒绝放不进分区的数据）。除大小相关字段外，几何一律保持；扩容后扣掉 ext4 驱动自留的块（2 % 与 4096 块取小）仍须留出 16 MiB 和 4096 个 inode，否则构建失败。教训（5.3.0.5 RC）：官方 5.3.0 rootfs 加上 EngineX 后只剩 4 MiB，低于 ext4 的 4096 块保留，门禁和 nspawn 挂载的副本连一个目录都建不了。较大的自定义应用仍应部署到持久化数据分区，再通过服务启动。

```bash
python3 -m unittest discover -s tools/az01-packer -v 2>&1 | cut -c1-200 | head -40
```

## Every button of a panel, start after start (`restart-keys-probe.qml`)

`fx-led-sandbox.sh` with `FXLED_STARTS` keeps one unit alive through several starts of Engine, made as on a deck: `engine-ui-guard pre`, `launch` and `stop` with `watch` beside it (`unit-life.sh.inc`), a restart by the service, one after a changed setting (Engine quits by itself) or a power cut. `restart-keys-probe.qml` takes the list of controls from the board's own button file (`restart_keys_panel.py`), presses each, and writes down what changed on all four decks, where the knob and BACK lead, and whether BACK leaves what a press opened; the panel trace has the lights. `restart_keys_report.py` compares the starts of one unit.

```sh
FXLED_BOARD=JP07 FXLED_STARTS='first:quick,lib,role=off setting:quick,role=13 restart:quick,role=13 kill:quick,role=13' \
    FXLED_PACKS=<build_packs output> FXLED_SUITE=<armhf enginex-suite> FXLED_SECONDS=900 \
    enginex-run sandbox -- bash tools/az01-packer/fx-led-sandbox.sh <new-dir> tools/az01-packer/restart-keys-probe.qml
python3 tools/az01-packer/restart_keys_report.py <new-dir>/run
```

A start is `first|restart|setting|kill:<plan>`. In the plan: `quick` presses each button once; `held`, `twice`, `shift` add those; `lib` repeats the browse controls with the library open; `layer` presses each again after LAYER; `only=<regex>` picks controls; `role=<off|auto|13|24|12|34|1|2|3|4>` is Show Linked Player and Deck Role for this start; `number=<n>` gives the unit that player number. JP14 needs `FXLED_ENGINE_ARGS=-skipFirmwareUpdate`. The report's `--against <arm>` lists the controls that do less in any start than in the first start of that arm (a player without the linked layout), `--dead` those that did nothing, `--lights` every blink caught differently.
