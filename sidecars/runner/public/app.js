(() => {
'use strict';

const SVG_NS = 'http://www.w3.org/2000/svg';

const ICON_PATHS = {
  play: ['M7 5v14l11-7z'],
  stop: ['M6 6h12v12H6z'],
  refresh: ['M21 12a9 9 0 1 1-2.64-6.36', 'M21 3v6h-6'],
  eye: ['M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7z', 'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z'],
  external: ['M14 5h5v5', 'M10 14 19 5', 'M19 14v4a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V6a1 1 0 0 1 1-1h4'],
  copy: ['M9 9h10v10H9z', 'M5 15H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h10a1 1 0 0 1 1 1v1'],
  package: ['M12 3l8 4.5v9L12 21l-8-4.5v-9z', 'M12 12l8-4.5', 'M12 12v9', 'M12 12L4 7.5'],
  download: ['M12 3v12', 'm7 10 5 5 5-5', 'M5 20h14'],
  folder: ['M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z'],
  bolt: ['M13 2 4 14h7l-1 8 10-12h-7z'],
  sparkles: ['M12 3l1.7 5.1L19 10l-5.3 1.9L12 17l-1.7-5.1L5 10l5.3-1.9z', 'M19 15.5l.6 1.9 1.9.6-1.9.6-.6 1.9-.6-1.9-1.9-.6 1.9-.6z'],
  branch: ['M6 5a2 2 0 1 0 0 .01', 'M18 5a2 2 0 1 0 0 .01', 'M6 19a2 2 0 1 0 0 .01', 'M6 7v10', 'M18 7c0 4-6 3-12 8'],
  check: ['M5 12.5 9.5 17 19 7.5'],
  alert: ['M12 3 21 19H3z', 'M12 9v4', 'M12 16h.01'],
  chevronDown: ['m6 9 6 6 6-6'],
  chevronUp: ['m18 15-6-6-6 6'],
  close: ['M18 6 6 18', 'm6 6 12 12'],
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
  version: 0,
  view: null,
  demo: initialDemoParam,
  activeScenario: initialScenarioParam || 'daily',
  scenarios: [],
  footerExpanded: false,
  registering: false,
  busyKeys: new Set(),
  modal: null,
  theme: document.documentElement.dataset.theme || 'dark',
};

const el = {
  demoToolbar: document.getElementById('demo-toolbar'),
  header: document.getElementById('header'),
  content: document.getElementById('content'),
  globalFooter: document.getElementById('global-footer'),
  modalRoot: document.getElementById('modal-root'),
  toast: document.getElementById('toast'),
};

let toastTimer = null;
let pollAbortController = null;
let pollLoopRunning = false;
let unmounted = false;

function h(tag, props = null, children = []) {
  const node = document.createElement(tag);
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
      } else if (key === 'onClick') {
        node.addEventListener('click', value);
      } else if (key.startsWith('aria-')) {
        node.setAttribute(key, String(value));
      } else if (key.startsWith('data-')) {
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
  return node;
}

function createIcon(name) {
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '2');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('class', 'icon');
  svg.setAttribute('aria-hidden', 'true');
  const paths = ICON_PATHS[name] || [];
  for (const d of paths) {
    const p = document.createElementNS(SVG_NS, 'path');
    p.setAttribute('d', d);
    svg.appendChild(p);
  }
  return svg;
}

function showToast(message, isError = false) {
  if (!message) {
    return;
  }
  clearTimeout(toastTimer);
  el.toast.textContent = message;
  el.toast.className = isError ? 'toast is-error' : 'toast';
  el.toast.hidden = false;
  toastTimer = setTimeout(() => {
    el.toast.hidden = true;
  }, 2200);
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
    return trimmed;
  }
  try {
    const parsed = new URL(trimmed);
    return decodeURIComponent(parsed.pathname);
  } catch {
    return trimmed;
  }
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

async function openExternalUrl(url) {
  if (!url) {
    return;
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

function formatHostLabel(urlString, port) {
  if (urlString) {
    try {
      const parsed = new URL(urlString);
      return parsed.host;
    } catch {
      // ignore
    }
  }
  return port ? `localhost:${port}` : '';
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

async function handleServiceAction(action, itemId = undefined) {
  const key = `svc:${action}:${itemId || 'all'}`;
  withBusy(key, async () => {
    const data = await apiFetch('/api/service/action', { action, itemId });
    if (data.view) {
      applyServerState(data);
    }
    if (!data.ok) {
      showToast(data.error || '操作失败', true);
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

async function handleAiHandoff(mode, kind = undefined, itemId = undefined) {
  if (mode === 'register') {
    state.registering = true;
    render();
  }
  try {
    const conversationId = typeof window.sidecar?.conversationId === 'string'
      ? window.sidecar.conversationId.trim()
      : '';
    const data = await apiFetch('/api/ai/handoff', { mode, kind, itemId, conversationId });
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
    applyServerState(data);
    render();
  } else {
    showToast(data.error || '操作失败', true);
  }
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
  const identityChildren = [
    h('h1', { className: 'project-name', text: view?.displayName || 'AGY Runner' }),
  ];

  if (view?.gitBranch) {
    const inheritTip = view.inheritedFrom
      ? `继承自 ${view.inheritedName || ''} (${view.inheritedFrom})`
      : '';
    identityChildren.push(
      h('span', {
        className: 'branch-badge',
        title: inheritTip,
      }, [createIcon('branch'), view.gitBranch]),
    );
  }

  const syncBtn = h('button', {
    type: 'button',
    className: 'btn btn-ghost',
    disabled: state.busyKeys.has('sync'),
    onClick: () => handleAiHandoff('sync'),
  }, [createIcon('refresh'), '同步']);

  el.header.replaceChildren(
    h('div', { className: 'header-identity' }, identityChildren),
    syncBtn,
  );
}

function renderServiceCard(service) {
  const status = service.status || 'stopped';
  const card = h('div', { className: `item-card is-${status}` });

  if (status === 'stopped') {
    const left = [
      h('span', { className: 'status-dot is-stopped' }),
      h('span', { className: 'item-name', text: service.name }),
    ];
    if (service.expectedPort) {
      left.push(h('span', { className: 'port-label', text: `:${service.expectedPort}` }));
    }
    card.appendChild(
      h('div', { className: 'card-row' }, [
        h('div', { className: 'card-main' }, left),
        h('div', { className: 'card-controls' }, [
          h('button', {
            type: 'button',
            className: 'btn btn-primary',
            disabled: state.busyKeys.has(`svc:start:${service.id}`),
            onClick: () => handleServiceAction('start', service.id),
          }, [createIcon('play'), '启动']),
        ]),
      ]),
    );
    return card;
  }

  if (status === 'starting') {
    const left = [
      h('span', { className: 'status-dot is-starting' }),
      h('span', { className: 'item-name', text: service.name }),
    ];
    if (service.expectedPort) {
      left.push(h('span', { className: 'port-label', text: `:${service.expectedPort}` }));
    }
    card.appendChild(
      h('div', { className: 'card-row' }, [
        h('div', { className: 'card-main' }, left),
        h('span', { className: 'status-pill', text: '启动中…' }),
      ]),
    );
    return card;
  }

  if (status === 'running') {
    const left = [
      h('span', { className: 'status-dot is-running' }),
      h('span', { className: 'item-name', text: service.name }),
    ];
    if (service.external) {
      left.push(h('span', { className: 'badge badge-neutral', text: '外部' }));
    }

    const topRow = h('div', { className: 'card-row' }, [
      h('div', { className: 'card-main' }, left),
      h('div', { className: 'card-controls' }, [
        h('button', {
          type: 'button',
          className: 'btn btn-icon',
          title: '重启',
          'aria-label': '重启',
          disabled: state.busyKeys.has(`svc:restart:${service.id}`),
          onClick: () => handleServiceAction('restart', service.id),
        }, [createIcon('refresh')]),
        h('button', {
          type: 'button',
          className: 'btn btn-danger-ghost',
          disabled: state.busyKeys.has(`svc:stop:${service.id}`),
          onClick: () => handleServiceAction('stop', service.id),
        }, [createIcon('stop'), '停止']),
      ]),
    ]);

    const activeUrl = service.activeUrl || (service.activePort ? `http://localhost:${service.activePort}` : '');
    const hostLabel = formatHostLabel(activeUrl, service.activePort);
    const chipChildren = [h('span', { className: 'tabular', text: hostLabel || 'localhost' })];
    if (service.driftedFromPort && service.activePort && service.driftedFromPort !== service.activePort) {
      chipChildren.push(
        h('span', {
          className: 'badge badge-drift',
          text: `${service.driftedFromPort}→${service.activePort}`,
        }),
      );
    }

    const bottomRow = h('div', { className: 'card-row card-row-wrap' }, [
      h('button', {
        type: 'button',
        className: 'url-chip',
        onClick: () => openPreviewUrl(activeUrl),
      }, chipChildren),
      h('div', { className: 'card-controls' }, [
        h('button', {
          type: 'button',
          className: 'btn',
          onClick: () => openPreviewUrl(activeUrl),
        }, [createIcon('eye'), '预览']),
        h('button', {
          type: 'button',
          className: 'btn btn-icon',
          title: '外部打开',
          'aria-label': '外部打开',
          onClick: () => openExternalUrl(activeUrl),
        }, [createIcon('external')]),
        h('button', {
          type: 'button',
          className: 'btn btn-icon',
          title: '复制地址',
          'aria-label': '复制地址',
          onClick: () => copyText(activeUrl, '已复制'),
        }, [createIcon('copy')]),
      ]),
    ]);

    card.appendChild(topRow);
    card.appendChild(bottomRow);
    return card;
  }

  if (status === 'conflict') {
    const portPart = service.expectedPort ? `:${service.expectedPort} ` : '';
    const conflictText = service.conflictKind === 'worktree'
      ? `${portPart}主工作树占用`
      : `${portPart}被占用${service.conflictOwner ? ` (${service.conflictOwner})` : ''}`;
    card.appendChild(
      h('div', { className: 'card-row card-row-wrap' }, [
        h('div', { className: 'card-main' }, [
          h('span', { className: 'status-dot is-conflict' }),
          h('span', { className: 'item-name', text: service.name }),
          h('span', { className: 'conflict-text', text: conflictText }),
        ]),
        h('div', { className: 'card-controls' }, [
          h('button', {
            type: 'button',
            className: 'btn btn-warning',
            disabled: state.busyKeys.has(`svc:release_and_start:${service.id}`),
            onClick: () => handleServiceAction('release_and_start', service.id),
          }, [createIcon('bolt'), '接管']),
        ]),
      ]),
    );
    return card;
  }

  // error
  card.appendChild(
    h('div', { className: 'card-row card-row-wrap' }, [
      h('div', { className: 'card-main' }, [
        h('span', { className: 'status-dot is-error' }),
        h('span', { className: 'item-name', text: service.name }),
        h('span', { className: 'error-text', text: service.errorSummary || '启动失败' }),
      ]),
      h('div', { className: 'card-controls' }, [
        h('button', {
          type: 'button',
          className: 'btn btn-primary',
          onClick: () => handleAiHandoff('fix', 'service', service.id),
        }, [createIcon('sparkles'), 'AI 修复']),
        h('button', {
          type: 'button',
          className: 'btn btn-icon',
          title: '重试',
          'aria-label': '重试',
          disabled: state.busyKeys.has(`svc:start:${service.id}`),
          onClick: () => handleServiceAction('start', service.id),
        }, [createIcon('refresh')]),
      ]),
    ]),
  );
  return card;
}

function renderDeliveryCard(delivery) {
  const status = delivery.status || 'idle';
  const card = h('div', { className: `item-card is-${status}` });

  if (status === 'idle') {
    card.appendChild(
      h('div', { className: 'card-row' }, [
        h('div', { className: 'card-main' }, [
          h('span', { className: 'status-dot is-idle' }),
          h('span', { className: 'item-name', text: delivery.name }),
        ]),
        h('button', {
          type: 'button',
          className: 'btn',
          disabled: state.busyKeys.has(`del:build:${delivery.id}:`),
          onClick: () => handleDeliveryAction('build', delivery.id),
        }, [createIcon('package'), '打包']),
      ]),
    );
    return card;
  }

  if (status === 'building') {
    card.appendChild(
      h('div', { className: 'card-row' }, [
        h('div', { className: 'card-main' }, [
          h('span', { className: 'status-dot is-building' }),
          h('span', { className: 'item-name', text: delivery.name }),
        ]),
        h('span', { className: 'status-pill', text: '打包中…' }),
      ]),
    );
    return card;
  }

  if (status === 'delivered') {
    const titleChildren = [
      h('span', { className: 'status-dot is-delivered' }),
      h('span', { className: 'item-name', text: delivery.name }),
    ];
    if (delivery.durationText) {
      titleChildren.push(h('span', { className: 'duration-label', text: delivery.durationText }));
    }

    card.appendChild(
      h('div', { className: 'card-row' }, [
        h('div', { className: 'card-main' }, titleChildren),
        h('button', {
          type: 'button',
          className: 'btn btn-icon',
          title: '重新打包',
          'aria-label': '重新打包',
          disabled: state.busyKeys.has(`del:build:${delivery.id}:`),
          onClick: () => handleDeliveryAction('build', delivery.id),
        }, [createIcon('refresh')]),
      ]),
    );

    if (delivery.artifact) {
      card.appendChild(
        h('div', { className: 'artifact-row' }, [
          h('span', { className: 'artifact-name', text: delivery.artifact.name || '' }),
          h('span', { className: 'artifact-size', text: delivery.artifact.sizeFormatted || '' }),
        ]),
      );
    }

    const actionButtons = [];
    const postActions = Array.isArray(delivery.postActions) ? delivery.postActions : [];
    for (const postAction of postActions) {
      const iconName = postAction.kind === 'preview_static'
        ? 'eye'
        : (postAction.kind === 'install_macos_app' ? 'download' : 'external');
      actionButtons.push(
        h('button', {
          type: 'button',
          className: 'btn btn-primary',
          disabled: state.busyKeys.has(`del:post_action:${delivery.id}:${postAction.id}`),
          onClick: () => handleDeliveryAction('post_action', delivery.id, postAction.id),
        }, [createIcon(iconName), postAction.label]),
      );
    }
    actionButtons.push(
      h('button', {
        type: 'button',
        className: 'btn',
        disabled: state.busyKeys.has(`del:reveal_in_finder:${delivery.id}:`),
        onClick: () => handleDeliveryAction('reveal_in_finder', delivery.id),
      }, [createIcon('folder'), '定位']),
    );

    card.appendChild(h('div', { className: 'action-strip' }, actionButtons));
    return card;
  }

  // error
  card.appendChild(
    h('div', { className: 'card-row card-row-wrap' }, [
      h('div', { className: 'card-main' }, [
        h('span', { className: 'status-dot is-error' }),
        h('span', { className: 'item-name', text: delivery.name }),
        h('span', { className: 'error-text', text: delivery.errorSummary || '打包失败' }),
      ]),
      h('button', {
        type: 'button',
        className: 'btn btn-primary',
        onClick: () => handleAiHandoff('fix', 'delivery', delivery.id),
      }, [createIcon('sparkles'), 'AI 修复']),
    ]),
  );
  return card;
}

function renderContent(view) {
  if (!view || !view.registered) {
    el.content.replaceChildren(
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
    return;
  }

  const nodes = [];
  const services = Array.isArray(view.services) ? view.services : [];
  const deliveries = Array.isArray(view.deliveries) ? view.deliveries : [];

  if (services.length > 0) {
    const runningCount = services.filter((item) => item.status === 'running').length;
    const bulkActions = [];
    if (runningCount < services.length) {
      bulkActions.push(
        h('button', {
          type: 'button',
          className: 'btn btn-link',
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
          className: 'btn btn-link',
          text: '全停',
          disabled: state.busyKeys.has('svc:stop_all:all'),
          onClick: () => handleServiceAction('stop_all'),
        }),
      );
    }

    nodes.push(
      h('section', { className: 'section' }, [
        h('div', { className: 'section-header' }, [
          h('h2', { className: 'section-title', text: `服务 ${runningCount}/${services.length}` }),
          h('div', { className: 'section-actions' }, bulkActions),
        ]),
        h('div', { className: 'card-list' }, services.map(renderServiceCard)),
      ]),
    );
  }

  if (deliveries.length > 0) {
    nodes.push(
      h('section', { className: 'section' }, [
        h('div', { className: 'section-header' }, [
          h('h2', { className: 'section-title', text: '交付' }),
        ]),
        h('div', { className: 'card-list' }, deliveries.map(renderDeliveryCard)),
      ]),
    );
  }

  if (nodes.length === 0) {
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
      h('span', { className: 'footer-label' }, [createIcon('bolt'), `后台 ${otherRunning.length} 个服务`]),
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
            ? h('span', { className: 'port-label', text: `:${item.activePort}` })
            : null,
        ]),
        h('button', {
          type: 'button',
          className: 'btn btn-danger-ghost',
          text: '停止',
          onClick: () => handleGlobalAction('stop_one', item.workspacePath, item.serviceId),
        }),
      ]),
    );
    rows.push(
      h('button', {
        type: 'button',
        className: 'btn btn-danger-ghost footer-stop-all',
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

function renderModal() {
  if (!state.modal) {
    el.modalRoot.hidden = true;
    el.modalRoot.replaceChildren();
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
  renderContent(state.view);
  renderGlobalFooter(state.view);
}

el.modalRoot.addEventListener('click', (event) => {
  if (event.target === el.modalRoot) {
    closeModal();
  }
});

document.addEventListener('keydown', (event) => {
  if (event.key === 'Escape' && state.modal) {
    closeModal();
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

async function bootstrap() {
  if (window.sidecar?.getWorkspaceUris) {
    try {
      const uris = await window.sidecar.getWorkspaceUris();
      if (Array.isArray(uris) && uris.length > 0) {
        state.workspacePath = normalizeUriToPath(uris[0]);
      }
    } catch {
      // ignore initial workspace lookup error
    }
  }

  if (window.sidecar?.onWorkspaceChange) {
    window.sidecar.onWorkspaceChange((uris) => {
      const nextPath = Array.isArray(uris) && uris.length > 0
        ? normalizeUriToPath(uris[0])
        : '';
      if (nextPath !== state.workspacePath) {
        state.workspacePath = nextPath;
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
