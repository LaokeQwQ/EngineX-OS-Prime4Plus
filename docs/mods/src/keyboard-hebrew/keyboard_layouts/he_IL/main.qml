import QtQuick
import QtQuick.VirtualKeyboard
import QtQuick.VirtualKeyboard.Components
import QtQuick.Layouts

KeyboardLayout {
    FontLoader { id: hebrewFont; source: "NotoSansHebrew-Regular.ttf" }
    inputMode: InputEngine.InputMode.Latin
    keyWeight: 145
    KeyboardRow {
        Key {
            font.family: hebrewFont.name
            key: Qt.Key_Slash
            text: "/"
        }
        Key {
            font.family: hebrewFont.name
            key: Qt.Key_Apostrophe
            text: "'"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05E7
            text: "ק"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05E8
            text: "ר"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05D0
            text: "א"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05D8
            text: "ט"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05D5
            text: "ו"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05DF
            text: "ן"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05DD
            text: "ם"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05E4
            text: "פ"
        }
        BackspaceKey {
            weight: 200
        }
    }
    KeyboardRow {
        keyWeight: 145
        Key {
            font.family: hebrewFont.name
            key: 0x05E9
            text: "ש"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05D3
            text: "ד"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05D2
            text: "ג"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05DB
            text: "כ"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05E2
            text: "ע"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05D9
            text: "י"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05D7
            text: "ח"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05DC
            text: "ל"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05DA
            text: "ך"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05E3
            text: "ף"
        }
        EnterKey {
            weight: 240
        }
    }
    KeyboardRow {
        keyWeight: 145
        FillerKey {
            weight: 70
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05D6
            text: "ז"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05E1
            text: "ס"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05D1
            text: "ב"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05D4
            text: "ה"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05E0
            text: "נ"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05DE
            text: "מ"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05E6
            text: "צ"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05EA
            text: "ת"
        }
        Key {
            font.family: hebrewFont.name
            key: 0x05E5
            text: "ץ"
        }
        Key {
            font.family: hebrewFont.name
            key: Qt.Key_Period
            text: "."
            alternativeKeys: ".!?:;"
        }
        FillerKey {
            weight: 70
        }
    }
    KeyboardRow {
        keyWeight: 154
        SymbolModeKey {
            weight: 217
        }
        ChangeLanguageKey {
            weight: 154
        }
        SpaceKey {
            weight: 864
        }
        Key {
            font.family: hebrewFont.name
            key: Qt.Key_Comma
            text: ","
            alternativeKeys: "\"'-"
        }
        HideKeyboardKey {
            weight: 204
        }
    }
}
