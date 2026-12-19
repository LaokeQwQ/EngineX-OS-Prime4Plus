import QtQuick
import QtQuick.VirtualKeyboard
import QtQuick.VirtualKeyboard.Components
import QtQuick.Layouts

KeyboardLayout {
    inputMode: InputEngine.InputMode.Cyrillic
    keyWeight: 130
    KeyboardRow {
        Key {
            key: 0x0439
            text: "й"
        }
        Key {
            key: 0x0446
            text: "ц"
        }
        Key {
            key: 0x0443
            text: "у"
        }
        Key {
            key: 0x043A
            text: "к"
        }
        Key {
            key: 0x0435
            text: "е"
            alternativeKeys: "её"
        }
        Key {
            key: 0x043D
            text: "н"
        }
        Key {
            key: 0x0433
            text: "г"
        }
        Key {
            key: 0x0448
            text: "ш"
        }
        Key {
            key: 0x0449
            text: "щ"
        }
        Key {
            key: 0x0437
            text: "з"
        }
        Key {
            key: 0x0445
            text: "х"
        }
        Key {
            key: 0x044A
            text: "ъ"
        }
        BackspaceKey {
            weight: 180
        }
    }
    KeyboardRow {
        keyWeight: 135
        Key {
            key: 0x0444
            text: "ф"
        }
        Key {
            key: 0x044B
            text: "ы"
        }
        Key {
            key: 0x0432
            text: "в"
        }
        Key {
            key: 0x0430
            text: "а"
        }
        Key {
            key: 0x043F
            text: "п"
        }
        Key {
            key: 0x0440
            text: "р"
        }
        Key {
            key: 0x043E
            text: "о"
        }
        Key {
            key: 0x043B
            text: "л"
        }
        Key {
            key: 0x0434
            text: "д"
        }
        Key {
            key: 0x0436
            text: "ж"
        }
        Key {
            key: 0x044D
            text: "э"
        }
        EnterKey {
            weight: 220
        }
    }
    KeyboardRow {
        keyWeight: 135
        ShiftKey {
            weight: 170
        }
        Key {
            key: 0x044F
            text: "я"
        }
        Key {
            key: 0x0447
            text: "ч"
        }
        Key {
            key: 0x0441
            text: "с"
        }
        Key {
            key: 0x043C
            text: "м"
        }
        Key {
            key: 0x0438
            text: "и"
        }
        Key {
            key: 0x0442
            text: "т"
        }
        Key {
            key: 0x044C
            text: "ь"
        }
        Key {
            key: 0x0431
            text: "б"
        }
        Key {
            key: 0x044E
            text: "ю"
        }
        Key {
            key: Qt.Key_Period
            text: "."
            alternativeKeys: ".!?:;"
        }
        ShiftKey {
            weight: 170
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
            key: Qt.Key_Comma
            text: ","
            alternativeKeys: "-;'\""
        }
        HideKeyboardKey {
            weight: 204
        }
    }
}
