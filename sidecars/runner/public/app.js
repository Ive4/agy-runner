(() => {
'use strict';

const SVG_NS = 'http://www.w3.org/2000/svg';

const ICON_PATHS = {
  play: ['M7 5v14l11-7z'],
  stop: ['M6 6h12v12H6z'],
  refresh: ['M21 12a9 9 0 1 1-2.64-6.36', 'M21 3v6h-6'],
  eye: ['M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7z', 'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z'],
  eyeOff: ['M17.94 17.94A10.07 10.07 0 0 1 12 20c-7 0-10-8-10-8a18.45 18.45 0 0 1 5.06-5.94', 'M9.9 4.24A9.12 9.12 0 0 1 12 4c7 0 10 8 10 8a18.5 18.5 0 0 1-2.16 3.19', 'm2 2 20 20'],
  external: ['M14 5h5v5', 'M10 14 19 5'],
  copy: ['M9 9h10v10H9z', 'M5 15H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h10a1 1 0 0 1 1 1v1'],
  package: ['M12 3l8 4.5v9L12 21l-8-4.5v-9z', 'M12 12l8-4.5', 'M12 12v9', 'M12 12L4 7.5'],
  download: ['M12 3v12', 'm7 10 5 5 5-5', 'M5 20h14'],
  folder: ['M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z'],
  bolt: ['M13 2 4 14h7l-1 8 10-12h-7z'],
  sparkles: ['M12 3l1.7 5.1L19 10l-5.3 1.9L12 17l-1.7-5.1L5 10l5.3-1.9z'],
  branch: ['M6 5a2 2 0 1 0 0 .01', 'M18 5a2 2 0 1 0 0 .01', 'M6 19a2 2 0 1 0 0 .01', 'M6 7v10', 'M18 7c0 4-6 3-12 8'],
  check: ['M5 12.5 9.5 17 19 7.5'],
  alert: ['M12 3 21 19H3z', 'M12 9v4', 'M12 16h.01'],
  chevronDown: ['m6 9 6 6 6-6'],
  chevronUp: ['m18 15-6-6-6 6'],
  chevronRight: ['m9 18 6-6-6-6'],
  close: ['M18 6 6 18', 'm6 6 12 12'],
  sliders: ['M4 7h10', 'M18 7h2', 'M4 17h4', 'M12 17h8', 'M14 5v4', 'M8 15v4'],
  settings: [
    'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z',
    'M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.01a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51h.01a1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.01a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z',
  ],
  collapseAll: ['m7 8 5-4 5 4', 'm7 16 5 4 5-4'],
  expandAll: ['m7 10 5 4 5-4', 'm7 14 5-4 5 4'],
};

const urlParams = new URLSearchParams(window.location.search || '');
const initialDemoParam = urlParams.get('demo') === '1';
const initialScenarioParam = urlParams.get('scenario') || '';
const hasSidecarHost = Boolean(window.sidecar);

if (!hasSidecarHost) {
  document.documentElement.dataset.standalone = 'true';
  document.documentElement.dataset.theme = urlParams.get('theme') === 'light' ? 'light' : 'dark';
}

const state = {
  workspacePath: '',
  workspacePaths: [],
  version: 0,
  view: null,
  demo: initialDemoParam,
  activeScenario: initialScenarioParam || 'daily',
  scenarios: [],
  onlyRunning: false,
  popoverOpen: false,
  popoverRepoId: null,
  popoverExpandedRepos: new Set(),
  footerExpanded: false,
  registering: false,
  busyKeys: new Set(),
  modal: null,
  theme: document.documentElement.dataset.theme || 'dark',
};

const el = {
  demoToolbar: document.getElementById('demo-toolbar'),
  header: document.getElementById('header'),
  controlStrip: document.getElementById('control-strip'),
  content: document.getElementById('content'),
  globalFooter: document.getElementById('global-footer'),
  popoverBackdrop: document.getElementById('popover-backdrop'),
  visibilityPopover: document.getElementById('visibility-popover'),
  modalRoot: document.getElementById('modal-root'),
  toast: document.getElementById('toast'),
};

let toastTimer = null;
let pollAbortController = null;
let pollLoopRunning = false;
let unmounted = false;

function h(tag, props = null, children = []) {
  const node = document.createElement(tag);
  let deferredValue = undefined;
  if (props) {
    for (const [key, value] of Object.entries(props)) {
      if (value === undefined || value === null || value === false) {
        continue;
      }
      if (key === 'className') {
        node.className = value;
      } else if (key === 'text') {
        node.textContent = value;
      } else if (key === 'title') {
        node.title = value;
      } else if (key === 'disabled') {
        node.disabled = Boolean(value);
      } else if (key === 'hidden') {
        node.hidden = Boolean(value);
      } else if (key === 'checked') {
        node.checked = Boolean(value);
      } else if (key === 'selected') {
        node.selected = Boolean(value);
      } else if (key === 'value') {
        deferredValue = value;
      } else if (key === 'onClick') {
        node.addEventListener('click', value);
      } else if (key === 'onInput') {
        node.addEventListener('input', value);
      } else if (key === 'onChange') {
        node.addEventListener('change', value);
      } else if (key === 'onKeyDown') {
        node.addEventListener('keydown', value);
      } else if (key.startsWith('aria-') || key.startsWith('data-')) {
        node.setAttribute(key, String(value));
      } else {
        node.setAttribute(key, String(value));
      }
    }
  }
  for (const child of children) {
    if (child === null || child === undefined || child === false) {
      continue;
    }
    if (typeof child === 'string') {
      node.appendChild(document.createTextNode(child));
    } else {
      node.appendChild(child);
    }
  }
  if (deferredValue !== undefined) {
    node.value = deferredValue;
  }
  return node;
}

function createIcon(name, extraClass = '') {
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '2');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('class', extraClass ? `icon ${extraClass}` : 'icon');
  svg.setAttribute('aria-hidden', 'true');
  const paths = ICON_PATHS[name] || [];
  for (const d of paths) {
    const p = document.createElementNS(SVG_NS, 'path');
    p.setAttribute('d', d);
    svg.appendChild(p);
  }
  return svg;
}

function stopProp(fn) {
  return (event) => {
    event.stopPropagation();
    fn(event);
  };
}

function showToast(message, options = false) {
  if (!message) {
    return;
  }
  clearTimeout(toastTimer);
  const isError = typeof options === 'boolean' ? options : Boolean(options?.isError);
  const undoLabel = typeof options === 'object' && options ? options.undoLabel : null;
  const onUndo = typeof options === 'object' && options ? options.onUndo : null;

  const nodes = [h('span', { text: message })];
  if (undoLabel && typeof onUndo === 'function') {
    nodes.push(
      h('button', {
        type: 'button',
        className: 'toast-undo',
        text: undoLabel,
        onClick: () => {
          el.toast.hidden = true;
          clearTimeout(toastTimer);
          onUndo();
        },
      }),
    );
  }
  el.toast.className = isError ? 'toast is-error' : 'toast';
  el.toast.replaceChildren(...nodes);
  el.toast.hidden = false;
  toastTimer = setTimeout(() => {
    el.toast.hidden = true;
  }, onUndo ? 3800 : 2200);
}

function normalizeUriToPath(uri) {
  if (typeof uri !== 'string') {
    return '';
  }
  const trimmed = uri.trim();
  if (!trimmed) {
    return '';
  }
  if (!trimmed.startsWith('file://')) {
    if (/^\/[A-Za-z]:(?:[\\/]|$)/.test(trimmed)) {
      return `${trimmed[1].toUpperCase()}${trimmed.slice(2)}`;
    }
    return trimmed;
  }
  try {
    const parsed = new URL(trimmed);
    const decoded = decodeURIComponent(parsed.pathname);
    if (parsed.hostname && parsed.hostname.toLowerCase() !== 'localhost') {
      return `//${parsed.hostname}${decoded}`;
    }
    if (/^\/[A-Za-z]:(?:\/|$)/.test(decoded)) {
      return `${decoded[1].toUpperCase()}${decoded.slice(2)}`;
    }
    return decoded;
  } catch {
    return trimmed;
  }
}

function isMultiRepo(view) {
  return Boolean(view && Array.isArray(view.repos) && view.repos.length > 1);
}

function getUiPrefs(view) {
  const raw = view?.uiPrefs && typeof view.uiPrefs === 'object' ? view.uiPrefs : {};
  return {
    collapsedRepos: Array.isArray(raw.collapsedRepos) ? raw.collapsedRepos : [],
    hiddenRepos: Array.isArray(raw.hiddenRepos) ? raw.hiddenRepos : [],
    hiddenItems: Array.isArray(raw.hiddenItems) ? raw.hiddenItems : [],
    startupExcludedItems: Array.isArray(raw.startupExcludedItems) ? raw.startupExcludedItems : [],
    ptFilter: raw.ptFilter === 'service' || raw.ptFilter === 'delivery' ? raw.ptFilter : null,
  };
}

function getItemRepoId(item, view) {
  if (item && typeof item.repo === 'string' && item.repo) {
    return item.repo;
  }
  if (view && Array.isArray(view.repos) && view.repos.length > 0 && view.repos[0]?.id) {
    return view.repos[0].id;
  }
  return '';
}

function makeItemKey(repoId, itemId) {
  return repoId ? `${repoId}:${itemId}` : String(itemId || '');
}

function itemShowKeys(repoId, itemId) {
  const key = makeItemKey(repoId, itemId);
  if (repoId && itemId && itemId !== key) {
    return [key, itemId];
  }
  return [key];
}

function closePopover(view = state.view) {
  state.popoverOpen = false;
  state.popoverRepoId = null;
  renderPopover(view);
  renderHeader(view);
}

function isRepoHidden(view, repoId) {
  return getUiPrefs(view).hiddenRepos.includes(repoId);
}

function isRepoCollapsed(view, repoId) {
  return getUiPrefs(view).collapsedRepos.includes(repoId);
}

function isItemHidden(view, repoId, itemId) {
  const hidden = getUiPrefs(view).hiddenItems;
  return hidden.includes(makeItemKey(repoId, itemId)) || hidden.includes(itemId);
}

function isStartupExcluded(view, service) {
  const excluded = getUiPrefs(view).startupExcludedItems;
  const repoId = getItemRepoId(service, view);
  const key = makeItemKey(repoId, service.id);
  if (excluded.includes(key) || excluded.includes(service.id)) {
    return true;
  }
  return false;
}

function getRepoServices(view, repoId, includeHiddenItems = false) {
  const services = Array.isArray(view?.services) ? view.services : [];
  return services.filter(
    (s) => s.repo === repoId && (includeHiddenItems || !isItemHidden(view, repoId, s.id)),
  );
}

function getRepoDeliveries(view, repoId, includeHiddenItems = false) {
  const deliveries = Array.isArray(view?.deliveries) ? view.deliveries : [];
  return deliveries.filter(
    (d) => d.repo === repoId && (includeHiddenItems || !isItemHidden(view, repoId, d.id)),
  );
}

function computeRepoStatus(view, repoId) {
  const repoObj = Array.isArray(view?.repos) ? view.repos.find((r) => r.id === repoId) : null;
  if (repoObj?.unregistered) {
    return { status: 'stopped', label: '未注册', runningCount: 0, errorCount: 0, conflictCount: 0, totalServices: 0 };
  }
  const services = getRepoServices(view, repoId);
  const deliveries = getRepoDeliveries(view, repoId);
  const errorCount = services.filter((s) => s.status === 'error').length
    + deliveries.filter((d) => d.status === 'error').length;
  const conflictCount = services.filter((s) => s.status === 'conflict').length;
  const hasBusy = services.some((s) => s.status === 'starting')
    || deliveries.some((d) => d.status === 'building');
  const runningCount = services.filter((s) => s.status === 'running').length;

  let status = 'stopped';
  let label = services.length > 0 ? `${runningCount}/${services.length}` : '就绪';
  if (errorCount > 0) {
    status = 'error';
    label = errorCount > 1 ? `异常 ${errorCount}` : '异常';
  } else if (conflictCount > 0) {
    status = 'conflict';
    label = conflictCount > 1 ? `冲突 ${conflictCount}` : '冲突';
  } else if (hasBusy) {
    status = 'starting';
    label = '启动中';
  } else if (runningCount > 0) {
    status = 'running';
    label = `${runningCount}/${services.length}`;
  }
  return { status, label, runningCount, errorCount, conflictCount, totalServices: services.length };
}

async function apiFetch(route, payload = {}, signal = undefined) {
  const fetcher = window.sidecar && typeof window.sidecar.fetch === 'function'
    ? window.sidecar.fetch.bind(window.sidecar)
    : window.fetch.bind(window);
  const body = { ...payload };
  if (state.demo) {
    body.demo = true;
    body.scenario = body.scenario || state.activeScenario;
  }
  if (!body.workspacePath && state.workspacePath) {
    body.workspacePath = state.workspacePath;
  }
  if (!body.workspacePaths && Array.isArray(state.workspacePaths) && state.workspacePaths.length > 0) {
    body.workspacePaths = state.workspacePaths;
  }
  const response = await fetcher(route, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal,
  });
  const data = await response.json().catch(() => ({ ok: false, error: '响应解析失败' }));
  if (!response.ok && data.ok !== false) {
    return { ok: false, error: data.error || `请求失败 (${response.status})` };
  }
  return data;
}

