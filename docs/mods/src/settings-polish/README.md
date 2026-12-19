# Settings Polish

Community Mod by JaviLabarumDJ (issue #219), MIT licensed, declarative QML only: no script, no helper, no network.

Cleaner Preferences and Layout screens (updated for EngineX OS 5.4.0.3; requires Engine OS >= 5.4.0):

- **ListEntry.qml**: list options become a segmented control (rounded pills, the chosen one tinted and outlined in the active colour) and SpinBox controls use rounded `-` / `+` buttons. Keeps EngineX OS 5.4.0's own `ListEntry.qml` layout and translation rules (`scMeasure`/`scNeed` measured option widths, `scForcedSpin` SpinBox fallback for >8 or narrow/crowded lists, `scStacked` stacked rows, `scLineShift`/`scRightReserve` bindings on `PrefsEntry`, `isSelected(value)`, and `root.scT`).
- **PrefsHeadline.qml**: section headlines line up with the rows, with a little air above them and a quieter grey.
- **PrefsEntryButton.qml**: entry buttons are rounded and lighter while pressed.

Visual only: selection and values behave exactly as in EngineX OS. The Mod replaces three stock files while enabled and the stock files come back when it is disabled or removed. Requires Engine OS `>= 5.4.0`; since it overrides `ListEntry.qml`, re-check it whenever a release changes that file.
