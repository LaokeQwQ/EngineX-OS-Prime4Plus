package main

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

const (
	langEN   = "en"
	langZHCN = "zh-CN"
	langZHTW = "zh-TW"
)

type langOption struct {
	Code  string
	Label string
}

var supportedLangs = []langOption{
	{Code: langEN, Label: "EN"},
	{Code: langZHCN, Label: "简体中文"},
	{Code: langZHTW, Label: "繁體中文"},
}

func isValidLangTag(t string) bool {
	if t == "" {
		return false
	}
	for _, sub := range strings.Split(t, "-") {
		if sub == "" {
			return false
		}
		for i := 0; i < len(sub); i++ {
			c := sub[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
				return false
			}
		}
	}
	return true
}

func normalizeLangTag(tag string) (string, bool) {
	t := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(tag, "_", "-")))
	if !isValidLangTag(t) {
		return "", false
	}
	parts := strings.Split(t, "-")
	switch parts[0] {
	case "en":
		return langEN, true
	case "zh":
		if len(parts) == 1 {
			return langZHCN, true
		}
		for _, sub := range parts[1:] {
			switch sub {
			case "tw", "hk", "mo", "hant":
				return langZHTW, true
			case "cn", "sg", "hans":
				return langZHCN, true
			}
		}
		return "", false
	default:
		return "", false
	}
}

// requestLang resolves the UI language for an HTTP request.
// Explicit ?lang= overrides Accept-Language; non-zh* requests default to English.
func requestLang(r *http.Request) string {
	if r == nil {
		return langEN
	}
	if q := r.URL.Query().Get("lang"); q != "" {
		if l, ok := normalizeLangTag(q); ok {
			return l
		}
	}
	hdr := r.Header.Get("Accept-Language")
	if hdr == "" {
		return langEN
	}
	type pref struct {
		lang  string
		q     float64
		order int
	}
	var prefs []pref
	for i, part := range strings.Split(hdr, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		segs := strings.Split(part, ";")
		tag := strings.TrimSpace(segs[0])
		q := 1.0
		badQ := false
		for _, s := range segs[1:] {
			s = strings.TrimSpace(s)
			if strings.HasPrefix(strings.ToLower(s), "q=") {
				v, err := strconv.ParseFloat(strings.TrimSpace(s[2:]), 64)
				if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
					badQ = true
					break
				}
				q = v
			}
		}
		if badQ || q <= 0 {
			continue
		}
		if l, ok := normalizeLangTag(tag); ok {
			prefs = append(prefs, pref{lang: l, q: q, order: i})
		} else if tag != "*" {
			// Record unsupported explicit tags (e.g. es-ES) so a lower-q zh fallback
			// does not override a user's primary non-Chinese language.
			prefs = append(prefs, pref{lang: langEN, q: q, order: i})
		}
	}
	if len(prefs) == 0 {
		return langEN
	}
	sort.SliceStable(prefs, func(i, j int) bool {
		if prefs[i].q != prefs[j].q {
			return prefs[i].q > prefs[j].q
		}
		return prefs[i].order < prefs[j].order
	})
	return prefs[0].lang
}

func langSwitchHref(r *http.Request, target string) string {
	if r == nil {
		return "?lang=" + url.QueryEscape(target)
	}
	q := r.URL.Query()
	q.Set("lang", target)
	if r.URL.Path == "/login" {
		return "./?" + q.Encode()
	}
	return "?" + q.Encode()
}

type i18nErr struct {
	key  string
	args []any
}

func newErr(key string, args ...any) error {
	return &i18nErr{key: key, args: args}
}

func (e *i18nErr) Error() string {
	return tr(langEN, e.key, e.args...)
}

func (e *i18nErr) Tr(lang string) string {
	return tr(lang, e.key, e.args...)
}

func errText(lang string, err error) string {
	if err == nil {
		return ""
	}
	var ie *i18nErr
	if errors.As(err, &ie) {
		return ie.Tr(lang)
	}
	return err.Error()
}

func tr(lang, key string, args ...any) string {
	v, ok := i18nCatalog[key]
	var s string
	if !ok {
		s = key
	} else {
		switch lang {
		case langZHCN:
			s = v[1]
		case langZHTW:
			s = v[2]
		default:
			s = v[0]
		}
	}
	if len(args) > 0 {
		return fmt.Sprintf(s, args...)
	}
	return s
}

