    // The existing settings refresh rebinds a missing link. Once bound,
    // changes arrive as one value; there is no extra poll or network call.
    readonly property bool scPerformanceRequired: !!Config.device && Config.device.name === "JC11S"
    property var scPerformanceRef: null
    function scBindPerformance() {
        if (!scPerformanceRequired) return
        if (!scPerformanceRef) scPerformanceRef = scPadTranslator("/GUI/Scripted/EngineXPerformance")
        if (scPerformanceRef) scBindKeyPlay()
    }
    readonly property int scPerformanceWord: scPerformanceRef ? Math.round(scPerformanceRef.value * 524288) : 0
    readonly property bool scPerformanceReady: !!(scPerformanceWord & 0x40000)
    readonly property bool scKeyPlayHold: !!(scPerformanceWord & 1)
    readonly property string scKeyPlayScale: ["chromatic", "major", "minor"][(scPerformanceWord >> 1) & 3] || "chromatic"
    readonly property string scKeyPlayGlide: ["off", "short", "long"][(scPerformanceWord >> 3) & 3] || "off"
    readonly property bool scKeyPlayVocal: !!(scPerformanceWord & 32)
    readonly property string scBuildCurve: ["even", "late", "early"][(scPerformanceWord >> 6) & 3] || "even"
    readonly property bool scBuildSpace: !!(scPerformanceWord & 256)
    readonly property int scWordPitch: [0, 12, -12, 7, -5][(scPerformanceWord >> 9) & 7] || 0
    readonly property bool scWordDecay: !!(scPerformanceWord & 4096)
    readonly property bool scRelayLatch: !!(scPerformanceWord & 8192)
    readonly property int scGuideA: scPerformanceReady ? ((scPerformanceWord >> 14) & 3) + 1 : 1
    readonly property int scGuideB: scPerformanceReady ? ((scPerformanceWord >> 16) & 3) + 1 : 2
