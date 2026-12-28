'use strict';

const vscode = require('vscode');
const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');

const SUPPORTED_EXTENSIONS = new Set(['.org', '.md', '.markdown']);

function isSupportedFile(filePath) {
  return SUPPORTED_EXTENSIONS.has(path.extname(filePath).toLowerCase());
}

function isLoadWarning(warning) {
  return /^skipped\b/i.test(String(warning || '').trim());
}

// Shared pins file written by the pin_item MCP tool (any harness) and
// the OpenCode pins plugin; this sidebar watches and renders it. Path
// mirrors Go's os.UserConfigDir() + "org-mcp/pins.json".
function defaultPinsFilePath() {
  if (process.env.ORG_MCP_PINS_FILE) {
    return process.env.ORG_MCP_PINS_FILE;
  }
  const home = os.homedir();
  if (process.platform === 'win32') {
    return path.join(process.env.APPDATA || path.join(home, 'AppData', 'Roaming'), 'org-mcp', 'pins.json');
  }
  if (process.platform === 'darwin') {
    return path.join(home, 'Library', 'Application Support', 'org-mcp', 'pins.json');
  }
  return path.join(process.env.XDG_CONFIG_HOME || path.join(home, '.config'), 'org-mcp', 'pins.json');
}

class BasketSearchProvider {
  constructor() {
    this.view = null;
    this.basket = []; // absolute paths, in-memory only for this extension session
    this.pins = []; // resolved pins from the shared pins file (see defaultPinsFilePath)
    this.pinCache = new Map();
    this.pinsRefreshing = false;
    this.indexAgain = false;
    const config = vscode.workspace.getConfiguration('orgMcpSearch');
    const defaultLimit = Math.max(1, Number(config.get('limit', 10)) || 10);
    const defaultMethod = config.get('embeddingMethod', 'depth1') === 'node' ? 'node' : 'depth1';
    const defaultRerank = config.get('rerank', false) === true;
    this.state = {
      query: '',
      results: [],
      warnings: [],
      loadWarnings: [],
      status: '',
      error: '',
      busy: false,
      indexing: false,
      limit: defaultLimit,
      embeddingMethod: defaultMethod,
      rerank: defaultRerank,
      reranked: false,
    };
  }

  resolveWebviewView(webviewView) {
    this.view = webviewView;
    webviewView.webview.options = { enableScripts: true };
    webviewView.webview.html = this.getHtml(webviewView.webview);
    webviewView.webview.onDidReceiveMessage((message) => this.handleMessage(message));
    this.postState();
    this.startPinsWatcher();
    this.refreshPins();
  }

  displayPath(filePath) {
    const folder = vscode.workspace.getWorkspaceFolder(vscode.Uri.file(filePath));
    if (folder) {
      const relative = path.relative(folder.uri.fsPath, filePath);
      if (!relative) {
        return '.';
      }
      if (!relative.startsWith('..')) {
        return relative;
      }
    }
    return filePath;
  }

  postState() {
    if (!this.view) {
      return;
    }
    this.view.webview.postMessage({
      type: 'state',
      state: {
        ...this.state,
        basket: this.basket.map((filePath) => ({
          path: filePath,
          display: this.displayPath(filePath),
        })),
        pins: this.pins,
      },
    });
  }

  addPaths(paths) {
    let added = 0;
    for (const filePath of paths) {
      if (!filePath) {
        continue;
      }
      let isDirectory = false;
      try {
        isDirectory = fs.statSync(filePath).isDirectory();
      } catch (_) {
        continue;
      }
      if (!isDirectory && !isSupportedFile(filePath)) {
        continue;
      }
      const normalized = path.resolve(filePath);
      if (!this.basket.includes(normalized)) {
        this.basket.push(normalized);
        added += 1;
      }
    }
    if (added > 0) {
      this.state.status = `Added ${added} file${added === 1 ? '' : 's'} to basket.`;
      this.state.error = '';
      this.state.warnings = [];
      this.state.loadWarnings = [];
      this.postState();
      const config = vscode.workspace.getConfiguration('orgMcpSearch');
      if (config.get('autoIndexOnAdd', true)) {
        this.indexBasket();
        return;
      }
    } else {
      this.postState();
    }
  }