function applyServerState(data) {
  if (!data || typeof data !== 'object') {
    return;
  }
  if (typeof data.version === 'number' && data.version >= state.version) {
    state.version = data.version;
  }
  if (typeof data.demo === 'boolean') {
    state.demo = data.demo;
  }
  if (typeof data.activeScenario === 'string' && data.activeScenario) {
    state.activeScenario = data.activeScenario;
  }
  if (Array.isArray(data.scenarios)) {
    state.scenarios = data.scenarios;
  }
  if (data.view) {
    state.view = data.view;
    if (!isMultiRepo(state.view)) {
      state.popoverOpen = false;
      state.onlyRunning = false;
    }
  }
}

async function openPreviewUrl(url) {
  if (!url) {
    return;
  }
  if (window.sidecar?.ui?.toggleAuxPane) {
    try {
      window.sidecar.ui.toggleAuxPane({ tabType: 'browserView', uri: url });
      return;
    } catch {
      // fallback to external open
    }
  }
  const res = await apiFetch('/api/open-external', { url });
  if (!res.ok) {
    showToast(res.error || '打开失败', true);
  }
}

async function copyText(text, successLabel = '已复制') {
  if (!text) {
    return;
  }
  try {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      await navigator.clipboard.writeText(text);
    } else {
      const area = document.createElement('textarea');
      area.value = text;
      area.style.position = 'fixed';
      area.style.opacity = '0';
      document.body.appendChild(area);
      area.select();
      document.execCommand('copy');
      area.remove();
    }
    showToast(successLabel);
  } catch {
    showToast('复制失败', true);
  }
}

function withBusy(key, fn) {
  if (state.busyKeys.has(key)) {
    return;
  }
  state.busyKeys.add(key);
  render();
  Promise.resolve()
    .then(fn)
    .finally(() => {
      state.busyKeys.delete(key);
      render();
    });
}

async function loadState() {
  try {
    const data = await apiFetch('/api/state', {});
    if (data && data.ok) {
      applyServerState(data);
      render();
      return;
    }
    showToast(data?.error || '加载失败', true);
    render();
  } catch (error) {
    showToast(error?.message || '加载失败', true);
    render();
  }
}

async function updateUiPrefs(patch, afterSuccess = null) {
  const data = await apiFetch('/api/ui-prefs/update', { patch });
  if (data.view) {
    applyServerState(data);
  }
  if (!data.ok) {
    showToast(data.error || '更新视图偏好失败', true);
    return false;
  }
  render();
  if (typeof afterSuccess === 'function') {
    afterSuccess(data);
  }
  return true;
}

async function handleServiceAction(action, itemId = undefined, extra = {}) {
  const scopeSuffix = extra.repoId || (Array.isArray(extra.repoIds) ? extra.repoIds.join(',') : '');
  const key = `svc:${action}:${itemId || scopeSuffix || 'all'}`;
  withBusy(key, async () => {
    const data = await apiFetch('/api/service/action', { action, itemId, ...extra });
    if (data.view) {
      applyServerState(data);
    }
    if (!data.ok) {
      showToast(data.error || '操作失败', true);
      return;
    }
    const skippedCount = Number(data.skippedCount ?? data.result?.skippedCount ?? 0);
    const startedCount = Number(
      data.startedCount
      ?? data.result?.startedCount
      ?? (Array.isArray(data.result?.affected) ? data.result.affected.length : 0),
    );
    const stoppedCount = Number(data.stoppedCount ?? data.result?.stoppedCount ?? 0);
    if (action === 'start_visible' || action === 'start_repo') {
      if (skippedCount > 0) {
        showToast(startedCount > 0
          ? `已启动 ${startedCount} 项，跳过 ${skippedCount} 个手动项`
          : `已跳过 ${skippedCount} 个手动项`);
      } else if (startedCount > 0) {
        showToast(`已启动 ${startedCount} 项`);
      } else if (action === 'start_visible' || action === 'start_repo') {
        showToast('没有待启动的服务');
      }
    } else if (action === 'stop_hidden' && stoppedCount > 0) {
      showToast(`已停止 ${stoppedCount} 个隐藏服务`);
    } else if ((action === 'stop_visible' || action === 'stop_repo') && stoppedCount > 0) {
      showToast(`已停止 ${stoppedCount} 项`);
    }
  });
}

async function handleDeliveryAction(action, itemId, postActionId = undefined) {
  const key = `del:${action}:${itemId}:${postActionId || ''}`;
  withBusy(key, async () => {
    const data = await apiFetch('/api/delivery/action', { action, itemId, postActionId });
    if (data.view) {
      applyServerState(data);
    }
    if (!data.ok) {
      showToast(data.error || '操作失败', true);
      return;
    }
    const previewUrl = data.previewUrl || data.result?.previewUrl;
    if (previewUrl) {
      await openPreviewUrl(previewUrl);
      return;
    }
    const message = data.message || data.result?.message;
    if (message) {
      showToast(message);
    }
  });
}

async function handleGlobalAction(action, targetWorkspacePath = undefined, serviceId = undefined) {
  const key = `global:${action}:${targetWorkspacePath || ''}:${serviceId || ''}`;
  withBusy(key, async () => {
    const data = await apiFetch('/api/global/action', {
      action,
      targetWorkspacePath,
      serviceId,
    });
    if (data.view) {
      applyServerState(data);
    }
    if (!data.ok) {
      showToast(data.error || '操作失败', true);
    }
  });
}

async function handleAiHandoff(mode, kind = undefined, itemId = undefined, targetWorkspacePath = undefined) {
  if (mode === 'register') {
    state.registering = true;
    render();
  }
  try {
    const conversationId = typeof window.sidecar?.conversationId === 'string'
      ? window.sidecar.conversationId.trim()
      : '';
    const payload = { mode, kind, itemId, conversationId };
    if (targetWorkspacePath) {
      payload.targetWorkspacePath = targetWorkspacePath;
    }
    const data = await apiFetch('/api/ai/handoff', payload);
    if (!data.ok) {
      showToast(data.error || '请求失败', true);
      return;
    }
    if (data.dispatched) {
      if (data.mode === 'new_conversation' && data.conversationId && window.sidecar?.ui?.toggleConversation) {
        window.sidecar.ui.toggleConversation(data.conversationId);
        showToast('已新建 AI 对话');
      } else if (data.mode === 'current_conversation') {
        showToast('已发送给当前对话');
      } else {
        showToast('已发送给 AI');
      }
      return;
    }
    state.modal = {
      type: 'ai',
      title: data.title || 'AI 任务',
      prompt: data.prompt || '',
      mode,
      kind,
      itemId,
      demo: Boolean(data.demo || state.demo),
    };
    renderModal();
  } finally {
    if (mode === 'register') {
      state.registering = false;
      render();
    }
  }
}

async function handleDemoAction(action, extra = {}) {
  const data = await apiFetch('/api/demo/action', { action, ...extra });
  if (data.ok) {
    if (action === 'select_scenario' || action === 'reset') {
      state.onlyRunning = false;
      state.popoverOpen = false;
      state.popoverExpandedRepos.clear();
      state.footerExpanded = false;
      closeModal();
    }
    applyServerState(data);
    render();
  } else {
    showToast(data.error || '操作失败', true);
  }
}

