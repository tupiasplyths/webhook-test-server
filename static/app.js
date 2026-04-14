let cmModules = null;

async function loadCM() {
    if (cmModules) return cmModules;
    const results = await Promise.all([
        import('https://esm.sh/codemirror@6?bundle').catch(() => null),
        import('https://esm.sh/@codemirror/view@6').catch(() => null),
        import('https://esm.sh/@codemirror/state@6').catch(() => null),
        import('https://esm.sh/@codemirror/language@6').catch(() => null),
        import('https://esm.sh/@codemirror/commands@6').catch(() => null),
        import('https://esm.sh/@codemirror/lang-javascript@6').catch(() => null),
        import('https://esm.sh/@codemirror/theme-one-dark@6').catch(() => null),
        import('https://esm.sh/@codemirror/autocomplete@6').catch(() => null),
        import('https://esm.sh/@codemirror/search@6').catch(() => null),
        import('https://esm.sh/@codemirror/lint@6').catch(() => null),
    ]);
    const [cmPkg, viewPkg, statePkg, langPkg, cmdPkg, jsPkg, themePkg, autoPkg, searchPkg, lintPkg] = results;

    if (!viewPkg || !statePkg) return null;

    const { EditorView, keymap, lineNumbers, highlightActiveLineGutter, highlightSpecialChars, drawSelection, highlightActiveLine } = viewPkg;
    const { EditorState } = statePkg;
    const { indentOnInput, bracketMatching, foldGutter } = langPkg || {};
    const { defaultKeymap, historyKeymap, indentWithTab, history } = cmdPkg || {};
    const { javascript } = jsPkg || {};
    const { oneDark } = themePkg || {};
    const { autocompletion, closeBrackets, closeBracketsKeymap, completionKeymap } = autoPkg || {};
    const { highlightSelectionMatches, searchKeymap } = searchPkg || {};
    const { lintKeymap } = lintPkg || {};

    let basicSetup;
    if (cmPkg && cmPkg.basicSetup) {
        basicSetup = cmPkg.basicSetup;
    } else {
        const exts = [];
        if (lineNumbers) exts.push(lineNumbers());
        if (highlightActiveLineGutter) exts.push(highlightActiveLineGutter());
        if (highlightSpecialChars) exts.push(highlightSpecialChars());
        if (history) exts.push(history());
        if (foldGutter) exts.push(foldGutter());
        if (drawSelection) exts.push(drawSelection());
        if (EditorState && EditorState.allowMultipleSelections) exts.push(EditorState.allowMultipleSelections.of(true));
        if (indentOnInput) exts.push(indentOnInput());
        if (bracketMatching) exts.push(bracketMatching());
        if (closeBrackets) exts.push(closeBrackets());
        if (autocompletion) exts.push(autocompletion());
        if (highlightActiveLine) exts.push(highlightActiveLine());
        if (highlightSelectionMatches) exts.push(highlightSelectionMatches());
        const km = [];
        if (defaultKeymap) km.push(...defaultKeymap);
        if (searchKeymap) km.push(...searchKeymap);
        if (historyKeymap) km.push(...historyKeymap);
        if (lintKeymap) km.push(...lintKeymap);
        if (completionKeymap) km.push(...completionKeymap);
        if (km.length) exts.push(keymap.of(km));
        basicSetup = exts;
    }

    cmModules = {
        EditorView, basicSetup, javascript, oneDark,
        keymap: viewPkg.keymap, EditorState,
        indentWithTab,
        rectangularSelection: viewPkg.rectangularSelection,
        crosshairCursor: viewPkg.crosshairCursor,
    };
    return cmModules;
}

const API = '/api/webhooks';
let currentWebhookId = null;
let currentTab = 'requests';
let pollTimer = null;
let editorView = null;

function $(sel) { return document.querySelector(sel); }
function $$(sel) { return document.querySelectorAll(sel); }

function showToast(msg) {
    const t = $('#toast');
    t.textContent = msg;
    t.classList.remove('hidden');
    setTimeout(() => t.classList.add('hidden'), 2500);
}

async function api(path, opts = {}) {
    const res = await fetch(path, {
        ...opts,
        headers: { 'Content-Type': 'application/json', ...opts.headers },
    });
    if (res.status === 204) return null;
    if (opts.method === 'DELETE') return null;
    const t = await res.text();
    if (!t) return null;
    try {
        return JSON.parse(t);
    } catch (e) {
        console.error('Failed to parse JSON', t);
        return null;
    }
}

