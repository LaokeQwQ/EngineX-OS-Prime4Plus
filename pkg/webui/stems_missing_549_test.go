package webui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// #549: songs without Stems are listed, and get their first ones.

type noneRow struct {
	Drive, Title, Artist, Filename, Token, BlockedReason, TrackPath string
	LibraryUUID                                                     string `json:"libraryUuid"`
	TrackID                                                         int64  `json:"trackId"`
	Renderable, NoStems                                             bool
}
type noneList struct {
	Files          []noneRow
	Total, Limit   int
	Drives, Unread []string
}

// newNoneRig has, beside the three songs with Stems, more songs on the drive USB_DJ.
func newNoneRig(t *testing.T) *oldRig {
	g := newOldRig(t)
	g.exec(`ALTER TABLE Track ADD COLUMN streamingSource TEXT`, `ALTER TABLE Track ADD COLUMN uri TEXT`,
		fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid, streamingSource, uri) VALUES
		(4, '../Music/Four.wav', 'Four.wav', 'Four', 'b', '', 4, '%[1]s', '', ''),
		(5, '../Music/Five.wav', 'Five.wav', 'Five', 'A', 'Köln', 501, '%[2]s', NULL, NULL),
		(6, '../Music/Six.wav', 'Six.wav', 'Six', 'C', '', NULL, NULL, NULL, NULL),
		(7, 'x', 'x', 'Streamed', 'D', '', 7, '%[1]s', 'TIDAL', ''),
		(8, 'y', 'y', 'Streamed too', 'D', '', 8, '%[1]s', '', 'streaming://TIDAL/Track/8'),
		(9, '../Music/Nine.wav', 'Nine.wav', 'Nine', 'E', '', 9, '%[1]s', '', ''),
		(10, '../Music/Ten.wav', 'Ten.wav', 'Ten', 'F', '', 502, '%[2]s', '', '')`, smUSBUUID, smDesktop))
	smEnsureAudio(t, g.lib)
	if err := os.Remove(filepath.Join(g.media, "USB_DJ", "Music", "Nine.wav")); err != nil {
		t.Fatal(err)
	}
	if os.MkdirAll(g.ours, 0o755) != nil || os.WriteFile(filepath.Join(g.ours, "502 "+smDesktop+".stems"), []byte("ours"), 0o644) != nil {
		t.Fatal("setup")
	}
	return g
}

func (g *oldRig) exec(q ...string) {
	g.t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(g.lib, "Database2", "m.db"))
	if err != nil {
		g.t.Fatal(err)
	}
	defer db.Close()
	for _, s := range q {
		if _, err := db.Exec(s); err != nil {
			g.t.Fatal(err)
		}
	}
}

func (g *oldRig) none(query string) noneList {
	g.t.Helper()
	w := g.do(smReq("GET", "/api/stems/missing"+query, "", ""))
	var l noneList
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &l) != nil {
		g.t.Fatalf("missing%s = %d %s", query, w.Code, w.Body.String())
	}
	return l
}

func (l noneList) String() string {
	var out []string
	for _, f := range l.Files {
		out = append(out, strings.TrimSpace(fmt.Sprintf("%d %s %s", f.TrackID, f.Title, f.BlockedReason)))
	}
	return strings.Join(out, ", ")
}

// firsts asks for first Stems with the tokens of the list as given, and answers what was refused.
func (g *oldRig) firsts(l noneList, ids ...int64) []string {
	g.t.Helper()
	items, why := []string{}, []string{}
	for _, id := range ids {
		tok := ""
		for _, f := range l.Files {
			if f.TrackID == id {
				tok = f.Token
			}
		}
		items = append(items, fmt.Sprintf(`{"libraryUuid":%q,"trackId":%d,"token":%q}`, smUSBUUID, id, tok))
	}
	w := g.do(smReq("POST", "/api/stems/requests", `{"action":"render","items":[`+strings.Join(items, ",")+`]}`, ""))
	var r struct{ Rejected []struct{ Reason string } }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil {
		g.t.Fatalf("render = %d %s", w.Code, w.Body.String())
	}
	for _, x := range r.Rejected {
		why = append(why, x.Reason)
	}
	return why
}

func (g *oldRig) ends() string {
	g.t.Helper()
	var out []string
	for _, q := range g.statusList(g.t) {
		out = append(out, strings.TrimSpace(fmt.Sprintf("%d %s %s", q.TrackID, q.Status, q.Reason)))
	}
	return strings.Join(out, ", ")
}

func same(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s:\n got %s\nwant %s", what, got, want)
	}
}

func TestSongsWithoutStems_549(t *testing.T) {
	g := newNoneRig(t)
	l := g.none("")
	same(t, "the list", l.String(), "5 Five, 4 Four, 6 Six, 9 Nine audio_missing")
	if l.Total != 4 || !slices.Equal(l.Drives, []string{"SD_DJ", "USB_DJ"}) || len(l.Unread) != 0 {
		t.Fatalf("%+v", l)
	}
	for _, f := range l.Files {
		if !f.NoStems || f.Renderable != (f.Token != "") || f.Renderable == (f.TrackID == 9) || f.Drive != "USB_DJ" || f.LibraryUUID != smUSBUUID {
			t.Fatalf("%+v", f)
		}
	}
	// The name Engine will give the Stems: the origin's for a song exported by the computer.
	same(t, "names", l.Files[0].Filename+"|"+l.Files[1].Filename+"|"+l.Files[2].Filename, "501 "+smDesktop+".stems|4 "+smUSBUUID+".stems|6 "+smUSBUUID+".stems")
	same(t, "path", l.Files[0].TrackPath, "Music/Five.wav")
	same(t, "search", g.none("?q="+url.QueryEscape("KÖLN")).String(), "5 Five")
	same(t, "search by path", g.none("?q=music%2Fsix").String(), "6 Six")
	same(t, "the other drive", g.none("?drive=SD_DJ").String(), "")
	// Stems in either folder, under either name, take the song off the list; so do old ones that wait for new ones. macOS's own files and
	// a file that is still being written do not.
	put := func(dir, name string) {
		if os.MkdirAll(dir, 0o755) != nil || os.WriteFile(filepath.Join(dir, name), nil, 0o644) != nil {
			t.Fatal("setup")
		}
	}
	put(g.usb, "._501 "+smDesktop+".stems")
	put(g.usb, "501 "+smDesktop+".stems_temp")
	same(t, "no Stems yet", g.none("").String(), "5 Five, 4 Four, 6 Six, 9 Nine audio_missing")
	put(g.usb, "501 "+strings.ToUpper(smDesktop)+".stems")
	put(g.ours, "4 "+smUSBUUID+".stems")
	put(filepath.Join(g.lib, filepath.FromSlash(stemsOldDir)), "6 "+smUSBUUID+".stems"+stemsOldOurs)
	same(t, "Stems meanwhile", g.none("").String(), "9 Nine audio_missing")
	// A file in the place of our folders is no folder: Engine's own Stems still count.
	if os.RemoveAll(filepath.Join(g.lib, ".enginex")) != nil || os.WriteFile(filepath.Join(g.lib, ".enginex"), []byte("x"), 0o644) != nil {
		t.Fatal("setup")
	}
	if l := g.none(""); l.String() != "4 Four, 6 Six, 9 Nine audio_missing, 10 Ten" || len(l.Unread) != 0 {
		t.Fatalf("a file in the place of our folder: %s, unread %v", l, l.Unread)
	}
}

func TestSongsWithoutStemsReadOnlyTwinAndUnreadable_549(t *testing.T) {
	g := newNoneRig(t)
	g.s.stemsMgr.readOnly = func(string) bool { return true }
	same(t, "read-only", g.none("").String(), "5 Five read_only, 4 Four read_only, 6 Six read_only, 9 Nine read_only")
	g.s.stemsMgr.readOnly = nil
	if err := os.WriteFile(filepath.Join(g.media, "SD_DJ", "Engine Library", "Database2", "m.db"), []byte("not a database, not at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	if l := g.none(""); l.Total != 4 || !slices.Equal(l.Unread, []string{"SD_DJ"}) {
		t.Fatalf("an unreadable library is not said, or takes the others with it: %+v", l)
	}
	smDrive(t, g.media, "COPY", smUSBUUID, `INSERT INTO Track(id, path, title) VALUES(4, '../Music/F.wav', 'Copy')`)
	same(t, "the same library twice", g.none("?drive=COPY").String(), "4 Copy twin_library")
	if why := g.firsts(g.none(""), 4); len(why) != 1 {
		t.Fatalf("a song of a library that is there twice was taken: %v", why)
	}
}

// A big library: a part is sent, all are counted.
func TestSongsWithoutStemsOfABigLibrary_549(t *testing.T) {
	g := newOldRig(t)
	const n = 20000
	g.exec(fmt.Sprintf(`WITH RECURSIVE c(i) AS (SELECT 100 UNION ALL SELECT i+1 FROM c WHERE i < %d)
		INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid)
		SELECT i, '../Music/One.flac', 'One.flac', printf('Song %%05d', %d - i), 'Artist', 'Album', i, '%s' FROM c`, n+99, n+99, smUSBUUID))
	from := time.Now()
	w := g.do(smReq("GET", "/api/stems/missing", "", ""))
	t.Logf("%d songs: %v, %d bytes", n, time.Since(from), w.Body.Len())
	l := g.none("")
	if l.Total != n || len(l.Files) != l.Limit || l.Files[0].Title != "Song 00000" || l.Files[1].Title != "Song 00001" {
		t.Fatalf("total %d, %d of %d sent, first %+v", l.Total, len(l.Files), l.Limit, l.Files[0])
	}
	if l := g.none("?q=song+1999"); l.Total != 10 || len(l.Files) != 10 {
		t.Fatalf("search: %d, %d sent", l.Total, len(l.Files))
	}
}

func TestFirstStems_549(t *testing.T) {
	g := newNoneRig(t)
	l := g.none("")
	if why := g.firsts(l, 9, 4, 5, 6, 1); !slices.Equal(why, []string{stemsWhyNotIdentified, stemsWhyHasStems}) {
		t.Fatalf("refused: %v", why)
	}
	if why := g.firsts(l, 4); !slices.Equal(why, []string{"already_queued"}) {
		t.Fatalf("twice: %v", why)
	}
	if q := g.next("?left=2"); q != nil {
		t.Fatalf("handed over while Engine has two to do: %+v", q)
	}
	w := g.do(smReq("GET", "/v1/enginex/stems/requests/next?left=0", "", ""))
	var a, b struct{ Request smPinned }
	if json.Unmarshal(w.Body.Bytes(), &a) != nil || a.Request.Action != "render" || a.Request.TrackID != 4 || a.Request.OriginUUID != "" || a.Request.Pin == nil {
		t.Fatalf("first = %s", w.Body.String())
	}
	if _, err := os.Stat(stemsAgainPath); err == nil {
		t.Fatal("a song without Stems has none to keep")
	}
	verify := func(id string) string {
		w := g.do(smReq("POST", "/v1/enginex/stems/requests/verify", fmt.Sprintf(`{"id":%q}`, id), ""))
		return strings.TrimSpace(w.Body.String())
	}
	same(t, "the last look", verify(a.Request.ID), `{"ok":true}`)
	g.report(&smQueued{ID: a.Request.ID}, "done", "render_queued")
	if w := g.do(smReq("GET", "/api/stems/requests", "", "")); strings.Count(w.Body.String(), `"making":true`) != 1 {
		t.Fatalf("the page does not learn that one is on its way: %s", w.Body.String())
	}
	w = g.do(smReq("GET", "/v1/enginex/stems/requests/next?left=1", "", ""))
	if json.Unmarshal(w.Body.Bytes(), &b) != nil || b.Request.TrackID != 5 || b.Request.OriginTrackID != 501 || b.Request.OriginUUID != smDesktop {
		t.Fatalf("a song from the computer without its origin: %s", w.Body.String())
	}
	g.report(&smQueued{ID: b.Request.ID}, "done", "render_queued")
	g.made("4 " + smUSBUUID + ".stems")
	c := g.next("?left=1") // Engine is through with the first, at the second
	same(t, "one is there", g.ends(), "4 done made, 5 done render_queued, 6 running")
	g.made("6 " + smUSBUUID + ".stems") // somebody tapped Stems at the unit meanwhile
	if v := verify(c.ID); !strings.Contains(v, stemsWhyHasStems) {
		t.Fatalf("the last look does not see them: %s", v)
	}
	g.report(c, "failed", "changed")
	g.next("?left=0")
	same(t, "the second never came", g.ends(), "4 done made, 5 failed none_made, 6 failed changed")
	same(t, "and is still listed", g.none("").String(), "5 Five, 9 Nine audio_missing")
	if len(g.s.stemsMgr.waiting) != 0 {
		t.Fatalf("still waiting: %+v", g.s.stemsMgr.waiting)
	}
}

// What changes between the choice and the turn.
func TestFirstStemsWhatChanges_549(t *testing.T) {
	g := newNoneRig(t)
	l := g.none("")
	g.firsts(l, 4, 5, 6)
	g.made("4 " + smUSBUUID + ".stems")
	if err := os.WriteFile(filepath.Join(g.media, "USB_DJ", "Music", "Five.wav"), []byte("another song"), 0o644); err != nil {
		t.Fatal(err)
	}
	if q := g.next("?left=0"); q == nil || q.TrackID != 6 {
		t.Fatalf("next = %+v", q)
	}
	same(t, "ends", g.ends(), "4 done has_stems, 5 failed changed, 6 running")
	if why := g.firsts(l, 5); !slices.Equal(why, []string{stemsWhyChanged}) {
		t.Fatalf("an old row: %v", why)
	}
	// Engine writes in the library: the song waits for the next poll instead of failing.
	g = newNoneRig(t)
	g.firsts(g.none(""), 4)
	db, away := filepath.Join(g.lib, "Database2", "m.db"), filepath.Join(g.lib, "Database2", "away")
	if os.Rename(db, away) != nil || os.WriteFile(db, []byte("cannot be read just now, not at all"), 0o644) != nil {
		t.Fatal("setup")
	}
	if q := g.next("?left=0"); q != nil {
		t.Fatalf("handed over unread: %+v", q)
	}
	same(t, "waits", g.ends(), "4 pending")
	if os.Rename(away, db) != nil {
		t.Fatal("setup")
	}
	q := g.next("?left=0")
	if q == nil || q.TrackID != 4 {
		t.Fatalf("next = %+v", q)
	}
	g.report(q, "failed", "not_taken")
	g.next("?left=0")
	same(t, "the deck does not take it", g.ends(), "4 failed not_taken")
	// A read-only drive, and a drive that went away while its song was on its way.
	g = newNoneRig(t)
	g.firsts(g.none(""), 4, 5)
	q = g.next("?left=0")
	g.report(q, "done", "render_queued")
	g.s.stemsMgr.readOnly = func(string) bool { return true }
	g.next("?left=1")
	same(t, "read-only", g.ends(), "4 done render_queued, 5 failed read_only")
	if os.Rename(g.lib, g.lib+"-away") != nil {
		t.Fatal("setup")
	}
	g.next("?left=0")
	same(t, "gone", g.ends(), "4 failed drive_gone, 5 failed read_only")
}

// Two songs of one origin share the Stems: the second one waits for the first, and then has them.
func TestFirstStemsOfOneOrigin_549(t *testing.T) {
	g := newNoneRig(t)
	g.exec(fmt.Sprintf(`INSERT INTO Track(id, path, title, originTrackId, originDatabaseUuid) VALUES(11, '../Music/Five.wav', 'Five again', 501, '%s')`, smDesktop))
	g.firsts(g.none(""), 5, 11)
	q := g.next("?left=0")
	g.report(q, "done", "render_queued")
	if q := g.next("?left=1"); q != nil {
		t.Fatalf("the same Stems twice: %+v", q)
	}
	g.made("501 " + smDesktop + ".stems")
	g.next("?left=0")
	g.next("?left=0")
	same(t, "ends", g.ends(), "5 done made, 11 done has_stems")
}

// The page: asked for when chosen, honest numbers, one button, and the unit is asked again only when it held something back.
func TestConsoleSongsWithoutStems_549(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"None", "NoneN", "NoneMost", "NoneEmpty", "NoneLook", "NoneUnread", "NoneHint", "None_audio_missing", "None_read_only", "Make", "ConfirmMake", "ReqMake",
		"Why_render_queued", "Why_made", "Why_none_made", "Why_not_taken", "Why_has_stems"} {
		line := regexp.MustCompile(`(?m)^stemsMgr` + key + `:\[(.*)\],$`).FindSubmatch(page)
		if line == nil || len(regexp.MustCompile(`'(?:[^'\\]|\\.)+'`).FindAll(line[1], -1)) != 4 {
			t.Errorf("%s: %s", key, line)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	var code strings.Builder
	for _, name := range []string{"stemKey", "stemItem", "stemRowOk", "stemLeftover", "stemRowPick", "stemsNoneOn", "stemsNoneAll", "stemsNoneFits", "loadStemsNone", "stemsWaits", "stemsLook", "stemsLookPoll", "stemsLookSay", "stemsFilter", "filteredStems",
		"selectedStemRows", "syncStemsButtons", "fillStemsFilter", "renderStemsFiles", "loadStemsFiles", "stemsAll", "stemsRequest"} {
		line := regexp.MustCompile(`(?ms)^(?:async )?function ` + name + `\(.*?^(?:async function|function|//|let |\$\()`).Find(page)
		if line == nil {
			t.Fatalf("the page has no %s", name)
		}
		code.Write(line[:strings.LastIndex(string(line), "\n")+1])
	}
	script := `const T={stemsMgrNone_audio_missing:1,stemsMgrBlock_audio_missing:1},t=(k,...a)=>k+(a.length?'('+a.join(',')+')':''),fmtBytes=n=>n+'B',stemsEngineText=f=>f.engine,lang='en';let stemsFilesSent=0,stemsFilesApplied=0,lastStemsData=null,lastUI=null,stemsHadLive=false,stemsLost=0;
let stemsLooks=0,stemsLookAt=null,stemsLookErr='',stemsLookTimer=0;const srvText=x=>x;const stemsAcked=new Map(),stemsWhy=x=>x,stemsSelected=new Set();let stemsNone=null,stemsNoneSent=0,stemsNoneApplied=0;let said='';const notice=m=>{said=m},showStemsRequests=async()=>{};
class El{constructor(){this.children=[];this.value='';this.textContent=''}append(...c){this.children.push(...c)}replaceChildren(...c){this.children=c}get options(){return this.children}}
const els={},$=id=>els[id]||(els[id]=new El()),document={createElement:()=>new El()};const asked=[];let confirm=async(m,b)=>{asked.push(m+' ['+b+']');return true};let busy=null;const action=f=>busy=f();
const song=(id,more)=>({drive:'STICK',trackId:id,token:'t'+id,libraryUuid:'L',renderable:true,noStems:true,title:'song '+id,artist:'',album:'',trackPath:'Music/'+id,filename:id+' L.stems',engine:'',engineLabel:'',sizeBytes:0,...more});
const songs=Array.from({length:7},(_,i)=>song(i+1));songs[6]=song(7,{renderable:false,blockedReason:'audio_missing',token:'',drive:'CARD'});let most=9;const log=[];
const api=async(p,o)=>{log.push(p+(o?' '+o.body:''));if(o)return{queued:[],rejected:[]};if(p==='stems/files')return{files:[song(20,{engine:'hpss',sizeBytes:5})],drives:['STICK','CARD'],engines:['hpss']};const u=new URLSearchParams(p.split('?')[1]),hit=songs.filter(f=>f.title.includes(u.get('q'))&&(!u.get('drive')||f.drive===u.get('drive')));return{files:hit.slice(0,most),total:hit.length,drives:[],unread:most===8?['CARD']:[]}};
` + code.String() + `
const out=[],say=(...x)=>out.push(x.join(' ')),line=()=>[$('stemsMgrState').textContent.trim(),$('stemsRows').children.length,log.length,$('stemsRecalcSelBtn').textContent,$('stemsDelSelBtn').hidden].join(' | ');
(async()=>{await loadStemsFiles();say('files:',line());
$('stemsSearch').value='song 3';stemsFilter();say('not found:',$('stemsRows').children[0].textContent);$('stemsSearch').value='';
$('stemsEngineFilter').value='none';stemsFilter();say('looking:',$('stemsMgrState').textContent.trim());await busy;say('chosen:',line());
$('stemsSearch').value='song 3';stemsFilter();say('searched here:',line());$('stemsSearch').value='';$('stemsDriveFilter').value='CARD';stemsFilter();say('one drive:',line());$('stemsDriveFilter').value='';
for(const f of songs)stemsSelected.add(stemKey(f));stemsFilter();say('checked:',$('stemsN').textContent,$('stemsAll').checked);
const row=$('stemsRows').children[0].children[1];say('row:',row.children.map(c=>c.textContent||c.children.map(x=>x.textContent).join('/')).join(' | '));
const gone=$('stemsRows').children[6];say('missing:',gone.className,gone.children[0].disabled,gone.children[1].children[0].children.at(-1).textContent);
await stemsRequest('render',selectedStemRows());say('asked:',asked.join());const post=JSON.parse(log.at(-1).replace('stems/requests ',''));say('sent:',post.action,post.items.length,said);
most=3;await loadStemsNone();say('part:',line());$('stemsSearch').value='song 6';stemsFilter();await busy;say('asked the unit:',log.at(-1),line());
$('stemsSearch').value='nobody';most=8;stemsNone=null;stemsFilter();await busy;say('unread:',$('stemsMgrState').textContent.trim());
most=9;stemsNone=null;songs.length=0;$('stemsSearch').value='';stemsFilter();await busy;say('none left:',$('stemsRows').children[0].textContent);
$('stemsEngineFilter').value='';stemsFilter();say('back:',line());
process.stdout.write(out.join('\n'))})().catch(e=>{console.log(e.stack);process.exit(1)})`
	got, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	same(t, "the page", string(got), `files: stemsMgrSummary(1,5B) | 1 | 1 | stemsMgrRecalcSel | false
not found: nNothing stemsMgrNoneHint
looking: stemsMgrNoneLook
chosen: stemsMgrNoneN(7,7) | 7 | 2 | stemsMgrMake | true
searched here: stemsMgrNoneN(1,7) | 1 | 2 | stemsMgrMake | true
one drive: stemsMgrNoneN(1,7) | 1 | 2 | stemsMgrMake | true
checked: stemsMgrChecked(6) true
row: song 1/STICK | Music/1 | stemsMgrMake
missing: row st no true stemsMgrNone_audio_missing
asked: stemsMgrConfirmMake(6) [stemsMgrMake]
sent: render 6 stemsMgrQueued(0,0)
part: stemsMgrNoneMost(3,7) | 3 | 4 | stemsMgrMake | true
asked the unit: stems/missing?drive=&q=song%206 stemsMgrNoneN(1,1) | 1 | 5 | stemsMgrMake | true
unread: stemsMgrNoneN(0,0) stemsMgrNoneUnread(CARD)
none left: stemsMgrNoneEmpty
back: stemsMgrSummary(1,5B) | 1 | 7 | stemsMgrRecalcSel | false`)
}