function hideRepoWithUndo(repo) {
  const view = state.view;
  if (!view) {
    return;
  }
  const runningCount = getRepoServices(view, repo.id, true)
    .filter((s) => s.status === 'running' || s.status === 'starting')
    .length;
  updateUiPrefs({ hideRepos: [repo.id] }, () => {
    const msg = runningCount > 0
      ? `已隐藏 ${repo.name}（${runningCount} 运行中）`
      : `已隐藏 ${repo.name}`;
    showToast(msg, {
      undoLabel: '撤销',
      onUndo: () => {
        void updateUiPrefs({ showRepos: [repo.id] });
      },
    });
  });
}

function keepOnlyRunningRepos() {
  const view = state.view;
  if (!view) {
    return;
  }
  const services = Array.isArray(view.services) ? view.services : [];
  const runningIds = [...new Set(
    services
      .filter((s) => s.repo && (s.status === 'running' || s.status === 'starting'))
      .map((s) => s.repo),
  )];
  if (runningIds.length === 0) {
    showToast('暂无运行中仓库');
    return;
  }
  state.onlyRunning = false;
  void updateUiPrefs({ onlyRepos: runningIds });
}

function openSettingsModal(item, kind) {
  const view = state.view;
  const repoId = getItemRepoId(item, view);
  const draft = kind === 'service'
    ? {
        name: item.name || '',
        command: item.command || '',
        cwd: item.cwd || '.',
        expectedPort: item.expectedPort ?? '',
        protocol: item.protocol === 'tcp' ? 'tcp' : 'http',
        stopCommand: item.stopCommand || '',
        autoStart: !isStartupExcluded(view, item),
      }
    : {
        name: item.name || '',
        command: item.command || '',
        cwd: item.cwd || '.',
        artifactPatterns: Array.isArray(item.artifactPatterns) ? item.artifactPatterns.join(', ') : '',
      };

  state.modal = {
    type: 'settings',
    kind,
    item,
    repoName: isMultiRepo(view) ? (item.repo || repoId || null) : null,
    title: `设置 · ${item.name}`,
    draft,
    saving: false,
  };
  renderModal();
}

async function submitSettingsModal(restart = false) {
  if (!state.modal || state.modal.type !== 'settings' || state.modal.saving) {
    return;
  }
  const { kind, item, draft } = state.modal;
  const nextName = String(draft.name ?? '').trim();
  const nextCommand = String(draft.command ?? '').trim();
  if (!nextName || !nextCommand) {
    showToast('名称和脚本不能为空', true);
    return;
  }

  let updatedItem;
  let autoStart = undefined;

  if (kind === 'service') {
    const rawPort = String(draft.expectedPort ?? '').trim();
    const parsedPort = rawPort ? Number.parseInt(rawPort, 10) : null;
    if (rawPort && (!Number.isInteger(parsedPort) || parsedPort <= 0 || parsedPort > 65535)) {
      showToast('预期端口须在 1–65535 之间', true);
      return;
    }
    updatedItem = {
      id: item.id,
      ...(item.repo ? { repo: item.repo } : {}),
      name: nextName,
      command: nextCommand,
      cwd: String(draft.cwd ?? '').trim() || '.',
      expectedPort: parsedPort,
      protocol: draft.protocol === 'tcp' ? 'tcp' : 'http',
      stopCommand: String(draft.stopCommand ?? '').trim(),
    };
    autoStart = Boolean(draft.autoStart);
  } else {
    updatedItem = {
      id: item.id,
      ...(item.repo ? { repo: item.repo } : {}),
      name: nextName,
      command: nextCommand,
      cwd: String(draft.cwd ?? '').trim() || '.',
      artifactPatterns: String(draft.artifactPatterns ?? '')
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean),
    };
  }

  state.modal.saving = true;
  renderModal();

  const data = await apiFetch('/api/item/update', {
    kind,
    item: updatedItem,
    autoStart,
    restart: Boolean(restart && kind === 'service'),
  });

  if (data.view) {
    applyServerState(data);
  }
  if (!data.ok) {
    if (state.modal) {
      state.modal.saving = false;
      renderModal();
    }
    showToast(data.error || '保存失败', true);
    return;
  }

  closeModal();
  render();
  showToast(restart && kind === 'service' ? '已保存并重启' : '已保存配置');
}

function renderDemoToolbar() {
  if (!state.demo) {
    el.demoToolbar.hidden = true;
    el.demoToolbar.replaceChildren();
    return;
  }
  el.demoToolbar.hidden = false;

  const scenariosWrap = h('div', { className: 'demo-scenarios' });
  const list = state.scenarios.length > 0
    ? state.scenarios
    : [
        { id: 'unregistered', label: '未注册' },
        { id: 'daily', label: '日常' },
        { id: 'wild-and-conflict', label: '冲突' },
        { id: 'error-self-heal', label: '自愈' },
        { id: 'worktree-global', label: '工作树' },
        { id: 'multi-repo', label: '多仓库' },
      ];

  for (const scenario of list) {
    const isActive = scenario.id === state.activeScenario;
    scenariosWrap.appendChild(
      h('button', {
        type: 'button',
        className: isActive ? 'demo-pill is-active' : 'demo-pill',
        text: scenario.label,
        onClick: () => handleDemoAction('select_scenario', { scenario: scenario.id }),
      }),
    );
  }

  const toolsWrap = h('div', { className: 'demo-tools' });
  if (!hasSidecarHost) {
    toolsWrap.appendChild(
      h('button', {
        type: 'button',
        className: 'demo-pill',
        text: state.theme === 'light' ? '深色' : '浅色',
        onClick: () => {
          state.theme = state.theme === 'light' ? 'dark' : 'light';
          document.documentElement.dataset.theme = state.theme;
          renderDemoToolbar();
        },
      }),
    );
  }
  toolsWrap.appendChild(
    h('button', {
      type: 'button',
      className: 'demo-pill',
      text: '重置',
      onClick: () => handleDemoAction('reset', { scenario: state.activeScenario }),
    }),
  );

  el.demoToolbar.replaceChildren(scenariosWrap, toolsWrap);
}

function renderHeader(view) {
  const multi = isMultiRepo(view);
  const identityChildren = [
    h('h1', {
      className: 'project-name',
      text: view?.displayName || 'AGY Runner',
      title: view?.workspacePath || '',
    }),
  ];

  if (!multi && view?.gitBranch) {
    const inheritTip = view.inheritedFrom
      ? `继承自 ${view.inheritedName || ''} (${view.inheritedFrom})`
      : view.gitBranch;
    identityChildren.push(
      h('span', {
        className: 'branch-badge',
        title: inheritTip,
      }, [createIcon('branch'), view.gitBranch]),
    );
  } else if (!multi && view?.repos?.[0]?.branch) {
    identityChildren.push(
      h('span', {
        className: 'branch-badge',
        title: view.repos[0].branch,
      }, [createIcon('branch'), view.repos[0].branch]),
    );
  }

  const actions = [];
  if (multi) {
    const visibleCount = view.repos.filter((r) => !isRepoHidden(view, r.id)).length;
    const totalCount = view.repos.length;
    const isTopOpen = state.popoverOpen && !state.popoverRepoId;
    actions.push(
      h('button', {
        type: 'button',
        className: isTopOpen ? 'btn btn-primary tabular' : 'btn tabular',
        title: '管理仓库显隐与全启项',
        'aria-expanded': String(isTopOpen),
        onClick: stopProp(() => {
          if (isTopOpen) {
            closePopover(view);
          } else {
            state.popoverOpen = true;
            state.popoverRepoId = null;
            renderPopover(view);
            renderHeader(view);
          }
        }),
      }, [createIcon('sliders'), `${visibleCount}/${totalCount}`]),
    );
  } else if (view?.registered) {
    const allServices = Array.isArray(view.services) ? view.services : [];
    const allDeliveries = Array.isArray(view.deliveries) ? view.deliveries : [];
    const totalItems = allServices.length + allDeliveries.length;
    if (totalItems > 0) {
      const visibleItems = allServices.filter((s) => !isItemHidden(view, getItemRepoId(s, view), s.id)).length
        + allDeliveries.filter((d) => !isItemHidden(view, getItemRepoId(d, view), d.id)).length;
      const isSingleOpen = state.popoverOpen && state.popoverRepoId === '__single__';
      actions.push(
        h('button', {
          type: 'button',
          className: isSingleOpen ? 'btn btn-primary tabular' : 'btn tabular',
          title: '管理可见运行与交付',
          'aria-expanded': String(isSingleOpen),
          onClick: stopProp(() => {
            if (isSingleOpen) {
              closePopover(view);
            } else {
              state.popoverOpen = true;
              state.popoverRepoId = '__single__';
              renderPopover(view);
              renderHeader(view);
            }
          }),
        }, [createIcon('sliders'), `${visibleItems}/${totalItems}`]),
      );
    }
  }

  actions.push(
    h('button', {
      type: 'button',
      className: multi ? 'btn btn-icon btn-ghost' : 'btn btn-ghost',
      title: 'AI 同步',
      'aria-label': 'AI 同步',
      disabled: state.busyKeys.has('sync'),
      onClick: stopProp(() => handleAiHandoff('sync')),
    }, multi ? [createIcon('refresh')] : [createIcon('refresh'), '同步']),
  );

  el.header.replaceChildren(
    h('div', { className: 'header-identity' }, identityChildren),
    h('div', { className: 'header-actions' }, actions),
  );
}

