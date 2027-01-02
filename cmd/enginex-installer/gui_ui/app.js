const $=s=>document.querySelector(s), $$=s=>[...document.querySelectorAll(s)];
let lang=localStorage.lang||((navigator.language||'').startsWith('zh-TW')?'zh-Hant':((navigator.language||'').startsWith('zh')?'zh-Hans':'en'));let state={};let models=[];let activePromptId='';
let prime4plus=false, starting=false;
const T={en:{installer:'Desktop Installer',install:'Install / Update',restore:'Restore official',uninstall:'Uninstall',backend:'Streaming backend',diagnostics:'Diagnostics',quit:'Quit',welcome:'Install EngineX without the command line',welcomeSub:'Connect a deck, choose a signed package, and follow the safe steps.',scan:'Scan for decks',ready:'Ready to scan.',package:'Package',latest:'Automatic: prefer a signed package matching this installer; otherwise check the latest release',localRequired:'Choose a local package or enter its path.',primeGuide:'Fastboot (USB): Back up your music and settings before the first unlock. Connect the PRIME 4+ directly with a USB data cable in Fastboot mode.\nLAN: Keep the deck powered on and on the same local network as this computer.',primeRestore:'Restore a PRIME 4+ only over LAN. Keep it powered on and connected to the same local network as this computer. No USB image is needed.',gen2:'2nd Generation',gen1:'1st Generation',noDeck:'No deck found. Check the preparation guide below and scan again.',busy:'Another operation is running.',startFailed:'Could not start the operation.',working:'Working…',local:'Use a local package',browse:'Browse…',guide:'Model preparation guide',choose:'Choose your deck model',guideHint:'Select a model for clear preparation steps.',advanced:'Advanced options',installBtn:'Install / Update EngineX OS',cancel:'Cancel',activity:'Activity log',copy:'Copy log',restoreTitle:'Restore official firmware',restoreText:'First-generation decks use their official update image over USB. Second-generation decks are restored over the local network. Music and library are kept where the official restore supports it.',restoreBtn:'Start official restore',uninstallTitle:'Remove EngineX from a second-generation deck',uninstallText:"The deck must be powered on and on this computer's local network. Your music and library stay on the deck.",uninstallBtn:'Uninstall EngineX OS',backendTitle:'Streaming backend',backendText:'Read or change the backend saved on a running deck. Your password is never shown in the activity log.',check:'Check connection',save:'Save to deck',diagTitle:'Diagnostics',diagText:'Scan without opening USB interfaces or installing anything. Copy the report when asking for help.',scanNow:'Scan now',ack:'I understand this may erase internal music and settings.',continue:'Continue'},'zh-Hans':{installer:'桌面安装器',install:'安装 / 更新',restore:'恢复官方系统',uninstall:'卸载',backend:'流媒体后端',diagnostics:'诊断',quit:'退出',welcome:'不用命令行安装 EngineX',welcomeSub:'连接碟机，选择签名包，按照安全步骤操作。',scan:'扫描碟机',ready:'准备扫描。',package:'安装包',latest:'自动：优先使用与安装器同版本的本地签名包，否则检查最新版本',localRequired:'请选择本地安装包或输入文件路径。',primeGuide:'Fastboot（USB）：首次解锁前请备份音乐和设置。让 PRIME 4+ 进入 Fastboot 模式，用 USB 数据线直连电脑。\n局域网（LAN）：保持碟机开机，并与电脑连接到同一局域网。',primeRestore:'PRIME 4+ 仅通过局域网（LAN）恢复原厂系统。请保持碟机开机并与电脑连接到同一局域网，无需 USB 镜像。',gen2:'第二代',gen1:'第一代',noDeck:'未找到碟机。请查看下方的准备指南后重新扫描。',busy:'有其他操作正在进行。',startFailed:'无法启动操作。',working:'正在处理…',local:'使用本地安装包',browse:'浏览…',guide:'机型准备指南',choose:'选择机型',guideHint:'选择机型查看准备步骤。',advanced:'高级选项',installBtn:'安装 / 更新 EngineX OS',cancel:'取消',activity:'活动日志',copy:'复制日志',restoreTitle:'恢复官方固件',restoreText:'一代机使用官方镜像通过 USB 恢复。二代机通过局域网恢复。音乐和曲库会保留。',restoreBtn:'开始恢复官方系统',uninstallTitle:'从二代机移除 EngineX',uninstallText:'碟机必须开机并与电脑在同一局域网。音乐和曲库会保留。',uninstallBtn:'卸载 EngineX OS',backendTitle:'流媒体后端',backendText:'读取或更改正在运行的碟机上的后端。密码不会出现在活动日志中。',check:'检查连接',save:'保存到碟机',diagTitle:'诊断',diagText:'扫描时不打开 USB 接口，也不安装任何内容。',scanNow:'立即扫描',ack:'我了解这可能会清除内置音乐和设置。',continue:'继续'},'zh-Hant':{installer:'桌面安裝器',install:'安裝 / 更新',restore:'恢復官方系統',uninstall:'解除安裝',backend:'串流後端',diagnostics:'診斷',quit:'退出',welcome:'不用命令列安裝 EngineX',welcomeSub:'連接播放機，選擇簽名套件，按照安全步驟操作。',scan:'掃描播放機',ready:'準備掃描。',package:'安裝套件',latest:'自動：優先使用與安裝器同版本的本機簽名套件，否則檢查最新版本',localRequired:'請選擇本機安裝套件或輸入檔案路徑。',primeGuide:'Fastboot（USB）：首次解鎖前請備份音樂和設定。讓 PRIME 4+ 進入 Fastboot 模式，使用 USB 資料線直接連接電腦。\n區域網路（LAN）：請保持播放機開機，並與電腦連接至同一區域網路。',primeRestore:'PRIME 4+ 僅透過區域網路（LAN）恢復原廠系統。請保持播放機開機並與電腦連接至同一區域網路，無需 USB 映像。',gen2:'第二代',gen1:'第一代',noDeck:'找不到播放機。請查看下方準備指南後重新掃描。',busy:'其他操作正在進行中。',startFailed:'無法啟動操作。',working:'正在處理…',local:'使用本機安裝套件',browse:'瀏覽…',guide:'機型準備指南',choose:'選擇機型',guideHint:'選擇機型查看準備步驟。',advanced:'進階選項',installBtn:'安裝 / 更新 EngineX OS',cancel:'取消',activity:'活動記錄',copy:'複製記錄',restoreTitle:'恢復官方韌體',restoreText:'第一代播放機使用官方映像透過 USB 恢復。第二代播放機透過區域網路恢復。音樂和曲庫會保留。',restoreBtn:'開始恢復官方系統',uninstallTitle:'從第二代播放機移除 EngineX',uninstallText:'播放機必須開機並與電腦在同一區域網路。音樂和曲庫會保留。',uninstallBtn:'解除安裝 EngineX OS',backendTitle:'串流後端',backendText:'讀取或更改正在運行的播放機上的後端。密碼不會出現在活動記錄中。',check:'檢查連線',save:'儲存到播放機',diagTitle:'診斷',diagText:'掃描時不開啟 USB 介面，也不安裝任何內容。',scanNow:'立即掃描',ack:'我了解這可能會清除內置音樂和設定。',continue:'繼續'}};
const guide={gen2_fastboot:['Keep the deck on this computer’s LAN, or select Fastboot/USB update mode. Keep music backed up before a first unlock.','保持碟机与电脑同一局域网，或选择 Fastboot/USB 更新模式。首次解锁前请备份音乐。','保持播放機與電腦同一區域網路，或選擇 Fastboot/USB 更新模式。首次解鎖前請備份音樂。'],gen2_az:['Use Firmware Update Mode over a direct USB data cable. Do not disconnect power during writing.','使用 Firmware Update Mode，并用数据 USB 线直连。写入期间不要断电。','使用 Firmware Update Mode，並以資料 USB 線直連。寫入期間不要斷電。'],gen1_sc:['Copy the matching official image to a FAT32/exFAT USB stick, or use Computer Update Mode with MEDIA EJECT + SOURCE + LAYER.','把匹配的官方镜像复制到 FAT32/exFAT U 盘，或按住 MEDIA EJECT + SOURCE + LAYER 进入电脑更新模式。','將匹配的官方映像複製到 FAT32/exFAT 隨身碟，或按住 MEDIA EJECT + SOURCE + LAYER 進入電腦更新模式。'],gen1_aio:['Use the matching USB stick image and follow the official update screen. Back up internal music first.','使用匹配的 U 盘镜像，按照官方更新画面操作。先备份内置音乐。','使用匹配的隨身碟映像，按照官方更新畫面操作。先備份內置音樂。']};
function tr(k){return T[lang][k]||T.en[k]||k}function renderText(){document.documentElement.lang=lang;populateModels();$$('[data-i18n]').forEach(e=>e.textContent=tr(e.dataset.i18n));$$('[data-lang]').forEach(e=>e.classList.toggle('selected',e.dataset.lang===lang));renderGuide();renderLogs()}function api(url,body){return fetch(url,{method:'POST',headers:{'Content-Type':'application/json','X-EngineX-CSRF':window.csrf||''},body:JSON.stringify(body||{})}).then(async r=>({status:r.status,data:await r.json().catch(()=>({}))}))}function setStatus(s,cl='info'){const e=$('#status');e.textContent=s;e.className='status '+cl}function renderLogs(){$('#log').textContent=(state.logs||[]).map(l=>lang==='en'?l.en:l.zh).join('\n')}
function renderGuide(){if(prime4plus){$('#guideText').textContent=tr('primeGuide');return}const m=models.find(x=>x.code===$('#models').value);$('#guideText').textContent=m?(guide[m.hint]||guide.gen2_fastboot)[lang==='en'?0:(lang==='zh-Hans'?1:2)]:tr('guideHint')}
function addOption(parent,text,value){const o=document.createElement('option');o.textContent=text;o.value=value;parent.append(o)}
function populateModels(){
  const sel=$('#models'), selected=sel.value;
  sel.replaceChildren();
  sel.disabled=prime4plus;
  if(prime4plus){
    const deck=models.find(m=>m.code.toLowerCase()==='jc11s');
    if(deck){addOption(sel,deck.name,deck.code);sel.value=deck.code}
    return;
  }
  addOption(sel,tr('choose'),'');
  for(const gen of [2,1]){
    const group=document.createElement('optgroup');
    group.label=tr(gen===2?'gen2':'gen1');
    models.filter(m=>m.generation===gen).forEach(m=>addOption(group,m.name,m.code));
    sel.append(group);
  }
  if(models.some(m=>m.code===selected))sel.value=selected;
}
const bundleInput=$('#bundle'), localRadio=$('input[name="pkg"][value="local"]');
function localError(show){
  $('#localRequired').classList.toggle('hidden',!show);
  bundleInput.setAttribute('aria-invalid',String(show));
}
function selectLocal(path){
  if(path!==undefined)bundleInput.value=path;
  localRadio.checked=true;
  localError(false);
}
// Clearing a typed path must leave Local selected, never silently switch to online.
bundleInput.oninput=()=>selectLocal();
$$('input[name="pkg"]').forEach(radio=>radio.onchange=()=>localError(false));
function renderFiles(files){
  const box=$('#files');
  box.replaceChildren();
  const counts=new Map();
  for(const f of files||[])counts.set(f.name,(counts.get(f.name)||0)+1);
  for(const f of files||[]){
    const b=document.createElement('button');
    b.className='secondary';
    b.textContent=counts.get(f.name)>1?f.path:f.name;
    b.title=f.path;
    b.onclick=()=>selectLocal(f.path);
    box.append(b);
  }
}
function renderDecks(d){const box=$('#decks');box.replaceChildren();const all=[...(d.usbDevices||[]),...(d.lanDevices||[])];if(!all.length){const e=document.createElement('div');e.className='empty-decks';e.textContent=tr('noDeck');box.append(e)}for(const x of d.usbDevices||[]){const e=document.createElement('div');e.className='deck';e.textContent=`${x.model||x.product||'USB deck'} — ${x.vidPid} — ${x.mode} — ${x.ready?'Ready':'Check USB'}`;box.append(e)}for(const x of d.lanDevices||[]){const e=document.createElement('div');e.className='deck';e.textContent=`${x.model||x.name||'LAN deck'} — ${x.ip} — LAN`;box.append(e)}$('#diag').textContent=d.diagnosticText||'';const chips=$('#backendDecks');chips.replaceChildren();for(const x of d.lanDevices||[]){const b=document.createElement('button');b.className='secondary';b.textContent=x.ip;b.onclick=()=>$('#deckAddress').value=x.consoleURL||`http://${x.ip}:8080`;chips.append(b)}}
function updateActions(){
  const busy=!window.csrf||starting||state.state==='running'||state.state==='prompt';
  for(const id of ['#installBtn','#restoreBtn','#uninstallBtn'])$(id).disabled=busy;
}
function renderState(s){
  state=s;
  $('#cancel').hidden=!(s.action==='detect'&&s.state==='running'||s.activePrompt);
  updateActions();
  renderLogs();
  if(s.detect){
    renderDecks(s.detect);
    // A scan replaces the available choices, not the user's path or selection.
    if(s.action==='detect'&&s.state==='done')renderFiles(s.detect.localFiles);
  }
  if(s.progress){$('#bar').style.width=(s.progress.percent||0)+'%';$('#phase').textContent=s.progress.total?`${s.progress.percent}% — ${(s.progress.done/1048576).toFixed(1)} / ${(s.progress.total/1048576).toFixed(1)} MB`:s.phase||''}if(s.activePrompt)promptBox(s.activePrompt);else if(!activePromptId)$('#modal').classList.add('hidden');const steps=$$('.step');const idx={detect:0,download:1,confirm:2,flash:3,done:4}[s.phase];steps.forEach((e,i)=>{e.classList.toggle('done',idx!==undefined&&i<idx);e.classList.toggle('active',i===idx)});if(s.state==='done'){setStatus('Done','ok');$('#cancel').hidden=true}if(s.state==='error'){setStatus(s.error||'Error','error');$('#cancel').hidden=true}}
