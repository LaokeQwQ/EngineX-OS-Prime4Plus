// Sandbox only. Replaces QmlWarnings, not EmbeddedMain or the Playback page.
// Use the installed page and save one pad into the disposable sandbox only.
import QtQuick
import QtQuick.Window

Item {
    id: probe
    visible: false
    readonly property string lang: "@LANG@"
    readonly property string title: ({
        "en": "Performance tools", "zh-Hans": "演出助手",
        "zh-Hant": "演出助手", "es": "Herramientas de actuación"
    })[lang]
    readonly property string openLabel: ({
        "en": "Open", "zh-Hans": "打开", "zh-Hant": "開啟", "es": "Abrir"
    })[lang]
    property var page: null
    property int step: 0
    property int ticks: 0
    property int retries: 0
    property bool captured: false
    property int sectionIndex: 0
    property string expectedPads: ""
    readonly property var panels: ["Slot", "Key", "FX", "Pair", "Memory"]

    function finish(result) {
        tick.stop()
        console.warn("P4PERF " + result + "|" + lang + "|")
        // The launcher owns this isolated process and observes the marker.
    }

    // Screenshots are for review only. Never use an image in place of an
    // assertion, and do not wait indefinitely for a headless renderer.
    function capture(suffix, nextStep) {
        captured = false
        ticks = 0
        step = nextStep
        try {
            if (!page.grabToImage(function(image) {
                try { image.saveToFile("/data/performance-preview" + suffix + ".png") } catch (e) {}
                if (probe.step === nextStep) probe.captured = true
            })) captured = true
        } catch (e) { captured = true }
    }

    function check(ok, what) {
        if (!ok) throw new Error(what)
    }

    function find(item, name) {
        if (!item) return null
        if (item.objectName === name) return item
        if (item instanceof Loader) return find(item.item, name)
        const children = item === page ? page.content : item.children
        for (let i = 0; children && i < children.length; ++i) {
            const hit = find(children[i], name)
            if (hit) return hit
        }
        return null
    }

    function onScreen(item) {
        if (!item || !item.visible || !item.enabled || item.width <= 0 || item.height <= 0) return false
        for (let p = item; p && p !== page; p = p.parent)
            if (p.opacity <= 0) return false
        const a = item.mapToItem(page, 0, 0)
        const b = item.mapToItem(page, item.width, item.height)
        return a.x >= -1 && a.y >= -1 && b.x > a.x && b.y > a.y && b.x <= page.width + 1 && b.y <= page.height + 1
    }

    function expectRows(first, second, why) {
        // A Loader can be Ready before ColumnLayout has polished its children's geometry.
        if (onScreen(first) && onScreen(second)) {
            retries = 0
            return true
        }
        if (++retries < 40) return false
        for (const row of [first, second]) {
            if (!row) continue
            const pos = row.mapToItem(page, 0, 0)
            console.warn("P4PERF ROW|" + lang + "|" + row.objectName + "|" + row.visible + "|" + row.enabled
                         + "|" + pos.x + "," + pos.y + "|" + row.width + "x" + row.height)
        }
        throw new Error(why)
    }

    function advance() {
        if (step === 0) {
            if (!root.scUiLoaded || !probe.Window.window) return
            check(root.scBoard === "JC11S" && root.scLang === lang, "board/lang: " + root.scBoard + "/" + root.scLang)
            const url = "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/PlaybackTabContent.qml"
            const component = Qt.createComponent(url, Component.PreferSynchronous)
            check(component.status === Component.Ready, "Playback: " + component.errorString())
            // Profile > Playback content width on the 1280 panel (88px margins); leave room for both tab bars.
            page = component.createObject(probe.Window.window.contentItem, {width: 1104, height: 480, z: 1000, visible: false})
            check(!!page, "cannot instantiate Playback")
            console.warn("P4PERF PAGE|" + lang + "|JC11S|Profile > Playback|")
            step = 1
        } else if (step === 1) {
            // Exercise the actual lazy-build transition. Never force scBuilt, Loader.active, or the expansion flag.
            page.visible = true
            step = 2
        } else if (step === 2) {
            if (!page.scBuilt) return
            const row = find(page, "EngineX_PerformanceTools")
            const button = find(row, "EntryButton")
            if (!expectRows(row, button, "entry or button missing or outside first screen")) return
            check(Math.abs(page.contentY - page.originY) < 1, "Playback scrolled")
            check(row.text === title, "bad entry label: " + row.text)
            check(row.buttonText === openLabel, "bad open button: " + row.buttonText)
            const section = find(page, "EngineX_PerformanceSection")
            check(!section || !section.visible, "already open before click")
            console.warn("P4PERF ENTRY|" + lang + "|" + row.text + "|" + row.buttonText + "|")
            capture("-Entry", 10)
        } else if (step === 10) {
            if (!captured && ticks < 8) return
            const button = find(find(page, "EngineX_PerformanceTools"), "EntryButton")
            check(onScreen(button), "entry button moved")
            button.clicked()
            step = 3
        } else if (step === 3) {
            const section = find(page, "EngineX_PerformanceSection")
            const slot = find(page, "EngineX_PerformanceSlot")
            if (!expectRows(section, slot, "click did not show section and slot")) return
            check(section.values.length === 5 && section.currentValue === section.values[0], "expected Pads of five sections")
            check(slot.values.length > 0, "no pad slots")
            console.warn("P4PERF OPEN|" + lang + "|pads|")
            capture("", 4)
        } else if (step === 4) {
            if (!captured && ticks < 8) return
            const entry = find(page, "EngineX_PerformanceAssign")
            check(!!entry && !!entry.visible, "pad assignment is unreachable")
            check(root.scPadModeSlots.join(",") === "Default,Default,Default,Default", "opening editor changed modes")
            check(root.scCustomPads[0] === "CUE1" && !root.scStemsFx, "opening editor changed pads or effects")
            // Scroll, then click the actual nested PrefsEntryButton. The fixture is
            // a fresh /data copy, never the boot gate or an installed unit.
            const job = find(page, "EngineX_PerformanceJob")
            check(!!job && !!job.visible, "pad action is unreachable")
            const y = job.mapToItem(page.contentItem, 0, 0).y
            page.contentY = Math.min(page.contentHeight - page.height, Math.max(page.originY, y))
            step = 5
        } else if (step === 5) {
            const entry = find(page, "EngineX_PerformanceAssign")
            const button = find(entry, "EntryButton")
            if (!expectRows(entry, button, "assignment button not usable")) return
            capture("-Assign", 11)
        } else if (step === 11) {
            if (!captured && ticks < 8) return
            const button = find(find(page, "EngineX_PerformanceAssign"), "EntryButton")
            check(onScreen(button), "assignment button moved")
            const jobs = root.scCustomPads.slice()
            check(jobs.length === 16, "incomplete pad banks")
            jobs[0] = "AUTO_BUILD_UP_8"
            expectedPads = jobs.join(",")
            button.clicked()
            step = 6
        } else if (step === 6) {
            if (root.scUiPending > 0) return
            check(root.scPadModeSlots.join(",") === "Default,Default,Default,CUSTOM", "unexpected change to mode buttons")
            check(root.scCustomPads.join(",") === expectedPads, "unexpected change to pad bank")
            check(!root.scPerfSettingsUnsaved && !root.scStemsFx, "not persisted or FX switched without asking")
            page.contentY = page.originY
            console.warn("P4PERF ASSIGN|" + lang + "|4/1|")
            step = 7
        } else if (step === 7) {
            const tab = find(page, "EngineX_PerformanceSection")
            if (!onScreen(tab)) return
            sectionIndex++
            tab.selected(sectionIndex)
            ticks = 0
            step = 8
        } else if (step === 8) {
            // Allow the stock tab's highlight animation to settle before capture.
            if (ticks < 6) return
            const tab = find(page, "EngineX_PerformanceSection")
            check(tab.currentValue === tab.values[sectionIndex], "wrong section selected")
            const item = find(page, "EngineX_Performance" + panels[sectionIndex])
            if (!item || !item.visible || item.width <= 0 || item.height <= 0) {
                if (++retries >= 40) throw new Error("did not open " + panels[sectionIndex])
                return
            }
            console.warn("P4PERF PANEL|" + lang + "|" + panels[sectionIndex] + "|")
            retries = 0
            capture("-" + panels[sectionIndex], 9)
        } else if (step === 9) {
            if (!captured && ticks < 8) return
            if (sectionIndex + 1 < panels.length) step = 7
            else finish("PASS")
        }
    }

    Component.onCompleted: console.warn("P4PERF START|" + lang + "|")
    Timer {
        id: tick
        interval: 250
        running: true
        repeat: true
        onTriggered: {
            try {
                if (++probe.ticks > 300) throw new Error("timeout waiting for UI")
                probe.advance()
            } catch (e) {
                console.warn("P4PERF ERROR|" + probe.lang + "|step " + probe.step + "|" + String(e).slice(0, 58))
                probe.finish("FAIL")
            }
        }
    }
}
