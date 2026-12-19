// One fresh processor instance per render. Only static program files cross the network.
"use strict";
function renderAudio(api, { left, right, from, to, method, taps, cutoff, gain, fx, depth, bpm, beats }) {
  if (left.length !== right.length || left.length > from * 60 || !left.length ||
      api.begin(from, to, left.length, method, taps, cutoff, gain)) throw Error("format");
  const offset = api.buffer();
  for (let i = 0; i < left.length; i += 1024) {
    const n = Math.min(1024, left.length - i);
    const buf = new Float32Array(api.memory.buffer, offset, n * 2);
    for (let j = 0; j < n; j++) {
      const l = left[i+j], r = right[i+j];
      if (!Number.isFinite(l) || !Number.isFinite(r) || Math.max(Math.abs(l),Math.abs(r)) > 64) throw Error("format");
      buf[j*2] = l;
      buf[j*2+1] = r;
    }
    if (api.feed(n)) throw Error("render");
  }
  const count = api.prepare(fx, depth, bpm, beats);
  if (count <= 0) throw Error("render");
  const wav = new ArrayBuffer(44 + count * 6);
  const view = new DataView(wav);
  const text = (at,s) => { for (let i = 0; i < s.length; i++) view.setUint8(at+i,s.charCodeAt(i)); };
  const u16 = (at,n) => view.setUint16(at,n,true);
  const u32 = (at,n) => view.setUint32(at,n,true);
  text(0,"RIFF"); u32(4,wav.byteLength-8); text(8,"WAVEfmt "); u32(16,16);
  u16(20,1); u16(22,2); u32(24,to); u32(28,to*6); u16(32,6); u16(34,24);
  text(36,"data"); u32(40,count*6);
  let peak = 0, clipped = 0, at = 44;
  for (let i = 0; i < count; i += 1024) {
    const n = Math.min(1024,count-i);
    if (api.render(n)) throw Error("render");
    const buf = new Float32Array(api.memory.buffer,offset,2*n);
    for (const v of buf) {
      if (!Number.isFinite(v)) throw Error("render");
      peak = Math.max(peak, Math.abs(v));
      if (v > 1 || v < -1) clipped++;
      const sample = Math.max(-8388608,Math.min(8388607,Math.round(v*8388608)));
      view.setUint8(at++,sample);view.setUint8(at++,sample>>8);view.setUint8(at++,sample>>16);
    }
  }
  return {wav, peak, clipped};
}

self.onmessage = async ({data}) => {
  try {
    const response = await fetch("preview.wasm");
    if (!response.ok) throw Error("render");
    const {instance} = await WebAssembly.instantiate(await response.arrayBuffer());
    instance.exports._initialize();
    const result = renderAudio(instance.exports,data);
    self.postMessage(result,[result.wav]);
  } catch (e) {
    self.postMessage({error:e.message==="format"?"format":"render"});
  }
};