// i18nCatalog maps message keys to {en, zh-CN, zh-TW}.
var i18nCatalog = map[string][3]string{
	"brand.badge": {"Official EngineX OS Relay", "EngineX OS 官方凭证中继", "EngineX OS 官方憑證中繼"},
	"brand.trust": {
		"This page is hosted by your EngineX OS relay to link streaming accounts to your DJ deck.",
		"此页面由您的 EngineX OS 凭证中继提供，用于将流媒体账号安全连接到您的碟机。",
		"此頁面由您的 EngineX OS 憑證中繼提供，用於將串流帳號安全連接到您的碟機。",
	},
	"sub.qr": {
		"EngineX OS deck QR sign-in · Works on Wi-Fi or mobile data",
		"EngineX OS 碟机扫码登录 · 手机用 5G/4G 也可以",
		"EngineX OS 碟機掃碼登入 · 手機用 5G/4G 也可以",
	},
	"done.title":   {"Connected", "已完成连接", "已完成連接"},
	"done.heading": {"Connected!", "已完成连接！", "已完成連接！"},
	"done.deezerHint": {
		"Your deck has automatically signed in to Deezer and Deemix.",
		"碟机已自动登录 Deezer 与 Deemix。",
		"碟機已自動登入 Deezer 與 Deemix。",
	},
	"done.body": {
		"The QR code on your deck will close automatically and load your playlists. You can close this page now.",
		"碟机屏幕上的二维码将自动关闭并加载歌单。现在可以关闭此页面。",
		"碟機螢幕上的 QR Code 將自動關閉並載入歌單。現在可以關閉此頁面。",
	},
	"err.rateTitle":      {"Too many requests", "请求过于频繁", "請求過於頻繁"},
	"err.rateMsg":        {"Please try again in a moment.", "请稍后再试。", "請稍後再試。"},
	"err.invalidQRTitle": {"Invalid or expired QR code", "二维码无效或已过期", "QR Code 無效或已過期"},
	"err.invalidQRMsg":   {"Please generate a new QR code on your deck and scan it again.", "请在碟机上重新生成二维码后再扫码。", "請在碟機上重新產生 QR Code 後再掃碼。"},
	"err.expiredTitle":   {"Session expired", "会话已过期", "工作階段已過期"},
	"err.expiredMsg":     {"Please generate a new QR code on your deck.", "请在碟机上重新生成二维码。", "請在碟機上重新產生 QR Code。"},
	"err.spotifyCIDMsg": {
		"Please set your own Spotify Client ID in the deck's web console first.",
		"请先在碟机网页控制台填入你自己的 Spotify Client ID。",
		"請先在碟機網頁控制台填入你自己的 Spotify Client ID。",
	},
	"err.tooFast":       {"Too many requests. Please try again shortly.", "请求过于频繁，请稍后再试", "請求過於頻繁，請稍後再試"},
	"err.qrExpired":     {"QR code is invalid or expired. Please generate a new QR code on your deck.", "二维码无效或已过期，请在碟机上重新生成二维码", "QR Code 無效或已過期，請在碟機上重新產生 QR Code"},
	"err.sessionGone":   {"Session expired. Please generate a new QR code on your deck.", "会话已过期，请在碟机上重新生成二维码", "工作階段已過期，請在碟機上重新產生 QR Code"},
	"err.sessionDone":   {"This sign-in has already completed.", "这次登录已经完成", "這次登入已經完成"},
	"err.dzSessionGone": {"Deezer session expired or completed. Please scan the QR code again.", "Deezer 会话已过期或已完成，请重新扫码", "Deezer 工作階段已過期或已完成，請重新掃碼"},

	// Beatport
	"bp.title":  {"Connect Beatport", "连接 Beatport", "連接 Beatport"},
	"bp.done":   {"This QR code is already connected. Submitting again will overwrite the previous sign-in.", "此二维码已完成连接。重新提交会覆盖之前的登录。", "此 QR Code 已完成連接。重新提交會覆蓋先前的登入。"},
	"bp.user":   {"Beatport account", "Beatport 账号", "Beatport 帳號"},
	"bp.userPh": {"Email or username", "邮箱或用户名", "電子郵件或使用者名稱"},
	"bp.pass":   {"Password", "密码", "密碼"},
	"bp.hint": {
		"The relay uses your password once to obtain a Beatport OAuth token; your deck only stores the token, never your password. Essential streams 128k, Advanced downloads 128k AAC, and Professional downloads FLAC or 256k AAC.",
		"中继只用密码换取登录令牌，碟机只保存令牌，不会保存密码。Essential 播放 128k 流，Advanced 下载 128k AAC，Professional 下载 FLAC 或 256k AAC。",
		"中繼只用密碼換取登入權杖，碟機只儲存權杖，不會儲存密碼。Essential 播放 128k 串流，Advanced 下載 128k AAC，Professional 下載 FLAC 或 256k AAC。",
	},
	"bp.pasteSummary": {"Or paste a Token", "或者粘贴 Token", "或者貼上 Token"},
	"bp.tokenPh":      {`{"access_token":"…","refresh_token":"…"} or Access Token`, `{"access_token":"…","refresh_token":"…"} 或 Access Token`, `{"access_token":"…","refresh_token":"…"} 或 Access Token`},
	"bp.submit":       {"Connect", "连接", "連接"},
	"err.bpMissing":   {"Enter your Beatport account and password, or paste a token.", "请填写 Beatport 账号和密码，或者粘贴 Token", "請填寫 Beatport 帳號和密碼，或者貼上 Token"},
	"err.bpFailed":    {"Beatport sign-in failed. Check your username, password, or token.", "Beatport 登录失败，请检查账号密码或 Token", "Beatport 登入失敗，請檢查帳號密碼或 Token"},

	// SoundCloud
	"sc.title":   {"Connect SoundCloud", "连接 SoundCloud", "連接 SoundCloud"},
	"sc.done":    {"This QR code is already connected. Submitting again will overwrite the previous settings.", "此二维码已完成连接。重新提交会覆盖之前的设置。", "此 QR Code 已完成連接。重新提交會覆蓋先前的設定。"},
	"sc.m1":      {"Option 1: Sign in with your account (accesses private playlists & likes)", "方式一：登录账号（可读私密歌单和私人收藏）", "方式一：登入帳號（可讀取私人歌單與收藏）"},
	"sc.authBtn": {"Open SoundCloud Authorization", "打开 SoundCloud 账号登录授权", "開啟 SoundCloud 帳號登入授權"},
	"sc.authHint": {
		"After approving, you will return here automatically. If your browser lands on an unreachable 127.0.0.1 page, copy the full URL from the address bar and paste it below.",
		"同意后会自动回到这里完成连接。如果跳到打不开的 127.0.0.1 页面，复制地址栏的完整地址粘贴到下面。",
		"同意後會自動回到這裡完成連接。如果跳到打不開的 127.0.0.1 頁面，請複製網址列的完整網址貼到下方。",
	},
	"sc.pasteClip":    {"Read clipboard & sign in", "一键读取剪贴板并完成登录", "一鍵讀取剪貼簿並完成登入"},
	"sc.pasteSubmit":  {"Complete sign-in", "粘贴后点这里完成登录", "貼上後點這裡完成登入"},
	"sc.m2":           {"Option 2: Public profile only (no sign-in required)", "方式二：只填公开主页（免登录）", "方式二：只填公開主頁（免登入）"},
	"sc.userLabel":    {"Profile URL, share link, or username", "主页链接、分享链接或用户名", "主頁連結、分享連結或使用者名稱"},
	"sc.userPh":       {"https://soundcloud.com/your-profile", "https://soundcloud.com/你的主页", "https://soundcloud.com/你的主頁"},
	"sc.userHint":     {"For example https://soundcloud.com/your-profile. Your liked tracks and playlists will load.", "例如 https://soundcloud.com/你的主页。填好就能看到点赞的曲目和歌单。", "例如 https://soundcloud.com/你的主頁。填好就能看到按讚的曲目和歌單。"},
	"sc.cidLabel":     {"Client ID (leave blank if already configured on relay)", "Client ID（已在后台配置时可留空）", "Client ID（已在後台設定時可留空）"},
	"sc.csecLabel":    {"Client Secret (leave blank if already configured on relay)", "Client Secret（已在后台配置时可留空）", "Client Secret（已在後台設定時可留空）"},
	"sc.tokLabel":     {"OAuth Token (optional)", "OAuth Token（可选）", "OAuth Token（選填）"},
	"sc.apiNote":      {"Your deck only plays tracks marked as full-playback by the SoundCloud API.", "碟机只播放 API 标记为可完整播放的内容。", "碟機只播放 API 標記為可完整播放的內容。"},
	"sc.submit":       {"Connect", "完成连接", "完成連接"},
	"err.scDenied":    {"SoundCloud denied authorization: %s", "SoundCloud 拒绝了授权：%s", "SoundCloud 拒絕了授權：%s"},
	"err.scNet":       {"Could not reach SoundCloud. Please try again.", "无法连接 SoundCloud，请重试", "無法連接 SoundCloud，請重試"},
	"err.scReject":    {"SoundCloud rejected this authorization (HTTP %d). Authorization codes are single-use; please open sign-in again.", "SoundCloud 拒绝了这次授权（HTTP %d），授权码只能用一次，请重新打开登录", "SoundCloud 拒絕了這次授權（HTTP %d），授權碼只能使用一次，請重新開啟登入"},
	"err.scProfile":   {"Could not read SoundCloud profile. Please try again.", "无法读取 SoundCloud 账号，请重试", "無法讀取 SoundCloud 帳號，請重試"},
	"err.scWrongSess": {"This callback URL belongs to a different sign-in attempt. Please open sign-in again.", "这个地址属于另一次登录，请重新打开登录", "這個網址屬於另一次登入，請重新開啟登入"},
	"err.scNoApp":     {"SoundCloud app credentials are not configured on this relay.", "后台还没有配置 SoundCloud 应用", "後台尚未設定 SoundCloud 應用"},
	"err.scPair":      {"Provide both Client ID and Client Secret, or leave both blank.", "请同时填写 Client ID 和 Client Secret，或将两项都留空", "請同時填寫 Client ID 和 Client Secret，或將兩項都留空"},
	"err.scMissing":   {"Enter a SoundCloud profile URL/username, Client ID + Secret, or an OAuth Token.", "请填写 SoundCloud 主页链接 / 用户名、Client ID 和 Client Secret，或者 OAuth Token", "請填寫 SoundCloud 主頁連結／使用者名稱、Client ID 和 Client Secret，或者 OAuth Token"},

	// Deezer
	"dz.title": {"Connect Deezer", "连接 Deezer", "連接 Deezer"},
	"dz.done":  {"This QR code is already connected. Submitting again will overwrite the previous settings.", "此二维码已完成连接。重新提交会覆盖之前的设置。", "此 QR Code 已完成連接。重新提交會覆蓋先前的設定。"},
	"dz.m1":    {"Option 1: Sign in online (automatically fetches ARL)", "方式一：在线登录 Deezer 账号（自动获取 ARL）", "方式一：線上登入 Deezer 帳號（自動取得 ARL）"},
	"dz.m1Hint": {
		"Sign in to Deezer in the isolated browser below. Once signed in, your deck connects automatically and the browser window is destroyed. Closes after 5 minutes of inactivity.",
		"在下方云端浏览器中登录 Deezer。登录成功后会自动连接碟机，并销毁登录窗口。五分钟无操作会关闭窗口。",
		"在下方雲端瀏覽器中登入 Deezer。登入成功後會自動連接碟機，並銷毀登入視窗。五分鐘無操作將關閉視窗。",
	},
	"dz.start":             {"Launch Browser Sign-In", "启动云端登录窗口", "啟動雲端登入視窗"},
	"dz.frameAlt":          {"Deezer browser sign-in view; tap to focus an input field", "Deezer 云端登录画面，点击选择输入框", "Deezer 雲端登入畫面，點擊選擇輸入框"},
	"dz.frameHint":         {"Tap the view to select an input field; swipe or use the buttons below to scroll.", "点击画面选择输入框；在画面上滑动，或用下方按钮滚动。", "點擊畫面選擇輸入框；在畫面上滑動，或使用下方按鈕捲動。"},
	"dz.scrollUp":          {"Scroll Up", "向上滚动", "向上捲動"},
	"dz.scrollDown":        {"Scroll Down", "向下滚动", "向下捲動"},
	"dz.inputLabel":        {"Type text (email / password / verification code)", "输入文字（邮箱/密码/验证码）", "輸入文字（電子郵件／密碼／驗證碼）"},
	"dz.inputPh":           {"Tap an input field in the view first", "先点击画面中的目标输入框", "先點擊畫面中的目標輸入框"},
	"dz.fill":              {"Send to focused field", "填入当前焦点框", "填入目前焦點框"},
	"dz.enter":             {"Enter", "按回车 (Enter)", "按 Enter"},
	"dz.tab":               {"Tab", "按 Tab", "按 Tab"},
	"dz.backspace":         {"Backspace", "退格", "倒退鍵"},
	"dz.stop":              {"Close & clear browser window", "关闭并清除登录窗口", "關閉並清除登入視窗"},
	"dz.m2":                {"Option 2: Paste share link / User ID / ARL", "方式二：直接粘贴分享链接 / 用户 ID / ARL", "方式二：直接貼上分享連結／使用者 ID／ARL"},
	"dz.userLabel":         {"Deezer link or User ID", "Deezer 链接或用户 ID", "Deezer 連結或使用者 ID"},
	"dz.userPh":            {"https://link.deezer.com/s/… or 6850245583", "https://link.deezer.com/s/… 或 6850245583", "https://link.deezer.com/s/… 或 6850245583"},
	"dz.userHint":          {"Supports link.deezer.com share links, deezer.com/profile/…, deezer.com/playlist/…, or numeric IDs.", "支持 Deezer App「分享个人资料」的 link.deezer.com 短链、deezer.com/profile/…、deezer.com/playlist/… 或纯数字 ID。", "支援 Deezer App「分享個人資料」的 link.deezer.com 短網址、deezer.com/profile/…、deezer.com/playlist/… 或純數字 ID。"},
	"dz.curUID":            {"Current relay User ID:", "当前服务端 User ID：", "目前伺服器端 User ID："},
	"dz.or":                {"— Fill in either field, or both —", "— 可以任填其一，也可以同时填写 —", "— 可任填其一，或同時填寫 —"},
	"dz.arlLabel":          {"Deezer ARL Cookie (optional)", "Deezer ARL Cookie（可选）", "Deezer ARL Cookie（選填）"},
	"dz.arlPh":             {"192-character hex arl", "192 位十六进制 arl", "192 位十六進位 arl"},
	"dz.arlHint":           {"Enables both Deezer playlists and lossless Deemix downloads. On a desktop browser signed in to deezer.com, copy the <code>arl</code> cookie from DevTools → Cookies.", "填入后自动登录 Deezer 歌单，并同时登录 Deemix 无损下载。在电脑浏览器登录 deezer.com 后，从开发者工具 → Cookie 里复制 <code>arl</code>。", "填入後自動登入 Deezer 歌單，並同時登入 Deemix 無損下載。在電腦瀏覽器登入 deezer.com 後，從開發者工具 → Cookie 複製 <code>arl</code>。"},
	"dz.submit":            {"Connect", "完成连接", "完成連接"},
	"dz.jsDone":            {"Connected! Your deck has signed in to Deezer and Deemix.", "已完成连接！碟机已自动登录 Deezer 与 Deemix", "已完成連接！碟機已自動登入 Deezer 與 Deemix"},
	"dz.jsUnavail":         {"Sign-in window is temporarily unavailable", "登录窗口暂不可用", "登入視窗暫時無法使用"},
	"dz.jsFrameErr":        {"Unable to fetch sign-in frame", "无法获取登录画面", "無法取得登入畫面"},
	"dz.jsPrompt":          {"Sign in to Deezer in the view above; your deck will connect automatically.", "请在画面中登录 Deezer，登录后将自动完成连接。", "請在畫面中登入 Deezer，登入後將自動完成連接。"},
	"dz.jsStopped":         {"Sign-in window closed and browser data cleared.", "登录窗口已关闭，浏览器数据已清除。", "登入視窗已關閉，瀏覽器資料已清除。"},
	"dz.jsStarting":        {"Starting isolated sign-in window…", "正在启动隔离登录窗口…", "正在啟動隔離登入視窗…"},
	"err.dzMissing":        {"Enter a Deezer link/User ID or ARL Cookie.", "请填写 Deezer 链接 / 用户 ID，或 ARL Cookie", "請填寫 Deezer 連結／使用者 ID，或 ARL Cookie"},
	"err.dzARLWrap":        {"%v (to connect with a link only, clear the ARL field)", "%v（如只想用链接连接，请清空 ARL 输入框）", "%v（若只想用連結連接，請清空 ARL 輸入框）"},
	"err.dzPlaylists":      {"Could not access playlists for Deezer user %s: %v", "Deezer 用户 %s 的歌单无法访问：%v", "無法存取 Deezer 使用者 %s 的歌單：%v"},
	"err.dzDomain":         {"Only deezer.com links or numeric user IDs are supported.", "只支持 deezer.com 链接或数字用户 ID", "僅支援 deezer.com 連結或數字使用者 ID"},
	"err.dzOpen":           {"Could not open link: %v", "无法打开链接：%v", "無法開啟連結：%v"},
	"err.dzReadPl":         {"Could not read playlist: %v", "读取歌单失败：%v", "讀取歌單失敗：%v"},
	"err.dzNoUID":          {"Could not find a Deezer user ID in that link.", "没有在链接里找到 Deezer 用户 ID", "無法在該連結中找到 Deezer 使用者 ID"},
	"dz.maskedLen":         {" (%d chars)", "（%d 位）", "（%d 字元）"},
	"err.dzBrowserUnavail": {"Cloud sign-in is temporarily unavailable.", "云端登录暂不可用", "雲端登入暫時無法使用"},
	"err.dzNeedJSON":       {"JSON body required.", "请使用 JSON", "請使用 JSON"},
	"err.dzBadAction":      {"Invalid browser action.", "无效的浏览器操作", "無效的瀏覽器操作"},
	"err.dzQRExpired":      {"QR code expired. Please scan again.", "二维码已过期，请重新扫码", "QR Code 已過期，請重新掃碼"},
	"err.dzBusy":           {"Another sign-in window is currently in use. Please try again shortly.", "已有其他登录窗口正在使用，请稍后再试", "已有其他登入視窗正在使用，請稍後再試"},
	"err.dzClosed":         {"Sign-in window closed or timed out after 5 minutes. Please launch it again.", "登录窗口已关闭或五分钟无操作，请重新启动", "登入視窗已關閉或五分鐘無操作，請重新啟動"},
	"err.dzNotStarted":     {"Please launch the sign-in window first.", "请先启动云端登录窗口", "請先啟動雲端登入視窗"},
	"err.dzLaunchFail":     {"Could not start sign-in window. Please try again shortly.", "无法启动云端登录窗口，请稍后重试", "無法啟動雲端登入視窗，請稍後重試"},
	"err.dzActionFail":     {"Browser action failed. Please restart the sign-in window.", "浏览器操作失败，请重新启动窗口", "瀏覽器操作失敗，請重新啟動視窗"},
	"err.dzCheckFail":      {"Sign-in check failed. Please try again.", "登录检查失败，请重试", "登入檢查失敗，請重試"},
	"err.dzFrameFail":      {"Could not capture sign-in frame. Please restart the window.", "获取登录画面失败，请重新启动窗口", "取得登入畫面失敗，請重新啟動視窗"},
	"err.dzFrameInvalid":   {"Invalid sign-in frame. Please restart the window.", "登录画面无效，请重新启动窗口", "登入畫面無效，請重新啟動視窗"},

	// Spotify
	"sp.title":    {"Connect Spotify", "连接 Spotify", "連接 Spotify"},
	"sp.done":     {"This QR code is already connected. Your deck will load playlists automatically.", "此二维码已完成连接，碟机会自动加载歌单。", "此 QR Code 已完成連接，碟機會自動載入歌單。"},
	"sp.authBtn":  {"Open Spotify Authorization", "打开 Spotify 授权", "開啟 Spotify 授權"},
	"sp.authHint": {"After signing in and approving, you will return here automatically.", "登录并同意后会自动跳回这里完成连接。", "登入並同意後會自動跳回這裡完成連接。"},
	"sp.fallback": {"Redirect failed? Paste manually instead", "跳转失败？改用粘贴方式", "跳轉失敗？改用貼上方式"},
	"sp.loopBtn":  {"Open Spotify Authorization (127.0.0.1 callback)", "打开 Spotify 登录授权（127.0.0.1 回调）", "開啟 Spotify 登入授權（127.0.0.1 回呼）"},
	"sp.step1Btn": {"1. Open Spotify Authorization", "1. 打开 Spotify 登录授权", "1. 開啟 Spotify 登入授權"},
	"sp.step1Hint": {
		"After approving, your browser will jump to an unreachable <code>http://127.0.0.1:8080/…</code> page — this is expected. Copy the full URL from the address bar.",
		"同意授权后，浏览器会跳到一个打不开的 <code>http://127.0.0.1:8080/…</code> 页面——这是正常的，复制地址栏里的完整链接即可。",
		"同意授權後，瀏覽器會跳到一個打不開的 <code>http://127.0.0.1:8080/…</code> 頁面——這是正常的，複製網址列裡的完整連結即可。",
	},
	"sp.step2Label": {"2. Paste the 127.0.0.1 callback URL (or code)", "2. 粘贴授权后地址栏的 127.0.0.1 链接（或 code）", "2. 貼上授權後網址列的 127.0.0.1 連結（或 code）"},
	"sp.autoTitle":  {"Want automatic redirect after scanning?", "想要扫码后全自动跳转？", "想要掃碼後全自動跳轉？"},
	"sp.autoHint1":  {"Add this Redirect URI to your app on developer.spotify.com:", "在 developer.spotify.com 为该 App 添加 Redirect URI：", "在 developer.spotify.com 為該 App 新增 Redirect URI："},
	"sp.autoHint2":  {"Once added, test it once below — future QR scans will complete automatically:", "添加后点下面按钮试一次，成功后以后扫码都会全自动完成：", "新增後點下方按鈕測試一次，成功後以後掃碼都會全自動完成："},
	"sp.autoBtn":    {"Added — test automatic redirect", "已添加，试试全自动跳转", "已新增，試試全自動跳轉"},
	"sp.cidSummary": {"Change Client ID (optional)", "更换 Client ID（可选）", "更換 Client ID（選填）"},
	"sp.cidCurrent": {"Current Client ID:", "当前 Client ID：", "目前 Client ID："},
	"sp.cidPh":      {"32-character Client ID", "32 位 Client ID", "32 位元 Client ID"},
	"sp.cidBtn":     {"Use this Client ID", "使用此 Client ID", "使用此 Client ID"},
	"paste.clip":    {"Read clipboard & sign in", "一键读取剪贴板并完成登录", "一鍵讀取剪貼簿並完成登入"},
	"paste.submit":  {"Submit", "提交", "提交"},
	"paste.empty":   {"Clipboard is empty", "剪贴板是空的", "剪貼簿是空的"},
	"paste.fail":    {"Could not read clipboard. Long-press the box to paste manually and tap Submit.", "无法读取剪贴板，请长按输入框手动粘贴后点「提交」", "無法讀取剪貼簿，請長按輸入框手動貼上後點「提交」"},
	"err.spDenied":  {"Spotify denied authorization: %s", "Spotify 拒绝了授权：%s", "Spotify 拒絕了授權：%s"},
	"err.spNoPKCE":  {"Session is missing PKCE state. Please reopen the QR page.", "会话缺少 PKCE 信息，请重新打开扫码页面", "工作階段缺少 PKCE 資訊，請重新開啟掃碼頁面"},
	"err.spToken":   {"Spotify token exchange failed: %v", "Spotify 换取令牌失败：%v", "Spotify 換取權杖失敗：%v"},
	"err.spEmpty":   {"Paste the callback URL or authorization code.", "请粘贴授权后的地址或 code", "請貼上授權後的網址或 code"},
	"err.spBadURL":  {"Could not parse the pasted URL.", "无法解析粘贴的地址", "無法解析貼上的網址"},
	"err.spAuthErr": {"Authorization returned error: %s", "授权返回错误：%s", "授權回傳錯誤：%s"},
	"err.spNoCode":  {"No valid authorization code found.", "没有找到有效的 code", "找不到有效的 code"},

	// Login & Console Panel
	"login.title":        {"EngineX OS Sign In", "EngineX OS 登录", "EngineX OS 登入"},
	"login.sub":          {"QR sign-in & credential relay · Enter master password or a connected deck's access code", "扫码登录与凭证中继 · 请输入主密码或已连接碟机的本机访问码", "掃碼登入與憑證中繼 · 請輸入主密碼或已連接碟機的本機存取碼"},
	"login.pwLabel":      {"Access password / Deck access code", "访问密码 / 碟机访问码", "存取密碼／碟機存取碼"},
	"login.pwPh":         {"Master password or deck code (e.g. ABCD-1234)", "主密码或碟机访问码 (如 ABCD-1234)", "主密碼或碟機存取碼 (如 ABCD-1234)"},
	"login.submit":       {"Sign In", "登录", "登入"},
	"err.loginRate":      {"Too many failed attempts. Please try again in 5 minutes.", "失败次数过多，请 5 分钟后再试", "失敗次數過多，請 5 分鐘後再試"},
	"err.loginBadPW":     {"Incorrect password.", "密码不正确", "密碼不正確"},
	"panel.title":        {"EngineX OS Console", "EngineX OS 控制台", "EngineX OS 控制台"},
	"panel.logout":       {"Sign Out", "退出", "登出"},
	"panel.decks":        {"Connected Deck Cluster (Multi-Deck Hub)", "已连接碟机集群 (Multi-Deck Hub)", "已連接碟機叢集 (Multi-Deck Hub)"},
	"panel.decksHint":    {"Decks connected to this relay automatically share Deezer / SoundCloud / Spotify / Beatport config and Stems workers.", "同一后端下的多台碟机自动合并共享 Deezer / SoundCloud / Spotify / Beatport 配置与 Stems 算力节点", "同一後端下的多台碟機自動合併共享 Deezer / SoundCloud / Spotify / Beatport 設定與 Stems 算力節點"},
	"panel.online":       {"Online", "在线", "線上"},
	"panel.offline":      {"Offline", "离线", "離線"},
	"panel.busy":         {"Busy", "繁忙", "忙碌"},
	"panel.none":         {"None", "无", "無"},
	"panel.openDeck":     {"Open Deck Console", "打开碟机控制台", "開啟碟機控制台"},
	"panel.lanIP":        {"LAN IP:", "局域网 IP：", "區域網路 IP："},
	"panel.loggedIn":     {"Signed-in services:", "已登录流媒体：", "已登入串流服務："},
	"panel.noDecks":      {"No decks connected yet. Enter this relay URL and password in your deck's console to register.", "暂无已连接碟机。在碟机控制台填入此后端地址与访问密码后将自动注册合并。", "尚無已連接碟機。在碟機控制台填入此後端網址與存取密碼後將自動註冊合併。"},
	"panel.stems":        {"Remote Stems Worker", "Stems 远程算力节点", "Stems 遠端算力節點"},
	"panel.stemsOff":     {"Offline / Not connected", "离线 / 未连接", "離線／未連接"},
	"panel.stemsHint":    {"Multiple decks share this remote Stems separation worker, alongside direct passwordless LAN discovery.", "多台碟机共享此远程 Stems 分轨算力节点，同时支持家庭局域网直连免密探测与分轨。", "多台碟機共享此遠端 Stems 分軌算力節點，同時支援家庭區域網路直連免密探測與分軌。"},
	"panel.backend":      {"EngineX OS Relay", "EngineX OS 后端", "EngineX OS 後端"},
	"panel.bAddr":        {"Relay URL", "后端地址", "後端網址"},
	"panel.tunnel":       {"Public Tunnel", "免域名公网隧道", "免網域公網通道"},
	"panel.tunnelWait":   {"Allocating trycloudflare.com URL…", "正在分配 trycloudflare.com 地址…", "正在分配 trycloudflare.com 網址…"},
	"panel.tunnelOff":    {"Not enabled", "未启用", "未啟用"},
	"panel.pwState":      {"Password", "访问密码", "存取密碼"},
	"panel.pwDef":        {"Still using default initial password; please change it", "仍为默认初始密码，建议修改", "仍為預設初始密碼，建議修改"},
	"panel.pwCustom":     {"Customized", "已自定义", "已自訂"},
	"panel.spRedir":      {"Spotify Redirect", "Spotify 回调", "Spotify 回呼"},
	"panel.relayNote":    {"This web page only handles sign-in and credential relay. Audio is downloaded and saved directly by your EngineX OS deck.", "此网页用于登录和传递凭证。音频由 EngineX OS 碟机本机直接下载并保存。", "此網頁用於登入與傳遞憑證。音訊由 EngineX OS 碟機本機直接下載並儲存。"},
	"panel.arlPh":        {"Paste a new ARL (validated and User ID extracted on save)", "粘贴新的 arl（保存时自动校验并提取 User ID）", "貼上新的 arl（儲存時自動驗證並擷取 User ID）"},
	"panel.arlSave":      {"Validate & Save ARL", "校验并保存 ARL", "驗證並儲存 ARL"},
	"panel.arlClear":     {"Clear ARL", "清除 ARL", "清除 ARL"},
	"panel.arlConfirm":   {"Clear the saved ARL on the relay?", "确定清除服务端保存的 ARL？", "確定清除伺服器端儲存的 ARL？"},
	"panel.arlSet":       {"Saved:", "已保存：", "已儲存："},
	"panel.arlUser":      {"User", "用户", "使用者"},
	"panel.arlUnset":     {"ARL not set", "未设置 ARL", "未設定 ARL"},
	"panel.arlUnsetHint": {"(save an ARL so EngineX OS decks can sync sign-in)", "（请先保存 ARL，供 EngineX OS 碟机同步登录）", "（請先儲存 ARL，供 EngineX OS 碟機同步登入）"},
	"panel.uidPh":        {"Numeric ID or Deezer profile/playlist/short link", "数字 ID 或 Deezer 个人资料/歌单/短链", "數字 ID 或 Deezer 個人資料／歌單／短網址"},
	"panel.save":         {"Save", "保存", "儲存"},
	"panel.cidPh":        {"32-character hex", "32 位十六进制", "32 位元十六進位"},
	"panel.bpm":          {"BPM Enrichment (optional)", "BPM 增强（可选）", "BPM 增強（選填）"},
	"panel.scidPh":       {"SoundCloud Client ID (leave blank to keep)", "SoundCloud Client ID（留空不改）", "SoundCloud Client ID（留空不改）"},
	"panel.scsecPh":      {"SoundCloud Client Secret (leave blank to keep)", "SoundCloud Client Secret（留空不改）", "SoundCloud Client Secret（留空不改）"},
	"panel.sctokPh":      {"SoundCloud OAuth Token (leave blank to keep)", "SoundCloud OAuth Token（留空不改）", "SoundCloud OAuth Token（留空不改）"},
	"panel.gsbPh":        {"GetSongBPM API Key (leave blank to keep)", "GetSongBPM API Key（留空不改）", "GetSongBPM API Key（留空不改）"},
	"panel.clear":        {"Clear", "清除", "清除"},
	"panel.bpmConfirm":   {"Clear these keys?", "确定清除这些密钥？", "確定清除這些金鑰？"},
	"panel.set":          {"Set", "已设置", "已設定"},
	"panel.unset":        {"Not set", "未设置", "未設定"},
	"panel.am":           {"Apple Music Helper (optional)", "Apple Music 助手（可选）", "Apple Music 助手（選填）"},
	"panel.amurlPh":      {"Helper API URL (e.g. http://192.168.6.104:12341)", "助手 API 地址（如 http://192.168.6.104:12341）", "助手 API 網址（如 http://192.168.6.104:12341）"},
	"panel.amlurlPh":     {"Helper QR login URL (blank auto-derives :12342)", "助手扫码登录页地址（留空则自动推导 :12342）", "助手掃碼登入頁網址（留空則自動推導 :12342）"},
	"panel.amtokPh":      {"Helper access token (leave blank to keep)", "助手访问 Token（留空不改）", "助手存取 Token（留空不改）"},
	"panel.amConfirm":    {"Clear Apple Music helper settings?", "确定清除 Apple Music 助手配置？", "確定清除 Apple Music 助手設定？"},
	"panel.amAddr":       {"API URL:", "API 地址：", "API 網址："},
	"panel.amAuto":       {" (auto-detected)", "（自动检测）", "（自動偵測）"},
	"panel.pwTitle":      {"Change Access Password", "修改访问密码", "變更存取密碼"},
	"panel.pwCurPh":      {"Current password", "当前密码", "目前密碼"},
	"panel.pwNewPh":      {"New password (at least 8 characters)", "新密码（至少 8 位）", "新密碼（至少 8 個字元）"},
	"panel.pwBtn":        {"Change Password", "修改密码", "變更密碼"},

	// Config / API messages
	"cfg.saveErr":    {"Failed to save config: %v", "保存配置失败：%v", "儲存設定失敗：%v"},
	"cfg.pwLen":      {"New password must be 8–128 characters.", "新密码长度需为 8~128 位", "新密碼長度需為 8~128 個字元"},
	"api.arlCleared": {"ARL cleared.", "已清除 ARL", "已清除 ARL"},
	"api.arlValid":   {"ARL is valid; signed in as Deezer user %s.", "ARL 有效，已登录 Deezer 用户 %s", "ARL 有效，已登入 Deezer 使用者 %s"},
	"api.uidSet":     {"Deezer User ID set to %s.", "Deezer User ID 已设为 %s", "Deezer User ID 已設為 %s"},
	"api.cidBad":     {"Spotify Client ID must be 32 hex characters.", "Spotify Client ID 应为 32 位十六进制", "Spotify Client ID 應為 32 位元十六進位"},
	"api.cidSaved":   {"Spotify Client ID saved.", "Spotify Client ID 已保存", "Spotify Client ID 已儲存"},
	"api.bpmCleared": {"BPM service keys cleared.", "已清除 BPM 服务密钥", "已清除 BPM 服務金鑰"},
	"api.bpmSaved":   {"BPM service keys saved. EngineX OS decks will sync within an hour (restart stream-sync to sync immediately).", "BPM 服务密钥已保存，EngineX OS 碟机会在一小时内同步（重启 stream-sync 立即同步）", "BPM 服務金鑰已儲存，EngineX OS 碟機將在一小時內同步（重啟 stream-sync 立即同步）"},
	"api.amCleared":  {"Apple Music helper settings cleared.", "已清除 Apple Music 助手配置", "已清除 Apple Music 助手設定"},
	"api.amBadURL":   {"Apple Music helper URL must be a valid http/https URL (no query or fragment).", "Apple Music 助手地址必须是有效的 http/https URL（不含查询参数或片段）", "Apple Music 助手網址必須是有效的 http/https URL（不含查詢參數或片段）"},
	"api.amSaved":    {"Apple Music helper settings saved; EngineX OS decks will sync automatically.", "Apple Music 助手配置已保存，EngineX OS 碟机会在同步周期内自动生效", "Apple Music 助手設定已儲存，EngineX OS 碟機將在同步週期內自動生效"},
	"api.pwWrong":    {"Current password is incorrect.", "当前密码不正确", "目前密碼不正確"},
	"api.pwChanged":  {"Password changed (other sessions must sign in again; update the password on EngineX OS decks).", "密码已修改（其它已登录设备需重新登录，EngineX OS 碟机需填写新密码）", "密碼已變更（其他已登入裝置需重新登入，EngineX OS 碟機需填寫新密碼）"},
}