function renderControlStrip(view) {
  if (!isMultiRepo(view)) {
    el.controlStrip.hidden = true;
    el.controlStrip.replaceChildren();
    return;
  }
  el.controlStrip.hidden = false;

  const services = Array.isArray(view.services) ? view.services : [];
  const visibleRepos = view.repos.filter((r) => !isRepoHidden(view, r.id));
  const runningRepoCount = visibleRepos.filter((r) =>
    services.some((s) => s.repo === r.id && (s.status === 'running' || s.status === 'starting')),
  ).length;

  const shownIds = (state.onlyRunning
    ? visibleRepos.filter((r) =>
        services.some((s) => s.repo === r.id && (s.status === 'running' || s.status === 'starting')),
      )
    : visibleRepos
  ).map((r) => r.id);
  const allCollapsed = shownIds.length > 0 && shownIds.every((id) => isRepoCollapsed(view, id));

  const hasVisibleStopped = services.some(
    (s) => !isRepoHidden(view, s.repo) && !isItemHidden(view, s.repo, s.id) && (s.status === 'stopped' || s.status === 'error'),
  );
  const hasVisibleRunning = services.some(
    (s) => !isRepoHidden(view, s.repo) && (s.status === 'running' || s.status === 'starting'),
  );

  const rightControls = [
    h('button', {
      type: 'button',
      className: 'btn btn-icon btn-ghost',
      title: allCollapsed ? '展开全部' : '折叠全部',
      'aria-label': allCollapsed ? '展开全部' : '折叠全部',
      disabled: shownIds.length === 0,
      onClick: stopProp(() => {
        if (allCollapsed) {
          void updateUiPrefs({ expandRepos: shownIds });
        } else {
          void updateUiPrefs({ collapseRepos: shownIds });
        }
      }),
    }, [createIcon(allCollapsed ? 'expandAll' : 'collapseAll')]),
  ];

  if (hasVisibleStopped) {
    rightControls.push(
      h('button', {
        type: 'button',
        className: 'btn-link',
        text: '启可见',
        title: '仅启动可见且随全启的服务',
        disabled: state.busyKeys.has('svc:start_visible:all'),
        onClick: stopProp(() => handleServiceAction('start_visible')),
      }),
    );
  }
  if (hasVisibleRunning) {
    rightControls.push(
      h('button', {
        type: 'button',
        className: 'btn-link',
        text: '全停',
        title: '停止可见仓库中的运行服务',
        disabled: state.busyKeys.has('svc:stop_visible:all'),
        onClick: stopProp(() => handleServiceAction('stop_visible')),
      }),
    );
  }

  el.controlStrip.replaceChildren(
    h('button', {
      type: 'button',
      className: state.onlyRunning ? 'strip-chip is-active' : 'strip-chip',
      'aria-pressed': String(state.onlyRunning),
      text: runningRepoCount > 0 ? `仅运行 ${runningRepoCount}` : '仅运行',
      onClick: stopProp(() => {
        state.onlyRunning = !state.onlyRunning;
        render();
      }),
    }),
    h('div', { className: 'strip-actions' }, rightControls),
  );
}

function renderRepoItemsPopover(view, targetRepoId) {
  const isSingle = targetRepoId === '__single__';
  const services = Array.isArray(view.services) ? view.services : [];
  const deliveries = Array.isArray(view.deliveries) ? view.deliveries : [];

  let repoId = '';
  let repoName = '';
  let allServices = [];
  let allDeliveries = [];

  if (isSingle) {
    repoId = view.repos?.[0]?.id || '';
    repoName = view.displayName || view.repos?.[0]?.name || '当前仓库';
    allServices = services;
    allDeliveries = deliveries;
  } else {
    const repo = Array.isArray(view.repos) ? view.repos.find((r) => r.id === targetRepoId) : null;
    if (!repo) {
      closePopover(view);
      return;
    }
    repoId = repo.id;
    repoName = repo.name;
    allServices = services.filter((s) => s.repo === repo.id);
    allDeliveries = deliveries.filter((d) => d.repo === repo.id);
  }

  const resolveRepoId = (item) => (isSingle ? getItemRepoId(item, view) : repoId);
  const svcHideKeys = allServices.map((s) => makeItemKey(resolveRepoId(s), s.id));
  const svcShowKeys = allServices.flatMap((s) => itemShowKeys(resolveRepoId(s), s.id));
  const delHideKeys = allDeliveries.map((d) => makeItemKey(resolveRepoId(d), d.id));
  const delShowKeys = allDeliveries.flatMap((d) => itemShowKeys(resolveRepoId(d), d.id));
  const allShowKeys = [...svcShowKeys, ...delShowKeys];

  const visibleSvcCount = allServices.filter((s) => !isItemHidden(view, resolveRepoId(s), s.id)).length;
  const visibleDelCount = allDeliveries.filter((d) => !isItemHidden(view, resolveRepoId(d), d.id)).length;

  const listChildren = [];
  if (allServices.length > 0) {
    listChildren.push(
      h('div', { className: 'pop-section-head' }, [
        h('span', { className: 'pop-section-title', text: `运行 ${visibleSvcCount}/${allServices.length}` }),
        h('button', {
          type: 'button',
          className: 'btn-link',
          text: visibleSvcCount > 0 ? '全隐' : '全显',
          onClick: stopProp(() => {
            if (visibleSvcCount > 0) {
              void updateUiPrefs({ hideItems: svcHideKeys });
            } else {
              void updateUiPrefs({ showItems: svcShowKeys });
            }
          }),
        }),
      ]),
    );
    for (const s of allServices) {
      const rId = resolveRepoId(s);
      const key = makeItemKey(rId, s.id);
      const showKeys = itemShowKeys(rId, s.id);
      const itemHidden = isItemHidden(view, rId, s.id);
      const excluded = isStartupExcluded(view, s);
      listChildren.push(
        h('div', { className: 'pop-sub-row is-repo-scoped' }, [
          h('div', { className: 'pop-sub-main' }, [
            h('button', {
              type: 'button',
              className: itemHidden ? 'vis-check' : 'vis-check is-checked',
              'aria-label': itemHidden ? `显示 ${s.name}` : `隐藏 ${s.name}`,
              onClick: stopProp(() => {
                void updateUiPrefs(itemHidden ? { showItems: showKeys } : { hideItems: [key] });
              }),
            }, itemHidden ? [] : [createIcon('check')]),
            h('span', { className: `status-dot is-${s.status || 'stopped'}` }),
            h('span', {
              className: itemHidden ? 'pop-sub-name is-hidden' : 'pop-sub-name',
              text: s.name,
            }),
          ]),
          h('button', {
            type: 'button',
            className: excluded ? 'bolt-toggle' : 'bolt-toggle is-on',
            title: excluded ? '不随全启（点击开启）' : '随全启（点击改为手动）',
            onClick: stopProp(() => {
              void updateUiPrefs({ setAutoStart: { [key]: excluded } });
            }),
          }, [createIcon('bolt'), excluded ? '手动' : '全启']),
        ]),
      );
    }
  }

  if (allDeliveries.length > 0) {
    listChildren.push(
      h('div', { className: 'pop-section-head' }, [
        h('span', { className: 'pop-section-title', text: `交付 ${visibleDelCount}/${allDeliveries.length}` }),
        h('button', {
          type: 'button',
          className: 'btn-link',
          text: visibleDelCount > 0 ? '全隐' : '全显',
          onClick: stopProp(() => {
            if (visibleDelCount > 0) {
              void updateUiPrefs({ hideItems: delHideKeys });
            } else {
              void updateUiPrefs({ showItems: delShowKeys });
            }
          }),
        }),
      ]),
    );
    for (const d of allDeliveries) {
      const rId = resolveRepoId(d);
      const key = makeItemKey(rId, d.id);
      const showKeys = itemShowKeys(rId, d.id);
      const itemHidden = isItemHidden(view, rId, d.id);
      listChildren.push(
        h('div', { className: 'pop-sub-row is-repo-scoped' }, [
          h('div', { className: 'pop-sub-main' }, [
            h('button', {
              type: 'button',
              className: itemHidden ? 'vis-check' : 'vis-check is-checked',
              'aria-label': itemHidden ? `显示 ${d.name}` : `隐藏 ${d.name}`,
              onClick: stopProp(() => {
                void updateUiPrefs(itemHidden ? { showItems: showKeys } : { hideItems: [key] });
              }),
            }, itemHidden ? [] : [createIcon('check')]),
            h('span', {
              className: itemHidden ? 'pop-sub-name is-hidden' : 'pop-sub-name',
              text: d.name,
            }),
          ]),
          h('span', { className: 'item-meta', text: '交付' }),
        ]),
      );
    }
  }

  const quickActions = [
    h('button', {
      type: 'button',
      className: 'btn-link',
      text: '全显',
      onClick: stopProp(() => {
        void updateUiPrefs({ showItems: allShowKeys });
      }),
    }),
  ];
  if (allServices.length > 0 && allDeliveries.length > 0) {
    quickActions.push(
      h('button', {
        type: 'button',
        className: 'btn-link',
        text: '仅运行',
        onClick: stopProp(() => {
          void updateUiPrefs({ showItems: svcShowKeys, hideItems: delHideKeys });
        }),
      }),
      h('button', {
        type: 'button',
        className: 'btn-link',
        text: '仅交付',
        onClick: stopProp(() => {
          void updateUiPrefs({ showItems: delShowKeys, hideItems: svcHideKeys });
        }),
      }),
    );
  }
  quickActions.push(
    h('button', {
      type: 'button',
      className: 'btn btn-icon btn-ghost',
      'aria-label': '关闭',
      onClick: stopProp(() => closePopover(view)),
    }, [createIcon('close')]),
  );

  const titleText = `${repoName} · 可见运行与交付`;
  el.visibilityPopover.replaceChildren(
    h('div', { className: 'popover-header' }, [
      h('span', { className: 'popover-title', text: titleText, title: titleText }),
      h('div', { className: 'popover-quick' }, quickActions),
    ]),
    h('div', { className: 'popover-list' }, listChildren),
  );
}

