"""Web Console Stems Manager page (pkg/webui/index.html): the page script runs in Node against stubs.

Covers the stems-fix round: no endless files/requests loop (S1), the render_started text (S3), 200-item POST chunks and
reason-key coverage (S4), blocked-row text, and the Desktop warning on Delete.
"""
import json
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
INDEX = REPO / "pkg/webui/index.html"
BUILD_PACKS = REPO / "tools/ui-mod/build_packs.py"
STEMS_GO = REPO / "pkg/webui/stems_manager.go"
CATALOG_GO = REPO / "internal/stems/catalog.go"
LANGS = ["en", "zh-Hans", "zh-Hant", "es"]
NODE = shutil.which("node")


def page_source():
    return INDEX.read_text(encoding="utf-8")


def extract_fn(src, name):
    m = re.search(rf"^(?:async )?function {re.escape(name)}\(", src, re.M)
    assert m is not None, f"missing function {name}"
    i = src.index("{", m.start())
    depth = 0
    for j in range(i, len(src)):
        if src[j] == "{":
            depth += 1
        elif src[j] == "}":
            depth -= 1
            if depth == 0:
                return src[m.start():j + 1]
    raise AssertionError(f"unterminated {name}")


def i18n_lines(src, pattern=r"^stems(Mgr|Block|Helper)\w*:\["):
    return [l for l in src.splitlines() if re.match(pattern, l)]


def i18n_table(src):
    t = {}
    for l in i18n_lines(src):
        m = re.match(r"^(\w+):\[(.*)\],?$", l)
        t[m.group(1)] = re.findall(r"'((?:[^'\\]|\\.)*)'", m.group(2))
    return t


FUNCS = ["fmtBytes", "stemKey", "stemItem", "stemRowOk", "filteredStems", "selectedStemRows", "syncStemsButtons",
         "fillStemsFilter", "renderStemsFiles", "stemsRequest", "renderStemsRequests", "showStemsRequests",
         "showStemsFiles"]
# Helpers the reason-code fix added: included when the page has them, so the new tests also run (and fail on
# their assertions, not on a missing function) against a page from before the fix.
OPTIONAL_FUNCS = ["stemLeftover", "stemRowPick", "stemsDeleteLeftovers", "stemsWhy", "stemsRequestRow", "renderStemsProblems", "stemsProblemRows", "stemsEngineText",
                  "stemsDeckIdleMin", "renderStemsWarn", "stemsSearchInput", "stemsRetry", "stemsAckedSeen", "loadStemsFiles",
                  "stemsNoneOn", "stemsNoneAll", "stemsNoneFits", "loadStemsNone", "stemsFilter",
                  "stemsWaits", "stemsLook", "stemsLookPoll", "stemsLookSay", "renderStemsRun", "renderStemsAway",
                  "renderStemsHelpers", "stemsAll"]

PRELUDE = r"""
const LANGS=['en','zh-Hans','zh-Hant','es'];let lang='en';
const T={%(T)s};
function t(k,...a){const v=T[k];if(!v)return k;return v[Math.max(0,LANGS.indexOf(lang))].replace(/\{(\d)\}/g,(_,i)=>a[i]??'')}
class El{constructor(tag){this.tag=tag;this.children=[];this.style={};this.value='';this.textContent='';this.disabled=false;this.checked=false;this.className=''}
 append(...c){this.children.push(...c)}replaceChildren(...c){this.children=c}get options(){return this.children}}
const els={};const $=id=>els[id]||(els[id]=new El(id));
const document={createElement:t=>new El(t)};
const sleep=ms=>new Promise(r=>setTimeout(r,ms));
let api;let noticeText='';function notice(m){noticeText=m}
function all(el){return [el,...el.children.flatMap(all)]}
"""


def run_node(body, timeout=60, extra_funcs=(), analyze_i18n=False):
    src = page_source()
    extra_i18n = i18n_lines(src, r"^(?:analyze|srvErr)\w*:\[") if analyze_i18n else []
    t_body = "\n".join(i18n_lines(src) + extra_i18n)
    code = PRELUDE.replace("%(T)s", t_body)
    code += "let lastStemsData=null,stemsLoaded=false,stemsLoading=false,stemsPoll=null,stemsHadLive=false;const stemsSelected=new Set();\n"
    code += "let stemsEpoch='',stemsLive=0,stemsLost=0,stemsIdleMin=0,stemsSearchTimer=null;\n"
    code += "let stemsAcked=new Map(),stemsRefreshFails=0,stemsRefreshIn=0;\n"
    code += "let stemsReqSent=0,stemsReqApplied=0,stemsFilesSent=0,stemsFilesApplied=0,stemsNone=null,stemsNoneSent=0,stemsNoneApplied=0;\n"
    code += "let lastUI=null;\n"
    code += "let stemsLooks=0,stemsLookAt=null,stemsLookErr='',stemsLookTimer=0;\n"
    if "srvText" not in extra_funcs:
        code += "const srvText=x=>x;\n"
    if "srvText" in extra_funcs:
        m = re.search(r"^const SRV_ERR=.*$", src, re.M)
        assert m is not None, "missing SRV_ERR"
        code += m.group(0) + "\n"
    code += "\n".join(extract_fn(src, f) for f in FUNCS) + "\n"
    code += "\n".join(extract_fn(src, f) for f in OPTIONAL_FUNCS if re.search(rf"^(?:async )?function {f}\(", src, re.M)) + "\n"
    if extra_funcs:
        code += "\n".join(extract_fn(src, f) for f in extra_funcs) + "\n"
    code += "(async()=>{\n" + body + "\n})().catch(e=>{console.log('ERR '+e.stack);process.exit(2)});\n"
    with tempfile.TemporaryDirectory() as d:
        p = Path(d) / "page.js"
        p.write_text(code, encoding="utf-8")
        r = subprocess.run([NODE, str(p)], capture_output=True, text=True, timeout=timeout)
    assert r.returncode == 0, r.stdout + r.stderr
    return json.loads(r.stdout.strip().splitlines()[-1])


@unittest.skipUnless(NODE, "node not installed")
class PageLoop(unittest.TestCase):
    API = r"""
let calls={files:0,requests:0};let reqs=[];
api=async(p)=>{await sleep(3);if(p==='stems/files'){calls.files++;return{files:[],drives:[],engines:[]}}calls.requests++;return{requests:reqs}};
"""

    def test_finished_request_does_not_loop(self):
        r = run_node(self.API + """
reqs=[{status:'done',action:'delete',trackId:1}];
showStemsFiles().catch(()=>{});await sleep(1000);
console.log(JSON.stringify(calls));process.exit(0)""")
        self.assertEqual(r["files"], 1, r)
        self.assertLessEqual(r["requests"], 2, r)

    def test_live_to_idle_refreshes_files_once(self):
        r = run_node(self.API + """
reqs=[{status:'running',action:'delete',trackId:1}];
showStemsFiles().catch(()=>{});await sleep(200);
const before={...calls};
reqs=[{status:'done',action:'delete',trackId:1}];
await showStemsRequests();await sleep(1000);
console.log(JSON.stringify({before,calls}));process.exit(0)""")
        self.assertEqual(r["before"]["files"], 1, r)
        self.assertEqual(r["calls"]["files"], 2, r)

    def test_empty_list_no_extra_scan(self):
        r = run_node(self.API + """
reqs=[];showStemsFiles().catch(()=>{});await sleep(500);
console.log(JSON.stringify(calls));process.exit(0)""")
        self.assertEqual(r["files"], 1, r)
        self.assertEqual(r["requests"], 1, r)