  removePath(filePath) {
    this.basket = this.basket.filter((item) => item !== filePath);
    this.state.warnings = [];
    this.state.loadWarnings = [];
    this.state.status = 'Removed file from basket.';
    this.postState();
  }

  clearBasket() {
    this.basket = [];
    this.state.results = [];
    this.state.warnings = [];
    this.state.loadWarnings = [];
    this.state.status = 'Basket cleared.';
    this.postState();
  }

  startPinsWatcher() {
    if (this.pinsWatcher) {
      return;
    }
    try {
      this.pinsWatcher = fs.watchFile(defaultPinsFilePath(), { interval: 1000 }, () => {
        this.refreshPins();
      });
    } catch (_) {
      this.pinsWatcher = null;
    }
  }

  pinsInWorkspace(pinPath) {
    const folders = vscode.workspace.workspaceFolders || [];
    if (folders.length === 0) {
      return true;
    }
    return folders.some((folder) => {
      const root = folder.uri.fsPath;
      return pinPath === root || pinPath.startsWith(root + path.sep);
    });
  }

  readPinsFile() {
    try {
      const decoded = JSON.parse(fs.readFileSync(defaultPinsFilePath(), 'utf8'));
      if (!Array.isArray(decoded.pins)) {
        return [];
      }
      return decoded.pins.filter((pin) => pin && pin.path && pin.uid);
    } catch (_) {
      return [];
    }
  }

  writePinsFile(pins) {
    const pinsPath = defaultPinsFilePath();
    fs.mkdirSync(path.dirname(pinsPath), { recursive: true });
    const tmp = pinsPath + '.tmp';
    fs.writeFileSync(tmp, JSON.stringify({ pins }, null, 2) + '\n');
    fs.renameSync(tmp, pinsPath);
  }

  async refreshPins() {
    if (this.pinsRefreshing) {
      return;
    }
    this.pinsRefreshing = true;
    try {
      const pins = this.readPinsFile().filter((pin) => this.pinsInWorkspace(pin.path));
      const resolved = [];
      for (const pin of pins) {
        resolved.push(await this.resolvePin(pin));
      }
      this.pins = resolved;
    } finally {
      this.pinsRefreshing = false;
    }
    this.postState();
  }

  async resolvePin(pin) {
    let mtimeMs = 0;
    try {
      mtimeMs = fs.statSync(pin.path).mtimeMs;
    } catch (_) {
      // Missing file: resolve as unresolved below without caching.
    }
    const key = pin.path + '\0' + pin.uid;
    const hit = this.pinCache.get(key);
    if (hit && hit.mtimeMs === mtimeMs) {
      return hit.value;
    }
    let item = null;
    if (mtimeMs) {
      try {
        const { stdout } = await this.runCLI(['item', pin.uid, '--path', pin.path], undefined, 15000);
        item = JSON.parse(stdout.trim().split('\n').pop());
      } catch (_) {
        item = null;
      }
    }
    const value = item ? {
      path: pin.path,
      uid: pin.uid,
      preview: item.preview || '',
      status: item.status || '',
      type: item.type || '',
      line: Number(item.line) || 0,
      display: this.displayPath(pin.path),
    } : {
      path: pin.path,
      uid: pin.uid,
      preview: '',
      status: '',
      type: '',
      line: 0,
      display: this.displayPath(pin.path),
      unresolved: true,
    };
    if (mtimeMs) {
      this.pinCache.set(key, { mtimeMs, value });
    }
    return value;
  }

  removePin(pin) {
    if (!pin || !pin.path || !pin.uid) {
      return;
    }
    const pins = this.readPinsFile().filter((p) => !(p.path === pin.path && p.uid === pin.uid));
    this.writePinsFile(pins);
    this.pinCache.delete(pin.path + '\0' + pin.uid);
    this.refreshPins();
  }

  openPin(pin) {
    if (!pin || !pin.path) {
      return;
    }
    this.openResult({ file: pin.path, line: pin.line || 1 });
  }

