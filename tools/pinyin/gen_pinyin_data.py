#!/usr/bin/env python3
"""Generate compact, zero-dependency CJK Pinyin & Chinese IME lexicon tables.

Open-source data attribution:
  - Single-character Unihan Pinyin mappings (U+4E00..U+9FFF + polyphones):
    derived from mozillazg/go-pinyin / mozillazg/pinyin-data (MIT License).
  - Simplified Chinese phrase lexicon with frequency weights:
    derived from rime-pinyin-simp / Android Open Source Project PinyinIME
    (Apache-2.0 License), augmented with curated DJ / music / Mandopop terms.

Outputs:
  - tools/ui-mod/cjk_pinyin_table.h   (~58 KiB .rodata C header for SQLite LIKE)
  - pkg/pinyin/data_cjk.go            (Go U+4E00..U+9FFF + polyphone table)
  - pkg/pinyin/lexicon.tsv.gz         (gzipped phrase<TAB>pinyin<TAB>weight)
"""
from __future__ import annotations

import gzip
import re
import unicodedata
from pathlib import Path

GO_PINYIN_DICT = Path("/usr/share/gocode/src/github.com/mozillazg/go-pinyin/pinyin_dict.go")
RIME_SIMP_DICT = Path("/usr/share/rime-data/pinyin_simp.dict.yaml")
REPO_ROOT = Path(__file__).resolve().parents[2]

CJK_START = 0x4E00
CJK_END = 0x9FFF
CJK_COUNT = CJK_END - CJK_START + 1