@unittest.skipUnless(NODE, "node not installed")
class PageRows(unittest.TestCase):
    def test_blocked_rows_show_translated_reason(self):
        r = run_node("""
const base={libraryUuid:'u',trackId:5,title:'A',artist:'B',drive:'D',engine:'deck',sizeBytes:10,trackPath:'x.mp3'};
const out={};
for(const code of ['twin_library','linked_database']){
  lastStemsData={drives:['D'],engines:['deck'],files:[{...base,renderable:false,blockedReason:code}]};
  renderStemsFiles();
  const txt=all($('stemsRows')).map(e=>e.textContent).join('|');
  out[code]={ok:txt.includes(t('stemsMgrBlock_'+code)),ok2:stemRowOk(lastStemsData.files[0]),
    disabled:all($('stemsRows')).filter(e=>e.tag==='input'||e.tag==='button').every(e=>e.disabled)};
}
lastStemsData={drives:['D'],engines:['deck'],files:[{...base,renderable:false,blockedReason:'<img src=x>'}]};
renderStemsFiles();out.unknown=all($('stemsRows')).map(e=>e.textContent).join('|').includes('<img');
console.log(JSON.stringify(out));""")
        for code in ("twin_library", "linked_database"):
            self.assertTrue(r[code]["ok"], r)
            self.assertFalse(r[code]["ok2"], r)
            self.assertTrue(r[code]["disabled"], r)
        self.assertFalse(r["unknown"], r)

    def test_desktop_warning_on_delete_and_recalculate(self):
        r = run_node(self._desktop_body())
        self.assertTrue(r["delete/desktop"], r)
        self.assertFalse(r["delete/deck"], r)
        self.assertTrue(r["recalculate/desktop"], r)
        self.assertFalse(r["recalculate/deck"], r)

    @staticmethod
    def _desktop_body():
        return """
let msgs=[];globalThis.confirm=m=>{msgs.push(m);return true};
api=async(p,o)=>{if(o&&o.method==='POST')return{queued:[1],rejected:[]};return{requests:[]}};
const W=t('stemsMgrDesktopWarn');
const desk={libraryUuid:'u',trackId:1,renderable:true,engine:'desktop'},deck={libraryUuid:'u',trackId:2,renderable:true,engine:'deck'};
const out={};
for(const [act,row] of [['delete',desk],['delete',deck],['recalculate',desk],['recalculate',deck]]){
  msgs=[];await stemsRequest(act,[row]);out[act+'/'+row.engine]=msgs[0].includes(W)}
console.log(JSON.stringify(out));process.exit(0)"""

    # #548: all computers of the network share a list.
    def test_the_computers_that_share_a_list_are_named_with_what_they_do_in_every_language(self):
        r = run_node("""
const v={requests:[{status:'running',action:'render',trackId:1,title:'One',computer:'Mac'}],progress:{done:3,left:27,secondsLeft:600},computers:[
 {name:'Mac',made:12,state:'works',songs:[{title:'One',state:'made',percent:43},{title:'Two',state:'waits'}]},
 {name:'PC',made:0,state:'works',songs:[{title:'<b>Three</b>',state:'sends'}]},{name:'Old',made:3,state:'away'}]};
api=async p=>v;const out={};
for(lang of LANGS){await showStemsRequests();clearTimeout(stemsPoll);out[lang]=$('stemsHelpers').children.map(r=>all(r).map(e=>e.textContent).filter(Boolean))}
out.shown=!$('stemsHelpers').hidden;delete v.computers;await showStemsRequests();clearTimeout(stemsPoll);out.gone=$('stemsHelpers').hidden&&!$('stemsHelpers').children.length;
console.log(JSON.stringify(out));process.exit(0)""")
        self.assertEqual(r["en"], [["Mac", "One: 43 % \u00b7 next: Two \u00b7 12 made"], ["PC", "gets <b>Three</b>"], ["Old", "is not there right now \u00b7 3 made"]])
        self.assertTrue(r["shown"] and r["gone"], r)
        for lang in ("zh-Hans", "zh-Hant", "es"):
            self.assertEqual([c[0] for c in r[lang]], ["Mac", "PC", "Old"])
            self.assertTrue(all("stems" not in c[1] and "{" not in c[1] and c[1] != e[1] for c, e in zip(r[lang], r["en"])), r[lang])

    def test_with_all_computers_the_question_says_where_the_stems_play(self):
        r = run_node("""
let msgs=[];globalThis.confirm=m=>{msgs.push(m);return false};api=async()=>({requests:[]});
const row={libraryUuid:'u',trackId:1,renderable:true,engine:'deck'},out={};
for(const [name,ui] of [['one',{stemsComputers:'one',stemsTarget:'auto'}],['all',{stemsComputers:'all',stemsTarget:'auto'}],['local',{stemsComputers:'all',stemsTarget:'local'}]]){
 lastUI=ui;out[name]={};for(const act of ['render','recalculate','delete']){msgs=[];await stemsRequest(act,[row]);out[name][act]=msgs[0]}}
console.log(JSON.stringify(out));process.exit(0)""")
        for act in ("render", "recalculate"):
            self.assertIn("only on decks with this EngineX version", r["all"][act])
            self.assertNotIn("only on decks with this EngineX version", r["one"][act])
        self.assertEqual(r["all"]["delete"], r["one"]["delete"])
        self.assertEqual(r["local"], r["one"])

    def test_post_is_chunked_at_200(self):
        r = run_node("""
const sizes=[];globalThis.confirm=()=>true;
api=async(p,o)=>{if(o&&o.method==='POST'){const n=JSON.parse(o.body).items.length;sizes.push(n);return{queued:Array(n-1).fill(1),rejected:[1]}}return{requests:[]}};
const rows=Array.from({length:450},(_,i)=>({libraryUuid:'u',trackId:i+1,renderable:true,engine:'deck'}));
await stemsRequest('delete',rows);
console.log(JSON.stringify({sizes,notice:noticeText}));process.exit(0)""")
        self.assertEqual(r["sizes"], [200, 200, 50], r)
        self.assertIn("447", r["notice"])
        self.assertIn("3", r["notice"])

    def test_a_failing_later_chunk_still_shows_the_requests_already_queued(self):
        r = run_node("""
const sizes=[];let reqPolls=0;globalThis.confirm=()=>true;
api=async(p,o)=>{if(o&&o.method==='POST'){sizes.push(JSON.parse(o.body).items.length);if(sizes.length===2)throw new Error('link down');return{queued:Array(200).fill(1),rejected:[]}}reqPolls++;return{requests:[{status:'pending',action:'delete',trackId:1}]}};
const rows=Array.from({length:450},(_,i)=>({libraryUuid:'u',trackId:i+1,renderable:true,engine:'deck'}));
let err='';try{await stemsRequest('delete',rows)}catch(e){err=e.message}
clearTimeout(stemsPoll);
console.log(JSON.stringify({sizes,err,reqPolls}));process.exit(0)""")
        self.assertEqual(r["sizes"], [200, 200], r)       # stops at the failing chunk
        self.assertEqual(r["err"], "link down", r)         # the error still reaches the page's notice
        self.assertGreaterEqual(r["reqPolls"], 1, r)       # but the 200 queued requests are listed

    def test_a_failing_first_chunk_queues_nothing_and_just_fails(self):
        r = run_node("""
let reqPolls=0;globalThis.confirm=()=>true;
api=async(p,o)=>{if(o&&o.method==='POST')throw new Error('link down');reqPolls++;return{requests:[]}};
const rows=[{libraryUuid:'u',trackId:1,renderable:true,engine:'deck'}];
let err='';try{await stemsRequest('delete',rows)}catch(e){err=e.message}
console.log(JSON.stringify({err,reqPolls}));process.exit(0)""")
        self.assertEqual(r["err"], "link down", r)
        self.assertEqual(r["reqPolls"], 0, r)

    def test_rejected_request_reasons_read_in_the_consoles_language(self):
        """The server refuses a request with a code (`not_identified`, `already_queued`); the notice names it in text."""
        r = run_node("""
globalThis.confirm=()=>true;
api=async(p,o)=>{if(o&&o.method==='POST')return{queued:[],rejected:[
  {libraryUuid:'u',trackId:1,reason:'not_identified'},{libraryUuid:'u',trackId:2,reason:'already_queued'},
  {libraryUuid:'u',trackId:3,reason:'already_queued'}]};return{requests:[]}};
const row={libraryUuid:'u',trackId:1,renderable:true,engine:'deck'};
const out={};
for(const l of LANGS){lang=l;noticeText='';await stemsRequest('delete',[row]);
  out[l]={notice:noticeText,notIdentified:t('stemsMgrWhy_not_identified'),alreadyQueued:t('stemsMgrWhy_already_queued'),
    sent:t('stemsMgrQueued',0,3)}}
console.log(JSON.stringify(out));process.exit(0)""")
        for i, lang in enumerate(LANGS):
            o = r[lang]
            with self.subTest(lang=lang):
                self.assertTrue(o["notice"].startswith(o["sent"]), o)       # the counts are still first
                self.assertIn(o["notIdentified"], o["notice"], o)
                self.assertIn(o["alreadyQueued"], o["notice"], o)
                self.assertEqual(o["notice"].count(o["alreadyQueued"]), 1, o)  # two refusals, one mention
                self.assertNotIn("not_identified", o["notice"], o)             # never the bare code
                self.assertNotIn("already_queued", o["notice"], o)
                if i:
                    self.assertNotIn("not identified", o["notice"], o)         # nor the English text
                    self.assertNotIn("already queued", o["notice"], o)

    def test_rejected_reason_nobody_knows_falls_back_to_its_own_text(self):
        r = run_node("""
globalThis.confirm=()=>true;
api=async(p,o)=>{if(o&&o.method==='POST')return{queued:[],rejected:[{libraryUuid:'u',trackId:1,reason:'a brand new reason'},
  {libraryUuid:'u',trackId:2},{libraryUuid:'u',trackId:3,reason:'__proto__'}]};return{requests:[]}};
lang='zh-Hans';await stemsRequest('delete',[{libraryUuid:'u',trackId:1,renderable:true,engine:'deck'}]);
console.log(JSON.stringify({notice:noticeText}));process.exit(0)""")
        self.assertIn("a brand new reason", r["notice"], r)
        self.assertIn("__proto__", r["notice"], r)

    def test_a_refusal_without_a_reason_adds_no_text(self):
        r = run_node("""
globalThis.confirm=()=>true;
api=async(p,o)=>{if(o&&o.method==='POST')return{queued:[1,2],rejected:[1,{libraryUuid:'u',trackId:1}]};return{requests:[]}};
await stemsRequest('delete',[{libraryUuid:'u',trackId:1,renderable:true,engine:'deck'}]);
console.log(JSON.stringify({notice:noticeText,want:t('stemsMgrQueued',2,2)}));process.exit(0)""")
        self.assertEqual(r["notice"], r["want"], r)

    def test_every_reason_code_reads_in_every_language_in_the_request_list(self):
        keys = [k[len("stemsMgrWhy_"):] for k in i18n_table(page_source()) if k.startswith("stemsMgrWhy_")]
        self.assertGreaterEqual(len(keys), 12, keys)
        r = run_node("""
const codes=%s;const out={};
for(const l of LANGS){lang=l;out[l]=codes.map(c=>{
  renderStemsRequests([{id:'r',status:'failed',action:'delete',trackId:1,reason:c}]);
  return{code:c,text:all($('stemsReqs')).map(e=>e.textContent).join('|'),want:t('stemsMgrWhy_'+c)}})}
renderStemsRequests([{id:'x',status:'failed',action:'delete',trackId:1,reason:'<b>odd</b>'}]);
out.unknown=all($('stemsReqs')).map(e=>e.textContent).join('|');
console.log(JSON.stringify(out));process.exit(0)""" % json.dumps(keys))
        for lang in LANGS:
            for o in r[lang]:
                with self.subTest(lang=lang, code=o["code"]):
                    self.assertIn(o["want"], o["text"], o)
                    self.assertNotIn(o["code"], o["text"].replace(o["want"], ""), o)  # the code itself is not shown
        self.assertIn("<b>odd</b>", r["unknown"])                    # only an unknown code falls back, as plain text