async function createEditor() {
    const container = $('#script-editor');
    if (editorView) {
        editorView.destroy();
    }

    const cm = await loadCM();
    if (!cm.EditorView || !cm.EditorState) {
        container.innerHTML = '<p class="empty-state">Failed to load code editor. Check your network connection.</p>';
        return null;
    }

    const saveBinding = cm.keymap.of([{
        key: 'Mod-s',
        run: () => { saveScript(); return true; },
        preventDefault: true,
    }]);

    const extensions = [cm.basicSetup];
    if (cm.javascript) extensions.push(cm.javascript());
    if (cm.oneDark) extensions.push(cm.oneDark);
    extensions.push(cm.keymap.of([cm.indentWithTab]));
    if (cm.rectangularSelection) extensions.push(cm.rectangularSelection());
    if (cm.crosshairCursor) extensions.push(cm.crosshairCursor());
    extensions.push(saveBinding);
    extensions.push(cm.EditorView.lineWrapping);

    const state = cm.EditorState.create({
        doc: '',
        extensions,
    });

    editorView = new cm.EditorView({
        state,
        parent: container,
    });

    return editorView;
}

async function loadWebhooks() {
    const hooks = await api(API);
    const list = $('#webhook-list');
    if (!hooks || hooks.length === 0) {
        list.innerHTML = '<p class="empty-state">No webhooks yet. Create one to get started.</p>';
        return;
    }
    list.innerHTML = hooks.map(h => `
        <div class="webhook-item ${h.id === currentWebhookId ? 'active' : ''}" data-id="${h.id}">
            <div class="wh-name">${esc(h.name)}</div>
            <div class="wh-path">${esc(h.path)}</div>
            <div class="wh-count">${h.requests_count} request${h.requests_count !== 1 ? 's' : ''}</div>
        </div>
    `).join('');
    $$('.webhook-item').forEach(el => {
        el.addEventListener('click', () => selectWebhook(el.dataset.id));
    });
}

async function createWebhook() {
    const name = 'Webhook ' + new Date().toLocaleTimeString();
    const hook = await api(API, {
        method: 'POST',
        body: JSON.stringify({ name }),
    });
    if (hook) {
        currentWebhookId = hook.id;
        await loadWebhooks();
        selectWebhook(hook.id);
        showToast('Webhook created! URL: ' + hook.url);
    }
}

async function deleteWebhook() {
    if (!currentWebhookId) return;
    if (!confirm('Delete this webhook?')) return;
    await api(`${API}/${currentWebhookId}`, { method: 'DELETE' });
    currentWebhookId = null;
    stopPolling();
    await loadWebhooks();
    showNoSelection();
    showToast('Webhook deleted');
}

async function selectWebhook(id) {
    currentWebhookId = id;
    stopPolling();
    $('#no-selection').classList.add('hidden');
    $('#webhook-detail').classList.remove('hidden');
    await loadWebhooks();
    await loadDetail();
    await loadRequests();
    startPolling();
}

function showNoSelection() {
    $('#no-selection').classList.remove('hidden');
    $('#webhook-detail').classList.add('hidden');
}

async function loadDetail() {
    const hooks = await api(API);
    const hook = hooks.find(h => h.id === currentWebhookId);
    if (!hook) { showNoSelection(); return; }
    $('#detail-name').textContent = hook.name;
    $('#detail-url').textContent = hook.url;
}

async function loadScript() {
    const data = await api(`${API}/${currentWebhookId}/script`);
    if (data) {
        if (editorView) {
            editorView.dispatch({
                changes: { from: 0, to: editorView.state.doc.length, insert: data.script || '' },
            });
        }
    }
}

async function saveScript() {
    if (!editorView || !currentWebhookId) return;
    const script = editorView.state.doc.toString();
    await api(`${API}/${currentWebhookId}/script`, {
        method: 'PUT',
        body: JSON.stringify({ script }),
    });
    showToast('Script saved');
}

async function resetScript() {
    if (!confirm('Reset script to default?')) return;
    const defaultScript = `var method = request.method;
var body = request.body;
return {
  status: 200,
  body: "Received " + method + " request. Body: " + body
};`;
    if (editorView) {
        editorView.dispatch({
            changes: { from: 0, to: editorView.state.doc.length, insert: defaultScript },
        });
    }
    await saveScript();
}