function renderPopover(view) {
  if (!state.popoverOpen || (!isMultiRepo(view) && state.popoverRepoId !== '__single__')) {
    el.popoverBackdrop.hidden = true;
    return;
  }
  el.popoverBackdrop.hidden = false;

  if (state.popoverRepoId) {
    renderRepoItemsPopover(view, state.popoverRepoId);
    return;
  }

  const services = Array.isArray(view.services) ? view.services : [];
  const deliveries = Array.isArray(view.deliveries) ? view.deliveries : [];

  const repoBlocks = view.repos.map((repo) => {
    const hidden = isRepoHidden(view, repo.id);
    const summary = computeRepoStatus(view, repo.id);
    const allServices = services.filter((s) => s.repo === repo.id);
    const allDeliveries = deliveries.filter((d) => d.repo === repo.id);
    const hasItems = (allServices.length + allDeliveries.length) > 0;
    const expanded = hasItems && state.popoverExpandedRepos.has(repo.id);

    const row = h('div', { className: 'pop-repo-row' }, [
      h('div', {
        className: 'pop-repo-main',
        title: repo.branch ? `${repo.name} (${repo.branch})` : repo.name,
      }, [
        h('button', {
          type: 'button',
          className: hidden ? 'vis-check' : 'vis-check is-checked',
          'aria-label': hidden ? `显示 ${repo.name}` : `隐藏 ${repo.name}`,
          onClick: stopProp(() => {
            if (hidden) {
              void updateUiPrefs({ showRepos: [repo.id] });
            } else {
              void updateUiPrefs({ hideRepos: [repo.id] });
            }
          }),
        }, hidden ? [] : [createIcon('check')]),
        h('span', { className: `status-dot is-${summary.status}` }),
        h('span', {
          className: hidden ? 'pop-repo-name is-hidden' : 'pop-repo-name',
          text: repo.name,
        }),
      ]),
      h('div', { className: 'pop-repo-actions' }, [
        h('button', {
          type: 'button',
          className: 'solo-link',
          text: '只看',
          onClick: stopProp(() => {
            state.onlyRunning = false;
            state.popoverOpen = false;
            state.popoverRepoId = null;
            void updateUiPrefs({ onlyRepos: [repo.id], expandRepos: [repo.id] }, () => {
              showToast(`仅显示 ${repo.name}`);
            });
          }),
        }),
        hasItems
          ? h('button', {
              type: 'button',
              className: 'btn btn-icon btn-ghost',
              title: expanded ? '收起细项' : '细项显隐与全启',
              'aria-expanded': String(expanded),
              onClick: stopProp(() => {
                if (expanded) {
                  state.popoverExpandedRepos.delete(repo.id);
                } else {
                  state.popoverExpandedRepos.add(repo.id);
                }
                renderPopover(view);
              }),
            }, [createIcon(expanded ? 'chevronDown' : 'chevronRight')])
          : null,
      ]),
    ]);

    let subitems = null;
    if (expanded) {
      const subRows = [
        ...allServices.map((s) => {
          const key = makeItemKey(repo.id, s.id);
          const showKeys = itemShowKeys(repo.id, s.id);
          const itemHidden = isItemHidden(view, repo.id, s.id);
          const excluded = isStartupExcluded(view, s);
          return h('div', { className: 'pop-sub-row' }, [
            h('div', { className: 'pop-sub-main' }, [
              h('button', {
                type: 'button',
                className: itemHidden ? 'vis-check' : 'vis-check is-checked',
                'aria-label': itemHidden ? `显示 ${s.name}` : `隐藏 ${s.name}`,
                onClick: stopProp(() => {
                  void updateUiPrefs(itemHidden ? { showItems: showKeys } : { hideItems: [key] });
                }),
              }, itemHidden ? [] : [createIcon('check')]),
              h('span', {
                className: itemHidden ? 'pop-sub-name is-hidden' : 'pop-sub-name',
                text: s.name,
              }),
            ]),
            h('button', {
              type: 'button',
              className: excluded ? 'bolt-toggle' : 'bolt-toggle is-on',
              title: excluded ? '不随全启（点击开启）' : '随全启（点击改为手动）',
              onClick: stopProp(() => {
                void updateUiPrefs({ setAutoStart: { [key]: excluded } });
              }),
            }, [createIcon('bolt'), excluded ? '手动' : '全启']),
          ]);
        }),
        ...allDeliveries.map((d) => {
          const key = makeItemKey(repo.id, d.id);
          const showKeys = itemShowKeys(repo.id, d.id);
          const itemHidden = isItemHidden(view, repo.id, d.id);
          return h('div', { className: 'pop-sub-row' }, [
            h('div', { className: 'pop-sub-main' }, [
              h('button', {
                type: 'button',
                className: itemHidden ? 'vis-check' : 'vis-check is-checked',
                'aria-label': itemHidden ? `显示 ${d.name}` : `隐藏 ${d.name}`,
                onClick: stopProp(() => {
                  void updateUiPrefs(itemHidden ? { showItems: showKeys } : { hideItems: [key] });
                }),
              }, itemHidden ? [] : [createIcon('check')]),
              h('span', {
                className: itemHidden ? 'pop-sub-name is-hidden' : 'pop-sub-name',
                text: d.name,
              }),
            ]),
            h('span', { className: 'item-meta', text: '交付' }),
          ]);
        }),
      ];
      subitems = h('div', { className: 'pop-subitems' }, subRows);
    }

    return h('div', { className: 'pop-repo-block' }, [row, subitems]);
  });

  el.visibilityPopover.replaceChildren(
    h('div', { className: 'popover-header' }, [
      h('span', { className: 'popover-title', text: '仓库显隐' }),
      h('div', { className: 'popover-quick' }, [
        h('button', {
          type: 'button',
          className: 'btn-link',
          text: '全显',
          onClick: stopProp(() => {
            state.onlyRunning = false;
            void updateUiPrefs({ hiddenRepos: [] });
          }),
        }),
        h('button', {
          type: 'button',
          className: 'btn-link',
          text: '仅运行',
          onClick: stopProp(() => keepOnlyRunningRepos()),
        }),
        h('button', {
          type: 'button',
          className: 'btn btn-icon btn-ghost',
          'aria-label': '关闭',
          onClick: stopProp(() => closePopover(view)),
        }, [createIcon('close')]),
      ]),
    ]),
    h('div', { className: 'popover-list' }, repoBlocks),
  );
}

function makeSettingsBtn(item, kind) {
  return h('button', {
    type: 'button',
    className: 'btn btn-icon btn-ghost item-settings-btn',
    title: '项设置 / 编辑脚本',
    'aria-label': `设置 ${item.name}`,
    onClick: stopProp(() => openSettingsModal(item, kind)),
  }, [createIcon('settings')]);
}

function renderServiceRow(view, service, flat = false) {
  const status = service.status || 'stopped';
  const excluded = isStartupExcluded(view, service);
  const multi = isMultiRepo(view);
  const rowClass = flat ? `item-row is-flat is-${status}` : `item-row is-${status}`;

  if (status === 'stopped') {
    return h('div', { className: rowClass }, [
      h('div', {
        className: 'item-main',
        title: excluded ? `${service.name}（手动启动，不随全启）` : service.name,
      }, [
        h('span', { className: 'status-dot is-stopped' }),
        h('span', { className: 'item-name', text: service.name }),
        service.expectedPort ? h('span', { className: 'item-meta', text: `:${service.expectedPort}` }) : null,
        excluded && multi ? h('span', { className: 'item-meta is-manual', text: '手动' }) : null,
      ]),
      h('div', { className: 'item-controls' }, [
        makeSettingsBtn(service, 'service'),
        h('button', {
          type: 'button',
          className: 'btn btn-icon btn-primary',
          title: '启动',
          'aria-label': `启动 ${service.name}`,
          disabled: state.busyKeys.has(`svc:start:${service.id}`),
          onClick: stopProp(() => handleServiceAction('start', service.id)),
        }, [createIcon('play')]),
      ]),
    ]);
  }

  if (status === 'starting') {
    return h('div', { className: rowClass }, [
      h('div', { className: 'item-main' }, [
        h('span', { className: 'status-dot is-starting' }),
        h('span', { className: 'item-name', text: service.name }),
        service.expectedPort ? h('span', { className: 'item-meta', text: `:${service.expectedPort}` }) : null,
      ]),
      h('span', { className: 'status-text', text: '启动中…' }),
    ]);
  }

  if (status === 'running') {
    const activeUrl = service.activeUrl || (service.activePort ? `http://localhost:${service.activePort}` : '');
    const drifted = Boolean(service.driftedFromPort && service.activePort && service.driftedFromPort !== service.activePort);
    const portTitle = drifted
      ? `预览 ${activeUrl}（${service.driftedFromPort}→${service.activePort}）`
      : `预览 ${activeUrl}`;
    return h('div', { className: rowClass }, [
      h('div', { className: 'item-main' }, [
        h('span', { className: 'status-dot is-running' }),
        h('span', { className: 'item-name', text: service.name, title: service.name }),
        service.external
          ? h('span', { className: 'item-meta is-external', text: '外部', title: service.externalPid ? `PID ${service.externalPid}` : '外部进程' })
          : null,
        service.activePort
          ? h('button', {
              type: 'button',
              className: drifted ? 'port-link is-drifted' : 'port-link',
              title: portTitle,
              onClick: stopProp(() => openPreviewUrl(activeUrl)),
            }, [`:${service.activePort}`, createIcon('external')])
          : null,
      ]),
      h('div', { className: 'item-controls' }, [
        makeSettingsBtn(service, 'service'),
        h('button', {
          type: 'button',
          className: 'btn btn-icon btn-ghost',
          title: '复制地址',
          'aria-label': `复制地址 ${service.name}`,
          onClick: stopProp(() => copyText(activeUrl, '已复制地址')),
        }, [createIcon('copy')]),
        h('button', {
          type: 'button',
          className: 'btn btn-icon btn-ghost',
          title: '重启',
          'aria-label': `重启 ${service.name}`,
          disabled: state.busyKeys.has(`svc:restart:${service.id}`),
          onClick: stopProp(() => handleServiceAction('restart', service.id)),
        }, [createIcon('refresh')]),
        h('button', {
          type: 'button',
          className: 'btn btn-icon btn-danger-ghost',
          title: '停止',
          'aria-label': `停止 ${service.name}`,
          disabled: state.busyKeys.has(`svc:stop:${service.id}`),
          onClick: stopProp(() => handleServiceAction('stop', service.id)),
        }, [createIcon('stop')]),
      ]),
    ]);
  }

  if (status === 'conflict') {
    const conflictTip = service.conflictKind === 'worktree'
      ? `主工作树占用${service.conflictOwner ? ` (${service.conflictOwner})` : ''}`
      : (service.conflictOwner ? `占用进程: ${service.conflictOwner}` : '端口被占用');
    return h('div', { className: rowClass }, [
      h('div', { className: 'item-main' }, [
        h('span', { className: 'status-dot is-conflict' }),
        h('span', { className: 'item-name', text: service.name }),
        h('span', {
          className: 'item-meta is-conflict',
          text: `${service.expectedPort ? `:${service.expectedPort}` : ''}占用`,
          title: conflictTip,
        }),
      ]),
      h('div', { className: 'item-controls' }, [
        makeSettingsBtn(service, 'service'),
        h('button', {
          type: 'button',
          className: 'btn btn-warning',
          disabled: state.busyKeys.has(`svc:release_and_start:${service.id}`),
          onClick: stopProp(() => handleServiceAction('release_and_start', service.id)),
        }, [createIcon('bolt'), '接管']),
      ]),
    ]);
  }

  // error
  return h('div', { className: rowClass }, [
    h('div', { className: 'item-main' }, [
      h('span', { className: 'status-dot is-error' }),
      h('span', { className: 'item-name', text: service.name }),
      h('span', {
        className: 'item-meta is-error',
        text: service.errorSummary || '异常',
        title: service.errorSummary || '启动失败',
      }),
    ]),
    h('div', { className: 'item-controls' }, [
      makeSettingsBtn(service, 'service'),
      h('button', {
        type: 'button',
        className: 'btn btn-primary',
        onClick: stopProp(() => handleAiHandoff('fix', 'service', service.id)),
      }, [createIcon('sparkles'), '修复']),
    ]),
  ]);
}