function scan(){setStatus('Scanning…');api('/api/detect').then(x=>{if(x.status===409)setStatus('Another operation is running','warn')})}
async function start(action){
  if(!window.csrf||starting||state.state==='running'||state.state==='prompt')return;
  const localOnly=action==='install'&&localRadio.checked;
  let bundlePath='';
  if(localOnly){
    bundlePath=bundleInput.value.trim();
    if(!bundlePath){localError(true);bundleInput.focus();return}
  }else if(action==='restore_stock'&&!prime4plus){
    bundlePath=$('#stockImage').value.trim();
  }
  starting=true;
  updateActions();
  setStatus(tr('working'),'warn');
  try{
    const x=await api('/api/job/start',{action,bundlePath,localOnly,backupPath:$('#backup').value,sshKey:$('#sshKey').value,sshPassword:$('#sshPassword').value});
    if(x.status<200||x.status>=300)setStatus(tr(x.status===409?'busy':'startFailed'),'error');
  }catch{
    setStatus(tr('startFailed'),'error');
  }finally{
    starting=false;
    updateActions();
  }
}
function versionBelow540(v){const m=String(v).trim().match(/^(\d+)\.(\d+)(?:\.(\d+))?/);if(!m)return true;return [+m[1],+m[2],+(m[3]||0)].some((n,i)=>n<[5,4,0][i]||n>[5,4,0][i])&&[+m[1],+m[2],+(m[3]||0)].join('.')!=='5.4.0'&&([+m[1],+m[2],+(m[3]||0)][0]<5||([+m[1],+m[2],+(m[3]||0)][0]===5&&([+m[1],+m[2],+(m[3]||0)][1]<4||([+m[1],+m[2],+(m[3]||0)][1]===4&&[+m[1],+m[2],+(m[3]||0)][2]<0))));}function promptBox(p){if(p.id===activePromptId)return;activePromptId=p.id;$('#modalTitle').textContent=lang==='en'?p.titleEN:p.titleZH;$('#modalBody').textContent=lang==='en'?p.bodyEN:p.bodyZH;$('#modalWarn').classList.add('hidden');const input=$('#modalInput');input.replaceChildren();if(p.kind==='stock_version'){const i=document.createElement('input');i.id='promptValue';i.placeholder=p.placeholder||'5.4.0';i.oninput=()=>{$('#modalWarn').textContent=i.value&&versionBelow540(i.value)?'This version is too old. Use 5.4.0 or newer.':'';$('#modalWarn').classList.toggle('hidden',!i.value||!versionBelow540(i.value))};input.append(i)}else{const i=document.createElement('input');i.id='promptValue';i.value='yes';i.hidden=true;input.append(i)}$('#ackWrap').classList.toggle('hidden',!p.destructive);$('#ack').checked=false;$('#modalOk').disabled=!!p.destructive;$('#ack').onchange=()=>$('#modalOk').disabled=!$('#ack').checked;$('#modal').classList.remove('hidden');$('#modalOk').onclick=()=>{api('/api/job/prompt',{id:p.id,answer:$('#promptValue').value||'yes',acknowledged:$('#ack').checked});activePromptId='';$('#modal').classList.add('hidden')};$('#modalCancel').onclick=()=>{api('/api/job/prompt',{id:p.id,cancel:true});activePromptId='';$('#modal').classList.add('hidden')}}
$$('[data-lang]').forEach(b=>b.onclick=()=>{lang=b.dataset.lang;localStorage.lang=lang;renderText()});$('#theme').onclick=()=>{document.body.classList.toggle('light');localStorage.theme=document.body.classList.contains('light')?'light':'dark'};if(localStorage.theme==='light')document.body.classList.add('light');$$('.nav').forEach(b=>b.onclick=()=>{$$('.nav').forEach(x=>x.classList.remove('active'));b.classList.add('active');$$('.tab').forEach(x=>x.classList.add('hidden'));$('#'+b.dataset.tab).classList.remove('hidden')});$('#scan').onclick=scan;$('#diagScan').onclick=scan;$('#installBtn').onclick=()=>start('install');$('#restoreBtn').onclick=()=>start('restore_stock');$('#uninstallBtn').onclick=()=>start('uninstall');$('#cancel').onclick=()=>api('/api/job/cancel');$('#copy').onclick=()=>navigator.clipboard.writeText($('#log').textContent);$('#diagCopy').onclick=()=>navigator.clipboard.writeText($('#diag').textContent);$('#browse').onclick=()=>api('/api/pick-file',{kind:'bundle'}).then(x=>{if(x.data.path)selectLocal(x.data.path)});$('#browseBackup').onclick=()=>api('/api/pick-file',{kind:'backup'}).then(x=>{if(x.data.path)$('#backup').value=x.data.path});$('#browseStock').onclick=()=>!prime4plus&&api('/api/pick-file',{kind:'image'}).then(x=>{if(x.data.path)$('#stockImage').value=x.data.path});$('#models').onchange=renderGuide;$('#checkBackend').onclick=()=>api('/api/backend/check',{address:$('#deckAddress').value,code:$('#deckCode').value}).then(x=>{$('#backendUrl').value=x.data.backend||'';$('#backendStatus').textContent=x.data.error||'Connected'});$('#saveBackend').onclick=()=>api('/api/backend/save',{address:$('#deckAddress').value,code:$('#deckCode').value,backend:$('#backendUrl').value,password:$('#backendPassword').value}).then(x=>{$('#backendStatus').textContent=x.data.error||'Saved'});$('#quitBtn').onclick=()=>api('/api/quit').then(x=>setStatus(x.status===409?'Wait until the current operation finishes':'Installer closed — you can close this window',x.status===409?'warn':'ok'));
const es=new EventSource('/api/events');es.onmessage=e=>renderState(JSON.parse(e.data));
fetch('/api/bootstrap').then(r=>r.json()).then(d=>{
  window.csrf=d.csrfToken;
  prime4plus=d.prime4plus===true;
  models=d.models||[];
  $('#edition').hidden=!prime4plus;
  if(prime4plus)document.title='EngineX Installer · PRIME 4+';
  $('#stockFiles').classList.toggle('hidden',prime4plus);
  $('#stockImage').disabled=$('#browseStock').disabled=prime4plus;
  if(prime4plus)$('#restore [data-i18n="restoreText"]').dataset.i18n='primeRestore';
  $('#versionPill').textContent=d.version;
  renderText();
  if(!state.state&&d.state)renderState(d.state);
  renderFiles(d.localFiles);
  updateActions();
  if(state.state!=='running'&&state.state!=='prompt'&&!state.detect)scan();
});