async function loadRequests() {
    if (!currentWebhookId) return;
    const reqs = await api(`${API}/${currentWebhookId}/requests`);
    const list = $('#requests-list');
    const countEl = $('#requests-count');

    if (!reqs || reqs.length === 0) {
        list.innerHTML = '<p class="empty-state">No requests received yet.</p>';
        countEl.textContent = '';
        $('#request-detail').classList.add('hidden');
        return;
    }

    countEl.textContent = `${reqs.length} request${reqs.length !== 1 ? 's' : ''}`;
    list.innerHTML = reqs.reverse().map(r => {
        const escapedMethod = esc(r.method);
        const methodClass = r.method.replace(/[^a-zA-Z0-9]/g, '-');
        return `
            <div class="request-item" data-id="${esc(r.id)}">
                <span class="method-badge method-${methodClass}">${escapedMethod}</span>
                <span class="req-time">${new Date(r.timestamp).toLocaleTimeString()}</span>
                <span class="req-preview">${esc(truncate(r.body, 80))}</span>
            </div>
        `;
    }).join('');

    $$('.request-item').forEach(el => {
        el.addEventListener('click', () => showRequestDetail(el.dataset.id, reqs));
    });
}

async function clearRequests() {
    if (!currentWebhookId) return;
    await api(`${API}/${currentWebhookId}/requests`, { method: 'DELETE' });
    await loadRequests();
    showToast('Requests cleared');
}

function showRequestDetail(id, reqs) {
    const req = reqs.find(r => r.id === id);
    if (!req) return;

    $$('.request-item').forEach(el => el.classList.remove('active'));
    document.querySelector(`.request-item[data-id="${id}"]`)?.classList.add('active');

    const detail = $('#request-detail');
    detail.classList.remove('hidden');

    $('#req-detail-method').textContent = req.method;
    const methodClass = req.method.replace(/[^a-zA-Z0-9]/g, '-');
    $('#req-detail-method').className = `method-badge method-${methodClass}`;
    $('#req-detail-time').textContent = new Date(req.timestamp).toLocaleString();

    let headers = '';
    for (const [k, v] of Object.entries(req.headers || {})) {
        headers += `${k}: ${v}\n`;
    }
    $('#req-detail-headers').textContent = headers || '(none)';

    let query = '';
    for (const [k, v] of Object.entries(req.query || {})) {
        query += `${k}: ${v}\n`;
    }
    $('#req-detail-query').textContent = query || '(none)';

    let body = req.body || '(empty)';
    try {
        body = JSON.stringify(JSON.parse(req.body), null, 2);
    } catch {}
    $('#req-detail-body').textContent = body;
}

function startPolling() {
    stopPolling();
    pollTimer = setInterval(() => {
        if (currentWebhookId && currentTab === 'requests') {
            loadRequests();
        }
    }, 2000);
}

function stopPolling() {
    if (pollTimer) {
        clearInterval(pollTimer);
        pollTimer = null;
    }
}

function esc(s) {
    const d = document.createElement('div');
    d.textContent = s;
    return d.innerHTML;
}

function truncate(s, n) {
    if (!s) return '';
    return s.length > n ? s.substring(0, n) + '...' : s;
}

function copyUrl() {
    const url = $('#detail-url').textContent;
    navigator.clipboard.writeText(url).then(() => showToast('URL copied!'));
}

async function switchTab(tab) {
    currentTab = tab;
    $$('.tab').forEach(t => t.classList.toggle('active', t.dataset.tab === tab));
    $$('.tab-content').forEach(tc => tc.classList.remove('active'));
    $(`#tab-${tab}`).classList.add('active');

    if (tab === 'script') {
        if (!editorView) {
            await createEditor();
        }
        await loadScript();
        stopPolling();
    } else {
        loadRequests();
        startPolling();
    }
}

document.addEventListener('DOMContentLoaded', () => {
    $('#btn-create').addEventListener('click', createWebhook);
    $('#btn-delete').addEventListener('click', deleteWebhook);
    $('#btn-copy-url').addEventListener('click', copyUrl);
    $('#btn-save-script').addEventListener('click', saveScript);
    $('#btn-reset-script').addEventListener('click', resetScript);
    $('#btn-clear-requests').addEventListener('click', clearRequests);

    $$('.tab').forEach(t => {
        t.addEventListener('click', () => switchTab(t.dataset.tab));
    });

    loadWebhooks();
});