function renderDeliveryRow(delivery, flat = false) {
  const status = delivery.status || 'idle';
  const rowClass = flat ? `item-row is-flat is-${status}` : `item-row is-${status}`;

  if (status === 'idle') {
    return h('div', { className: rowClass }, [
      h('div', { className: 'item-main' }, [
        createIcon('package', 'delivery-icon'),
        h('span', { className: 'item-name', text: delivery.name }),
      ]),
      h('div', { className: 'item-controls' }, [
        makeSettingsBtn(delivery, 'delivery'),
        h('button', {
          type: 'button',
          className: 'btn',
          disabled: state.busyKeys.has(`del:build:${delivery.id}:`),
          onClick: stopProp(() => handleDeliveryAction('build', delivery.id)),
        }, '打包'),
      ]),
    ]);
  }

  if (status === 'building') {
    return h('div', { className: rowClass }, [
      h('div', { className: 'item-main' }, [
        h('span', { className: 'status-dot is-building' }),
        h('span', { className: 'item-name', text: delivery.name }),
      ]),
      h('span', { className: 'status-text', text: '打包中…' }),
    ]);
  }

  if (status === 'delivered') {
    const primaryAction = (Array.isArray(delivery.postActions) ? delivery.postActions : [])[0] || null;
    const tipParts = [delivery.artifact?.name || delivery.name];
    if (delivery.durationText) {
      tipParts.push(delivery.durationText);
    }
    return h('div', { className: rowClass }, [
      h('div', { className: 'item-main', title: tipParts.join(' · ') }, [
        h('span', { className: 'status-dot is-delivered' }),
        h('span', { className: 'item-name', text: delivery.name }),
        delivery.artifact?.sizeFormatted
          ? h('span', { className: 'item-meta', text: delivery.artifact.sizeFormatted })
          : null,
      ]),
      h('div', { className: 'item-controls' }, [
        makeSettingsBtn(delivery, 'delivery'),
        primaryAction
          ? h('button', {
              type: 'button',
              className: 'btn btn-primary',
              disabled: state.busyKeys.has(`del:post_action:${delivery.id}:${primaryAction.id}`),
              onClick: stopProp(() => handleDeliveryAction('post_action', delivery.id, primaryAction.id)),
            }, primaryAction.label)
          : null,
        h('button', {
          type: 'button',
          className: 'btn btn-icon btn-ghost',
          title: '定位产物',
          'aria-label': `定位 ${delivery.name}`,
          disabled: state.busyKeys.has(`del:reveal_in_finder:${delivery.id}:`),
          onClick: stopProp(() => handleDeliveryAction('reveal_in_finder', delivery.id)),
        }, [createIcon('folder')]),
        h('button', {
          type: 'button',
          className: 'btn btn-icon btn-ghost',
          title: '重新打包',
          'aria-label': `重新打包 ${delivery.name}`,
          disabled: state.busyKeys.has(`del:build:${delivery.id}:`),
          onClick: stopProp(() => handleDeliveryAction('build', delivery.id)),
        }, [createIcon('refresh')]),
      ]),
    ]);
  }

  // error
  return h('div', { className: rowClass }, [
    h('div', { className: 'item-main' }, [
      h('span', { className: 'status-dot is-error' }),
      h('span', { className: 'item-name', text: delivery.name }),
      h('span', {
        className: 'item-meta is-error',
        text: delivery.errorSummary || '失败',
        title: delivery.errorSummary || '打包失败',
      }),
    ]),
    h('div', { className: 'item-controls' }, [
      makeSettingsBtn(delivery, 'delivery'),
      h('button', {
        type: 'button',
        className: 'btn btn-primary',
        onClick: stopProp(() => handleAiHandoff('fix', 'delivery', delivery.id)),
      }, [createIcon('sparkles'), '修复']),
    ]),
  ]);
}

function collectCollapsedChips(services, deliveries) {
  const chips = [];
  for (const s of services) {
    if (s.status === 'running' && s.activePort) {
      const activeUrl = s.activeUrl || `http://localhost:${s.activePort}`;
      chips.push(
        h('button', {
          type: 'button',
          className: 'micro-chip is-running',
          title: `预览 ${activeUrl}`,
          onClick: stopProp(() => openPreviewUrl(activeUrl)),
        }, [`:${s.activePort}`, createIcon('external')]),
      );
    } else if (s.status === 'conflict') {
      chips.push(
        h('button', {
          type: 'button',
          className: 'micro-chip is-conflict',
          title: '一键接管端口',
          onClick: stopProp(() => handleServiceAction('release_and_start', s.id)),
        }, [createIcon('bolt'), `:${s.expectedPort || ''}`]),
      );
    } else if (s.status === 'error') {
      chips.push(
        h('button', {
          type: 'button',
          className: 'micro-chip is-error',
          title: `${s.name}: ${s.errorSummary || '异常'}`,
          onClick: stopProp(() => handleAiHandoff('fix', 'service', s.id)),
        }, [createIcon('sparkles'), '修复']),
      );
    }
  }
  for (const d of deliveries) {
    if (d.status === 'error') {
      chips.push(
        h('button', {
          type: 'button',
          className: 'micro-chip is-error',
          title: `${d.name}: ${d.errorSummary || '失败'}`,
          onClick: stopProp(() => handleAiHandoff('fix', 'delivery', d.id)),
        }, [createIcon('sparkles'), '修复']),
      );
    }
  }
  return chips;
}

function renderRepoGroup(view, repo) {
  const services = getRepoServices(view, repo.id);
  const deliveries = getRepoDeliveries(view, repo.id);
  const allServices = getRepoServices(view, repo.id, true);
  const allDeliveries = getRepoDeliveries(view, repo.id, true);
  const totalItems = allServices.length + allDeliveries.length;
  const visibleItems = services.length + deliveries.length;
  const hasHiddenItems = totalItems > 0 && visibleItems < totalItems;
  const allShowKeys = [
    ...allServices.flatMap((s) => itemShowKeys(repo.id, s.id)),
    ...allDeliveries.flatMap((d) => itemShowKeys(repo.id, d.id)),
  ];
  const summary = computeRepoStatus(view, repo.id);
  const collapsed = isRepoCollapsed(view, repo.id);
  const collapsedChips = collapsed ? collectCollapsedChips(services, deliveries) : [];
  const inlineChip = collapsedChips.length === 1 ? collapsedChips[0] : null;
  const stripChips = collapsedChips.length >= 2 ? collapsedChips : [];

  const headerControls = [];
  if (summary.runningCount > 0) {
    headerControls.push(
      h('button', {
        type: 'button',
        className: 'btn btn-icon btn-danger-ghost',
        title: '停止本仓',
        'aria-label': `停止 ${repo.name}`,
        disabled: state.busyKeys.has(`svc:stop_repo:${repo.id}`),
        onClick: stopProp(() => handleServiceAction('stop_repo', undefined, { repoId: repo.id })),
      }, [createIcon('stop')]),
    );
  } else if (services.some((s) => !isStartupExcluded(view, s))) {
    headerControls.push(
      h('button', {
        type: 'button',
        className: 'btn btn-icon btn-ghost',
        title: '启动本仓',
        'aria-label': `启动 ${repo.name}`,
        disabled: state.busyKeys.has(`svc:start_repo:${repo.id}`),
        onClick: stopProp(() => handleServiceAction('start_repo', undefined, { repoId: repo.id })),
      }, [createIcon('play')]),
    );
  }
  if (totalItems > 0) {
    const isRepoPopOpen = state.popoverOpen && state.popoverRepoId === repo.id;
    const visLabel = hasHiddenItems ? `可见运行与交付 (${visibleItems}/${totalItems})` : '可见运行与交付';
    const visClass = [
      'btn btn-icon btn-ghost repo-vis-btn',
      hasHiddenItems ? 'is-filtered' : '',
      isRepoPopOpen ? 'is-active' : '',
    ].filter(Boolean).join(' ');
    headerControls.push(
      h('button', {
        type: 'button',
        className: visClass,
        title: visLabel,
        'aria-label': visLabel,
        'aria-expanded': String(isRepoPopOpen),
        onClick: stopProp(() => {
          const same = state.popoverOpen && state.popoverRepoId === repo.id;
          state.popoverOpen = !same;
          state.popoverRepoId = same ? null : repo.id;
          renderPopover(view);
          renderHeader(view);
        }),
      }, [createIcon('sliders')]),
    );
  }
  headerControls.push(
    h('button', {
      type: 'button',
      className: 'btn btn-icon btn-ghost repo-hide-btn',
      title: `隐藏 ${repo.name}`,
      'aria-label': `隐藏 ${repo.name}`,
      onClick: stopProp(() => hideRepoWithUndo(repo)),
    }, [createIcon('eyeOff')]),
  );

  const groupClass = ['repo-group'];
  if (summary.status === 'error') {
    groupClass.push('is-error');
  } else if (summary.status === 'conflict') {
    groupClass.push('is-conflict');
  }

  const header = h('div', {
    className: 'repo-header',
    title: repo.branch ? `${repo.name} · ${repo.branch}` : repo.name,
    onClick: () => {
      if (collapsed) {
        void updateUiPrefs({ expandRepos: [repo.id] });
      } else {
        void updateUiPrefs({ collapseRepos: [repo.id] });
      }
    },
  }, [
    h('div', { className: 'repo-header-main' }, [
      h('span', { className: 'repo-chevron' }, [createIcon(collapsed ? 'chevronRight' : 'chevronDown')]),
      h('span', { className: `status-dot is-${summary.status}` }),
      h('span', { className: 'repo-name', text: repo.name }),
      inlineChip || h('span', { className: `repo-count is-${summary.status}`, text: summary.label }),
    ]),
    h('div', { className: 'repo-header-controls' }, headerControls),
  ]);

  const strip = stripChips.length > 0
    ? h('div', { className: 'repo-collapsed-strip' }, stripChips)
    : null;

  let body = null;
  if (!collapsed) {
    const rows = [
      ...services.map((s) => renderServiceRow(view, s, false)),
      ...deliveries.map((d) => renderDeliveryRow(d, false)),
    ];
    if (rows.length === 0) {
      if (repo.unregistered) {
        rows.push(
          h('div', { className: 'item-row' }, [
            h('span', { className: 'item-meta', text: '暂未注册' }),
            h('button', {
              type: 'button',
              className: 'btn btn-ghost',
              disabled: state.registering,
              onClick: stopProp(() => handleAiHandoff('register', undefined, undefined, repo.workspacePath)),
            }, [createIcon('sparkles'), state.registering ? '识别中…' : 'AI 注册']),
          ]),
        );
      } else {
        rows.push(
          h('div', { className: 'item-row' }, [
            h('span', { className: 'item-meta', text: '全部运行与交付已隐藏' }),
            h('div', { className: 'strip-actions' }, [
              h('button', {
                type: 'button',
                className: 'btn-link',
                text: '管理',
                onClick: stopProp(() => {
                  state.popoverOpen = true;
                  state.popoverRepoId = repo.id;
                  renderPopover(view);
                  renderHeader(view);
                }),
              }),
              h('button', {
                type: 'button',
                className: 'btn-link',
                text: '全显',
                onClick: stopProp(() => {
                  void updateUiPrefs({ showItems: allShowKeys });
                }),
              }),
            ]),
          ]),
        );
      }
    }
    body = h('div', { className: 'repo-body' }, rows);
  }

  return h('section', { className: groupClass.join(' ') }, [header, strip, body]);
}

