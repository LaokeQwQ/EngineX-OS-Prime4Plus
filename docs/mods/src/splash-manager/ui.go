package main

const indexHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Splash Manager — EngineX OS</title>
<style>
  :root {
    --bg: #0d1016;
    --card: #161b24;
    --border: #283141;
    --text: #e8edf5;
    --muted: #93a1b8;
    --accent: #00d2ff;
    --accent-hover: #35dcff;
    --danger: #ff5d6c;
    --ok: #3ad29f;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
    background: var(--bg);
    color: var(--text);
    min-height: 100vh;
    display: flex;
    justify-content: center;
    padding: 24px 16px;
  }
  main {
    width: 100%;
    max-width: 720px;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 14px;
    padding: 24px;
    box-shadow: 0 18px 40px rgba(0,0,0,0.45);
  }
  h1 { margin: 0 0 6px; font-size: 1.45rem; }
  .sub { color: var(--muted); margin: 0 0 18px; font-size: 0.92rem; line-height: 1.45; }
  .preview-box {
    background: #0a0c10;
    border: 1px solid var(--border);
    border-radius: 10px;
    padding: 12px;
    text-align: center;
    margin-bottom: 18px;
  }
  .preview-box img {
    max-width: 100%;
    max-height: 260px;
    border-radius: 6px;
    display: block;
    margin: 0 auto;
    object-fit: contain;
  }
  .drop {
    border: 2px dashed var(--border);
    border-radius: 10px;
    padding: 26px 16px;
    text-align: center;
    cursor: pointer;
    transition: border-color .15s, background .15s;
    margin-bottom: 16px;
  }
  .drop.drag { border-color: var(--accent); background: rgba(0,210,255,0.06); }
  .drop strong { display: block; margin-bottom: 6px; }
  .specs {
    font-size: 0.85rem;
    color: var(--muted);
    margin-bottom: 16px;
    line-height: 1.5;
  }
  .actions { display: flex; gap: 12px; flex-wrap: wrap; }
  button {
    flex: 1 1 180px;
    border: 0;
    border-radius: 8px;
    padding: 12px 16px;
    font-size: 0.95rem;
    font-weight: 600;
    cursor: pointer;
  }
  button:disabled { opacity: 0.45; cursor: not-allowed; }
  #applyBtn { background: var(--accent); color: #05131a; }
  #applyBtn:hover:not(:disabled) { background: var(--accent-hover); }
  #restoreBtn { background: #262e3d; color: var(--text); border: 1px solid var(--border); }
  #restoreBtn:hover:not(:disabled) { border-color: var(--danger); color: var(--danger); }
  #msg { margin-top: 14px; font-size: 0.9rem; min-height: 1.3em; }
  .ok { color: var(--ok); }
  .err { color: var(--danger); }
  .meta {
    margin-top: 18px;
    padding-top: 14px;
    border-top: 1px solid var(--border);
    font-size: 0.82rem;
    color: var(--muted);
  }
  code { color: #b7d7ff; }
</style>
</head>
<body>
<main>
  <h1>Splash Manager <span id="ver" style="font-size:0.85rem;color:var(--muted)">v1.0.3</span></h1>
  <p class="sub">Upload a custom PNG for the Engine QML startup splash across all installed language packs and screen geometries. Hardware bootloader splash is untouched.</p>

  <div class="preview-box">
    <img id="preview" alt="Current Splash Preview" src="/current.png">
  </div>

  <div class="drop" id="dropZone">
    <input id="fileInput" type="file" accept="image/png,.png" hidden>
    <strong id="fileLabel">Drop a PNG here or click to browse</strong>
    <span style="font-size:0.84rem;color:var(--muted)">PNG only &bull; Max 4 MiB &bull; Up to 4096&times;4096</span>
  </div>

  <div class="specs">
    Recommended dimensions: <code>1280&times;800</code> (16:10), <code>1366&times;768</code> (16:9), or <code>800&times;1280</code> (portrait &mdash; Rane SYSTEM ONE).
  </div>

  <div class="actions">
    <button id="applyBtn" type="button" disabled>Apply Custom Splash</button>
    <button id="restoreBtn" type="button">Restore Default</button>
  </div>

  <div id="msg"></div>
  <div class="meta" id="statusLine">Loading pack status...</div>
  <div class="meta">Originally created by DJ MR. BROWN (<code>@Frequenzbetrieb</code>) &middot; EngineX Community Mod (#170)</div>
</main>
<script>
(function () {
  const dropZone = document.getElementById('dropZone');
  const fileInput = document.getElementById('fileInput');
  const fileLabel = document.getElementById('fileLabel');
  const preview = document.getElementById('preview');
  const applyBtn = document.getElementById('applyBtn');
  const restoreBtn = document.getElementById('restoreBtn');
  const msg = document.getElementById('msg');
  const statusLine = document.getElementById('statusLine');
  let selectedFile = null;

  function showMsg(text, isErr) {
    msg.textContent = text;
    msg.className = isErr ? 'err' : 'ok';
  }

  function refreshPreview() {
    preview.src = '/current.png?t=' + Date.now();
  }

  async function loadStatus() {
    try {
      const res = await fetch('/status');
      const data = await res.json();
      if (data.ok) {
        const packs = (data.packs || []).join(', ') || 'none';
        const state = data.customActive ? 'Custom splash active' : 'Stock splash active';
        statusLine.textContent = state + ' • Packs: ' + packs + ' • Variants: ' + (data.variants || []).length;
      }
    } catch (_) {
      statusLine.textContent = 'Unable to read status.';
    }
  }

  function pickFile(file) {
    if (!file) return;
    if (file.type && file.type !== 'image/png' && !file.name.toLowerCase().endsWith('.png')) {
      showMsg('Please choose a PNG file.', true);
      return;
    }
    if (file.size > 4 * 1024 * 1024) {
      showMsg('File exceeds 4 MiB limit.', true);
      return;
    }
    selectedFile = file;
    fileLabel.textContent = file.name + ' (' + Math.round(file.size / 1024) + ' KiB)';
    applyBtn.disabled = false;
    const reader = new FileReader();
    reader.onload = function (e) { preview.src = e.target.result; };
    reader.readAsDataURL(file);
    showMsg('', false);
  }

  dropZone.addEventListener('click', function () { fileInput.click(); });
  fileInput.addEventListener('change', function () { pickFile(fileInput.files[0]); });
  dropZone.addEventListener('dragover', function (e) { e.preventDefault(); dropZone.classList.add('drag'); });
  dropZone.addEventListener('dragleave', function () { dropZone.classList.remove('drag'); });
  dropZone.addEventListener('drop', function (e) {
    e.preventDefault();
    dropZone.classList.remove('drag');
    pickFile(e.dataTransfer && e.dataTransfer.files[0]);
  });

  applyBtn.addEventListener('click', async function () {
    if (!selectedFile) return;
    applyBtn.disabled = true;
    showMsg('Uploading and applying...', false);
    try {
      const buf = await selectedFile.arrayBuffer();
      const res = await fetch('/upload', {
        method: 'POST',
        headers: { 'Content-Type': 'image/png' },
        body: buf
      });
      const text = await res.text();
      if (!res.ok) {
        showMsg('Upload failed: ' + text, true);
      } else {
        showMsg('Custom splash applied across all packs. Reboot Engine to view.', false);
        refreshPreview();
        await loadStatus();
      }
    } catch (err) {
      showMsg('Upload error: ' + err.message, true);
    } finally {
      applyBtn.disabled = !selectedFile;
    }
  });

  restoreBtn.addEventListener('click', async function () {
    restoreBtn.disabled = true;
    showMsg('Restoring stock splash...', false);
    try {
      const res = await fetch('/restore', {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-restore' },
        body: 'restore'
      });
      const text = await res.text();
      if (!res.ok) {
        showMsg('Restore failed: ' + text, true);
      } else {
        selectedFile = null;
        fileLabel.textContent = 'Drop a PNG here or click to browse';
        applyBtn.disabled = true;
        showMsg('Stock splash restored.', false);
        refreshPreview();
        await loadStatus();
      }
    } catch (err) {
      showMsg('Restore error: ' + err.message, true);
    } finally {
      restoreBtn.disabled = false;
    }
  });

  refreshPreview();
  loadStatus();
})();
</script>
</body>
</html>
`
