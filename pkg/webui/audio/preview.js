"use strict";
const el = id => document.getElementById(id);
const languages = ["en","zh-Hans","zh-Hant","es"];
const language = localStorage.getItem("enginex-console-lang") ||
  (/^zh-(tw|hk|mo|hant)/i.test(navigator.language)?"zh-Hant":/^zh/i.test(navigator.language)?"zh-Hans":/^es/i.test(navigator.language)?"es":"en");
const lang = Math.max(0,languages.indexOf(language));
document.documentElement.lang = languages[lang];
const t = (en,sc,tc,es) => [en,sc,tc,es][lang];
const labels = {
  back:t("Console","控制台","主控台","Consola"),
  title:t("Audio preview","音频试听","音訊試聽","Preescucha"),
  about:t("Render up to 60 seconds in your browser. No upload or change to live deck output.","在浏览器处理最长 60 秒的音频，不上传，不改变碟机实时输出。","在瀏覽器處理最長 60 秒的音訊，不上傳，不改變播放機即時輸出。","Procesa hasta 60 segundos en tu navegador. No se sube el archivo ni se modifica la salida en vivo."),
  original:t("01 · Original","01 · 原始音频","01 · 原始音訊","01 · Original"),
  format:"WAV · Mono / Stereo · 44.1 / 48 / 88.2 / 96 kHz · ≤ 48 MiB",
  convert:t("02 · Sample-rate conversion","02 · 采样率转换","02 · 取樣率轉換","02 · Conversión de frecuencia"),
  rateLabel:t("Output","输出","輸出","Salida"),filterLabel:t("Filter","滤波器","濾波器","Filtro"),
  orderLabel:t("Taps","抽头数","抽頭數","Coeficientes"),
  cornerLabel:t("Cutoff (% of Nyquist)","截止频率（奈奎斯特频率 %）","截止頻率（奈奎斯特頻率 %）","Corte (% de Nyquist)"),
  gainLabel:t("Gain (dB)","增益 (dB)","增益 (dB)","Ganancia (dB)"),
  same:t("At matching rates the converter only applies gain.","采样率相同时仅应用增益。","取樣率相同時僅套用增益。","Con la misma frecuencia solo se aplica la ganancia."),
  effects:t("03 · Effect","03 · 效果","03 · 效果","03 · Efecto"),
  modeLabel:t("Style","风格","風格","Estilo"),mixLabel:t("Amount (%)","强度 (%)","強度 (%)","Intensidad (%)"),
  beatLabel:t("Beats","拍数","拍數","Pulsos"),run:t("Render preview","生成试听","產生試聽","Procesar"),
  output:t("04 · Result","04 · 结果","04 · 結果","04 · Resultado"),
  save:t("Save WAV · 24 bit","保存 WAV · 24 位","儲存 WAV · 24 位","Guardar WAV · 24 bits")
};
for (const [id,value] of Object.entries(labels)) el(id).textContent = value;
const msg = {
  format:t("Choose a mono or stereo PCM WAV up to 60 seconds at one of the listed rates.","请选择符合上述采样率、最长 60 秒的单声道或立体声 PCM WAV。","請選取符合上述取樣率、最長 60 秒的單聲道或立體聲 PCM WAV。","Elige un WAV PCM mono o estéreo de hasta 60 segundos a una de las frecuencias indicadas."),
  render:t("Could not render. Try a shorter clip.","处理失败，请尝试更短的片段。","處理失敗，請試用更短的片段。","Error al procesar. Prueba un clip más corto."),
  clipping:t("Clipping detected. Lower the gain and render again.","检测到削波，请降低增益后重试。","偵測到削波，請降低增益後重試。","Se detectó saturación. Baja la ganancia y vuelve a procesar."),
  cancel:t("Cancel","取消","取消","Cancelar")
};
let source, worker, revision = 0;
function release(player) {
  player.pause();
  if (player.src) URL.revokeObjectURL(player.src);
  player.removeAttribute("src");
  player.load();
}
function clearOutput() {
  if (worker) worker.terminate();
  worker = null;
  el("run").textContent = labels.run;
  el("result").hidden = true;
  el("status").textContent = "";
  el("save").removeAttribute("href");
  release(el("wet"));
}
function syncInputs() {
  const same = source?.from === +el("rate").value;
  el("method").disabled = same;
  el("same").hidden = !same;
  el("taps").disabled = el("cutoff").disabled = same || !+el("method").value;
  el("bpm").disabled = el("depth").disabled = el("beats").disabled = !+el("fx").value;
  el("run").disabled = !source;
}

