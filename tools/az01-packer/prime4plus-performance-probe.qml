// Sandbox only. Replace QmlWarnings, never EmbeddedMain or a menu.
// Use the installed QRC pages, their actual controls and the sandbox stream-sync.
import QtQuick
import QtQuick.Window
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property string lang: "@LANG@"
    readonly property bool reload: "@RELOAD@" === "true"
    readonly property var labels: ({
        "en": ["ROLL button", "Original", "Shift layer", "Load a track", "A/B Radar"],
        "zh-Hans": ["ROLL 键", "原版", "Shift 二层", "请载入曲目", "双盘雷达"],
        "zh-Hant": ["ROLL 鍵", "原版", "Shift 第二層", "請載入曲目", "雙盤雷達"],
        "es": ["Botón ROLL", "Original", "Capa Shift", "Carga una pista", "Radar A/B"]
    })[lang]
    readonly property var pages: ["Playback", "Layout", "Device", "Library", "Mixer", "Services", "About"]
    readonly property var panels: ["Playback-0", "Roll", "Key", "FX", "Radar", "Memory", "Playback-6", "Playback-7"]
    readonly property var editors: ["", "", "Key", "FX", "Pair", "Memory"]
    readonly property string bank: "CUE1,LOOP_4,STEM_DRUMS,STEM_VOCAL,CUE2,ROLL_1/2,JUMP_BACK,JUMP_FWD"
    readonly property string initialPads: bank + "," + bank
    readonly property string expectedPads: "AUTO_BUILD_UP_8" + initialPads.slice(4)
    property int pageIndex: 0
    readonly property string name: pages[pageIndex]
    property var page: null
    property var menu: null
    property int group: 0
    readonly property string panel: name === "Playback" ? panels[group]
        : name === "Layout" && group === 3 ? "Pads" : name + "-" + group
    property string phase: "boot"
    property int ticks: 0
    property real headerY: 0
    property real headerBottom: 0
    property bool assigned: false

    function enter(next) {
        ticks = 0
        phase = next
    }
    function finish(result) {
        tick.stop()
        console.warn("P4PERF " + result + "|" + lang + "|")
    }
    function reportFailure(error) {
        console.warn("P4PERF ERROR|" + lang + "|" + panel + "|" + phase + "|" + String(error).slice(0, 65))
        // Preserve the offending frame, not just the preceding good tabs.
        // A failed renderer must not prevent the launcher from seeing FAIL.
        enter("failed")
        try {
            if (menu) console.warn("P4PERF VIEW|" + menu.width + "x" + menu.height + "|section " + menu.scSection
                                   + "|y " + menu.contentY + "|height " + menu.contentHeight + "|")
            if (page && page.visible && page.grabToImage(function(image) {
                try { image.saveToFile("/data/performance-preview-Failure-" + panel + ".png") }
                finally { probe.finish("FAIL") }
            })) return
        } catch (e) {}
        finish("FAIL")
    }
    function check(ok, what) {
        if (!ok) throw new Error(what)
    }
    function need(ok, what) {
        if (!ok && ticks > 60) throw new Error(what)
        return ok
    }

    // Traverse visual children: the pinned bar is NOT in the scrolling
    // column's content alias. Layout has a view selector above the Flickable.
    function collect(item, wanted, out) {
        if (!item) return
        if (wanted(item)) out.push(item)
        if (item instanceof Loader) return collect(item.item, wanted, out)
        if (item instanceof Flickable) return collect(item.contentItem, wanted, out)
        const children = item.children
        for (let i = 0; children && i < children.length; ++i) collect(children[i], wanted, out)
    }
    function all(item, key) {
        const hits = []
        collect(item, x => x.objectName === key, hits)
        return hits
    }
    function find(item, key) { return all(item, key)[0] }
    function tab(i) { return find(menu, "EngineX_Group_" + i) }
    function onScreen(item, area, belowBar) {
        if (!item || !item.visible || !item.enabled || item.width <= 0 || item.height <= 0) return false
        const view = area || menu
        for (let p = item; p && p !== view; p = p.parent)
            if (p.opacity <= 0) return false
        const a = item.mapToItem(view, 0, 0)
        const b = item.mapToItem(view, item.width, item.height)
        return a.x >= -1 && a.y >= (belowBar ? headerBottom : 0) - 1
            && b.x > a.x && b.y > a.y && b.x <= view.width + 1 && b.y <= view.height + 1
    }
    function exposed(item) { return onScreen(item, menu, true) }
    function flag(key) {
        const p = Planck.getProperty("/GUI/Scripted/EngineX" + key)
        return p && p.translator ? !!p.translator.state : null
    }
    function assertPads(changed) {
        check(root.scPadModeSlots.join(",") === "Default,Default,Default," + (changed ? "CUSTOM" : "Default"), "mode slots")
        check(root.scCustomPads.join(",") === (changed ? expectedPads : initialPads), "pad bank")
        check(!root.scPerfSettingsUnsaved && !root.scStemsFx, "unsaved or FX enabled")
    }

    // Keep every English section and the sections used in the translated guides.
    // Screenshots are evidence for review, never a substitute for assertions.
    function capture(tag, next) {
        if (lang !== "en" && !["Playback-0", "Roll", "Key", "FX", "Radar", "Memory", "Layout-0", "Pads", "Assign"].includes(tag)) {
            enter(next)
            return
        }
        enter("shot")
        check(page.grabToImage(function(image) {
            if (probe.phase !== "shot") return
            if (image.saveToFile("/data/performance-preview-" + tag + ".png")) probe.enter(next)
            else probe.finish("FAIL")
        }), "cannot capture " + tag)
    }

    function openPage() {
        const layout = name === "Layout"
        const url = "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/" +
            (layout ? "LayoutManagerTab.qml" : "Preferences/" + name + "TabContent.qml")
        const component = Qt.createComponent(url, Component.PreferSynchronous)
        check(component.status === Component.Ready, component.errorString())
        // 1280x800 minus 80px status bar + 80px main tabs. Preferences
        // additionally have 88px side margins and space for wrapping subtabs.
        page = component.createObject(probe.Window.window.contentItem, {
            width: layout ? 1280 : 1104, height: layout ? 640 : 480, z: 1000, visible: false
        })
        check(!!page, "cannot create " + name)
        menu = layout ? find(page, "ControlCenter_TabContent") : page
        check(!!menu, "missing settings viewport")
        group = 0
        enter("show")
    }
    function checkCaption(i) {
        const caption = []
        collect(tab(i).parent, t => t instanceof Text && t.visible, caption)
        check(caption.length === 1 && caption[0].text && !caption[0].truncated, "group caption " + i)
        if (name === "Playback") {
            if (i === 1) check(caption[0].text === "Roll", "bad Roll tab")
            if (i === 4) check(caption[0].text === labels[4], "bad Radar tab")
        }
    }
    function checkPage() {
        const groups = menu.scSections
        check(groups && groups.length >= 2 && menu.scSection === 0, "ungrouped or wrong initial section")
        if (name === "Playback") {
            check(groups.length === panels.length && groups[1] === "Roll" && groups[4] === "A/B Radar", "Roll / Radar access")
            check(!find(menu, "EngineX_PerformanceTools") && !find(menu, "EngineX_PerformanceSection"), "obsolete Open / section")
            const stock = []
            collect(menu, x => x.visible && x.text === root.scT("Track Start Position"), stock)
            check(stock.some(x => x.width > 0 && x.height > 0), "missing stock Track Start Position")
        }
        if (name === "Layout") {
            check(groups.length === 4 && groups[3] === "Custom pads", "custom pads access")
            const views = all(page, "ViewPresetButton")
            check(views.length === 5 && views.every(x => onScreen(x, page)), "view presets missing")
            for (const id of ["SaveCurrentViewButton", "ResetCurrentViewButton"])
                check(onScreen(find(page, id), page), "missing " + id)
        }
        let edge = -1
        for (let i = 0; i < groups.length; ++i) {
            const button = tab(i)
            check(onScreen(button) && button.height >= 40, "unreachable group " + i)
            checkCaption(i)
            const x = button.mapToItem(menu, 0, 0).x
            check(x >= edge - 1, "overlapping group " + i)
            edge = x + button.width
        }
        headerY = tab(0).mapToItem(menu, 0, 0).y
        headerBottom = menu.scBarHeight
        console.warn("P4PERF PAGE|" + lang + "|" + name + "|" + groups.length + "|")
    }
    function rollButtons() {
        const row = find(menu, "EngineX_RollMode")
        const buttons = all(row, "ListEntryButton")
        if (!need(exposed(row) && buttons.length === 2 && buttons.every(exposed), "ROLL controls off screen")) return null
        check(row.text === labels[0], "ROLL label: " + row.text)
        check(buttons[0].text === labels[1] && buttons[1].text === labels[2], "ROLL choices: " + buttons.map(x => x.text).join("/"))
        check(row.currentValue === row.values[root.scRollShiftLayer ? 1 : 0], "wrong ROLL selection")
        return buttons
    }
    function checkRollMap() {
        // Check both physical 4-pad rows and the shifted drum row. A
        // beautiful image of a clipped or reordered legend is still a failure.
        const diagram = find(menu, "EngineX_PerformanceRoll")
        let top = -1
        for (const role of ["Vocal Roll", "Drum Roll", "Shift: AutoBuildUp"]) {
            const ids = [], cells = []
            collect(diagram, x => x.visible && x.text === root.scT(role), ids)
            check(ids.length === 1 && exposed(ids[0]), "missing " + role)
            const y = ids[0].mapToItem(menu, 0, 0).y
            check(y > top, "inverted Roll legend")
            top = y
            collect(ids[0].parent, x => x instanceof Rectangle && x.visible, cells)
            check(cells.length === 4, "missing " + role + " cells")
            cells.sort((a, b) => a.x - b.x)
            for (let i = 0; i < 4; ++i) {
                const texts = []
                collect(cells[i], x => x instanceof Text && exposed(x), texts)
                const n = (role === "Vocal Roll" ? 1 : 5) + i
                const beat = role === "Shift: AutoBuildUp" ? ["4", "8", "16", "32"][i] : ["1/8", "1/4", "1/2", "1"][i]
                check(exposed(cells[i]) && texts.length === 2 && texts.some(x => x.text === String(n))
                      && texts.some(x => x.text === beat), "bad pad " + n + " / " + beat)
            }
        }
        const status = find(diagram, "EngineX_RollQuantize")
        check(exposed(status) && !status.truncated && status.text.indexOf("Quantize") >= 0, "Roll Quantize status")
    }

    // Render synthetic probabilities through the real reply parser and
    // delegates, only after asserting the real empty-deck state. Not an
    // audio analysis or a screenshot of a real track.
    function sampleRadar() {
        check(!root.scGuideSession && !root.scGuideRadar, "expected empty decks")
        const n = root.scRadarBars, now = Date.now()
        const pair = {a: {d: 1, playing: false}, b: {d: 2, playing: false}, bars: n}
        const stamp = {at: now, pair: pair, posA: 0, posB: 0, speedA: 1, speedB: 1}
        const a = [], b = [], clash = []
        for (let i = 0; i < n; ++i) {
            a.push(80)
            b.push(i % 2 ? 80 : 0)
            clash.push(i % 2 ? 80 : 0)
        }
        const data = root.scGuideReadRadar(stamp, {a: 1, b: 2, at: now, feedAt: now, ready: true, bars: n,
            positionA: 0, positionB: 0, voiceA: a, voiceB: b, clash: clash})
        check(data && data.overlap === n / 2, "synthetic overlap")
        root.scGuideRadar = data
    }
    function checkSample() {
        const tiles = [], n = root.scRadarBars
        collect(find(menu, "EngineX_RadarPreview"), x => x instanceof Rectangle && exposed(x), tiles)
        const count = key => tiles.filter(x => Qt.colorEqual(x.color, key)).length
        const red = count("#ff6849"), teal = count("#56e8d8"), gray = count("#55616b")
        check(tiles.length === n * 2 && red === n && teal === n / 2 && gray === n / 2,
              "synthetic tiles " + tiles.length + ": " + red + "/" + teal + "/" + gray)
        console.warn("P4PERF SYNTHETIC|" + lang + "|radar tiles " + tiles.length + "|overlap " + n / 2 + "|")
        root.scGuideRadar = null
    }
    function radarReady() {
        const a = find(menu, "EngineX_RadarStatusA")
        const b = find(menu, "EngineX_RadarStatusB")
        if (!need(exposed(find(menu, "EngineX_RadarPreview")) && exposed(a) && exposed(b), "radar rows outside viewport")) return false
        check(a.text.startsWith("D1") && b.text.startsWith("D2") && a.text.includes(labels[3]) && b.text.includes(labels[3]), "empty deck messages")
        check(!a.truncated && !b.truncated, "radar text truncated")
        console.warn("P4PERF RADAR|" + lang + "|D1+D2|" + labels[3] + "|")
        return true
    }
    function viewGroup() {
        if (ticks < 3 || root.scUiPending) return // allow Qt to polish the ColumnLayout and controls
        check(menu.scSection === group && Math.abs(menu.contentY - menu.originY) < 1, "selection / scroll not reset")
        if (!group) checkPage()
        assertPads(assigned || reload)
        if (panel === "Roll") {
            const buttons = rollButtons()
            if (!buttons) return
            if (!reload) {
                check(!root.scRollShiftLayer, "Shift layer on by default")
                buttons[1].clicked()
            }
            enter("roll")
            return
        }
        if (name === "Playback" && editors[group]) {
            const editor = find(menu, "EngineX_Performance" + editors[group])
            if (!need(editor && editor.visible && editor.width > 0 && editor.height > 0, "missing editor")) return
        }
        if (panel === "Radar") {
            const row = find(menu, "EngineX_VocalRadar")
            const control = find(row, "Entry_Switch")
            if (!need(exposed(row) && exposed(control), "radar switch off screen")) return
            check(!root.scVocalRadar && !control.checked, "radar unexpectedly on")
            control.toggled()
            enter("radar")
            return
        }
        if (panel === "Memory") check(root.scGuidePanels === 0, "hidden radar still subscribed")
        if (panel === "Pads") {
            const slot = find(menu, "EngineX_PerformanceSlot")
            if (!need(exposed(slot) && slot.values.length > 0, "missing first pad row")) return
            capture(panel, "scrollAssign")
            return
        }
        capture(panel, "end")
    }
    function endGroup() {
        const last = menu.originY + Math.max(0, menu.contentHeight - menu.height)
        if (ticks === 1 || Math.abs(menu.contentY - last) >= 1) {
            menu.contentY = last
            return
        }
        const button = tab(group)
        check(onScreen(button) && Math.abs(button.mapToItem(menu, 0, 0).y - headerY) < 1, "header scrolled off screen")
        checkCaption(group) // selected caption uses a heavier font
        const sections = []
        for (let i = 0; i < menu.content.length; ++i)
            if (menu.content[i].visible) sections.push(menu.content[i])
        check(sections.length === 1 && sections[0].objectName === "EngineX_Section_" + name + "_" + group, "wrong visible group")
        const body = sections[0], left = body.mapToItem(menu, 0, 0).x
        const bottom = body.mapToItem(menu, 0, body.height).y
        check(left >= -1 && left + body.width <= menu.width + 1 && body.width > 0, "section width " + body.width)
        check(bottom > headerBottom && bottom <= menu.height + 1, "empty or clipped section: " + bottom)
        console.warn("P4PERF GROUP|" + lang + "|" + name + "|" + group + "|" + menu.scSections[group]
                     + "|" + Math.round(menu.contentHeight) + "/" + Math.round(menu.height) + "|")
        if (group + 1 < menu.scSections.length) {
            group++
            const next = tab(group)
            check(onScreen(next), "next tab unavailable")
            next.clicked(null) // MouseArea in the installed, pinned strip
            enter("group")
        } else if (pageIndex + 1 < pages.length) {
            page.visible = false
            page.destroy()
            page = null
            menu = null
            pageIndex++
            enter("page")
        } else {
            check(assigned && root.scVocalRadar && root.scRollShiftLayer, "lost edits")
            assertPads(true)
            finish("PASS")
        }
    }

    function modeList(modes) {
        if (!modes || modes.length === undefined) return String(modes)
        const out = []
        for (let i = 0; i < modes.length; ++i) out.push(String(modes[i]))
        return out.join(",")
    }
    // Exercise the installed Drawer before creating any of the individual
    // screenshot pages. Wait for the real position, not just the logical
    // open flag. Offscreen QEMU may skip frames: no wall-clock FPS claims.
    function drawerStep() {
        const views = PlanckGUI.views, cc = views.controlCenter
        if (phase === "drawerBoot") {
            if (ticks <= 6) {
                // Only in this disposable sandbox, before opening the panel.
                if (views.outOfBoxUpdateScreenShowing) views.outOfBoxUpdateScreenShowing = false
                if (views.onBoardingController) views.onBoardingController.close()
                views.prompts.drop("StemsDownload")
                const close = Planck.getProperty("/GUI/CloseDialogs")
                if (close && close.translator) close.translator.state = true
                return
            }
            if (need(!cc.isOpen && cc.dragPosition === 0, "drawer startup")) enter("drawerOpen")
            return
        }
        if (phase === "drawerClose" || phase === "drawerFinish") {
            if (!need(!cc.isOpen && cc.dragPosition === 0, "drawer did not close")) return
            if (phase === "drawerFinish") {
                assertPads(false)
                console.warn("P4PERF DRAWER|" + lang + "|open/close/settings/close|")
                enter("page")
            } else enter("drawerSettings")
            return
        }
        const settings = phase === "drawerSettings"
        const target = settings ? ControlCenterTabNameSettings : ControlCenterTabNameControlCenter
        // Engine may ignore the first openTab while its startup panels are
        // closing. Never issue a fresh open in the middle of a slide.
        if (ticks === 1 || (ticks % 12 === 0 && !cc.isOpen && cc.dragPosition === 0))
            cc.openTab(target)
        if (!need(cc.isOpen && cc.dragPosition === 1, "drawer did not open")) return
        const view = find(probe.Window.window.contentItem, "ControlCenterTabView")
        const bar = find(view, "ControlCenter_TabBar")
        if (!need(view && view.visible && bar && bar.visible && bar.currentIndex >= 0 &&
                  bar.currentIndex === view.tabIndex(target), "drawer tab unavailable")) return
        cc.close()
        enter(settings ? "drawerFinish" : "drawerClose")
    }

    function advance() {
        switch (phase) {
        case "boot":
            if (!root.scUiLoaded || !probe.Window.window) return
            check(root.scBoard === "JC11S" && root.scLang === lang, "wrong board or language")
            console.warn("P4PERF PRIMARY|" + lang + "|" + modeList(Config.device.primaryPadModes) + "|")
            console.warn("P4PERF SECONDARY|" + lang + "|" + modeList(Config.device.secondaryPadModes) + "|")
            console.warn("P4PERF BOOT|" + lang + "|" + (reload ? "reload" : "initial") + "|"
                         + root.scPadModeSlots.join(",") + "|" + root.scRollShiftLayer + "|" + root.scVocalRadar + "|")
            assertPads(reload)
            check(root.scVocalRadar === reload && root.scRollShiftLayer === reload, "bad saved choices")
            enter(lang === "en" && !reload ? "drawerBoot" : "page")
            break
        case "drawerBoot":
        case "drawerOpen":
        case "drawerClose":
        case "drawerSettings":
        case "drawerFinish":
            drawerStep()
            break
        case "page":
            openPage()
            break
        case "show":
            page.visible = true // let Engine build lazily, never force scBuilt/Loader.active
            enter("group")
            break
        case "group":
            if (menu.scBuilt) viewGroup()
            break
        case "shot":
            if (ticks > 60) throw new Error("no screenshot")
            break
        case "roll":
            if (ticks < 4 || root.scUiPending) return
            if (!need(root.scRollShiftLayer && flag("RollShiftLayer") && flag("RollShiftReady"), "Shift layer not published")) return
            if (!rollButtons()) return
            checkRollMap()
            assertPads(reload)
            if (reload) {
                console.warn("P4PERF RELOAD|" + lang + "|")
                finish("PASS")
                return
            }
            console.warn("P4PERF ROLL|" + lang + "|" + labels[0] + "|" + labels[1] + "|" + labels[2] + "|")
            capture(panel, "end")
            break
        case "radar":
            if (ticks < 4 || root.scUiPending) return
            check(root.scVocalRadar && find(menu, "EngineX_VocalRadar").checked, "radar not enabled")
            if (radarReady()) capture(panel, lang === "en" ? "sample" : "end")
            break
        case "sample":
            sampleRadar()
            enter("checkSample")
            break
        case "checkSample":
            if (ticks < 2) return
            checkSample()
            enter("end")
            break
        case "end":
            endGroup()
            break
        case "scrollAssign": {
            const entry = find(menu, "EngineX_PerformanceAssign")
            const job = find(menu, "EngineX_PerformanceJob")
            check(job && job.visible && entry && entry.visible, "missing job or assignment")
            const y = entry.mapToItem(menu.contentItem, 0, 0).y - headerBottom - 80
            menu.contentY = Math.max(menu.originY, Math.min(menu.originY + menu.contentHeight - menu.height, y))
            enter("assign")
            break
        }
        case "assign":
        case "click": {
            const row = find(menu, "EngineX_PerformanceAssign")
            const button = find(row, "EntryButton")
            if (!need(exposed(row) && exposed(button), "assign button unreachable")) return
            if (phase === "assign") capture("Assign", "click")
            else {
                assertPads(false)
                button.clicked()
                enter("save")
            }
            break
        }
        case "save":
            if (ticks < 2 || root.scUiPending) return
            assertPads(true)
            assigned = true
            console.warn("P4PERF ASSIGN|" + lang + "|4/1|")
            enter("end")
            break
        }
    }

    Component.onCompleted: console.warn("P4PERF START|" + lang + "|")
    Timer {
        id: tick
        interval: 150
        running: true
        repeat: true
        onTriggered: {
            try {
                if (++probe.ticks > 300) throw new Error("timeout waiting for UI")
                if (probe.phase === "failed") {
                    if (probe.ticks > 12) probe.finish("FAIL")
                    return
                }
                probe.advance()
            } catch (e) {
                probe.reportFailure(e)
            }
        }
    }
}
