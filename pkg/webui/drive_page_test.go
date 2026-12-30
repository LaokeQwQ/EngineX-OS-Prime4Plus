package webui

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// #606: run the actual buttons, with a refresh or a form change at the await.
func TestDriveMountPage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("needs node")
	}
	page, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	var code strings.Builder
	for _, line := range strings.Split(string(page), "\n") {
		for _, prefix := range []string{"const kinds=", "function renderQueue(", "const runTraktor=", "function dropOne(", "async function dropFiles(", "let relPlan=", "function relRender(", "async function analyzeLibrary(", "const SRV_ERR=", "function srvText(",
			"let folderDrive=", "const folderQuery=", "async function useFolder(",
			"$('dropFiles').on", "$('dropZone').on", "$('relApply').on", "$('relScan').on", "$('rbWbBtn').on", "$('tkPreview').on", "$('analyzeBtn').on", "$('analyzePlaylistBtn').on"} {
			if strings.HasPrefix(line, prefix) {
				code.WriteString(line + "\n")
				break
			}
		}
	}
	const setup = `
const assert=require('node:assert/strict')
class Element {
 constructor(){this.children=[];this.value='';this.classList={remove(){}}}
 append(...kids){this.children.push(...kids)}
 replaceChildren(...kids){this.children=kids}
 setAttribute(){}
 click(){this.onclick?.()}
}
const elements={},$=id=>elements[id]??=new Element(),document={createElement:()=>new Element()}
const a={name:'USB #1',mount:'u901',kind:'usb',path:'/media/USB #1',free:2**31,queued:{total:1}},b={...a,mount:'u902'}
let lastDrives=[a],answer=()=>{},afterFile=()=>{},request,task,preview=[a]
const notices=[]
const t=(k,...args)=>[k,...args].join(' '),T={},notice=m=>notices.push(m),showDrives=async()=>{},showTraktor=()=>{}
const sent=[],confirm=async()=>{answer();return true},action=f=>task=f(),closeSheet=()=>{}
const post=async(url,body)=>{
 if(body?.dryRun)return {dryRun:true,drives:preview.map(d=>({...d,missing:1,moves:[{oldPath:'old',newPath:'new'}]}))}
 sent.push({url,body});return {discarded:1}
}
const api=async(url,o)=>o?post(url,JSON.parse(o.body)):{state:'done'}
const FormData=class{append(k,f){this.file=f}}
const XMLHttpRequest=class{
 upload={}
 open(method,url){this.url=url}
 send(form){sent.push({url:this.url,file:form.file.name});this.status=200;this.responseText='{"saved":["a"],"imported":0}';afterFile(this);this.onload()}
}
const files=['a.mp3','b.mp3','c.mp3'].map(name=>({name,size:42}))
for(const k of ['dropDrive','tkDrive','rbWbDrive'])$(k).value=a.name
$('dropPlaylist').value='Friday & Friends'
$('tkOn').checked=$('tkOverwrite').checked=true
$('tkFolder').value=$('tkFolder').picked='Friday #1 '
$('analyzePath').value=a.path+'/Music'
$('analyzePlaylist').value='Set'
const query=i=>new URL(sent[i].url,'http://local/').searchParams
function check(i=0){assert.equal(query(i).get('drive'),a.name);assert.equal(query(i).get('mount'),a.mount)}
function swap(){lastDrives=[b]}
`
	tests := map[string]string{
		"discard":                          `renderQueue();await $('queueRows').children[0].children[1].onclick();check()`,
		"discard changed":                  `renderQueue();answer=swap;await $('queueRows').children[0].children[1].onclick();assert.equal(sent.length,0)`,
		"writeback":                        `await $('rbWbBtn').onclick();check()`,
		"scan":                             `await $('relScan').onclick();answer=()=>{lastDrives=[a,{name:'LATE',mount:'u903'}]};await $('relApply').onclick();assert.deepEqual(sent[0].body,{dryRun:false,drives:[{name:a.name,mount:a.mount}]})`,
		"rescan":                           `await $('relScan').onclick();answer=()=>relRender({dryRun:true,drives:[{...b,missing:1,moves:[{}]}]});await $('relApply').onclick();if(sent.length)assert.equal(sent[0].body.drives[0].mount,a.mount)`,
		"picker":                           `$('dropZone').onkeydown({key:'Enter',preventDefault(){}});$('dropPlaylist').value='Other';$('dropDrive').value='Other';await $('dropFiles').onchange({target:{files}});assert.equal(sent.length,3);sent.forEach((v,i)=>{check(i);assert.equal(query(i).get('playlist'),'Friday & Friends');assert.equal(v.file,files[i].name)})`,
		"click picker":                     `$('dropFiles').click();swap();await $('dropFiles').onchange({target:{files}});assert.equal(sent.length,0)`,
		"drop":                             `afterFile=swap;$('dropZone').ondrop({preventDefault(){},dataTransfer:{files}});await task;assert.equal(sent.length,1);check();assert.match($('dropState').textContent,/savedN 1/)`,
		"drop 409":                         `afterFile=x=>{if(sent.length===2){x.status=409;x.responseText=JSON.stringify({error:'This drive has been taken out or changed in the meantime. Nothing was done.'})}};await dropFiles(files).catch(()=>{});assert.equal(sent.length,2);check(1);assert.match($('dropState').textContent,/savedN 1/);assert.match($('dropState').textContent,/srvErrDriveChanged/)`,
		"picked folder before replacement": `folderDrive=a.name;folderMount=a.mount;folderAt='Set #1 ';await useFolder();swap();await $('tkRun').onclick();assert.equal(sent.length,0);assert.equal(notices.at(-1),'srvErrDriveChanged');folderMount=b.mount;await useFolder();await $('tkRun').onclick();assert.equal(sent.length,1);assert.equal(query(0).get('folder'),'Set #1 ');assert.equal(query(0).get('mount'),b.mount)`,
		"picked root before replacement":   `folderDrive=a.name;folderMount=a.mount;folderAt='';await useFolder();swap();await $('tkRun').onclick();assert.equal(sent.length,0);assert.equal(notices.at(-1),'srvErrDriveChanged')`,
		"folder analysis":                  `await $('analyzeBtn').onclick();assert.equal(sent[0].body.mount,a.mount)`,
		"playlist analysis":                `await $('analyzePlaylistBtn').onclick();assert.deepEqual(sent[0].body,{path:a.path+'/Music',playlist:'Set',mount:a.mount})`,
	}
	for _, program := range []string{"traktor", "serato"} {
		set := "$('tkProgram').value='" + program + "';"
		tests[program] = set + `answer=()=>{$('tkFolder').value='';$('tkOverwrite').checked=false;$('tkProgram').value='other';lastDrives=[{...a}]};await $('tkRun').onclick();check();assert.equal(query(0).get('folder'),'Friday #1 ');assert.equal(query(0).get('overwrite'),'1');assert.equal(query(0).get('program')||'traktor','` + program + `')`
		tests[program+" changed"] = set + `answer=swap;await $('tkRun').onclick();assert.equal(sent.length,0)`
		tests[program+" preview"] = set + `await $('tkPreview').onclick();check();assert.equal(query(0).get('preview'),'1');assert.equal(query(0).has('overwrite'),false)`
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			out, err := exec.Command(node, "-e", setup+code.String()+"\n;(async()=>{"+test+"})().catch(e=>{console.error(e);process.exit(1)})").CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}