@unittest.skipUnless(NODE, "node not installed")
class PageLeftOver(unittest.TestCase):
    """#538: a Stems file that no song uses has its own name, is deleted by the Console, and is never recalculated."""

    COMMON = r"""
const left={libraryUuid:'u',originTrackId:7,filename:'7 u.stems',drive:'D',engine:'stock',sizeBytes:10,renderable:false,leftover:true,token:'tok'};
const song={libraryUuid:'u',trackId:2,title:'A',artist:'B',drive:'D',engine:'stock',sizeBytes:10,renderable:true,token:'s'};
const posts=[];let asked=[],scans=0,reply={deleted:['tok'],rejected:[]};globalThis.confirm=m=>{asked.push(m);return true};
api=async(p,o)=>{if(o&&o.method==='POST'){posts.push({p,body:JSON.parse(o.body)});return p==='stems/leftovers'?reply:{queued:[1],rejected:[]}}
  if(p==='stems/files'){scans++;return{files:[],drives:[],engines:[]}}return{requests:[]}};
"""

    def test_the_row_says_what_it_is_and_can_be_deleted(self):
        r = run_node(self.COMMON + """
const out={};
for(const l of LANGS){lang=l;lastStemsData={drives:['D'],engines:['stock'],files:[left]};renderStemsFiles();
  const els=all($('stemsRows'));
  out[l]={name:els.some(e=>e.tag==='b'&&e.textContent===t('stemsMgrLeftover')),want:t('stemsMgrLeftover'),
    file:els.some(e=>e.tag==='small'&&e.textContent.includes('7 u.stems')),
    enabled:els.filter(e=>e.tag==='input'||e.tag==='button').map(e=>!e.disabled)}}
console.log(JSON.stringify(out));process.exit(0)""")
        for lang in LANGS:
            with self.subTest(lang=lang):
                self.assertTrue(r[lang]["name"], r)
                self.assertNotIn("stemsMgr", r[lang]["want"], r)
                self.assertTrue(r[lang]["file"], r)
                self.assertEqual(r[lang]["enabled"], [True, True, True], r)

    def test_no_text_says_that_the_song_is_gone(self):
        """A song added again has a new number, and the file of the old one is left over while the song is in the library (a real Engine
        does that when a song that left the library is loaded from History)."""
        r = run_node(self.COMMON + """
const out={};
for(const k of ['stemsMgrLeftover','stemsMgrSongGone','stemsMgrConfirmLeft'])for(const l of LANGS){lang=l;out[k+' '+l]=t(k,1)}
console.log(JSON.stringify(out));process.exit(0)""")
        for key, text in r.items():
            with self.subTest(key=key):
                self.assertNotRegex(text, r"song[^.]* (is|are) no longer in|歌曲已不在|canci(ón|ones)[^.]* ya no est")

    def test_delete_goes_to_the_console_not_to_the_deck(self):
        r = run_node(self.COMMON + """
await stemsRequest('delete',[left]);
console.log(JSON.stringify({posts,asked,scans,notice:noticeText,ask:t('stemsMgrConfirmLeft',1),done:t('stemsMgrLeftDone',1,0)}));process.exit(0)""")
        self.assertEqual(r["posts"], [{"p": "stems/leftovers", "body": {"items": [
            {"libraryUuid": "u", "originTrackId": 7, "token": "tok"}]}}], r)
        self.assertEqual(r["asked"], [r["ask"]], r)
        self.assertEqual(r["notice"], r["done"], r)
        self.assertEqual(r["scans"], 1, r)

    def test_left_over_stems_from_the_desktop_are_warned_about_like_those_of_a_song(self):
        """Engine uses such a file again once Engine DJ Desktop has put its song back on the drive, and the deck cannot make the same."""
        r = run_node(self.COMMON + """
await stemsRequest('delete',[{...left,engine:'desktop'}]);await stemsRequest('delete',[left]);
await stemsRequest('recalculate',[{...left,engine:'desktop'},song]);
console.log(JSON.stringify({asked,warn:t('stemsMgrDesktopWarn')}));process.exit(0)""")
        self.assertEqual([r["warn"] in a for a in r["asked"]], [True, False, False], r)

    def test_a_failing_left_over_call_still_lists_what_was_sent_to_the_deck(self):
        r = run_node(self.COMMON + """
let listed=0;api=async(p,o)=>{if(o&&o.method==='POST'){if(p==='stems/leftovers')throw new Error('link down');return{queued:[1],rejected:[]}}listed++;return{requests:[]}};
let err='';try{await stemsRequest('delete',[left,song])}catch(e){err=e.message}
console.log(JSON.stringify({err,listed,notice:noticeText,sent:t('stemsMgrQueued',1,0)}));process.exit(0)""")
        self.assertEqual(r["err"], "link down", r)
        self.assertGreaterEqual(r["listed"], 1, r)
        self.assertEqual(r["notice"], r["sent"], r)

    def test_recalculate_says_the_song_is_gone(self):
        r = run_node(self.COMMON + """
lastStemsData={drives:['D'],engines:['stock'],files:[left]};renderStemsFiles();
all($('stemsRows')).find(e=>e.tag==='button'&&e.textContent===t('stemsMgrRecalc')).onclick();
const byButton=noticeText;noticeText='';await stemsRequest('recalculate',[left]);
const checked=noticeText;await stemsRequest('recalculate',[left,song]);
console.log(JSON.stringify({byButton,checked,mixed:noticeText,gone:t('stemsMgrSongGone'),posts:posts.map(x=>[x.p,x.body.items.length]),asked:asked.length}));process.exit(0)""")
        self.assertEqual(r["byButton"], r["gone"], r)
        self.assertEqual(r["checked"], r["gone"], r)
        self.assertIn(r["gone"], r["mixed"], r)
        self.assertEqual(r["posts"], [["stems/requests", 1]], r)     # only the song there is; the left-over is not sent
        self.assertEqual(r["asked"], 1, r)

    def test_a_file_the_console_keeps_says_why_in_every_language(self):
        r = run_node(self.COMMON + """
const out={};
for(const code of ['leftover_in_use','leftover_claimed','read_only','changed']){out[code]={};
  for(const l of LANGS){lang=l;noticeText='';reply={deleted:[],rejected:[{token:'tok',reason:code}]};await stemsRequest('delete',[left]);
    const k=T['stemsMgrBlock_'+code]?'stemsMgrBlock_'+code:'stemsMgrWhy_'+code;
    out[code][l]={notice:noticeText,want:t(k),counts:t('stemsMgrLeftDone',0,1)}}}
console.log(JSON.stringify(out));process.exit(0)""")
        for code, langs in r.items():
            for lang, o in langs.items():
                with self.subTest(code=code, lang=lang):
                    self.assertTrue(o["notice"].startswith(o["counts"]), o)
                    self.assertIn(o["want"], o["notice"], o)
                    self.assertNotIn(code, o["notice"].replace(o["want"], ""), o)  # the code itself is not shown