# Curated high-frequency DJ / music / Mandopop / Cantopop / EDM / colloquial phrases
# ensuring popular DJ search terms and modern phrases rank cleanly out of the box.
EXTRA_PHRASES: list[tuple[str, str, int]] = [
    ("周杰伦", "zhou jie lun", 60000),
    ("林俊杰", "lin jun jie", 55000),
    ("陈奕迅", "chen yi xun", 55000),
    ("邓紫棋", "deng zi qi", 50000),
    ("薛之谦", "xue zhi qian", 48000),
    ("毛不易", "mao bu yi", 45000),
    ("蔡徐坤", "cai xu kun", 45000),
    ("王菲", "wang fei", 48000),
    ("张学友", "zhang xue you", 52000),
    ("刘德华", "liu de hua", 50000),
    ("张国荣", "zhang guo rong", 50000),
    ("五月天", "wu yue tian", 52000),
    ("陶喆", "tao zhe", 46000),
    ("方大同", "fang da tong", 46000),
    ("王力宏", "wang li hong", 48000),
    ("孙燕姿", "sun yan zi", 48000),
    ("蔡依林", "cai yi lin", 48000),
    ("张惠妹", "zhang hui mei", 48000),
    ("李荣浩", "li rong hao", 46000),
    ("汪苏泷", "wang su long", 44000),
    ("许嵩", "xu song", 46000),
    ("告五人", "gao wu ren", 42000),
    ("草东没有派对", "cao dong mei you pai dui", 38000),
    ("万能青年旅店", "wan neng qing nian lv dian", 38000),
    ("新裤子", "xin ku zi", 40000),
    ("痛仰", "tong yang", 38000),
    ("二手玫瑰", "er shou mei gui", 38000),
    ("凤凰传奇", "feng huang chuan qi", 48000),
    ("刀郎", "dao lang", 44000),
    ("张杰", "zhang jie", 46000),
    ("华晨宇", "hua chen yu", 44000),
    ("周深", "zhou shen", 48000),
    ("单依纯", "shan yi chun", 42000),
    ("单依纯", "dan yi chun", 42000),
    ("朴树", "pu shu", 46000),
    ("许巍", "xu wei", 46000),
    ("赵雷", "zhao lei", 44000),
    ("伍佰", "wu bai", 48000),
    ("李宗盛", "li zong sheng", 46000),
    ("罗大佑", "luo da you", 44000),
    ("黄家驹", "huang jia ju", 46000),
    ("青花瓷", "qing hua ci", 55000),
    ("稻香", "dao xiang", 52000),
    ("晴天", "qing tian", 52000),
    ("夜曲", "ye qu", 50000),
    ("七里香", "qi li xiang", 50000),
    ("告白气球", "gao bai qi qiu", 50000),
    ("反方向的钟", "fan fang xiang de zhong", 46000),
    ("一路向北", "yi lu xiang bei", 46000),
    ("搁浅", "ge qian", 42000),
    ("珊瑚海", "shan hu hai", 42000),
    ("以父之名", "yi fu zhi ming", 44000),
    ("本草纲目", "ben cao gang mu", 44000),
    ("双截棍", "shuang jie gun", 44000),
    ("孤勇者", "gu yong zhe", 52000),
    ("富士山下", "fu shi shan xia", 48000),
    ("浮夸", "fu kua", 46000),
    ("十年", "shi nian", 48000),
    ("红玫瑰", "hong mei gui", 44000),
    ("海阔天空", "hai kuo tian kong", 52000),
    ("光辉岁月", "guang hui sui yue", 48000),
    ("真的爱你", "zhen de ai ni", 46000),
    ("起风了", "qi feng le", 50000),
    ("后来", "hou lai", 48000),
    ("突然好想你", "tu ran hao xiang ni", 45000),
    ("倔强", "jue jiang", 44000),
    ("江南", "jiang nan", 46000),
    ("曹操", "cao cao", 44000),
    ("修炼爱情", "xiu lian ai qing", 44000),
    ("泡沫", "pao mo", 46000),
    ("光年之外", "guang nian zhi wai", 46000),
    ("演员", "yan yuan", 45000),
    ("消愁", "xiao chou", 44000),
    ("大鱼", "da yu", 45000),
    ("平凡之路", "ping fan zhi lu", 46000),
    ("蓝莲花", "lan lian hua", 45000),
    ("成都", "cheng dou", 46000),
    ("挪威的森林", "nuo wei de sen lin", 45000),
    ("浪人情歌", "lang ren qing ge", 44000),
    ("月亮代表我的心", "yue liang dai biao wo de xin", 44000),
    ("甜蜜蜜", "tian mi mi", 45000),
    ("千千阙歌", "qian qian que ge", 44000),
    ("红日", "hong ri", 45000),
    ("吻别", "wen bie", 46000),
    ("电音", "dian yin", 52000),
    ("舞曲", "wu qu", 50000),
    ("电音", "dian yin", 56000),
    ("电音节", "dian yin jie", 48000),
    ("电子舞曲", "dian zi wu qu", 50000),
    ("舞曲", "wu qu", 56000),
    ("抖音", "dou yin", 56000),
    ("抖音热歌", "dou yin re ge", 54000),
    ("抖音热搜", "dou yin re sou", 52000),
    ("热搜", "re sou", 54000),
    ("热搜榜", "re sou bang", 48000),
    ("独家", "du jia", 54000),
    ("独家版", "du jia ban", 48000),
    ("车载", "che zai", 54000),
    ("车载舞曲", "che zai wu qu", 50000),
    ("车载串烧", "che zai chuan shao", 50000),
    ("车载音乐", "che zai yin yue", 48000),
    ("热歌", "re ge", 56000),
    ("热歌榜", "re ge bang", 50000),
    ("热门", "re men", 50000),
    ("神曲", "shen qu", 50000),
    ("爆火", "bao huo", 48000),
    ("原乡鼓", "yuan xiang gu", 52000),
    ("越南鼓", "yue nan gu", 54000),
    ("弹鼓", "tan gu", 50000),
    ("司凤", "si feng", 52000),
    ("劲爆", "jin bao", 52000),
    ("劲爆舞曲", "jin bao wu qu", 50000),
    ("重低音", "zhong di yin", 50000),
    ("低音炮", "di yin pao", 48000),
    ("串烧", "chuan shao", 52000),
    ("慢摇", "man yao", 50000),
    ("慢摇串烧", "man yao chuan shao", 48000),
    ("土嗨", "tu hai", 48000),
    ("蹦迪", "beng di", 50000),
    ("喊麦", "han mai", 48000),
    ("打碟", "da die", 50000),
    ("搓盘", "cuo pan", 48000),
    ("黑胶", "hei jiao", 48000),
    ("气氛", "qi fen", 48000),
    ("国语", "guo yu", 50000),
    ("伤感", "shang gan", 48000),
    ("怀旧", "huai jiu", 48000),
    ("经典", "jing dian", 52000),
    ("经典老歌", "jing dian lao ge", 50000),
    ("翻唱", "fan chang", 48000),
    ("加速版", "jia su ban", 48000),
    ("降调版", "jiang diao ban", 48000),
    ("完整版", "wan zheng ban", 50000),
    ("加长版", "jia chang ban", 48000),
    ("无损", "wu sun", 50000),
    ("试音", "shi yin", 48000),
    ("碎拍", "sui pai", 46000),
    ("说唱", "shuo chang", 48000),
    ("嘻哈", "xi ha", 46000),
    ("民谣", "min yao", 46000),
    ("国风", "guo feng", 46000),
    ("古风", "gu feng", 44000),
    ("摇滚", "yao gun", 48000),
    ("爵士", "jue shi", 46000),
    ("蓝调", "lan diao", 42000),
    ("放克", "fang ke", 42000),
    ("浩室", "hao shi", 42000),
    ("科技舞曲", "ke ji wu qu", 38000),
    ("迷幻", "mi huan", 42000),
    ("纯音乐", "chun yin yue", 48000),
    ("伴奏", "ban zou", 46000),
    ("清唱", "qing chang", 44000),
    ("人声", "ren sheng", 48000),
    ("鼓点", "gu dian", 46000),
    ("贝斯", "bei si", 46000),
    ("旋律", "xuan lv", 48000),
    ("混音", "hun yin", 50000),
    ("现场版", "xian chang ban", 46000),
    ("暖场", "nuan chang", 48000),
    ("炸场", "zha chang", 48000),
    ("高潮", "gao chao", 46000),
    ("副歌", "fu ge", 44000),
    ("前奏", "qian zou", 44000),
    ("尾奏", "wei zou", 42000),
    ("过渡", "guo du", 44000),
    ("接歌", "jie ge", 46000),
    ("对拍", "dui pai", 46000),
    ("节拍", "jie pai", 46000),
    ("速度", "su du", 46000),
    ("量化", "liang hua", 44000),
    ("热键", "re jian", 42000),
    ("热点", "re dian", 46000),
    ("循环", "xun huan", 46000),
    ("效果器", "xiao guo qi", 44000),
    ("歌单", "ge dan", 52000),
    ("曲库", "qu ku", 50000),
    ("曲目", "qu mu", 46000),
    ("专辑", "zhuan ji", 48000),
    ("歌手", "ge shou", 48000),
    ("艺人", "yi ren", 46000),
    ("流派", "liu pai", 44000),
    ("收藏", "shou cang", 50000),
    ("喜欢", "xi huan", 52000),
    ("新歌", "xin ge", 48000),
    ("老歌", "lao ge", 48000),
    ("金曲", "jin qu", 48000),
    ("华语", "hua yu", 50000),
    ("粤语", "yue yu", 50000),
    ("日语", "ri yu", 46000),
    ("韩语", "han yu", 46000),
    ("欧美", "ou mei", 50000),
    ("中文", "zhong wen", 52000),
    ("英文", "ying wen", 48000),
    ("网易云", "wang yi yun", 50000),
    ("网易云音乐", "wang yi yun yin yue", 48000),
    ("夜店", "ye dian", 50000),
    ("酒吧", "jiu ba", 50000),
    ("派对", "pai dui", 48000),
    ("音乐节", "yin yue jie", 48000),
    ("音乐", "yin yue", 58000),
    ("音乐", "yin le", 12000),
    ("你好", "ni hao", 65000),
    ("中国", "zhong guo", 65000),
    ("谢谢", "xie xie", 60000),
    ("什么", "shen me", 60000),
    ("怎么", "zen me", 60000),
    ("为什么", "wei shen me", 55000),
    ("没有", "mei you", 60000),
    ("可以", "ke yi", 60000),
    ("知道", "zhi dao", 58000),
    ("现在", "xian zai", 58000),
    ("时间", "shi jian", 58000),
    ("世界", "shi jie", 58000),
    ("一起", "yi qi", 56000),
    ("开始", "kai shi", 56000),
    ("结束", "jie shu", 54000),
    ("搜索", "sou suo", 56000),
    ("播放", "bo fang", 56000),
    ("暂停", "zan ting", 52000),
    ("下载", "xia zai", 54000),
    ("设置", "she zhi", 56000),
    ("输入法", "shu ru fa", 52000),
    ("拼音", "pin yin", 52000),
    ("键盘", "jian pan", 52000),
    ("风扇", "feng shan", 50000),
    ("亮度", "liang du", 50000),
    ("内存", "nei cun", 50000),
    ("性能", "xing neng", 50000),
    ("系统", "xi tong", 54000),
    ("固件", "gu jian", 50000),
    ("更新", "geng xin", 54000),
    ("重启", "chong qi", 52000),
    ("重置", "chong zhi", 52000),
    ("连接", "lian jie", 52000),
    ("网络", "wang luo", 52000),
    ("无线", "wu xian", 50000),
    ("蓝牙", "lan ya", 50000),
    ("密码", "mi ma", 54000),
]