  async pickFiles() {
    const uris = await vscode.window.showOpenDialog({
      canSelectMany: true,
      openLabel: 'Add to Basket',
      filters: { 'Org / Markdown': ['org', 'md', 'markdown'] },
    });
    if (!uris || uris.length === 0) {
      return;
    }
    this.addPaths(uris.map((uri) => uri.fsPath));
  }

  async pickFolder() {
    const uris = await vscode.window.showOpenDialog({
      canSelectMany: true,
      canSelectFolders: true,
      canSelectFiles: false,
      openLabel: 'Add Folder to Basket',
    });
    if (!uris || uris.length === 0) {
      return;
    }
    this.addPaths(uris.map((uri) => uri.fsPath));
  }

  addCurrentFile() {
    const editor = vscode.window.activeTextEditor;
    if (!editor) {
      vscode.window.showWarningMessage('Org MCP Search: no active editor.');
      return;
    }
    const filePath = editor.document.uri.fsPath;
    if (!isSupportedFile(filePath)) {
      vscode.window.showWarningMessage('Org MCP Search: active file is not .org, .md, or .markdown.');
      return;
    }
    this.addPaths([filePath]);
  }

  runCLI(args, stdinText, timeoutMs = 120000) {
    const config = vscode.workspace.getConfiguration('orgMcpSearch');
    const binary = config.get('binaryPath', 'org-mcp');
    const firstFolder = vscode.workspace.workspaceFolders && vscode.workspace.workspaceFolders[0];
    const cwd = firstFolder ? firstFolder.uri.fsPath : undefined;

    return new Promise((resolve, reject) => {
      let child;
      try {
        child = spawn(binary, args, { cwd, stdio: ['pipe', 'pipe', 'pipe'] });
      } catch (error) {
        reject(new Error(`Failed to start ${binary}: ${error.message}`));
        return;
      }
      let stdout = '';
      let stderr = '';
      let settled = false;
      const finish = (error, value) => {
        if (settled) {
          return;
        }
        settled = true;
        clearTimeout(timer);
        if (error) {
          reject(error);
        } else {
          resolve(value);
        }
      };
      const timer = setTimeout(() => {
        try {
          child.kill('SIGTERM');
        } catch (_) {
          // Ignore kill errors; the timeout error below is what matters.
        }
        finish(new Error(`${binary} ${args[0] || ''} timed out after ${Math.round(timeoutMs / 1000)}s`));
      }, timeoutMs);
      if (child.stdin) {
        child.stdin.on('error', () => {
          // The child may close stdin early; the exit code/stdout still decide
          // whether the command succeeded.
        });
      }
      child.stdout.on('data', (chunk) => { stdout += chunk.toString(); });
      child.stderr.on('data', (chunk) => { stderr += chunk.toString(); });
      child.on('error', (error) => {
        finish(new Error(`Failed to run ${binary}: ${error.message}`));
      });
      child.on('close', (code) => {
        if (code !== 0) {
          const detail = (stderr || stdout).trim();
          finish(new Error(detail || `${binary} exited with code ${code}`));
          return;
        }
        finish(null, { stdout, stderr });
      });
      if (stdinText !== undefined) {
        child.stdin.end(stdinText);
      } else {
        child.stdin.end();
      }
    });
  }

