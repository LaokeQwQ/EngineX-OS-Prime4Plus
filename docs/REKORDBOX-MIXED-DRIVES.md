# rekordbox and Engine on the same drive · 同盘使用 · 同碟使用

## English

**Stop automatic conversion on a Gen-2 player:** In the Web Console, tap **?**, open **EngineX features → Drives and sticks**, turn off `mount-hook`, select **Save features**, then reboot the player. This affects all drives and also turns off automatic library repair when connecting them. No folder is needed. The separate `rb-bridge` switch controls Pro DJ Link on the network.

**Stop imports and cue write-back on just one drive:** Use the empty `ENGINEX-RB-OFF` folder described below. It travels with the drive and works on both generations, including SC5000.

From the 5.4.0.3 fix for #458, a populated Engine library without verified bridge ownership stays as it is when a rekordbox export is also present. This includes a library with just one track or playlist. Blank drives and drives with only a rekordbox export still import normally. A drive with only Engine data needs no change. Existing bridge libraries continue to refresh.

1. Eject the drive from the player. On a computer, make a separate full copy of the drive, including the Engine Library and PIONEER folders. Close Engine DJ and rekordbox.
2. To keep the two libraries separate, leave a new mixed drive alone. To stop bridge imports, background updates and cue write-back on **any** drive, create an empty folder named `ENGINEX-RB-OFF` at the drive root, beside PIONEER. This wins over the merge option. It does not remove earlier imports.
3. To allow a merge, remove the OFF folder and create an empty folder named `ENGINEX-RB-MERGE` at the same level. Eject safely and reconnect to the player. The first authorized merge or verified legacy migration must first create and check a separate copy: `Engine Library/Database2/EngineX-backup-<unique suffix>/m.db`. Existing backups are never overwritten. If the database is busy, storage is full or verification fails, close the other application, free space if needed and retry. Allow space for at least another m.db and the import.
4. After a successful import, removing MERGE alone does not disable refresh. Use OFF for that. To resume, remove OFF and reconnect. These are **folders**, not files or settings in the Console.

The automatic copy contains only the database, not the music. Keep it with your independent backup. To inspect an earlier state, work on a duplicate drive with OFF enabled, all DJ software closed and the current Database2 folder saved separately. Use the matching full backup for restoration; do not mix an older database with newer SQLite journals or bridge state. A new backup cannot recover entries lost before it was made.

## 简体中文

**二代机关闭自动转换：** 在网页控制台点 **?**，打开「EngineX 功能开关 → 存储与 U 盘」，关闭 `mount-hook`，点「保存功能设置」后重启碟机。所有盘都会生效，插盘时的自动曲库修复也会关闭。无需创建文件夹。`rb-bridge` 开关控制的是网络上的 Pro DJ Link。

**只关闭某一块盘的导入和 Cue 写回：** 按下文创建空文件夹 `ENGINEX-RB-OFF`。此设置跟着盘走，一代和二代机都适用，包括 SC5000。

5.4.0.3 修复 #458 后，如果同一块盘上有 rekordbox 导出和已有内容的 Engine 曲库，且无法确认曲库由桥接功能创建，默认不合并。即使只有一首曲目或一个歌单也会保留。空盘、仅含 Engine 曲库的盘无需操作；仅有 rekordbox 导出的盘仍会正常导入，已有的桥接曲库仍会刷新。

1. 从播放器安全弹出，在电脑上完整备份整个盘，包括 Engine Library 和 PIONEER。关闭 Engine DJ 和 rekordbox。
2. 想让新混合盘上的曲库保持独立，无需操作。若要在任何盘上停用桥接导入、后台更新和 Cue 写回，在根目录与 PIONEER 同级新建空文件夹 `ENGINEX-RB-OFF`。停用优先于合并，不会删除已导入的内容。
3. 要允许合并，移除 OFF 文件夹，同级新建空文件夹 `ENGINEX-RB-MERGE`，安全弹出后插回播放器。首次合并或迁移经确认的旧版桥接曲库前，系统会先创建并校验 `Engine Library/Database2/EngineX-backup-<唯一后缀>/m.db`，不会覆盖旧备份。数据库被占用、空间不足或校验失败时会停止。关闭占用它的程序，预留至少一份 m.db 和导入内容所需的空间后再试。
4. 合并成功后，只移除 MERGE 不会停止刷新。请使用 OFF；要恢复，移除 OFF 后重插。以上标记都是文件夹。

自动备份只含数据库，不含音乐。恢复时请在副本上启用 OFF，关闭所有 DJ 软件，另存当前 Database2，使用同一时间的完整备份。不要将旧数据库与新的 SQLite 日志或桥接状态文件混用。新备份不能找回之前已丢失的条目。

## 繁體中文

**二代機關閉自動轉換：** 在網頁主控台點 **?**，開啟「EngineX 功能開關 → 儲存裝置與隨身碟」，關閉 `mount-hook`，按「儲存功能設定」後重新啟動播放機。所有磁碟都會套用，插入時的自動曲庫修復也會關閉。無需建立資料夾。`rb-bridge` 開關控制的是網路上的 Pro DJ Link。

**只關閉某一個磁碟的匯入和 Cue 寫回：** 依下文建立空資料夾 `ENGINEX-RB-OFF`。此設定跟著磁碟走，一代和二代機都適用，包括 SC5000。

5.4.0.3 修正 #458 後，如果同一個磁碟有 rekordbox 匯出資料和已有內容的 Engine 曲庫，且無法確認曲庫由橋接功能建立，預設不合併。即使只有一首曲目或一個歌單也會保留。空碟、僅有 Engine 曲庫的磁碟無需操作；僅有 rekordbox 匯出資料的磁碟仍會正常匯入，已有的橋接曲庫仍會更新。

1. 從播放器安全退出磁碟，在電腦上完整備份整個磁碟，包括 Engine Library 和 PIONEER。關閉 Engine DJ 和 rekordbox。
2. 想讓新混合磁碟上的曲庫保持獨立，無需操作。若要在任何磁碟上停用橋接匯入、背景更新和 Cue 寫回，在根目錄與 PIONEER 同層建立空資料夾 `ENGINEX-RB-OFF`。停用優先於合併，不會刪除已匯入的內容。
3. 要允許合併，移除 OFF 資料夾，同層建立空資料夾 `ENGINEX-RB-MERGE`，安全退出後插回播放器。首次合併或移轉經確認的舊版橋接曲庫前，系統會先建立並驗證 `Engine Library/Database2/EngineX-backup-<唯一後綴>/m.db`，不會覆蓋舊備份。資料庫使用中、空間不足或驗證失敗時會停止。關閉使用中的程式，預留至少一份 m.db 和匯入內容所需的空間後再試。
4. 合併成功後，只移除 MERGE 不會停止更新。請使用 OFF；要恢復，移除 OFF 後重插。以上標記都是資料夾。

自動備份只含資料庫，不含音樂。還原時請在副本上啟用 OFF，關閉所有 DJ 軟體，另存目前的 Database2，使用同一時間的完整備份。不要將舊資料庫與新的 SQLite 日誌或橋接狀態檔案混用。新備份無法找回之前已遺失的項目。