# High-value polyphone readings to guarantee on primary/secondary lookup (especially music/DJ terms)
# where Unihan's first listed reading may be literary rather than colloquial Mandarin.
PRIMARY_OVERRIDES: dict[str, list[str]] = {
    "只": ["zhi"],
    "因": ["yin"],
    "你": ["ni"],
    "太": ["tai"],
    "美": ["mei"],
    "乐": ["le", "yue"],
    "重": ["zhong", "chong"],
    "行": ["xing", "hang"],
    "长": ["chang", "zhang"],
    "调": ["diao", "tiao"],
    "弹": ["tan", "dan"],
    "传": ["chuan", "zhuan"],
    "藏": ["cang", "zang"],
    "单": ["dan", "shan", "chan"],
    "曾": ["ceng", "zeng"],
    "圈": ["quan", "juan"],
    "盛": ["sheng", "cheng"],
    "率": ["lv", "shuai"],
    "省": ["sheng", "xing"],
    "宿": ["su", "xiu"],
    "刹": ["sha", "cha"],
    "折": ["zhe", "she"],
    "参": ["can", "shen", "cen"],
    "奇": ["qi", "ji"],
    "校": ["xiao", "jiao"],
    "解": ["jie", "xie"],
    "朝": ["chao", "zhao"],
    "降": ["jiang", "xiang"],
    "强": ["qiang", "jiang"],
    "卡": ["ka", "qia"],
    "给": ["gei", "ji"],
    "阿": ["a", "e"],
    "的": ["de", "di"],
    "得": ["de", "dei"],
    "地": ["de", "di"],
    "了": ["le", "liao"],
    "着": ["zhe", "zhuo", "zhao"],
    "没": ["mei", "mo"],
    "还": ["hai", "huan"],
    "和": ["he", "huo"],
    "都": ["dou", "du"],
    "会": ["hui", "kuai"],
    "发": ["fa"],
    "好": ["hao"],
    "说": ["shuo"],
    "音": ["yin"],
    "曲": ["qu"],
    "绿": ["lv", "lu"],
    "女": ["nv", "nu"],
    "旅": ["lv", "lu"],
    "律": ["lv", "lu"],
    "略": ["lve", "lue"],
    "虐": ["nve", "nue"],
    "朴": ["pu", "piao"],
    "喆": ["zhe"],
}