function renderContent(view) {
  if (!view || !view.registered) {
    const repoCount = Array.isArray(view?.repos) ? view.repos.length : 0;
    const emptyText = repoCount > 1
      ? `已检测到 ${repoCount} 个仓库，暂未注册运行项`
      : '暂未注册运行项';
    el.content.replaceChildren(
      h('div', { className: 'empty-state' }, [
        h('p', { className: 'empty-title', text: emptyText }),
        h('button', {
          type: 'button',
          className: 'btn btn-primary',
          disabled: state.registering,
          onClick: () => handleAiHandoff('register'),
        }, [createIcon('sparkles'), state.registering ? 'AI 识别中…' : 'AI 注册']),
      ]),
    );
    return;
  }

  const services = Array.isArray(view.services) ? view.services : [];
  const deliveries = Array.isArray(view.deliveries) ? view.deliveries : [];

  // Single-repo flat fallback (zero multi-repo chrome)
  if (!isMultiRepo(view)) {
    const visibleServices = services.filter((s) => !isItemHidden(view, getItemRepoId(s, view), s.id));
    const visibleDeliveries = deliveries.filter((d) => !isItemHidden(view, getItemRepoId(d, view), d.id));
    const nodes = [];

    if (visibleServices.length > 0) {
      const runningCount = visibleServices.filter((item) => item.status === 'running').length;
      const bulkActions = [];
      if (runningCount < visibleServices.length) {
        bulkActions.push(
          h('button', {
            type: 'button',
            className: 'btn-link',
            text: '全启',
            disabled: state.busyKeys.has('svc:start_all:all'),
            onClick: () => handleServiceAction('start_all'),
          }),
        );
      }
      if (runningCount > 0) {
        bulkActions.push(
          h('button', {
            type: 'button',
            className: 'btn-link',
            text: '全停',
            disabled: state.busyKeys.has('svc:stop_all:all'),
            onClick: () => handleServiceAction('stop_all'),
          }),
        );
      }
      nodes.push(
        h('section', { className: 'flat-section' }, [
          h('div', { className: 'flat-header' }, [
            h('h2', { className: 'flat-title', text: `服务 ${runningCount}/${visibleServices.length}` }),
            h('div', { className: 'strip-actions' }, bulkActions),
          ]),
          ...visibleServices.map((s) => renderServiceRow(view, s, true)),
        ]),
      );
    }

    if (visibleDeliveries.length > 0) {
      nodes.push(
        h('section', { className: 'flat-section' }, [
          h('div', { className: 'flat-header' }, [
            h('h2', { className: 'flat-title', text: '交付' }),
          ]),
          ...visibleDeliveries.map((d) => renderDeliveryRow(d, true)),
        ]),
      );
    }

    if (nodes.length === 0) {
      if ((services.length + deliveries.length) > 0) {
        nodes.push(
          h('div', { className: 'empty-state' }, [
            h('p', { className: 'empty-title', text: '全部运行与交付已隐藏' }),
            h('div', { className: 'strip-actions' }, [
              h('button', {
                type: 'button',
                className: 'btn',
                text: '管理显隐',
                onClick: () => {
                  state.popoverOpen = true;
                  state.popoverRepoId = '__single__';
                  renderPopover(view);
                  renderHeader(view);
                },
              }),
              h('button', {
                type: 'button',
                className: 'btn btn-primary',
                text: '全显',
                onClick: () => {
                  void updateUiPrefs({ hiddenItems: [] });
                },
              }),
            ]),
          ]),
        );
      } else {
        nodes.push(
          h('div', { className: 'empty-state' }, [
            h('p', { className: 'empty-title', text: '暂未注册运行项' }),
            h('button', {
              type: 'button',
              className: 'btn btn-primary',
              disabled: state.registering,
              onClick: () => handleAiHandoff('register'),
            }, [createIcon('sparkles'), state.registering ? 'AI 识别中…' : 'AI 注册']),
          ]),
        );
      }
    }

    el.content.replaceChildren(...nodes);
    return;
  }

  // Multi-repo compact view
  const nodes = [];
  let repos = view.repos.filter((r) => !isRepoHidden(view, r.id));
  if (state.onlyRunning) {
    repos = repos.filter((r) =>
      services.some((s) => s.repo === r.id && (s.status === 'running' || s.status === 'starting')),
    );
  }

  if (repos.length === 0) {
    nodes.push(
      h('div', { className: 'empty-state' }, [
        h('span', { text: state.onlyRunning ? '可见仓库暂无运行服务' : '所有仓库已隐藏' }),
        h('button', {
          type: 'button',
          className: 'btn btn-primary',
          text: state.onlyRunning ? '显示全部' : '全显',
          onClick: () => {
            if (state.onlyRunning) {
              state.onlyRunning = false;
              render();
            } else {
              void updateUiPrefs({ hiddenRepos: [] });
            }
          },
        }),
      ]),
    );
  } else {
    for (const repo of repos) {
      nodes.push(renderRepoGroup(view, repo));
    }
  }

  // Quiet bottom hidden-repos strip
  const hiddenRepos = view.repos.filter((r) => isRepoHidden(view, r.id));
  if (hiddenRepos.length > 0) {
    const hiddenRunningCount = services.filter(
      (s) => isRepoHidden(view, s.repo) && (s.status === 'running' || s.status === 'starting'),
    ).length;

    const openPopover = () => {
      state.popoverOpen = true;
      renderPopover(view);
      renderHeader(view);
    };

    nodes.push(
      h('div', {
        className: 'hidden-strip',
        role: 'button',
        tabindex: '0',
        onClick: openPopover,
        onKeyDown: (event) => {
          if (event.key === 'Enter' || event.key === ' ') {
            event.preventDefault();
            openPopover();
          }
        },
      }, [
        h('span', { className: 'hidden-strip-main' }, [
          h('span', { text: `已隐藏 ${hiddenRepos.length} 仓` }),
          hiddenRunningCount > 0
            ? h('span', { className: 'hidden-running-tag', text: `· ${hiddenRunningCount} 运行` })
            : null,
        ]),
        hiddenRunningCount > 0
          ? h('button', {
              type: 'button',
              className: 'btn btn-danger-ghost',
              text: '停',
              title: '停止隐藏仓库中的所有运行服务',
              disabled: state.busyKeys.has('svc:stop_hidden:all'),
              onClick: stopProp(() => handleServiceAction('stop_hidden')),
            })
          : h('span', { text: '管理' }),
      ]),
    );
  }

  el.content.replaceChildren(...nodes);
}

function renderGlobalFooter(view) {
  const otherRunning = Array.isArray(view?.otherRunning) ? view.otherRunning : [];
  if (otherRunning.length === 0) {
    el.globalFooter.hidden = true;
    el.globalFooter.replaceChildren();
    state.footerExpanded = false;
    return;
  }

  el.globalFooter.hidden = false;
  const children = [
    h('button', {
      type: 'button',
      className: 'footer-toggle',
      onClick: () => {
        state.footerExpanded = !state.footerExpanded;
        renderGlobalFooter(state.view);
      },
    }, [
      h('span', { className: 'footer-label' }, [createIcon('bolt'), `其他项目 ${otherRunning.length} 运行`]),
      createIcon(state.footerExpanded ? 'chevronDown' : 'chevronUp'),
    ]),
  ];

  if (state.footerExpanded) {
    const rows = otherRunning.map((item) =>
      h('div', { className: 'global-row' }, [
        h('div', { className: 'global-row-info' }, [
          h('span', { className: 'status-dot is-running' }),
          h('span', { className: 'global-row-name', text: `${item.projectName} · ${item.serviceName}` }),
          item.activePort
            ? h('span', { className: 'item-meta', text: `:${item.activePort}` })
            : null,
        ]),
        h('button', {
          type: 'button',
          className: 'btn btn-danger-ghost',
          text: '停',
          onClick: () => handleGlobalAction('stop_one', item.workspacePath, item.serviceId),
        }),
      ]),
    );
    rows.push(
      h('button', {
        type: 'button',
        className: 'btn btn-danger-ghost',
        text: '全部停止',
        onClick: () => handleGlobalAction('stop_all'),
      }),
    );
    children.push(h('div', { className: 'footer-drawer' }, rows));
  }

  el.globalFooter.replaceChildren(...children);
}

function closeModal() {
  state.modal = null;
  el.modalRoot.hidden = true;
  el.modalRoot.replaceChildren();
}