  async search(query, limitValue, embeddingMethodValue, rerankValue) {
    const trimmed = (query || '').trim();
    if (!trimmed) {
      this.state.error = 'Enter a search query.';
      this.postState();
      return;
    }
    if (this.basket.length === 0) {
      this.state.error = 'Basket is empty. Add some Org/Markdown files first.';
      this.postState();
      return;
    }
    if (this.state.indexing) {
      this.state.error = 'Embedding generation is still running; wait for it to finish.';
      this.postState();
      return;
    }
    const config = vscode.workspace.getConfiguration('orgMcpSearch');
    const fallbackLimit = Math.max(1, Number(config.get('limit', 10)) || 10);
    const parsedLimit = Number.parseInt(limitValue, 10);
    const limit = Number.isFinite(parsedLimit) && parsedLimit > 0 ? parsedLimit : fallbackLimit;
    const methodValue = embeddingMethodValue || config.get('embeddingMethod', 'depth1');
    const embeddingMethod = methodValue === 'node' ? 'node' : 'depth1';
    let rerank = this.state.rerank;
    if (typeof rerankValue === 'boolean') {
      rerank = rerankValue;
    } else if (rerankValue === 'true' || rerankValue === 'on' || rerankValue === '1') {
      rerank = true;
    } else if (rerankValue === 'false' || rerankValue === 'off' || rerankValue === '0') {
      rerank = false;
    } else {
      rerank = this.state.rerank;
    }
    this.state = {
      ...this.state,
      query: trimmed,
      limit,
      embeddingMethod,
      rerank,
      reranked: false,
      results: [],
      warnings: [],
      status: 'Searching basket...',
      error: '',
      busy: true,
    };
    this.postState();

    try {
      const args = [
        'search',
        '--format', 'json',
        '--limit', String(limit),
        '--embedding-method', embeddingMethod,
      ];
      if (rerank) {
        args.push('--rerank');
      }
      args.push('--paths-from', '-', trimmed);
      const { stdout } = await this.runCLI(
        args,
        this.basket.join('\n') + '\n'
      );
      const parsed = JSON.parse(stdout);
      const results = Array.isArray(parsed.results) ? parsed.results : [];
      const rawWarnings = Array.isArray(parsed.warnings) ? parsed.warnings : [];
      const skippedWarnings = rawWarnings.filter(isLoadWarning);
      const searchWarnings = rawWarnings.filter((warning) => !isLoadWarning(warning));
      const reranked = parsed.reranked === true;
      const suffix = results.length === 1 ? '' : 'es';
      this.state = {
        ...this.state,
        results,
        warnings: searchWarnings,
        loadWarnings: skippedWarnings.length > 0 ? skippedWarnings : this.state.loadWarnings,
        reranked,
        status: results.length === 0
          ? 'No matching items.'
          : `Showing top ${results.length} match${suffix} (${embeddingMethod}${reranked ? ', reranked' : ''}).`,
        error: '',
        busy: false,
      };
    } catch (error) {
      this.state = {
        ...this.state,
        busy: false,
        status: '',
        error: error.message || String(error),
      };
    }
    this.postState();
  }

  async indexBasket() {
    if (this.basket.length === 0) {
      this.state.error = 'Basket is empty. Add some Org/Markdown files first.';
      this.postState();
      return;
    }
    if (this.state.indexing) {
      this.indexAgain = true;
      return;
    }
    this.state = {
      ...this.state,
      indexing: true,
      status: `Generating embeddings for ${this.basket.length} file(s)...`,
      error: '',
    };
    this.postState();

    try {
      const { stdout } = await this.runCLI(
        ['embed', '--json', '--paths-from', '-'],
        this.basket.join('\n') + '\n',
        600000
      );
      const parsed = JSON.parse(stdout);
      const files = Array.isArray(parsed.files) ? parsed.files : [];
      const generated = files.reduce((sum, file) => sum + (Number(file.generated) || 0), 0);
      const reused = files.reduce((sum, file) => sum + (Number(file.reused) || 0), 0);
      const warnings = Array.isArray(parsed.warnings) ? parsed.warnings : [];
      this.state = {
        ...this.state,
        indexing: false,
        status: `Indexed ${files.length} file(s): ${generated} generated, ${reused} reused.`,
        warnings,
        loadWarnings: warnings,
        error: '',
      };
    } catch (error) {
      this.state = {
        ...this.state,
        indexing: false,
        status: '',
        error: error.message || String(error),
      };
    }
    this.postState();
    if (this.indexAgain) {
      this.indexAgain = false;
      this.indexBasket();
    }
  }

  async openResult(result) {
    if (!result || !result.file) {
      return;
    }
    const uri = vscode.Uri.file(result.file);
    const document = await vscode.workspace.openTextDocument(uri);
    const line = Math.max(0, (Number(result.line) || 1) - 1);
    await vscode.window.showTextDocument(document, {
      selection: new vscode.Range(line, 0, line, 0),
      viewColumn: vscode.ViewColumn.One,
    });
  }