@unittest.skipUnless(NODE, "node not installed")
class PageBulkFailures(unittest.TestCase):
    """Task 153 review: the list of requests shows the 20 newest, so a failure of an early row of a bigger batch was never shown."""

    BATCH = """
const batch=(n,bad)=>Array.from({length:n},(_,i)=>({action:'recalculate',id:'r'+i,trackId:i+1,title:'song'+i,
  status:bad(i)?'failed':'pending',reason:bad(i)?'render_not_started':''}));
const text=el=>all(el).map(e=>e.textContent).join(' / ');
"""

    def test_a_failed_early_row_of_a_21_song_batch_is_shown_while_it_runs_and_after_in_every_language(self):
        r = run_node(self.BATCH + """
const q=batch(21,i=>i===0);q[0].title='FIRST';
const out={};
for(const l of LANGS){lang=l;
  const snap=()=>{renderStemsRequests(q);const txt=text($('stemsProblems'));
    return {first:txt.includes('FIRST'),reason:txt.includes(t('stemsMgrWhy_render_not_started')),count:txt.includes(t('stemsMgrProblems',1,21)),
            visible:$('stemsProblems').style.display!=='none',shown:$('stemsReqs').children.length}};
  out[l]={during:snap()};
  q.slice(1).forEach(o=>o.status='done');out[l].finished=snap();
  q.slice(1).forEach(o=>o.status='pending');}
console.log(JSON.stringify(out));process.exit(0)""")
        self.assertEqual(sorted(r), ["en", "es", "zh-Hans", "zh-Hant"], r)
        for lang, phases in r.items():
            for phase, o in phases.items():
                self.assertTrue(o["first"], (lang, phase, o))      # the track
                self.assertTrue(o["reason"], (lang, phase, o))     # the reason, in the Console's language
                self.assertTrue(o["count"], (lang, phase, o))      # the lasting count
                self.assertTrue(o["visible"], (lang, phase, o))

    def test_every_affected_row_is_listed_not_only_the_newest_20(self):
        r = run_node(self.BATCH + """
const q=batch(60,i=>i%2===0);q[1].status='skipped';q[1].reason='loaded';   // 30 failed, 1 of the others skipped
renderStemsRequests(q);
const rows=all($('stemsProblems')).filter(e=>e.className==='row');
console.log(JSON.stringify({problems:rows.length,recent:$('stemsReqs').children.length,head:$('stemsProblems').children[0].textContent,
  titles:rows.map(e=>text(e)).filter(x=>x.includes('song0')||x.includes('song58')||x.includes('song1 ')).length,
  hasLoaded:text($('stemsProblems')).includes(t('stemsMgrWhy_loaded'))}));process.exit(0)""")
        self.assertEqual(r["problems"], 31, r)                      # 30 failed + 1 skipped, all of them
        self.assertEqual(r["recent"], 21, r)                        # the 20 newest and a note that more exist
        self.assertIn("31", r["head"])
        self.assertIn("60", r["head"])
        self.assertTrue(r["hasLoaded"], r)
        self.assertGreaterEqual(r["titles"], 2, r)

    def test_nothing_is_shown_while_nothing_failed_and_a_title_is_never_markup(self):
        r = run_node(self.BATCH + """
const ok=batch(5,()=>false);ok.forEach(o=>o.status='done');
renderStemsRequests(ok);
const quiet={hidden:$('stemsProblems').style.display==='none',empty:$('stemsProblems').children.length===0,recent:$('stemsReqs').children.length};
const other=batch(1,()=>true);other[0].title='<img src=x onerror=alert(1)>';
renderStemsRequests(other);
const el=all($('stemsProblems')).find(e=>e.textContent==='<img src=x onerror=alert(1)>');
console.log(JSON.stringify({quiet,asText:!!el&&el.tag==='b'&&el.children.length===0}));process.exit(0)""")
        self.assertTrue(r["quiet"]["hidden"] and r["quiet"]["empty"], r)
        self.assertEqual(r["quiet"]["recent"], 5, r)
        self.assertTrue(r["asText"], r)                             # set as text, not parsed as HTML

    def test_a_failure_goes_when_a_later_request_for_the_same_track_is_done_and_stays_when_it_is_not(self):
        r = run_node(self.BATCH + """
const mk=(id,t,status,reason)=>({action:'recalculate',id,libraryUuid:'u',trackId:t,title:'song'+t,status,reason:reason||''});
const count=q=>{renderStemsRequests(q);return all($('stemsProblems')).filter(e=>e.className==='row').length};
const out={};
out.failedOnly=count([mk('a',1,'failed','render_not_started'),mk('b',2,'done')]);
out.retryDone=count([mk('a',1,'failed','render_not_started'),mk('b',1,'done')]);
out.retryRunning=count([mk('a',1,'failed','render_not_started'),mk('b',1,'running')]);
out.retryFailedAgain=count([mk('a',1,'failed','render_not_started'),mk('b',1,'failed','remove_failed')]);
out.otherLibrary=count([mk('a',1,'failed','x'),Object.assign(mk('b',1,'done'),{libraryUuid:'v'})]);
out.doneThenFailed=count([mk('a',1,'done'),mk('b',1,'failed','x')]);
console.log(JSON.stringify(out));process.exit(0)""")
        self.assertEqual(r, {"failedOnly": 1, "retryDone": 0, "retryRunning": 1, "retryFailedAgain": 2,
                             "otherLibrary": 1, "doneThenFailed": 1}, r)

    def test_the_request_list_keeps_the_rows_it_showed_before(self):
        r = run_node(self.BATCH + """
const q=batch(3,()=>false);q[2].status='done';
renderStemsRequests(q);
console.log(JSON.stringify({recent:$('stemsReqs').children.length,first:text($('stemsReqs').children[0]).includes('song2'),
  hidden:$('stemsProblems').style.display==='none'}));process.exit(0)""")
        self.assertEqual(r["recent"], 3, r)
        self.assertTrue(r["first"], r)                              # newest first, as before
        self.assertTrue(r["hidden"], r)