// Decode at the file's original rate. AudioContext would resample to the
// browser's output device before the chosen filter ever saw a sample.
function decodeWav(data) {
  const v = new DataView(data);
  const u16 = p => v.getUint16(p,true), u32 = p => v.getUint32(p,true);
  const key = p => String.fromCharCode(...new Uint8Array(data,p,4));
  if (key(0)!=="RIFF" || key(8)!=="WAVE") throw Error();
  let format,channels,from,bits,stride,offset,size;
  for (let i=12; i+8<=data.byteLength;) {
    const id=key(i), len=u32(i+4);
    i+=8;
    if (i+len>data.byteLength) throw Error();
    if (id==="fmt " && len>=16) {
      format=u16(i);channels=u16(i+2);from=u32(i+4);stride=u16(i+12);bits=u16(i+14);
      if (format===65534 && len>=40 && u16(i+16)>=22) format=u32(i+24);
    } else if (id==="data") { offset=i;size=len; }
    i+=len+(len%2);
  }
  if (![44100,48000,88200,96000].includes(from) || ![1,2].includes(channels) ||
      !(format===1 && [16,24,32].includes(bits) || format===3 && bits===32) ||
      !size || stride!==channels*bits/8 || size%stride || size>60*from*stride) throw Error();
  function sample(p) {
    if (format===3) return v.getFloat32(p,true);
    if (bits===16) return v.getInt16(p,true)/32768;
    if (bits===24) return (v.getUint8(p)+256*v.getInt16(p+1,true))/8388608;
    return v.getInt32(p,true)/2147483648;
  }
  const n=size/stride,left=new Float32Array(n),right=new Float32Array(n);
  for(let i=0;i<n;i++,offset+=stride){
    left[i]=sample(offset);
    right[i]=channels===2 ? sample(offset+bits/8) : left[i];
  }
  return {from,left,right};
}
el("editor").oninput=()=>{clearOutput();syncInputs()};
el("clip").onchange=async()=>{
  const id=++revision;
  clearOutput();release(el("dry"));el("dry").hidden=true;
  source=null;el("source").textContent="";syncInputs();
  const file=el("clip").files[0];
  if(!file)return;
  try {
    if(file.size>48*1024*1024)throw Error();
    const bytes=await file.arrayBuffer();
    if(id!==revision)return;
    source=decodeWav(bytes);
    el("source").textContent=source.from+" Hz · "+(source.left.length/source.from).toFixed(2)+" s";
    el("dry").src=URL.createObjectURL(file.slice(0,file.size,"audio/wav"));
    el("dry").hidden=false;
    syncInputs();
  }catch(e){if(id===revision)el("status").textContent=msg.format}
};
el("dry").onplay=()=>el("wet").pause();
el("wet").onplay=()=>el("dry").pause();
el("editor").onsubmit=event=>{
  event.preventDefault();
  if(worker || !source){clearOutput();return}
  clearOutput();
  const options={...source};
  for (const id of ["method","taps","cutoff","gain","fx","depth","bpm","beats"]) options[id]=+el(id).value;
  options.to=+el("rate").value;options.cutoff/=100;options.depth/=100;
  if(options.to===source.from || !options.method){options.taps=64;options.cutoff=.97}
  try {
    const job=worker=new Worker("worker.js");
    el("run").textContent=msg.cancel;
    function finish(error){
      job.terminate();worker=null;
      el("run").textContent=labels.run;
      el("status").textContent=error||"";
    }
    job.onerror=()=>{if(worker===job)finish(msg.render)};
    job.onmessage=({data})=>{
      if(worker!==job)return;
      if(data.error){finish(msg[data.error]);return}
      if(data.clipped){finish(msg.clipping);return}
      finish();
      const href=URL.createObjectURL(new Blob([data.wav],{type:"audio/wav"}));
      el("save").href=el("wet").src=href;
      el("save").download="EngineX-"+options.to+"Hz.wav";
      el("meter").textContent=options.to+" Hz · "+(data.peak ? (20*Math.log10(data.peak)).toFixed(2) : "−∞")+" dBFS";
      el("result").hidden=false;
    };
    job.postMessage(options);
  } catch(e){clearOutput();el("status").textContent=msg.render}
};
syncInputs();