function renderSettingsModal(modal) {
  const { title, kind, item, repoName, draft, saving } = modal;

  const fields = [
    h('label', { className: 'form-field' }, [
      h('span', { className: 'form-label', text: '名称' }),
      h('input', {
        type: 'text',
        className: 'form-input',
        value: draft.name,
        disabled: saving,
        onInput: (e) => { draft.name = e.target.value; },
      }),
    ]),
    h('label', { className: 'form-field' }, [
      h('span', { className: 'form-label', text: kind === 'service' ? '运行脚本' : '打包脚本' }),
      h('textarea', {
        className: 'form-textarea form-mono',
        rows: '2',
        value: draft.command,
        disabled: saving,
        placeholder: kind === 'service' ? '例如：pnpm dev --port 5173' : '例如：pnpm build:dmg',
        onInput: (e) => { draft.command = e.target.value; },
      }),
    ]),
  ];

  if (kind === 'service') {
    fields.push(
      h('div', { className: 'form-row-2' }, [
        h('label', { className: 'form-field' }, [
          h('span', { className: 'form-label', text: '工作目录 (cwd)' }),
          h('input', {
            type: 'text',
            className: 'form-input form-mono',
            value: draft.cwd,
            disabled: saving,
            placeholder: '.',
            onInput: (e) => { draft.cwd = e.target.value; },
          }),
        ]),
        h('label', { className: 'form-field' }, [
          h('span', { className: 'form-label', text: '预期端口' }),
          h('input', {
            type: 'number',
            className: 'form-input form-mono',
            value: draft.expectedPort === null || draft.expectedPort === undefined ? '' : String(draft.expectedPort),
            disabled: saving,
            placeholder: '可选',
            onInput: (e) => { draft.expectedPort = e.target.value; },
          }),
        ]),
      ]),
      h('div', { className: 'form-row-2' }, [
        h('label', { className: 'form-field' }, [
          h('span', { className: 'form-label', text: '探针协议' }),
          h('select', {
            className: 'form-select',
            value: draft.protocol,
            disabled: saving,
            onChange: (e) => { draft.protocol = e.target.value; },
          }, [
            h('option', { value: 'http', text: 'http', selected: draft.protocol !== 'tcp' }),
            h('option', { value: 'tcp', text: 'tcp', selected: draft.protocol === 'tcp' }),
          ]),
        ]),
        h('div', { className: 'form-field' }, [
          h('span', { className: 'form-label', text: '批量启动' }),
          h('label', { className: 'form-check-row' }, [
            h('input', {
              type: 'checkbox',
              checked: draft.autoStart,
              disabled: saving,
              onChange: (e) => { draft.autoStart = e.target.checked; },
            }),
            h('span', { text: '参与「启可见」' }),
          ]),
        ]),
      ]),
      h('label', { className: 'form-field' }, [
        h('span', { className: 'form-label', text: '停止命令（可选）' }),
        h('input', {
          type: 'text',
          className: 'form-input form-mono',
          value: draft.stopCommand,
          disabled: saving,
          placeholder: '留空则按进程组信号终止',
          onInput: (e) => { draft.stopCommand = e.target.value; },
        }),
      ]),
    );
  } else {
    fields.push(
      h('label', { className: 'form-field' }, [
        h('span', { className: 'form-label', text: '工作目录 (cwd)' }),
        h('input', {
          type: 'text',
          className: 'form-input form-mono',
          value: draft.cwd,
          disabled: saving,
          placeholder: '.',
          onInput: (e) => { draft.cwd = e.target.value; },
        }),
      ]),
      h('label', { className: 'form-field' }, [
        h('span', { className: 'form-label', text: '产物路径（逗号分隔）' }),
        h('input', {
          type: 'text',
          className: 'form-input form-mono',
          value: draft.artifactPatterns,
          disabled: saving,
          placeholder: 'dist/*.dmg, build/Release/*.app',
          onInput: (e) => { draft.artifactPatterns = e.target.value; },
        }),
      ]),
    );
  }

  fields.push(h('p', { className: 'form-hint', text: '保存将同步更新 .agents/agy-runner.json' }));

  const isRunningService = kind === 'service' && item.status === 'running';
  const footerButtons = isRunningService
    ? [
        h('button', {
          type: 'button',
          className: 'btn btn-primary',
          text: saving ? '保存中…' : '保存并重启',
          disabled: saving,
          onClick: () => submitSettingsModal(true),
        }),
        h('button', {
          type: 'button',
          className: 'btn',
          text: '仅保存',
          disabled: saving,
          onClick: () => submitSettingsModal(false),
        }),
        h('button', {
          type: 'button',
          className: 'btn btn-ghost',
          text: '关闭',
          disabled: saving,
          onClick: closeModal,
        }),
      ]
    : [
        h('button', {
          type: 'button',
          className: 'btn btn-primary',
          text: saving ? '保存中…' : '保存',
          disabled: saving,
          onClick: () => submitSettingsModal(false),
        }),
        h('button', {
          type: 'button',
          className: 'btn btn-ghost',
          text: '关闭',
          disabled: saving,
          onClick: closeModal,
        }),
      ];

  const card = h('div', { className: 'modal-card', role: 'dialog', 'aria-modal': 'true' }, [
    h('div', { className: 'modal-header' }, [
      h('div', { className: 'modal-title-wrap' }, [
        h('h3', { className: 'modal-title', text: title }),
        repoName ? h('span', { className: 'modal-repo-badge', text: repoName }) : null,
      ]),
      h('button', {
        type: 'button',
        className: 'btn btn-ghost btn-icon',
        'aria-label': '关闭',
        onClick: closeModal,
      }, [createIcon('close')]),
    ]),
    h('div', { className: 'modal-body' }, [
      h('div', { className: 'form-stack' }, fields),
    ]),
    h('div', { className: 'modal-footer' }, footerButtons),
  ]);

  el.modalRoot.hidden = false;
  el.modalRoot.replaceChildren(card);
}

function renderModal() {
  if (!state.modal) {
    el.modalRoot.hidden = true;
    el.modalRoot.replaceChildren();
    return;
  }

  if (state.modal.type === 'settings') {
    renderSettingsModal(state.modal);
    return;
  }

  const { title, prompt, mode, kind, itemId, demo } = state.modal;
  const footerButtons = [];

  if (demo && mode === 'register') {
    footerButtons.push(
      h('button', {
        type: 'button',
        className: 'btn btn-primary',
        text: '模拟注册',
        onClick: () => {
          closeModal();
          handleDemoAction('simulate_register', { scenario: state.activeScenario });
        },
      }),
    );
  } else if (demo && mode === 'fix') {
    footerButtons.push(
      h('button', {
        type: 'button',
        className: 'btn btn-primary',
        text: '模拟修复',
        onClick: () => {
          closeModal();
          handleDemoAction('simulate_ai_fix', {
            scenario: state.activeScenario,
            itemId,
            kind,
          });
        },
      }),
    );
  }

  footerButtons.push(
    h('button', {
      type: 'button',
      className: 'btn',
      text: '复制指令',
      onClick: () => copyText(prompt, '已复制'),
    }),
  );

  footerButtons.push(
    h('button', {
      type: 'button',
      className: 'btn btn-ghost',
      text: '关闭',
      onClick: closeModal,
    }),
  );

  const card = h('div', { className: 'modal-card', role: 'dialog', 'aria-modal': 'true' }, [
    h('div', { className: 'modal-header' }, [
      h('h3', { className: 'modal-title', text: title }),
      h('button', {
        type: 'button',
        className: 'btn btn-ghost btn-icon',
        'aria-label': '关闭',
        onClick: closeModal,
      }, [createIcon('close')]),
    ]),
    h('div', { className: 'modal-body' }, [
      h('pre', { className: 'modal-prompt', text: prompt }),
    ]),
    h('div', { className: 'modal-footer' }, footerButtons),
  ]);

  el.modalRoot.hidden = false;
  el.modalRoot.replaceChildren(card);
}

function render() {
  renderDemoToolbar();
  renderHeader(state.view);
  renderControlStrip(state.view);
  renderContent(state.view);
  renderGlobalFooter(state.view);
  renderPopover(state.view);
}

el.popoverBackdrop.addEventListener('click', (event) => {
  if (event.target === el.popoverBackdrop) {
    closePopover(state.view);
  }
});

el.modalRoot.addEventListener('click', (event) => {
  if (event.target === el.modalRoot) {
    closeModal();
  }
});

document.addEventListener('keydown', (event) => {
  if (event.key === 'Escape') {
    if (state.modal) {
      closeModal();
    } else if (state.popoverOpen) {
      closePopover(state.view);
    }
  }
});

function stopPolling() {
  if (pollAbortController) {
    pollAbortController.abort();
    pollAbortController = null;
  }
}

async function startPollingLoop() {
  if (pollLoopRunning || unmounted || document.hidden) {
    return;
  }
  pollLoopRunning = true;
  try {
    while (!unmounted && !document.hidden) {
      pollAbortController = new AbortController();
      try {
        const data = await apiFetch(
          '/api/events',
          { since: state.version, timeoutMs: 20000 },
          pollAbortController.signal,
        );
        if (unmounted || document.hidden) {
          break;
        }
        if (data.ok && data.changed) {
          applyServerState(data);
          render();
        }
      } catch (error) {
        if (error?.name === 'AbortError' || unmounted || document.hidden) {
          break;
        }
        await new Promise((resolve) => setTimeout(resolve, 1500));
      } finally {
        pollAbortController = null;
      }
    }
  } finally {
    pollLoopRunning = false;
  }
}

document.addEventListener('visibilitychange', () => {
  if (document.hidden) {
    stopPolling();
  } else {
    void loadState().finally(() => startPollingLoop());
  }
});

window.addEventListener('pagehide', () => {
  unmounted = true;
  stopPolling();
});

window.addEventListener('beforeunload', () => {
  unmounted = true;
  stopPolling();
});

function normalizeUriList(uris) {
  if (!Array.isArray(uris)) {
    return [];
  }
  const out = [];
  const seen = new Set();
  for (const uri of uris) {
    const p = normalizeUriToPath(uri);
    if (!p) continue;
    const key = /^[A-Za-z]:/.test(p) ? p.toLowerCase() : p;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(p);
  }
  return out;
}

async function bootstrap() {
  if (window.sidecar?.getWorkspaceUris) {
    try {
      const uris = await window.sidecar.getWorkspaceUris();
      const nextList = normalizeUriList(uris);
      if (nextList.length > 0) {
        state.workspacePaths = nextList;
        state.workspacePath = nextList[0];
      }
    } catch {
      // ignore initial workspace lookup error
    }
  }

  if (window.sidecar?.onWorkspaceChange) {
    window.sidecar.onWorkspaceChange((uris) => {
      const nextList = normalizeUriList(uris);
      const prevKey = state.workspacePaths.join('\n');
      const nextKey = nextList.join('\n');
      if (nextKey !== prevKey) {
        state.workspacePaths = nextList;
        state.workspacePath = nextList[0] || '';
        stopPolling();
        void loadState().finally(() => startPollingLoop());
      }
    });
  }

  try {
    await loadState();
    void startPollingLoop();
  } catch (error) {
    showToast(error?.message || '初始化失败', true);
    render();
  }
}

render();
void bootstrap();
})();