@unittest.skipUnless(NODE, "node not installed")
class ConsoleRestartAndDeckIdle(unittest.TestCase):
    """Issue #5: the page never fails silently. A WebUI restart that drops requests and a deck that stops asking for them
    are both said in the Console's language."""

    RESTART = r"""
let reply;api=async(p)=>{await sleep(1);if(p==='stems/files')return{files:[],drives:[],engines:[]};return reply};
const warn=()=>({text:$('stemsWarn').textContent,shown:$('stemsWarn').style.display!=='none'});
const step=async r=>{reply=r;await showStemsRequests();clearTimeout(stemsPoll);return warn()};
"""

    def test_a_restart_says_how_many_requests_were_lost_in_every_language(self):
        r = run_node(self.RESTART + """
const out={};
for(const l of LANGS){lang=l;stemsEpoch='';stemsLive=0;stemsLost=0;
  const before=await step({epoch:'A',now:1000,deckPolledAt:998,requests:[{status:'pending',trackId:1,action:'delete',at:999},
    {status:'running',trackId:2,action:'delete',at:998},{status:'done',trackId:3,action:'delete',at:990}]});
  const after=await step({epoch:'B',now:1010,deckPolledAt:0,requests:[]});
  const later=await step({epoch:'B',now:1013,deckPolledAt:0,requests:[]});
  out[l]={before,after,later,want:t('stemsMgrRestarted',2)}}
console.log(JSON.stringify(out));process.exit(0)""")
        for l in LANGS:
            o = r[l]
            with self.subTest(lang=l):
                self.assertNotIn("stemsMgrRestarted", o["want"], o)   # the page has the text
                self.assertIn("2", o["want"], o)
                self.assertFalse(o["before"]["shown"], o)
                self.assertTrue(o["after"]["shown"], o)
                self.assertIn(o["want"], o["after"]["text"], o)       # 2 of 3 had not finished: those are lost
                self.assertIn(o["want"], o["later"]["text"], o)       # it stays until the user sends again

    def test_no_word_without_lost_requests_and_a_new_send_clears_it(self):
        r = run_node(self.RESTART + """
const out={};
await step({epoch:'A',now:1000,requests:[{status:'done',trackId:3,action:'delete',at:990}]});
out.finishedThenRestart=await step({epoch:'B',now:1010,requests:[]});            // nothing was waiting: nothing lost
await step({epoch:'B',now:1011,requests:[{status:'pending',trackId:1,action:'delete',at:1011}]});
out.sameEpoch=await step({epoch:'B',now:1012,requests:[{status:'done',trackId:1,action:'delete',at:1011}]});
out.noEpoch=await step({now:1013,requests:[]});                                  // an older server without an epoch
await step({epoch:'B',now:1014,deckPolledAt:1014,requests:[{status:'pending',trackId:1,action:'delete',at:1014}]});
out.lost=await step({epoch:'C',now:1015,requests:[]});
globalThis.confirm=()=>true;reply={epoch:'C',now:1016,deckPolledAt:1016,requests:[{status:'pending',trackId:5,action:'delete',at:1016}]};
api=async(p,o)=>{if(o&&o.method==='POST')return{queued:[1],rejected:[]};return reply};
await stemsRequest('delete',[{libraryUuid:'u',trackId:5,renderable:true,engine:'deck'}]);clearTimeout(stemsPoll);
out.afterSend=warn();
console.log(JSON.stringify(out));process.exit(0)""")
        for k in ("finishedThenRestart", "sameEpoch", "noEpoch", "afterSend"):
            with self.subTest(case=k):
                self.assertFalse(r[k]["shown"], r)
                self.assertEqual(r[k]["text"], "", r)
        self.assertTrue(r["lost"]["shown"], r)

    def test_a_deck_that_stops_asking_is_said_after_two_minutes_in_every_language(self):
        r = run_node(self.RESTART + """
const P=(at)=>({status:'pending',trackId:1,action:'delete',at});
const cases={
  idle:{epoch:'A',now:1000,deckPolledAt:850,requests:[P(800)]},              // 150 s without a poll: 2 min
  neverPolled:{epoch:'A',now:1000,deckPolledAt:0,requests:[P(700)]},         // never polled since the request: 5 min
  justQueued:{epoch:'A',now:1000,deckPolledAt:850,requests:[P(900)]},        // queued 100 s ago: give the deck time
  recentPoll:{epoch:'A',now:1000,deckPolledAt:995,requests:[P(700)]},        // the deck asks; another request runs on it
  running:{epoch:'A',now:1000,deckPolledAt:600,requests:[P(700),{status:'running',trackId:2,action:'delete',at:650}]},
  nothingWaits:{epoch:'A',now:1000,deckPolledAt:0,requests:[{status:'done',trackId:1,action:'delete',at:100}]},
};
const out={};for(const l of LANGS){lang=l;out[l]={want2:t('stemsMgrDeckIdle',2),want5:t('stemsMgrDeckIdle',5)};
  for(const [k,v] of Object.entries(cases))out[l][k]=await step(v)}
console.log(JSON.stringify(out));process.exit(0)""")
        for l in LANGS:
            o = r[l]
            with self.subTest(lang=l):
                self.assertNotIn("stemsMgrDeckIdle", o["want2"], o)
                self.assertTrue(o["idle"]["shown"], o)
                self.assertIn(o["want2"], o["idle"]["text"], o)
                self.assertIn(o["want5"], o["neverPolled"]["text"], o)
                for k in ("justQueued", "recentPoll", "running", "nothingWaits"):
                    self.assertFalse(o[k]["shown"], (k, o))

    def test_console_search_is_debounced(self):
        src = page_source()
        m = re.search(r"\$\('stemsSearch'\)\.oninput=(\w+);", src)
        self.assertIsNotNone(m, "the search box has no plain oninput handler")
        r = run_node("""
let n=0;renderStemsFiles=()=>{n++};
%s
const h=$('stemsSearch').oninput;for(let i=0;i<5;i++)h();
const now=n;await sleep(60);const mid=n;await sleep(250);
console.log(JSON.stringify({now,mid,after:n}));process.exit(0)""" % m.group(0))
        self.assertEqual(r, {"now": 0, "mid": 0, "after": 1}, r)  # five key presses, one rebuild after the pause


@unittest.skipUnless(NODE, "node not installed")
class AcknowledgedAndRetried(unittest.TestCase):
    """Issue #8: a request the server acknowledged never vanishes silently, and a refresh that fails is said and tried again."""

    COMMON = r"""
const warn=()=>({text:$('stemsWarn').textContent,shown:$('stemsWarn').style.display!=='none'});
globalThis.confirm=()=>true;
const row={libraryUuid:'u',trackId:5,renderable:true,engine:'deck'};
"""

    def test_an_acknowledged_request_lost_to_a_restart_before_it_was_listed_is_reported_in_every_language(self):
        r = run_node(self.COMMON + """
const out={};
for(const l of LANGS){lang=l;stemsEpoch='';stemsLive=0;stemsLost=0;
  // The POST is acknowledged by process A; the first list comes from process B, which never had it.
  api=async(p,o)=>{if(o&&o.method==='POST')return{queued:[{id:'a1',status:'pending'}],rejected:[],epoch:'A'};return{epoch:'B',now:1,requests:[]}};
  await stemsRequest('delete',[row]);clearTimeout(stemsPoll);
  out[l]={lost:warn(),want:t('stemsMgrRestarted',1)};
  // Listed first, then a restart: counted once, not twice.
  stemsEpoch='';stemsLive=0;stemsLost=0;let list={epoch:'A',now:1,requests:[{id:'a2',status:'pending',action:'delete',trackId:5,at:1}]};
  api=async(p,o)=>{if(o&&o.method==='POST')return{queued:[{id:'a2',status:'pending'}],rejected:[],epoch:'A'};return list};
  await stemsRequest('delete',[row]);clearTimeout(stemsPoll);
  list={epoch:'B',now:2,requests:[]};await showStemsRequests();clearTimeout(stemsPoll);
  out[l].once=warn();out[l].once1=t('stemsMgrRestarted',1);
  // Acknowledged and listed by the same process: nothing is said.
  stemsEpoch='';stemsLive=0;stemsLost=0;
  api=async(p,o)=>{if(o&&o.method==='POST')return{queued:[{id:'a3',status:'pending'}],rejected:[],epoch:'C'};return{epoch:'C',now:1,requests:[{id:'a3',status:'done',action:'delete',trackId:5,at:1}]}};
  await stemsRequest('delete',[row]);clearTimeout(stemsPoll);
  out[l].quiet=warn();out[l].left=stemsAcked.size}
console.log(JSON.stringify(out));process.exit(0)""")
        for l in LANGS:
            o = r[l]
            with self.subTest(lang=l):
                self.assertTrue(o["lost"]["shown"], o)
                self.assertIn(o["want"], o["lost"]["text"], o)
                self.assertIn(o["once1"], o["once"]["text"], o)
                self.assertFalse(o["quiet"]["shown"], o)
                self.assertEqual(o["left"], 0, o)

    def test_a_failed_scheduled_refresh_warns_and_retries_with_a_short_backoff(self):
        r = run_node(self.COMMON + """
const delays=[];const realST=setTimeout;
globalThis.setTimeout=(fn,ms)=>{if(ms>=1000){delays.push(ms);return realST(fn,5)}return realST(fn,ms)};
const out={};
for(const l of LANGS){lang=l;delays.length=0;stemsRefreshFails=0;stemsRefreshIn=0;
  let fails=0,calls=0,seen=[];
  // A request waits, so the list is refreshed on a schedule; then three refreshes fail and the fourth works.
  api=async()=>{calls++;if(calls>=2&&calls<=4){fails++;seen.push(warn());throw new Error('network')}
    return calls===1?{epoch:'A',now:1,requests:[{id:'w',status:'pending',action:'delete',trackId:5,at:1}]}:{epoch:'A',now:2,requests:[{id:'w',status:'done',action:'delete',trackId:5,at:1}]}};
  await showStemsRequests();
  await sleep(300);
  out[l]={fails,calls,delays:delays.slice(),afterFirst:seen[1],want3:t('stemsMgrRefreshFailed',3),want6:t('stemsMgrRefreshFailed',6),end:warn()}}
console.log(JSON.stringify(out));process.exit(0)""")
        for l in LANGS:
            o = r[l]
            with self.subTest(lang=l):
                self.assertEqual(o["fails"], 3, o)
                self.assertEqual(o["calls"], 5, o)                           # it kept trying until one worked
                self.assertEqual(o["delays"], [3000, 3000, 6000, 12000], o)  # the schedule, then 3, 6, 12 s after each failure
                self.assertTrue(o["afterFirst"]["shown"], o)
                self.assertIn(o["want3"], o["afterFirst"]["text"], o)        # said while it retries
                self.assertNotIn("stemsMgrRefreshFailed", o["want3"], o)
                self.assertFalse(o["end"]["shown"], o)                        # and gone once a refresh works

    def test_the_new_texts_are_in_every_language(self):
        t = i18n_table(page_source())
        for k in ("stemsMgrRefreshFailed", "stemsMgrWhy_changed", "stemsMgrWhy_drive_gone", "stemsMgrWhy_read_only",
                  "stemsMgrWhy_target_gone", "stemsMgrWhy_shared_origin", "stemsMgrWhy_origin_changed"):
            with self.subTest(key=k):
                PageKeys().check_key(t, k)
        for v in t["stemsMgrRefreshFailed"]:
            self.assertIn("{0}", v)
        # The scan of the server's codes sees the hand-off reasons, so each is checked for page text there too.
        codes, _ = PageKeys().server_codes()
        self.assertTrue({"changed", "drive_gone", "read_only", "target_gone", "shared_origin", "origin_changed"} <= codes, codes)
        self.assertIn("changed", PageKeys().deck_codes())