def strip_tone(syl: str) -> str:
    """Convert accented pinyin like 'lǜ' or 'zhōng' to plain ASCII ('lv', 'zhong')."""
    s = syl.strip().lower()
    # Preserve ü as 'v' when after n/l (standard Chinese 26-key IME convention), 'u' elsewhere.
    nfd = unicodedata.normalize("NFD", s)
    out = []
    i = 0
    while i < len(nfd):
        ch = nfd[i]
        if ch == "u" and i + 1 < len(nfd) and nfd[i + 1] == "\u0308":
            # ü
            prev = out[-1] if out else ""
            out.append("v" if prev in ("n", "l") else "u")
            i += 2
            while i < len(nfd) and unicodedata.combining(nfd[i]):
                i += 1
            continue
        if ch == "ü" or ch == "ǖ" or ch == "ǘ" or ch == "ǚ" or ch == "ǜ":
            prev = out[-1] if out else ""
            out.append("v" if prev in ("n", "l") else "u")
            i += 1
            continue
        if unicodedata.combining(ch):
            i += 1
            continue
        if ch == "ê":
            out.append("e")
        elif "a" <= ch <= "z":
            out.append(ch)
        i += 1
    res = "".join(out)
    # Normalize rare 'm', 'n', 'ng', 'hm', 'hng' or empty
    return res


