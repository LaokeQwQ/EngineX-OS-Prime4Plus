package webui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the same JS as EmbeddedMain; do not reimplement marker matching
// or the deck sampler in the fixture.
func TestPerformanceMixQML(t *testing.T) {
	qml, err := os.ReadFile(filepath.Join("..", "..", "tools", "ui-mod", "performance_mix.qml"))
	if err != nil {
		t.Fatal(err)
	}
	_, after, found := strings.Cut(string(qml), "// BEGIN mix functions")
	js, _, end := strings.Cut(after, "// END mix functions")
	if !found || !end {
		t.Fatal("missing performance mix functions")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script := js + `
const assert=require("assert").strict
const Planck={recordingViewController:{state:1}}, RecordingViewStateController={Recording:1}
const sends=[]
let tick=100000
Date.now=()=>tick
class XMLHttpRequest {
    open(method,path,async) {
        assert.equal(method,"POST")
        assert.equal(path,"http://127.0.0.1:8080/v1/enginex/performance/mix/feed")
        assert(async)
    }
    setRequestHeader(k,v) {assert.equal(v,"application/json")}
    send(json) {this.data=JSON.parse(json);sends.push(this)}
    abort() {this.aborted=true}
    finish(data) {this.readyState=4;this.status=200;this.responseText=JSON.stringify(data);this.onreadystatechange()}
}
const deck={
    loaded:{state:true},loading:{state:false},play:{state:true},rate:{value:48000},
    original:{unnormalized:120},current:{unnormalized:121},analyzed:{state:true},
    uri:{string:"file:///private/x.wav?databaseUuid=db-a&trackId=131"},net:{string:"net://ab12/(Unknown)/x.wav"},
    touch:{},platterTouch:{},loop:{},slip:{state:true},stemmed:{state:true},title:{string:"Title [120 BPM]"},trackName:{},artist:{string:"Artist"},
    currentKey:{string:"9B"},keyOffset:{unnormalized:4},position:{unnormalized:480000},length:{unnormalized:960000},shown:{string:"0.83%"}
}
let fader=0.5, cue=false, hasParts=true
const root={
    scGigName,scGigBase,scGigMark,scGigUpdate,scMixLabel,scMixTrackId,scMixStreamId,scMixSample,scMixTick,
    scGigIndex:{},scGigRevision:0,scMixMemory:true,scGigMemory:true,scVocalRadar:true,scHasMixer:true,
    scRemoteLocal:d=>d===4,scShadowHeldBy:()=>false,scShadowProperties:()=>deck,
    scPlainTitle:s=>s.replace(" [120 BPM]",""),scHintAudible:(on,l)=>on&&l>0.02,
    scStemsFxOutProp:()=>({value:1/16}),scRecSeconds:()=>89.5,
    scTr:p=>{
        if(p.endsWith("/SongLoaded")) return deck.loaded
        if(p.endsWith("/SongLoading")) return deck.loading
        if(p.endsWith("/PostCrossfadeLevel")) return fader===null?null:{value:fader}
        if(p.endsWith("/RecordTime")) return {string:"01:29"}
        if(p.includes("/Stems/")) return hasParts?{state:!p.endsWith("/VocalBackgroundActive")}:null
        if(p.endsWith("/EngineXStemRollHeld4")) return {value:(8+64*2)/4096}
        if(p.endsWith("/CueAction")) return {value:cue?1:0}
        return null
    }
}
scMixTick()
tick+=500;scMixTick()
assert.equal(sends.length,1)
const first=sends[0].data
assert.equal(first.decks.length,1)
assert.equal(first.recordingMs,89500)
const d=first.decks[0]
assert.equal(d.deck,4);assert.equal(d.title,"Title");assert.equal(d.artist,"Artist")
assert.equal(d.uuid,"db-a");assert.equal(d.trackId,131);assert.equal(d.currentBpm,121)
assert.equal(d.positionMs,10000);assert.equal(d.durationMs,20000);assert.equal(d.net,deck.net.string)
assert.equal(d.slip,true);assert.equal(d.roll,"V1/8 D1/2");assert.equal(d.fx,"Echo 1");assert.equal(d.parts,14)
assert.equal(d.audible,true);assert.equal(d.keyOffset,4);assert(!JSON.stringify(first).includes("/private/"))
assert.equal(d.fileStems,true)
assert(!d.unanalyzed && !d.vocalMuted)
{
    const saved=root.scTr
    deck.analyzed.state=false
    deck.metaBpm={string:"96,5"}
    root.scTr=p=>p.endsWith("/MelodyState")?null:saved(p)
    const partial=scMixSample(4)
    assert.equal(partial.bpm,96.5);assert.equal(partial.currentBpm,0)
    assert.equal(partial.unanalyzed,true);assert.equal(partial.vocalMuted,true)
    assert(!("parts" in partial))
    deck.analyzed.state=true
    root.scTr=saved
}
assert(!("streamId" in d))
{
    const saved={uri:deck.uri.string,net:deck.net.string,tr:root.scTr}
    const db="11111111-aaaa-2222-bbbb-333333333333"
    root.scTr=p=>p.endsWith("/TrackId")?{string:"281474976710663"}:saved.tr(p)
    deck.uri.string="file:///private/x.wav?databaseUuid="+db+"&trackId=7%20"+db.toUpperCase()+"&uri=#"
    const local=scMixSample(4)
    assert.equal(local.trackId,7);assert.equal(local.uuid,db)
    assert.equal(scMixTrackId(4,""),7)
    deck.uri.string="file:///x?databaseUuid="+db+"&trackId=7%20db-b&uri=#"
    const mismatch=scMixSample(4)
    assert.equal(mismatch.trackId,0);assert(!mismatch.net&&!mismatch.uuid)
    for(const uri of ["streaming://TIDAL/Track/7?token=no","streaming://Beatport/Track/7",
        "streaming://TIDAL/Track/9007199254740993","streaming://TIDAL/Track/0"]) {
        deck.uri.string=uri
        const foreign=scMixSample(4)
        assert(!foreign.streamId && !foreign.net && !foreign.uuid)
        assert(!JSON.stringify(foreign).includes("streaming://"))
    }
    deck.uri.string="streaming://TIDAL/Track/24577"
    const stream=scMixSample(4)
    assert.equal(stream.trackId,0);assert.equal(stream.streamId,24577);assert(!stream.net&&!stream.uuid)
    assert(!JSON.stringify(stream).includes("streaming://"))
    assert.equal(scMixStreamId("",deck.uri.string),24577)
    deck.uri.string=saved.uri;deck.net.string=saved.net;root.scTr=saved.tr
}
sends[0].finish({rev:7,names:[["One (Radio Edit)","Artist"],["René","Another"]]})
assert.equal(scGigMark("ONE (Radio Edit) [120 BPM]"," artist "),1)
assert.equal(scGigMark("One - Original Mix","Artist"),2)
assert.equal(scGigMark("Rene\u0301","Another"),1)
assert.equal(scGigMark("Different","Artist"),3)
assert.equal(scGigMark("One","Other"),0)
assert.equal(scGigMark("","Artist"),0)
const longTitle="歌".repeat(54), longName="演".repeat(38)
assert.equal(scMixLabel(longTitle,160),"歌".repeat(53))
assert.equal(scMixLabel("abc🎧",6),"abc")
assert.equal(scMixLabel("abc🎧",7),"abc🎧")
scGigUpdate({rev:8,names:[["歌".repeat(53),"演".repeat(37)]]})
assert.equal(scGigMark(longTitle,longName),1)
root.scGigMemory=false;root.scMixMemory=false;Planck.recordingViewController.state=2
deck.uri.string=deck.net.string="https://local/private?token=secret";fader=null;cue=true;hasParts=false
tick+=500;scMixTick()
const second=sends[1].data
assert(!second.mix && !second.gig && !second.recordingMs)
assert.equal(second.decks[0].audible,false);assert.equal(second.decks[0].cue,true)
assert(!("parts" in second.decks[0]));assert(!JSON.stringify(second).includes("secret"))
assert.equal(scGigMark("One (Radio Edit)","Artist"),0)
tick+=3001;scMixTick();assert.equal(sends.length,3);assert(sends[1].aborted)
sends[1].finish({rev:9,names:[["One","Artist"]]});assert.equal(root.scGigRevision,0)
sends[2].finish({rev:0})
root.scGigMemory=true;scGigUpdate({rev:10,names:[]})
assert.equal(scGigMark("One","Artist"),0)
`
	cmd := exec.Command(node, "-")
	cmd.Stdin = strings.NewReader(script)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mix QML: %v\n%s", err, output)
	}
}