class PageKeys(unittest.TestCase):
    def table(self):
        return i18n_table(page_source())

    def check_key(self, t, key):
        self.assertTrue(key in t, f"index.html has no {key}")
        v = t[key]
        self.assertEqual(len(v), 4, key)
        for i, x in enumerate(v):
            self.assertTrue(x.strip(), f"{key} {LANGS[i]} empty")
        for i in (1, 2, 3):
            self.assertNotEqual(v[i], v[0], f"{key} {LANGS[i]} repeats English")

    @staticmethod
    def call_args(src, start):
        """The top-level arguments of the call whose opening parenthesis ends just before `start`."""
        args, cur, depth, quote, i = [], [], 0, None, start
        while i < len(src):
            c = src[i]
            if quote:
                cur.append(c)
                if c == "\\":
                    i += 1
                    cur.append(src[i])
                elif c == quote:
                    quote = None
            elif c in "\"'`":
                quote = c
                cur.append(c)
            elif c in "([{":
                depth += 1
                cur.append(c)
            elif c in ")]}":
                if depth == 0:
                    args.append("".join(cur).strip())
                    return args
                depth -= 1
                cur.append(c)
            elif c == "," and depth == 0:
                args.append("".join(cur).strip())
                cur = []
            else:
                cur.append(c)
            i += 1
        raise AssertionError("unterminated call")

    def deck_codes(self):
        """Every string literal in the reason argument of a scMgrReport(...) call, also inside a `? :` choice."""
        src = BUILD_PACKS.read_text(encoding="utf-8")
        codes = set()
        for m in re.finditer(r"\bscMgrReport\(", src):
            args = self.call_args(src, m.end())
            if len(args) == 3:
                codes.update(c for c in re.findall(r'"([^"]*)"', args[2]) if c)
        return codes

    def server_codes(self):
        src = STEMS_GO.read_text(encoding="utf-8")
        codes, english = set(), set()
        pats = [r'Reason\s*=\s*"([^"]*)"', r'Reason:\s*"([^"]*)"', r'"reason":\s*"([^"]*)"',
                r'Reason\s*=\s*"[^"]*",\s*"([^"]*)"', r'Status,\s*[\w.\[\]]*Reason\s*=\s*"[^"]*",\s*"([^"]*)"',
                r'reject\("([^"]*)"\)', r'stemsWhy\w+\s*=\s*"([^"]*)"']
        for p in pats:
            for m in re.finditer(p, src):
                if m.group(1) in ("failed", "done", "skipped", "pending", "running"):
                    continue  # a status literal, not a reason
                (codes if re.fullmatch(r"[a-z][a-z_]*", m.group(1)) else english).add(m.group(1))
        return codes, english

    def test_deck_reason_codes_have_page_text(self):
        t = self.table()
        codes = self.deck_codes()
        self.assertTrue(codes, "no scMgrReport codes parsed")
        for c in sorted(codes):
            with self.subTest(code=c):
                # the deck spells it deck_unknown; the page key is stemsMgrWhy_deck_unknown
                self.check_key(t, "stemsMgrWhy_" + c)

    def test_server_reason_codes_have_page_text(self):
        t = self.table()
        codes, english = self.server_codes()
        # the scan must really see the server's codes, or "no English text" would be true of an empty scan
        self.assertTrue({"not_identified", "already_queued", "no_answer"} <= codes, codes)
        for c in sorted(codes):
            with self.subTest(code=c):
                self.check_key(t, "stemsMgrWhy_" + c)
        # The page can only translate a code: English prose from the server would show in every language.
        self.assertEqual(english, set(), "the server emits English reason text instead of codes: %s" % sorted(english))

    def test_blocked_row_codes_have_page_text(self):
        t = self.table()
        codes = set(re.findall(r'\bBlocked\w+\s*=\s*"([^"]*)"', CATALOG_GO.read_text(encoding="utf-8")))
        self.assertTrue({"twin_library", "linked_database"} <= codes, codes)
        for c in sorted(codes):
            with self.subTest(code=c):
                self.assertRegex(c, r"^[a-z][a-z_]*$")
                self.check_key(t, "stemsMgrBlock_" + c)

    def test_a_rejection_notice_has_its_own_text(self):
        self.check_key(self.table(), "stemsMgrNotSent")

    def test_restart_and_deck_idle_texts_are_in_every_language(self):
        t = self.table()
        for k in ("stemsMgrRestarted", "stemsMgrDeckIdle", "stemsMgrBlock_shared_origin"):
            with self.subTest(key=k):
                self.check_key(t, k)
        for k in ("stemsMgrRestarted", "stemsMgrDeckIdle"):
            for i, v in enumerate(t[k]):
                self.assertIn("{0}", v, (k, LANGS[i]))

    def test_new_codes_have_keys(self):
        t = self.table()
        for k in ("stemsMgrWhy_render_started", "stemsMgrWhy_no_answer", "stemsMgrWhy_not_identified",
                  "stemsMgrWhy_already_queued", "stemsMgrBlock_twin_library",
                  "stemsMgrBlock_linked_database", "stemsMgrDesktopWarn"):
            with self.subTest(key=k):
                self.check_key(t, k)


@unittest.skipUnless(NODE, "node not installed")
class EngineNames(unittest.TestCase):
    """Issue #2 review: the row's "made by" tag and the source filter are in the Console's language, not the server's English."""

    def test_engine_tag_and_filter_follow_the_console_language(self):
        r = run_node("""
const base={libraryUuid:'u',title:'A',artist:'B',drive:'D',sizeBytes:10,renderable:true};
lastStemsData={drives:['D'],engines:['hpss','htdemucs','stock'],files:[
 {...base,trackId:1,engine:'stock',engineLabel:'Deck (stock Engine)'},
 {...base,trackId:2,engine:'htdemucs',model:'htdemucs_ft',target:'lan',host:'studio',engineLabel:'htdemucs / htdemucs_ft (LAN: studio)'},
 {...base,trackId:3,engine:'hpss',fallback:true,engineLabel:'On Deck (hpss) +deck fallback'}]};
const out={};
for(const l of ['en','zh-Hans','zh-Hant','es']){lang=l;renderStemsFiles();
 out[l]={tags:all($('stemsRows')).filter(e=>e.className==='tag'&&e.textContent!=='D').map(e=>e.textContent),
  filter:$('stemsEngineFilter').children.slice(1).map(o=>[o.value,o.textContent])};}
lang='zh-Hans';$('stemsSearch').value='本机';out.search=filteredStems().map(f=>f.trackId);$('stemsSearch').value='';
console.log(JSON.stringify(out));process.exit(0)""")
        t = i18n_table(page_source())
        for i, l in enumerate(LANGS):
            with self.subTest(lang=l):
                tags = r[l]["tags"]
                self.assertEqual(tags[0], t["stemsMgrEng_stock"][i], r)
                self.assertEqual(tags[1], "HTDemucs / htdemucs_ft (" + t["stemsMgrEngLan"][i] + ": studio)", r)
                self.assertEqual(tags[2], t["stemsMgrEng_hpss"][i] + " · " + t["stemsMgrEngFallback"][i], r)
                self.assertEqual(r[l]["filter"], [["better", t["stemsMgrBetter"][i]], ["none", t["stemsMgrNone"][i]], ["hpss", t["stemsMgrEng_hpss"][i]], ["htdemucs", "HTDemucs"], ["stock", t["stemsMgrEng_stock"][i]]], r)
        self.assertIn(1, r["search"], r)  # a search in the Console's language finds the translated maker

    def test_stems_that_end_after_a_few_seconds_say_so(self):
        """#576: they look like every other song in the list."""
        r = run_node("""
const base={libraryUuid:'u',artist:'B',drive:'D',sizeBytes:10,renderable:true,engine:'htdemucs',model:'htdemucs'};
lastStemsData={drives:['D'],engines:['htdemucs'],files:[{...base,trackId:1,title:'whole'},{...base,trackId:2,title:'short',cut:true}]};
const out={};
for(const l of ['en','zh-Hans','zh-Hant','es']){lang=l;renderStemsFiles();out[l]=all($('stemsRows')).filter(e=>e.className==='tag cut').map(e=>e.textContent)}
console.log(JSON.stringify(out));process.exit(0)""")
        t = i18n_table(page_source())
        self.assertEqual(r, {l: [t["stemsMgrCut"][i]] for i, l in enumerate(LANGS)})
        self.assertEqual(len(set(t["stemsMgrCut"]) - {""}), 3)

    def test_an_unknown_engine_keeps_the_server_label(self):
        r = run_node("""
lastStemsData={drives:['D'],engines:['zzz'],files:[{libraryUuid:'u',trackId:1,title:'A',drive:'D',engine:'zzz',engineLabel:'zzz'}]};
lang='es';renderStemsFiles();
console.log(JSON.stringify(all($('stemsRows')).filter(e=>e.className==='tag').map(e=>e.textContent)));process.exit(0)""")
        self.assertEqual(r, ["zzz", "D"])

    def test_engine_names_are_in_every_language(self):
        t = i18n_table(page_source())
        for k in ("stemsMgrEng_htdemucs", "stemsMgrEng_engine", "stemsMgrEng_hpss", "stemsMgrEng_stock", "stemsMgrEng_desktop",
                  "stemsMgrEngLan", "stemsMgrEngServer", "stemsMgrEngFallback", "stemsMgrBlock_read_only"):
            with self.subTest(key=k):
                self.assertIn(k, t)
                self.assertEqual(len(t[k]), 4)
                self.assertTrue(all(v.strip() for v in t[k]))


