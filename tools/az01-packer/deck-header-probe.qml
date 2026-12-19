// Sandbox only: loaded over QmlWarnings.qml by doc-shots.sh (DOC_SHOT_DECK_HEADER=1). Loads one long-titled track per deck, waits, and
// reports where each deck header's title and artist text ended up (DECKHDR lines), then saves the whole screen to /tmp/shot.png.
// @TRACKS@ is a JSON array of file URLs (Deck 1 first), @DECKS@ the number of decks to load.
import QtQuick 2.12
import QtQuick.Window 2.2
import QtQuick.Layouts 1.12
import Planck 1.0
import EngineOS.UI.Style 1.0
Item {
    id: probe
    visible: false
    property int tick: 0
    property int shotAt: 0
    readonly property var tracks: @TRACKS@
    readonly property int decks: @DECKS@
    // UI state properties of the EngineX root set every tick (JSON object, DOC_SHOT_SET_PROPS), for example {"scPairedEmpty":1} to make the
    // lazy shadow layer active, which a lone deck never does (four-deck roles, console Line view and an empty Paired Player lane do).
    readonly property var setProps: @SETPROPS@
    function applyProps(win) {
        probe.walk(win, function(o) {
            if (typeof o.scPairedEmpty === "undefined") return
            for (const k in probe.setProps) o[k] = probe.setProps[k]
        }, new Set())
    }
    readonly property var titles: [
        ["Jumping Gypsy Puppy, Jiggly Rhythm Type (Deep Mix)", "Jaggy Pygmy Group, Yogi Jay feat. Peggy"],
        ["Another Remarkably Lengthy Song Name That Keeps Going (Dub)", "DJ Someone With An Unusually Long Stage Name and Friends"],
        ["Third Deck Track With A Title Far Longer Than Any Header (Remix)", "Orchestra Of The Seventeen Thousand Sunsets"],
        ["Fourth Track Of The Evening Also Quite Long Indeed (Radio Edit)", "Maximilian Bartholomew Featherstonehaugh-Smythe"]]
    function say(m) { console.log("DECKHDR " + m) }
    function walk(o, f, seen) {
        if (!o || seen.has(o)) return
        seen.add(o)
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f, seen)
        if (o.contentItem) walk(o.contentItem, f, seen)
        if (o.item) walk(o.item, f, seen)
    }
    function tr(path) { const p = Planck.getProperty(path); return p && p.translator ? p.translator : null }
    function loaded(n) { const t = tr("/Engine/Deck" + n + "/Track/SongLoaded"); return !!t && !!t.state }
    function dismiss(win) {
        if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
        if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
        PlanckGUI.views.prompts.drop("StemsDownload")
        Planck.getProperty("/GUI/CloseDialogs").translator.state = true
        probe.walk(win, function(o) {
            if (o.objectName === "DismissButton" && typeof o.clicked === "function") o.clicked()
            if (o.objectName === "NextButton" && typeof o.clicked === "function") o.clicked()
            if (o.text === "Dismiss" && o.visible && o.parent && typeof o.parent.clicked === "function") o.parent.clicked()
        }, new Set())
    }
    // Title and artist texts of the loaded tracks (the tracks' tags and file names start with these words).
    function report(win, tag) {
        const out = []
        probe.walk(win, function(o) {
            if (typeof o.text !== "string" || !o.visible || o.text === "") return
            if (!/(Long|Lengthy|Longer|Extraordinar|Remarkabl|Maximilian|Orchestra|Artist|Stage Name)/.test(o.text)) return
            const p = o.mapToItem(null, 0, 0)
            out.push("T " + o.text.slice(0, 6) + " x=" + Math.round(p.x) + " y=" + Math.round(p.y) + " w=" + Math.round(o.width) + " h=" + Math.round(o.height) + " imp=" + Math.round(o.implicitWidth)
                + " el=" + (o.truncated === true ? 1 : 0))
        }, new Set())
        // The stock ArtistSong item itself: its text, its width on screen and the space its parent row gives it.
        const songs = []
        probe.walk(win, function(o) {
            if (typeof o.songName !== "string" || typeof o.artistName !== "string" || typeof o.deckIndex !== "number") return
            const p = o.mapToItem(null, 0, 0)
            songs.push("AS d" + o.deckIndex + " x=" + Math.round(p.x) + " w=" + Math.round(o.width) + " pw=" + Math.round(o.parent ? o.parent.width : -1)
                + " v=" + (o.visible ? 1 : 0) + " s=" + o.songName.length + "/" + o.artistName.length)
        }, new Set())
        for (const l of songs) say(tag + " " + l)
        // The title and artist lines of each ArtistSong: the two ScrollableWrappers of its text column (height) and the Text inside.
        probe.walk(win, function(o) {
            if (typeof o.songName !== "string" || typeof o.artistName !== "string" || typeof o.deckIndex !== "number" || !o.visible) return
            const col = o.children && o.children.length ? o.children.find(c => c.children && c.children.length >= 2 && typeof c.spacing === "number") : null
            const parts = []
            if (col) for (let i = 0; i < col.children.length; i++) {
                const w = col.children[i]
                if (!w.visible) continue
                parts.push("line" + i + " y=" + Math.round(w.mapToItem(null, 0, 0).y) + " h=" + Math.round(w.height) + " implicitH=" + Math.round(w.implicitHeight) + " clip=" + w.clip)
            }
            say(tag + " LINES d" + o.deckIndex + " asH=" + Math.round(o.height) + " " + parts.join(" | "))
        }, new Set())
        // FIT: every visible title / artist Text lies inside its own line (its ScrollableWrapper, which clips while it scrolls) and
        // the title line ends where the artist line starts: nothing clipped, nothing overlapping.
        probe.walk(win, function(o) {
            if (typeof o.songName !== "string" || typeof o.artistName !== "string" || typeof o.deckIndex !== "number" || !o.visible) return
            const boxes = {}
            probe.walk(o, function(t) {
                if ((t.objectName !== "Deck_Title" && t.objectName !== "Deck_Artist") || !t.visible) return
                let w = t.parent
                while (w && !(typeof w.scroll === "boolean" && typeof w.overflow === "boolean")) w = w.parent
                if (!w) return
                // In ArtistSong's own (logical) coordinates: the scene is scaled by UI Scale, the heights are not.
                const tp = t.mapToItem(o, 0, 0), wp = w.mapToItem(o, 0, 0)
                boxes[t.objectName] = {ty: tp.y, th: t.height, wy: wp.y, wh: w.height, size: t.font.pixelSize}
            }, new Set())
            const T = boxes.Deck_Title, A = boxes.Deck_Artist
            let ok = !!T
            const inside = b => b.ty >= b.wy - 0.5 && b.ty + b.th <= b.wy + b.wh + 0.5
            if (T && !inside(T)) ok = false
            if (A && !inside(A)) ok = false
            if (T && A && T.wy + T.wh > A.wy + 0.5) ok = false
            const f = b => b ? "px=" + b.size + " text=" + Math.round(b.ty) + "+" + Math.round(b.th) + " line=" + Math.round(b.wy) + "+" + Math.round(b.wh) : "none"
            say(tag + " FIT d" + o.deckIndex + " " + (ok ? "ok" : "FAIL") + " column=" + Math.round(o.height) + " title " + f(T) + " | artist " + f(A))
        }, new Set())
        say(tag + " FONTS H0=" + Style.fontH0.pixelSize + "/" + Style.fontH0.pointSize + " H1=" + Style.fontH1.pixelSize + "/" + Style.fontH1.pointSize
            + " H2=" + Style.fontH2.pixelSize + "/" + Style.fontH2.pointSize + " H3=" + Style.fontH3.pixelSize + "/" + Style.fontH3.pointSize)
        // The lazy shadow layer's Loader: whether it is active (four-deck role, console Line view, empty Paired Player lane) and visible.
        probe.walk(win, function(o) {
            if (typeof o.objectName !== "string" || o.objectName.indexOf("EngineX_ShadowLoader_track") !== 0) return
            say(tag + " LOADER active=" + (o.active ? 1 : 0) + " visible=" + (o.visible ? 1 : 0) + " w=" + Math.round(o.width) + " parentW=" + Math.round(o.parent ? o.parent.width : -1))
        }, new Set())
        // The row that holds the first ArtistSong of each deck: what every neighbour asks for (min / preferred / max width, fill).
        const seenRows = new Set()
        probe.walk(win, function(o) {
            if (typeof o.songName !== "string" || typeof o.artistName !== "string" || typeof o.deckIndex !== "number" || !o.visible || !o.parent || seenRows.has(o.parent)) return
            seenRows.add(o.parent)
            for (let i = 0; i < o.parent.children.length; i++) {
                const c = o.parent.children[i]
                if (!c.visible) continue
                say(tag + " ROW d" + o.deckIndex + " " + ("" + c).replace(/\(0x[0-9a-f]+.*$/, "").replace(/_QML.*$/, "") + " w=" + Math.round(c.width) + " imp=" + Math.round(c.implicitWidth)
                    + " min=" + Math.round(c.Layout.minimumWidth) + " pref=" + Math.round(c.Layout.preferredWidth) + " max=" + Math.round(c.Layout.maximumWidth)
                    + " fill=" + (c.Layout.fillWidth ? 1 : 0))
                if (c.children && ("" + c).indexOf("QQuickRowLayout") === 0)
                    for (let j = 0; j < c.children.length; j++) {
                        const d = c.children[j]
                        if (!d.visible) continue
                        say(tag + " BLK d" + o.deckIndex + " " + ("" + d).replace(/\(0x[0-9a-f]+.*$/, "").replace(/_QML.*$/, "") + " w=" + Math.round(d.width) + " imp=" + Math.round(d.implicitWidth)
                            + " min=" + Math.round(d.Layout.minimumWidth) + " pref=" + Math.round(d.Layout.preferredWidth) + " max=" + Math.round(d.Layout.maximumWidth)
                            + " fill=" + (d.Layout.fillWidth ? 1 : 0))
                    }
            }
        }, new Set())
        if (@DUMP@) probe.walk(win, function(o) {
            if (!o.visible || o.width <= 0) return
            const p = o.mapToItem(null, 0, 0)
            if (p.y > 190 || p.x > 660) return
            const t = ("" + o).replace(/\(0x[0-9a-f]+\)/, "").replace(/_QML_[0-9]+/, "")
            say(tag + " dump " + t + "|" + (o.objectName || "-") + "|x=" + Math.round(p.x) + "|y=" + Math.round(p.y) + "|w=" + Math.round(o.width) + "|h=" + Math.round(o.height) + (typeof o.text === "string" ? "|text=" + o.text.slice(0, 20) : ""))
        }, new Set())
        say(tag + " found=" + out.length + " screen=" + Math.round(win.width) + "x" + Math.round(win.height))
        for (const l of out) say(tag + " " + l)
        return out.length
    }
    Timer {
        interval: 1000; repeat: true; running: true
        onTriggered: {
            probe.tick++
            const win = probe.Window.window ? probe.Window.window.contentItem : null
            if (!win) return
            // Whole-tree walks cost seconds a tick on the larger all-in-one trees under software rendering (JC11 ran 13 s a tick and never
            // loaded its decks): walk only in the first ticks and then every sixth.
            if (probe.tick <= 8 || probe.tick % 6 === 0) {
                probe.dismiss(win)
                probe.applyProps(win)
            }
            if (probe.tick < 4) return
            if (probe.tick === 4) {
                try { Planck.getProperty("/GUI/ShowBrowseView").translator.state = false } catch (e) {}
                // @VIEW@: "4d" shows the stock four-deck view (deck count 4, four waveforms), as layer-switch-probe.qml does.
                if ("@VIEW@" === "4d") {
                    const pvc = PlanckGUI.views.performanceViewController, dc = pvc && pvc.deckController, wc = pvc && pvc.waveformController
                    if (dc && dc.deckCountSetting) dc.deckCountSetting.setCurrentIndex(1)
                    if (wc && wc.waveformCountSetting) wc.waveformCountSetting.setCurrentIndex(1)
                    probe.say("view 4d deckCount=" + (dc && dc.deckCountSetting ? dc.deckCountSetting.currentIndex : "none"))
                }
                for (let n = 1; n <= probe.decks; n++) {
                    const t = probe.tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + n)
                    if (t) t.url = probe.tracks[n - 1]; else probe.say("no load property for deck " + n)
                }
                return
            }
            let all = true
            for (let n = 1; n <= probe.decks; n++) if (!probe.loaded(n)) all = false
            if (probe.tick % 5 === 0) {
                probe.say("tick=" + probe.tick + " allLoaded=" + all)
                for (let n = 1; n <= probe.decks; n++) {
                    const a = probe.tr("/Engine/Deck" + n + "/Track/SongName"), b = probe.tr("/Engine/Deck" + n + "/Track/TrackName")
                    probe.say("names deck=" + n + " songName=" + (a ? a.string : "none") + " trackName=" + (b ? b.string : "none"))
                }
            }
            if (!all && probe.tick < 60) return
            if (!probe.shotAt) probe.say("loaded=" + all + " at tick " + probe.tick)
            if (!probe.shotAt) { probe.shotAt = probe.tick; return }
            // The sandbox library has no tags for these files: put the long names where the stock deck reads them (Track/SongName, ArtistName).
            // Again every tick until the shot: a library that fills the names in later would undo a single write.
            if (probe.tick >= probe.shotAt + 2) for (let n = 1; n <= probe.decks; n++) {
                const a = probe.tr("/Engine/Deck" + n + "/Track/SongName"), b = probe.tr("/Engine/Deck" + n + "/Track/ArtistName")
                try { if (a) a.string = probe.titles[n - 1][0]; if (b) b.string = probe.titles[n - 1][1] } catch (e) { probe.say("set names: " + e) }
                if (probe.tick === probe.shotAt + 2) probe.say("set names deck=" + n + " now=" + (a ? a.string : "none") + " / " + (b ? b.string : "none"))
            }
            if (probe.tick < probe.shotAt + 7) return
            if (probe.tick === probe.shotAt + 7) probe.report(win, "before-shot")
            if (probe.tick === probe.shotAt + 8)
                win.grabToImage(function(result) { probe.say("SHOT " + result.saveToFile("/tmp/shot.png")); probe.say("SHOT-SAVED") })
        }
    }
}