def load_unihan_pinyin() -> dict[int, list[str]]:
    text = GO_PINYIN_DICT.read_text(encoding="utf-8")
    mapping: dict[int, list[str]] = {}
    pat = re.compile(r"0x([0-9A-Fa-f]+):\s*\"([^\"]+)\"")
    for m in pat.finditer(text):
        cp = int(m.group(1), 16)
        if not (CJK_START <= cp <= CJK_END):
            continue
        raw_list = m.group(2).split(",")
        seen: list[str] = []
        for item in raw_list:
            s = strip_tone(item)
            if not s or len(s) > 6:
                continue
            if s not in seen:
                seen.append(s)
            # Also add 'u' variant for 'v' syllables so both 'lv' and 'lu' match!
            if "v" in s:
                uvar = s.replace("v", "u")
                if uvar not in seen:
                    seen.append(uvar)
        if seen:
            mapping[cp] = seen

    # Apply colloquial primary-reading overrides while keeping remaining Unihan readings.
    for ch, pref in PRIMARY_OVERRIDES.items():
        cp = ord(ch)
        existing = mapping.get(cp, [])
        merged: list[str] = []
        for s in pref + existing:
            if s not in merged:
                merged.append(s)
        mapping[cp] = merged
    return mapping


def load_lexicon(char_map: dict[int, list[str]]) -> list[tuple[str, str, int]]:
    entries: dict[tuple[str, str], int] = {}

    if RIME_SIMP_DICT.exists():
        in_body = False
        for line in RIME_SIMP_DICT.read_text(encoding="utf-8").splitlines():
            if not in_body:
                if line.strip() == "...":
                    in_body = True
                continue
            if not line or line.startswith("#"):
                continue
            parts = line.split("\t")
            if len(parts) < 2:
                continue
            word = parts[0].strip()
            py_raw = parts[1].strip().lower()
            weight = int(parts[2]) if len(parts) >= 3 and parts[2].strip().isdigit() else 1
            if not word or not py_raw:
                continue
            # Filter out ultra-rare zero-weight obscure single chars outside standard freq
            if len(word) == 1 and weight == 0 and ord(word) not in char_map:
                continue
            # Keep clean syllables
            syls = [re.sub(r"[^a-z]", "", s) for s in py_raw.split()]
            if not syls or any(not s or len(s) > 6 for s in syls):
                continue
            if len(syls) != len(word):
                continue
            py = " ".join(syls)
            key = (word, py)
            if weight > entries.get(key, -1):
                entries[key] = weight

    # Ensure every curated extra phrase is present with strong weight
    for word, py, weight in EXTRA_PHRASES:
        key = (word, py)
        if weight > entries.get(key, -1):
            entries[key] = weight

    # Ensure every common single char in char_map has at least a baseline entry
    existing_single = {(w, p) for (w, p) in entries if len(w) == 1}
    for cp, syls in char_map.items():
        ch = chr(cp)
        for idx, s in enumerate(syls[:2]):
            if (ch, s) not in existing_single:
                entries[(ch, s)] = 1 if idx == 0 else 0

    # Sort deterministically by (-weight, len(word), word, py)
    items = [(w, p, wt) for (w, p), wt in entries.items()]
    items.sort(key=lambda x: (-x[2], len(x[0]), x[0], x[1]))
    return items


