"""PRIME 4+: fail to the still, not a surprise film, on an incomplete boot."""


def apply(out, root):
    # The startup hook writes the switch before QML loads. A missing
    # switch is not consent to start the decoder while /data or HTTP is
    # unavailable. A 1x1 switch ("play intro") means that no early
    # decoder is alive, e.g. an Engine-only restart. Stay on the matching
    # poster, never instantiate the legacy field scene or its version badge.
    # Only the running-film sentinel is eligible for video hand-off.
    edits = out[root + "Items/SplashScreen.qml"]
    guard = 'readonly property bool allowBootFilm: bootConfigReady && bootAnim === "stock" && bootFilmRequested'
    if sum(after.count(guard) for _, after in edits) != 1 or not any(
        "id: scBootFilmSwitch;" in after for _, after in edits
    ):
        raise ValueError("PRIME 4+ boot film guard or switch changed")
    for i, (before, after) in enumerate(edits):
        if guard in after:
            edits[i] = (before, after.replace(guard, guard + " && scBootFilmSwitch.status === Image.Ready && scBootFilmSwitch.implicitHeight > 1"))
            return