@unittest.skipUnless(NODE, "node not installed")
class LibraryAnalyzeL10n(unittest.TestCase):
    """Library Analyze file errors: each server message is translated on its own, before the lines are joined."""

    def test_analyze_rejected_drive_and_changed_rows(self):
        rows = run_node("""
const messages = ['library analysis is not configured','library: multiple tracks name this file',
  'library: playlist track changed','library: track changed during analysis'];
const rows = ['en','zh-Hans','zh-Hant','es'].map(l=>{
  lang=l;
  return messages.map(m=>srvText(m));
});
console.log(JSON.stringify(rows));process.exit(0)""", extra_funcs=("srvText",), analyze_i18n=True)
        for values in zip(*rows):
            self.assertEqual(len(set(values)), 4, values)
            self.assertTrue(all(v.strip() and not v.startswith("library") for v in values))

    def test_library_analyze_errors_are_translated_per_file(self):
        r = run_node("""
lang='zh-Hans';
$('analyzePath').value='/music';
const status={state:'done-with-errors',progress:1,current:'',left_for_player:2,
 errors:['/music/missing.wav: stat /music/missing.wav: no such file or directory','/music/odd.wav: something odd happened'],
 errorItems:[{path:'/music/missing.wav',message:'stat /music/missing.wav: no such file or directory'},
   {path:'/music/odd.wav',message:'something odd happened'}]};
api=async(p)=>{if(p==='library/analyze')return{id:'job1'};return status};
let caught='';
try{await analyzeLibrary()}catch(e){caught=e.message}
console.log(JSON.stringify({state:$('analyzeState').textContent,caught,
 wantMissing:t('srvErrMissing','/music/missing.wav'),wantLeft:t('analyzeLeftNote',2)}));process.exit(0)""",
                         extra_funcs=("srvText", "analyzeLibrary"), analyze_i18n=True)
        text = r["state"]
        self.assertIn("/music/missing.wav: " + r["wantMissing"], text, r)
        self.assertIn("不存在", r["wantMissing"], r)
        self.assertNotIn("does not exist", text, r)
        self.assertNotIn("no such file or directory", text, r)
        self.assertIn("/music/odd.wav: something odd happened", text, r)
        self.assertIn(r["wantLeft"], text, r)
        self.assertLess(text.index("/music/missing.wav: "), text.index("/music/odd.wav: "), text)
        self.assertLess(text.index("/music/odd.wav: "), text.index(r["wantLeft"]), text)


@unittest.skipUnless(NODE, "node not installed")
class PageSyntax(unittest.TestCase):
    def test_script_parses(self):
        src = page_source()
        blocks = re.findall(r"<script[^>]*>(.*?)</script>", src, re.S)
        self.assertTrue(blocks)
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / "all.js"
            p.write_text("\n".join(blocks), encoding="utf-8")
            r = subprocess.run([NODE, "--check", str(p)], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)



@unittest.skipUnless(NODE, "node not installed")
class SongsWithoutStems(unittest.TestCase):
    """#549: the request list for songs that had no Stems."""

    def test_a_row_says_what_became_of_the_song_and_a_refresh_follows_it_to_the_end(self):
        r = run_node("""
let step=0;const seen=[];$('stemsEngineFilter').value='none';stemsLoaded=true;lastStemsData={files:[]};
const q=[{status:'done',reason:'render_queued',making:true},{status:'done',reason:'made'}];
api=async p=>{seen.push(p);if(p==='stems/requests')return{epoch:'e',requests:[{id:'1',action:'render',trackId:4,title:'A - Four',...q[step]}]};if(p.startsWith('stems/missing'))return{files:[],total:0};return{files:[]}};
const rows=()=>all($('stemsReqs')).map(e=>e.textContent).filter(Boolean).join(' | ');
await showStemsRequests();const first=rows();clearTimeout(stemsPoll);step=1;const live=stemsHadLive;seen.length=0;
await showStemsRequests();
console.log(JSON.stringify({first,live,second:rows(),seen}));process.exit(0)""")
        self.assertEqual(r["first"], "A - Four | Make Stems \u00b7 done \u00b7 the deck has it in its queue")
        self.assertTrue(r["live"], "the page stops looking while the deck still has the song")
        self.assertEqual(r["second"], "A - Four | Make Stems \u00b7 done \u00b7 the Stems are there")
        self.assertEqual(r["seen"], ["stems/requests", "stems/files", "stems/missing?drive=&q="], "the list is not brought up to date")