def write_c_header(char_map: dict[int, list[str]], out_path: Path) -> None:
    # Build sorted syllable vocabulary (1-based; 0 = none)
    syl_set: set[str] = set()
    for syls in char_map.values():
        syl_set.update(syls)
    syl_list = sorted(syl_set)
    syl_to_id = {s: i + 1 for i, s in enumerate(syl_list)}
    assert len(syl_list) < 65535

    primary = [0] * CJK_COUNT
    poly_rows: list[tuple[int, int]] = []
    for cp in range(CJK_START, CJK_END + 1):
        syls = char_map.get(cp)
        if not syls:
            continue
        off = cp - CJK_START
        primary[off] = syl_to_id[syls[0]]
        for extra in syls[1:]:
            poly_rows.append((off, syl_to_id[extra]))

    lines: list[str] = [
        "/* Auto-generated by tools/pinyin/gen_pinyin_data.py — DO NOT EDIT.",
        " * Unihan CJK U+4E00..U+9FFF Pinyin lookup table (MIT, derived from mozillazg/pinyin-data).",
        " * Read-only .rodata only: zero .bss, zero heap, O(1) primary + binary-search polyphones.",
        " */",
        "#ifndef ENGINEX_CJK_PINYIN_TABLE_H",
        "#define ENGINEX_CJK_PINYIN_TABLE_H",
        "",
        "#include <stdint.h>",
        "",
        f"#define SC_CJK_PINYIN_START 0x{CJK_START:04X}u",
        f"#define SC_CJK_PINYIN_END   0x{CJK_END:04X}u",
        f"#define SC_CJK_PINYIN_SYL_COUNT {len(syl_list) + 1}u",
        f"#define SC_CJK_PINYIN_POLY_COUNT {len(poly_rows)}u",
        "",
        "/* Fixed 8-byte entries avoid relocation tables in PIC shared libraries. */",
        "static const char sc_cjk_pinyin_syls[SC_CJK_PINYIN_SYL_COUNT][8] = {",
        '    "",',
    ]
    row_buf: list[str] = []
    for s in syl_list:
        row_buf.append(f'"{s}"')
        if len(row_buf) == 10:
            lines.append("    " + ", ".join(row_buf) + ",")
            row_buf = []
    if row_buf:
        lines.append("    " + ", ".join(row_buf) + ",")
    lines.append("};")
    lines.append("")

    lines.append(f"static const uint16_t sc_cjk_pinyin_primary[{CJK_COUNT}] = {{")
    for i in range(0, CJK_COUNT, 16):
        chunk = ", ".join(str(v) for v in primary[i : i + 16])
        lines.append(f"    {chunk},")
    lines.append("};")
    lines.append("")

    lines.append("struct sc_cjk_poly_entry { uint16_t off; uint16_t syl; };")
    lines.append(f"static const struct sc_cjk_poly_entry sc_cjk_pinyin_poly[{len(poly_rows)}] = {{")
    for i in range(0, len(poly_rows), 8):
        chunk = ", ".join(f"{{{o},{s}}}" for o, s in poly_rows[i : i + 8])
        lines.append(f"    {chunk},")
    lines.append("};")
    lines.append("")
    lines.append("#endif /* ENGINEX_CJK_PINYIN_TABLE_H */")
    lines.append("")
    out_path.write_text("\n".join(lines), encoding="utf-8")
    print(f"Wrote {out_path}: {len(syl_list)} syllables, {len(char_map)} CJK chars, {len(poly_rows)} polyphone entries")


