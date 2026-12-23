'use strict';

const vscode = require('vscode');
const { spawn } = require('child_process');
const fs = require('fs');
const path = require('path');

const SUPPORTED_EXTENSIONS = new Set(['.org', '.md', '.markdown']);

function isSupportedFile(filePath) {
  return SUPPORTED_EXTENSIONS.has(path.extname(filePath).toLowerCase());
}

function isLoadWarning(warning) {
  return /^skipped\b/i.test(String(warning || '').trim());
}

class BasketSearchProvider {
  constructor() {
    this.view = null;
    this.basket = []; // absolute paths, in-memory only for this extension session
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
    let currentState = { basket: [], results: [], warnings: [], loadWarnings: [], status: '', error: '', busy: false, indexing: false, limit: 10, embeddingMethod: 'depth1', rerank: false, reranked: false };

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