@unittest.skipUnless(NODE, "node not installed")
class IdentityTokenAndOrderedRefresh(unittest.TestCase):
    """Issue #12: a request carries the identity token of the row the DJ chose, and a refresh answered out of order never undoes a
    newer one."""

    TIMERS = r"""
const live=new Set();const realST=setTimeout,realCT=clearTimeout;
globalThis.setTimeout=(fn,ms)=>{const h=realST(()=>{live.delete(h);fn()},ms>=1000?2147483647:ms);if(ms>=1000)live.add(h);return h};
globalThis.clearTimeout=h=>{live.delete(h);realCT(h)};
const warn=()=>({text:$('stemsWarn').textContent,shown:$('stemsWarn').style.display!=='none'});
let calls=[];api=(p,o)=>new Promise((res,rej)=>calls.push({p,o,res,rej}));
const pending1={epoch:'A',now:10,deckPolledAt:10,requests:[{id:'q1',status:'pending',action:'delete',trackId:2,at:10}]};
"""

    def test_a_request_carries_the_token_of_the_row_and_a_changed_row_loses_its_check(self):
        r = run_node("""
globalThis.confirm=()=>true;let body=null;
api=async(p,o)=>{if(o&&o.method==='POST'){body=JSON.parse(o.body);return{queued:[],rejected:[]}}return{requests:[]}};
const levels={libraryUuid:'u',trackId:2,token:'tok-levels',renderable:true,engine:'deck',title:'Levels',artist:'Avicii',drive:'USB',trackPath:'Music/Two.mp3'};
await stemsRequest('delete',[levels]);clearTimeout(stemsPoll);
const sent=body.items;
// The DJ checks the Levels row; the list is read again and row 2 now names another file (another token): not checked any more.
lastStemsData={drives:['USB'],engines:['deck'],files:[levels]};stemsSelected.clear();stemsSelected.add(stemKey(levels));
const other={...levels,token:'tok-other',title:'Other',trackPath:'Music/Other.mp3'};
lastStemsData={drives:['USB'],engines:['deck'],files:[other]};
console.log(JSON.stringify({sent,selected:selectedStemRows().length,sameKey:stemKey(levels)===stemKey(other)}));process.exit(0)""")
        self.assertEqual(r["sent"], [{"libraryUuid": "u", "trackId": 2, "token": "tok-levels"}], r)
        self.assertEqual(r["selected"], 0, r)
        self.assertFalse(r["sameKey"], r)

    def test_an_old_empty_list_answered_after_a_newer_one_keeps_the_live_request_watched(self):
        r = run_node(self.TIMERS + """
// GET 1 leaves before the POST is listed; GET 2 after it. GET 2 answers first (1 pending), then the old GET 1 (empty).
const g1=showStemsRequests(),g2=showStemsRequests();
calls[1].res(pending1);await g2;
const afterNew={live:stemsLive,timers:live.size};
calls[0].res({epoch:'A',now:9,deckPolledAt:9,requests:[]});await g1;
const afterOld={live:stemsLive,timers:live.size,rows:$('stemsReqs').children.length};
// The same with an old error: no warning, no retry, no error thrown, the newer list stays.
const g3=showStemsRequests(),g4=showStemsRequests();
calls[3].res(pending1);await g4;
calls[2].rej(new Error('old network error'));let thrown='';try{await g3}catch(e){thrown=e.message}
const afterOldError={live:stemsLive,timers:live.size,warn:warn(),thrown,fails:stemsRefreshFails};
// A newer error after an applied list is not ignored: it is said and retried.
const g5=showStemsRequests();calls[4].rej(new Error('down'));try{await g5}catch(e){thrown=e.message}
const newerError={warn:warn(),thrown,fails:stemsRefreshFails};
for(const h of live)realCT(h);
console.log(JSON.stringify({afterNew,afterOld,afterOldError,newerError}));process.exit(0)""")
        self.assertEqual(r["afterNew"], {"live": 1, "timers": 1}, r)
        self.assertEqual(r["afterOld"], {"live": 1, "timers": 1, "rows": 1}, r)    # the live count and the poll timer stay
        self.assertEqual(r["afterOldError"]["live"], 1, r)
        self.assertEqual(r["afterOldError"]["timers"], 1, r)
        self.assertFalse(r["afterOldError"]["warn"]["shown"], r)
        self.assertEqual(r["afterOldError"]["thrown"], "", r)
        self.assertEqual(r["afterOldError"]["fails"], 0, r)
        self.assertTrue(r["newerError"]["warn"]["shown"], r)
        self.assertEqual(r["newerError"]["thrown"], "down", r)
        self.assertEqual(r["newerError"]["fails"], 1, r)

    def test_an_old_stems_list_answered_after_a_newer_one_is_not_shown(self):
        r = run_node(self.TIMERS + """
const row=(tok,title)=>({libraryUuid:'u',trackId:2,token:tok,title,artist:'x',renderable:true,engine:'deck',drive:'USB'});
const f1=loadStemsFiles(),f2=loadStemsFiles();
calls[1].res({files:[row('new','Other')],drives:['USB'],engines:['deck']});await f2;
calls[0].res({files:[row('old','Levels')],drives:['USB'],engines:['deck']});await f1;
console.log(JSON.stringify({token:lastStemsData.files[0].token}));process.exit(0)""")
        self.assertEqual(r["token"], "new", r)

    def test_an_acknowledged_request_is_kept_until_listed_and_a_restart_reports_it_unconfirmed(self):
        r = run_node(self.TIMERS + """
globalThis.confirm=()=>true;
const out={};
for(const l of LANGS){lang=l;stemsEpoch='';stemsLive=0;stemsLost=0;stemsAcked=new Map();
  // The POST is acknowledged by process A; the next list of process A does not show it yet (it was read just before).
  api=async(p,o)=>{if(o&&o.method==='POST')return{queued:[{id:'a1',status:'pending'}],rejected:[],epoch:'A'};return{epoch:'A',now:1,requests:[]}};
  await stemsRequest('delete',[{libraryUuid:'u',trackId:5,token:'t',renderable:true,engine:'deck'}]);
  const kept=stemsAcked.has('a1');
  // Then the Console restarts: nobody can say whether it ran.
  api=async()=>({epoch:'B',now:2,requests:[]});await showStemsRequests();
  out[l]={kept,warn:warn(),want:t('stemsMgrRestarted',1),left:stemsAcked.size}}
for(const h of live)realCT(h);
console.log(JSON.stringify(out));process.exit(0)""")
        for l in LANGS:
            o = r[l]
            with self.subTest(lang=l):
                self.assertTrue(o["kept"], o)
                self.assertTrue(o["warn"]["shown"], o)
                self.assertIn(o["want"], o["warn"]["text"], o)
                self.assertEqual(o["left"], 0, o)

    def test_the_restart_text_says_the_outcome_is_unconfirmed_in_every_language(self):
        t = i18n_table(page_source())
        PageKeys().check_key(t, "stemsMgrRestarted")
        # The #8 text said the requests "were lost": a job may have finished between two refreshes, so nobody can say that.
        old = ["The Console restarted, so {0} request(s) that had not finished were lost. Send them again if you still need them.",
               "控制台已重启，{0} 个未完成的请求已丢失。如仍需要，请重新发送。",
               "主控台已重新啟動，{0} 個未完成的請求已遺失。如仍需要，請重新傳送。",
               "La consola se reinició y se perdieron {0} solicitud(es) sin terminar. Vuelve a enviarlas si aún las necesitas."]
        for i, lang in enumerate(LANGS):
            with self.subTest(lang=lang):
                v = t["stemsMgrRestarted"][i]
                self.assertNotEqual(v, old[i])
                self.assertIn("{0}", v)
                self.assertIn(["unconfirmed", "无法确认", "無法確認", "no se puede confirmar"][i], v)

    def test_the_new_identity_texts_are_in_every_language(self):
        t = i18n_table(page_source())
        for k in ("stemsMgrWhy_audio_unreadable", "stemsMgrBlock_audio_missing", "stemsMgrBlock_drive_unverified"):
            with self.subTest(key=k):
                PageKeys().check_key(t, k)
        codes, _ = PageKeys().server_codes()
        self.assertIn("audio_unreadable", codes)


@unittest.skipUnless(NODE, "node not installed")
class InstantStemsRow(unittest.TestCase):
    """The Instant Stems switch (#197): on, off, and the refusal without an external computer."""

    def test_row_is_under_stems_processing_and_hidden_without_remote_stems(self):
        src = page_source()
        row = src.index('id="instantStemsRow"')
        self.assertLess(src.index('id="stemsTarget"'), row)
        self.assertLess(row, src.index('data-seg="lang"'))
        self.assertIn("$('instantStemsRow').hidden=caps.remoteStems===false;", src)
        self.assertNotIn('id="instantStems" checked', src)  # off unless the owner turns it on

    def test_on_off_and_refusal(self):
        r = run_node(r"""
const calls=[];const state={enabled:false,externalComputeOnline:true};let refuse=false;
api=async(p,o)=>{calls.push([p,o?o.method:'GET',o?o.body:'']);if(p==='stems/live/config'){if(refuse)throw Error('external_compute_required');state.enabled=JSON.parse(o.body).enabled;return {ok:true}}return state};
$('instantStems').checked=true;await setInstantStems(true);
const on=[$('instantStems').checked,$('instantStemsHint').hidden];
$('instantStems').checked=false;await setInstantStems(false);
const off=[$('instantStems').checked,state.enabled];
refuse=true;state.externalComputeOnline=false;$('instantStems').checked=true;await setInstantStems(true);
const refused=[$('instantStems').checked,$('instantStemsHint').hidden,state.enabled];
let other=null;api=async()=>{throw Error('settings_unavailable')};$('instantStems').checked=true;
try{await setInstantStems(true)}catch(e){other=e.message}
console.log(JSON.stringify({calls,on,off,refused,other,box:$('instantStems').checked}));
""", extra_funcs=("showInstantStems", "setInstantStems"))
        self.assertEqual(r["calls"][0], ["stems/live/config", "POST", '{"enabled":true}'])
        self.assertEqual(r["calls"][1][0], "stems/live/status")
        self.assertEqual(r["calls"][2], ["stems/live/config", "POST", '{"enabled":false}'])
        self.assertEqual(r["on"], [True, True])
        self.assertEqual(r["off"], [False, False])
        # refused: the box goes back, the hint shows, nothing was switched on, and no error banner
        self.assertEqual(r["refused"], [False, False, False])
        # any other failure also puts the box back and reaches the page's notice
        self.assertEqual(r["other"], "settings_unavailable")
        self.assertFalse(r["box"])

    def test_single_subtitle_visible_across_states(self):
        r = run_node(r"""
$('instantStemsSub').hidden=false;
$('instantStemsHint').hidden=true;
let mode='offline';
api=async(p)=>{
  if(p==='stems/live/config')throw Error('external_compute_required');
  if(mode==='err')throw Error('boom');
  if(mode==='offline')return{enabled:false,externalComputeOnline:false};
  if(mode==='ready')return{enabled:false,externalComputeOnline:true,backend:'htdemucs',endpoint:'http://lan:17890'};
  return{enabled:true,externalComputeOnline:true,backend:'htdemucs',endpoint:'http://lan:17890',decks:{1:{active:true,readyRanges:[[0,1]]}}};
};
const snap=()=>({subHidden:!!$('instantStemsSub').hidden,hintHidden:!!$('instantStemsHint').hidden});
await showInstantStems();const offline=snap();
mode='ready';await showInstantStems();const ready=snap();
mode='active';await showInstantStems();const active=snap();
mode='offline';$('instantStems').checked=true;await setInstantStems(true);const refused=snap();
mode='err';await showInstantStems();const err=snap();
console.log(JSON.stringify({offline,ready,active,refused,err}));
""", extra_funcs=("showInstantStems", "setInstantStems"))
        # Offline and 409 refusal show #instantStemsHint and hide #instantStemsSub (never both).
        self.assertEqual(r["offline"], {"subHidden": True, "hintHidden": False}, r)
        self.assertEqual(r["refused"], {"subHidden": True, "hintHidden": False}, r)
        # Online (ready/active) and status errors show #instantStemsSub and hide #instantStemsHint.
        self.assertEqual(r["ready"], {"subHidden": False, "hintHidden": True}, r)
        self.assertEqual(r["active"], {"subHidden": False, "hintHidden": True}, r)
        self.assertEqual(r["err"], {"subHidden": False, "hintHidden": True}, r)


if __name__ == "__main__":
    unittest.main()
