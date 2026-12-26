// Run on the build host: node tools/audio-preview/test_preview.cjs
const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const dir = __dirname + '/../../pkg/webui/audio/';
const ctx = vm.createContext({self:{}});
vm.runInContext(fs.readFileSync(dir+'worker.js','utf8'),ctx);
const moduleBytes = fs.readFileSync(dir+'preview.wasm');
const wasm = new WebAssembly.Module(moduleBytes);
assert.deepEqual(WebAssembly.Module.imports(wasm), []);
function render(changes={}) {
    const api = new WebAssembly.Instance(wasm).exports;
    api._initialize();
    const left=new Float32Array(96000),right=new Float32Array(96000);
    left[48000]=0.5;
    const result=ctx.renderAudio(api,{from:48000,to:48000,left,right,method:1,taps:64,cutoff:.97,gain:0,fx:0,depth:1,bpm:120,beats:1,...changes});
    const b=Buffer.from(result.wav);
    assert.equal(b.readUInt32LE(40), b.length-44);
    assert.equal(b.readUInt16LE(34),24);
    assert.equal(b.readUInt32LE(24),changes.to||48000);
    assert.equal(result.clipped,0);
    return n=>b.readIntLE(44+6*n,3)/8388608;
}
const dry=render(),pre=render({fx:1}),echo=render({fx:3});
assert.equal(dry(48000),.5);
assert.equal(dry(24000),0);
assert.equal(pre(48000),.5);
assert.ok(pre(24000)>.45);
assert.ok(echo(72000)>.45);
assert.equal(echo(24000),0);
for(const fx of [2,4]) {
    const get=render({fx});
    let peak=0;
    for(let i=fx===2?0:48001;i<(fx===2?48000:96000);i++)peak=Math.max(peak,Math.abs(get(i)));
    assert.ok(peak>.001);
}
for(const method of [0,1,2]) {
    const get=render({method,to:96000,gain:-6});
    let peak=0;
    for(let i=95996;i<96144;i++)peak=Math.max(peak,Math.abs(get(i)));
    assert.ok(peak>.15 && peak<.26);
}
console.log('PASS: no imports, dry alignment, four effects, three conversion modes, gain and PCM24');