  handleMessage(message) {
    if (!message || typeof message.type !== 'string') {
      return;
    }
    switch (message.type) {
      case 'addFiles':
        this.pickFiles();
        break;
      case 'addFolder':
        this.pickFolder();
        break;
      case 'addCurrent':
        this.addCurrentFile();
        break;
      case 'remove':
        this.removePath(message.path);
        break;
      case 'clear':
        this.clearBasket();
        break;
      case 'index':
        this.indexBasket();
        break;
      case 'search':
        this.search(message.query, message.limit, message.embeddingMethod, message.rerank);
        break;
      case 'open':
        this.openResult(message.result);
        break;
      case 'openPin':
        this.openPin(message.pin);
        break;
      case 'unpin':
        this.removePin(message.pin);
        break;
      case 'refreshPins':
        this.refreshPins();
        break;
      default:
        break;
    }
  }

  getHtml(webview) {
    const nonce = String(Math.random()).slice(2) + String(Date.now());
    return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-${nonce}';">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<style>
  body { font-family: var(--vscode-font-family); font-size: var(--vscode-font-size); color: var(--vscode-foreground); padding: 8px; }
  button { background: var(--vscode-button-background); color: var(--vscode-button-foreground); border: 0; padding: 4px 8px; cursor: pointer; border-radius: 2px; }
  button:hover { background: var(--vscode-button-hoverBackground); }
  button.secondary { background: var(--vscode-button-secondaryBackground); color: var(--vscode-button-secondaryForeground); }
  button:disabled { opacity: 0.5; cursor: default; }
  .toolbar { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 10px; }
  .section { margin: 10px 0; }
  .section-title { font-weight: 600; margin-bottom: 4px; display: flex; justify-content: space-between; align-items: center; }
  .basket-item, .result-item { border: 1px solid var(--vscode-panel-border); border-radius: 3px; padding: 6px; margin-bottom: 4px; }
  .basket-row { display: flex; justify-content: space-between; gap: 8px; align-items: center; }
  .path { overflow-wrap: anywhere; }
  .remove { padding: 1px 6px; }
  .search-row { display: flex; gap: 6px; margin-top: 8px; }
  .search-options { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 6px 8px; align-items: center; margin-bottom: 10px; font-size: 0.95em; }
  .search-options label { text-align: left; white-space: nowrap; }
  .search-options input, .search-options select { width: 100%; min-width: 0; box-sizing: border-box; }
  .search-options input[type="checkbox"] { width: auto; }
  .checkbox-row { display: flex; align-items: center; gap: 6px; }
  input[type="text"] { flex: 1; min-width: 0; background: var(--vscode-input-background); color: var(--vscode-input-foreground); border: 1px solid var(--vscode-input-border); padding: 4px 6px; }
  input[type="number"], select { background: var(--vscode-input-background); color: var(--vscode-input-foreground); border: 1px solid var(--vscode-input-border); padding: 3px 4px; }
  .status-line { display: flex; align-items: center; gap: 6px; }
  .status-line .status { flex: 1; min-width: 0; }
  .status { color: var(--vscode-descriptionForeground); margin: 6px 0; }
  .error { color: var(--vscode-errorForeground); white-space: pre-wrap; margin: 6px 0; }
  .warnings { color: var(--vscode-editorWarningForeground); white-space: pre-wrap; margin: 6px 0; font-size: 0.95em; }
  .warning-info { padding: 1px 6px; font-size: 0.9em; }
  [hidden] { display: none !important; }
  .result-item { cursor: pointer; }
  .result-item:hover { background: var(--vscode-list-hoverBackground); }
  .pin-item { cursor: pointer; }
  .pin-item:hover { background: var(--vscode-list-hoverBackground); }
  .pin-item .pin-uid { color: var(--vscode-descriptionForeground); }
  .result-head { display: flex; gap: 6px; align-items: baseline; }
  .score { color: var(--vscode-descriptionForeground); font-variant-numeric: tabular-nums; }
  .kind { color: var(--vscode-textLink-foreground); }
  .result-location { overflow-wrap: anywhere; color: var(--vscode-descriptionForeground); font-size: 0.95em; }
  .result-preview { margin-top: 3px; overflow-wrap: anywhere; }
  pre.snippet { margin: 4px 0 0; white-space: pre-wrap; font-family: var(--vscode-editor-font-family); font-size: 0.9em; color: var(--vscode-descriptionForeground); max-height: 120px; overflow: auto; }
  .empty { color: var(--vscode-descriptionForeground); font-style: italic; }
</style>
</head>
<body>
  <div class="search-options">
    <label for="topK">Top K</label>
    <input id="topK" type="number" min="1" step="1" value="10" />
    <label for="embeddingMethod">Strategy</label>
    <select id="embeddingMethod">
      <option value="depth1">depth1 (items with children)</option>
      <option value="node">node (all items, own content)</option>
    </select>
    <label for="rerank">Rerank</label>
    <label class="checkbox-row" for="rerank"><input id="rerank" type="checkbox" /> Rerank results</label>
  </div>

  <div class="toolbar">
    <button id="addFiles">Add Files...</button>
    <button id="addFolder" class="secondary">Add Folder...</button>
    <button id="addCurrent" class="secondary">Add Current File</button>
    <button id="indexBasket" class="secondary" title="Generate/update embeddings for all basket files">Generate Embeddings</button>
  </div>

  <div class="section">
    <div class="section-title"><span>Pinned</span><button id="refreshPins" class="secondary">Refresh</button></div>
    <div id="pins"></div>
  </div>

  <div class="section">
    <div class="section-title"><span>Basket <span id="basketCount">0</span></span><button id="clearBasket" class="secondary">Clear</button></div>
    <div id="basket"></div>
  </div>

  <div class="section">
    <div class="search-row">
      <input id="query" type="text" placeholder="Ask your Org/Markdown docs..." />
      <button id="search">Search</button>
    </div>
    <div class="status-line">
      <div id="status" class="status"></div>
      <button id="warningInfo" class="secondary warning-info" hidden title="Show indexing warnings">ⓘ <span id="warningCount">0</span></button>
    </div>
    <div id="loadWarnings" class="warnings" hidden></div>
    <div id="error" class="error"></div>
    <div id="warnings" class="warnings"></div>
  </div>

  <div id="results"></div>

  <script nonce="${nonce}">
    const vscode = acquireVsCodeApi();
    const basketEl = document.getElementById('basket');
    const basketCountEl = document.getElementById('basketCount');
    const pinsEl = document.getElementById('pins');
    const statusEl = document.getElementById('status');
    const errorEl = document.getElementById('error');
    const warningsEl = document.getElementById('warnings');
    const loadWarningsEl = document.getElementById('loadWarnings');
    const warningInfoEl = document.getElementById('warningInfo');
    const warningCountEl = document.getElementById('warningCount');
    const resultsEl = document.getElementById('results');
    const queryEl = document.getElementById('query');
    const topKEl = document.getElementById('topK');
    const embeddingMethodEl = document.getElementById('embeddingMethod');
    const rerankEl = document.getElementById('rerank');
    let inputsInitialized = false;
    let warningsOpen = false;
    let currentState = { basket: [], pins: [], results: [], warnings: [], loadWarnings: [], status: '', error: '', busy: false, indexing: false, limit: 10, embeddingMethod: 'depth1', rerank: false, reranked: false };

    function button(label, className, onClick) {
      const el = document.createElement('button');
      el.textContent = label;
      if (className) el.className = className;
      el.addEventListener('click', onClick);
      return el;
    }

    function renderBasket() {
      basketEl.innerHTML = '';
      basketCountEl.textContent = String(currentState.basket.length);
      if (currentState.basket.length === 0) {
        const empty = document.createElement('div');
        empty.className = 'empty';
        empty.textContent = 'No files selected.';
        basketEl.appendChild(empty);
        return;
      }
      for (const item of currentState.basket) {
        const row = document.createElement('div');
        row.className = 'basket-item basket-row';
        const name = document.createElement('span');
        name.className = 'path';
        name.textContent = item.display || item.path;
        name.title = item.path;
        const remove = button('Remove', 'secondary remove', () => vscode.postMessage({ type: 'remove', path: item.path }));
        row.appendChild(name);
        row.appendChild(remove);
        basketEl.appendChild(row);
      }
    }

    function renderPins() {
      pinsEl.innerHTML = '';
      const pins = Array.isArray(currentState.pins) ? currentState.pins : [];
      if (pins.length === 0) {
        const empty = document.createElement('div');
        empty.className = 'empty';
        empty.textContent = 'No pinned items. Ask the agent to pin_item a UID.';
        pinsEl.appendChild(empty);
        return;
      }
      for (const pin of pins) {
        const row = document.createElement('div');
        row.className = 'basket-item basket-row pin-item';
        row.title = (pin.display || pin.path) + ':' + (pin.line || 1);
        row.addEventListener('click', () => vscode.postMessage({ type: 'openPin', pin }));
        const label = document.createElement('span');
        label.className = 'path';
        if (pin.unresolved) {
          label.textContent = pin.uid + ' (unresolved)';
        } else {
          const text = document.createElement('span');
          text.textContent = (pin.status ? pin.status + ' ' : '') + (pin.preview || pin.uid);
          const uid = document.createElement('span');
          uid.className = 'pin-uid';
          uid.textContent = ' (' + pin.uid + ')';
          label.appendChild(text);
          label.appendChild(uid);
        }
        const remove = button('×', 'secondary remove', (event) => {
          event.stopPropagation();
          vscode.postMessage({ type: 'unpin', pin });
        });
        remove.title = 'Unpin';
        row.appendChild(label);
        row.appendChild(remove);
        pinsEl.appendChild(row);
      }
    }

    function renderResults() {
      resultsEl.innerHTML = '';
      for (const result of currentState.results) {
        const card = document.createElement('div');
        card.className = 'result-item';
        card.addEventListener('click', () => vscode.postMessage({ type: 'open', result }));
        const head = document.createElement('div');
        head.className = 'result-head';
        if (!currentState.reranked) {
          const score = document.createElement('span');
          score.className = 'score';
          score.textContent = Number(result.score || 0).toFixed(4);
          head.appendChild(score);
        }
        const kind = document.createElement('span');
        kind.className = 'kind';
        kind.textContent = '[' + (result.kind || '') + ']';
        head.appendChild(kind);
        const loc = document.createElement('div');
        loc.className = 'result-location';
        loc.textContent = (result.relative_path || result.file || '') + ':' + (result.line || 1);
        const preview = document.createElement('div');
        preview.className = 'result-preview';
        preview.textContent = result.preview || '';
        card.appendChild(head);
        card.appendChild(loc);
        card.appendChild(preview);
        if (result.snippet) {
          const pre = document.createElement('pre');
          pre.className = 'snippet';
          pre.textContent = result.snippet;
          card.appendChild(pre);
        }
        resultsEl.appendChild(card);
      }
      if (currentState.results.length === 0 && currentState.query && !currentState.busy && !currentState.error) {
        const empty = document.createElement('div');
        empty.className = 'empty';
        empty.textContent = 'No results.';
        resultsEl.appendChild(empty);
      }
    }

    function render() {
      renderPins();
      renderBasket();
      renderResults();
      statusEl.textContent = currentState.status || '';
      errorEl.textContent = currentState.error || '';
      warningsEl.textContent = (currentState.warnings || []).map((w) => 'Warning: ' + w).join('\\n');
      const loadWarnings = Array.isArray(currentState.loadWarnings) ? currentState.loadWarnings : [];
      warningInfoEl.hidden = loadWarnings.length === 0;
      warningInfoEl.title = loadWarnings.length === 1 ? '1 indexing warning' : loadWarnings.length + ' indexing warnings';
      warningCountEl.textContent = String(loadWarnings.length);
      loadWarningsEl.hidden = !(warningsOpen && loadWarnings.length > 0);
      loadWarningsEl.textContent = loadWarnings.map((w) => 'Warning: ' + w).join('\\n');
      document.getElementById('indexBasket').disabled = currentState.indexing || currentState.busy;
      document.getElementById('search').disabled = currentState.busy || currentState.indexing;
      document.getElementById('addFiles').disabled = currentState.busy || currentState.indexing;
      document.getElementById('addFolder').disabled = currentState.busy || currentState.indexing;
      document.getElementById('addCurrent').disabled = currentState.busy || currentState.indexing;
      queryEl.disabled = currentState.busy || currentState.indexing;
      topKEl.disabled = currentState.busy || currentState.indexing;
      embeddingMethodEl.disabled = currentState.busy || currentState.indexing;
      rerankEl.disabled = currentState.busy || currentState.indexing;
    }

    function submitSearch() {
      vscode.postMessage({
        type: 'search',
        query: queryEl.value,
        limit: topKEl.value,
        embeddingMethod: embeddingMethodEl.value,
        rerank: rerankEl.checked,
      });
    }

    document.getElementById('addFiles').addEventListener('click', () => vscode.postMessage({ type: 'addFiles' }));
    document.getElementById('addFolder').addEventListener('click', () => vscode.postMessage({ type: 'addFolder' }));
    document.getElementById('addCurrent').addEventListener('click', () => vscode.postMessage({ type: 'addCurrent' }));
    document.getElementById('indexBasket').addEventListener('click', () => vscode.postMessage({ type: 'index' }));
    document.getElementById('clearBasket').addEventListener('click', () => vscode.postMessage({ type: 'clear' }));
    document.getElementById('refreshPins').addEventListener('click', () => vscode.postMessage({ type: 'refreshPins' }));
    warningInfoEl.addEventListener('click', () => {
      warningsOpen = !warningsOpen;
      render();
    });
    document.getElementById('search').addEventListener('click', submitSearch);
    topKEl.addEventListener('wheel', (event) => {
      if (topKEl.disabled || event.deltaY === 0) {
        return;
      }
      event.preventDefault();
      const current = Math.max(1, Number.parseInt(topKEl.value, 10) || 1);
      topKEl.value = String(Math.max(1, current + (event.deltaY < 0 ? 1 : -1)));
    }, { passive: false });
    queryEl.addEventListener('keydown', (event) => {
      if (event.key === 'Enter') {
        submitSearch();
      }
    });

    window.addEventListener('message', (event) => {
      const message = event.data;
      if (message && message.type === 'state') {
        currentState = message.state;
        if (!inputsInitialized) {
          if (Number.isFinite(Number(currentState.limit)) && Number(currentState.limit) > 0) {
            topKEl.value = String(currentState.limit);
          }
          if (currentState.embeddingMethod === 'node' || currentState.embeddingMethod === 'depth1') {
            embeddingMethodEl.value = currentState.embeddingMethod;
          }
          rerankEl.checked = currentState.rerank === true;
          inputsInitialized = true;
        }
        if (currentState.query && !queryEl.value) {
          queryEl.value = currentState.query;
        }
        render();
      }
    });
  </script>
</body>
</html>`;
  }
}

function activate(context) {
  const provider = new BasketSearchProvider();
  context.subscriptions.push(
    vscode.window.registerWebviewViewProvider('orgMcpSearch.view', provider, {
      webviewOptions: { retainContextWhenHidden: true },
    })
  );
  context.subscriptions.push(
    vscode.commands.registerCommand('orgMcpSearch.addFiles', () => provider.pickFiles()),
    vscode.commands.registerCommand('orgMcpSearch.addFolder', () => provider.pickFolder()),
    vscode.commands.registerCommand('orgMcpSearch.addCurrentFile', () => provider.addCurrentFile()),
    vscode.commands.registerCommand('orgMcpSearch.searchBasket', async () => {
      const query = await vscode.window.showInputBox({ prompt: 'Org MCP semantic search query' });
      if (query !== undefined) {
        await provider.search(query);
      }
    })
  );
}

function deactivate() {}

module.exports = { activate, deactivate };