def write_go_data(char_map: dict[int, list[str]], lexicon: list[tuple[str, str, int]], pkg_dir: Path) -> None:
    pkg_dir.mkdir(parents=True, exist_ok=True)

    syl_set: set[str] = set()
    for syls in char_map.values():
        syl_set.update(syls)
    syl_list = sorted(syl_set)
    syl_to_id = {s: i + 1 for i, s in enumerate(syl_list)}

    primary = [0] * CJK_COUNT
    poly_rows: list[tuple[int, int]] = []
    for cp in range(CJK_START, CJK_END + 1):
        syls = char_map.get(cp)
        if not syls:
            continue
        off = cp - CJK_START
        primary[off] = syl_to_id[syls[0]]
        for extra in syls[1:]:
            poly_rows.append((off, syl_to_id[extra]))

    go_lines: list[str] = [
        "// Code generated by tools/pinyin/gen_pinyin_data.py. DO NOT EDIT.",
        "// Unihan CJK U+4E00..U+9FFF Pinyin lookup table (MIT, derived from mozillazg/pinyin-data).",
        "",
        "package pinyin",
        "",
        "const (",
        f"\tcjkStart = 0x{CJK_START:04X}",
        f"\tcjkEnd   = 0x{CJK_END:04X}",
        ")",
        "",
        "var cjkSyllables = [...]string{",
        '\t"",',
    ]
    row_buf: list[str] = []
    for s in syl_list:
        row_buf.append(f'"{s}"')
        if len(row_buf) == 12:
            go_lines.append("\t" + ", ".join(row_buf) + ",")
            row_buf = []
    if row_buf:
        go_lines.append("\t" + ", ".join(row_buf) + ",")
    go_lines.append("}")
    go_lines.append("")

    go_lines.append(f"var cjkPrimary = [{CJK_COUNT}]uint16{{")
    for i in range(0, CJK_COUNT, 16):
        chunk = ", ".join(str(v) for v in primary[i : i + 16])
        go_lines.append(f"\t{chunk},")
    go_lines.append("}")
    go_lines.append("")

    go_lines.append("type cjkPolyEntry struct{ off, syl uint16 }")
    go_lines.append("")
    go_lines.append(f"var cjkPoly = [{len(poly_rows)}]cjkPolyEntry{{")
    for i in range(0, len(poly_rows), 8):
        chunk = ", ".join(f"{{{o}, {s}}}" for o, s in poly_rows[i : i + 8])
        go_lines.append(f"\t{chunk},")
    go_lines.append("}")
    go_lines.append("")

    (pkg_dir / "data_cjk.go").write_text("\n".join(go_lines), encoding="utf-8")

    # Write deterministic gzipped TSV lexicon (mtime=0 for reproducible builds)
    tsv_bytes = "".join(f"{w}\t{p}\t{wt}\n" for w, p, wt in lexicon).encode("utf-8")
    gz_path = pkg_dir / "lexicon.tsv.gz"
    with gz_path.open("wb") as raw_f:
        with gzip.GzipFile(filename="", mode="wb", fileobj=raw_f, compresslevel=9, mtime=0) as gz:
            gz.write(tsv_bytes)
    print(f"Wrote {pkg_dir / 'data_cjk.go'} and {gz_path} ({len(lexicon)} entries, {gz_path.stat().st_size} bytes gz)")


def main() -> None:
    char_map = load_unihan_pinyin()
    # Sanity check critical characters
    assert char_map[ord("只")][0] == "zhi"
    assert char_map[ord("因")][0] == "yin"
    assert char_map[ord("你")][0] == "ni"
    assert char_map[ord("太")][0] == "tai"
    assert char_map[ord("美")][0] == "mei"
    assert "yue" in char_map[ord("乐")] and "le" in char_map[ord("乐")]

    lexicon = load_lexicon(char_map)
    write_c_header(char_map, REPO_ROOT / "tools/ui-mod/cjk_pinyin_table.h")
    write_go_data(char_map, lexicon, REPO_ROOT / "pkg/pinyin")


if __name__ == "__main__":
    main()
