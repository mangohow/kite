/* Kite SSH — 通用 UI 工具：图标、格式化、提示、模态框、右键菜单 */
(function (global) {
  'use strict';

  const ICONS = {
    plus: '<path d="M12 5v14M5 12h14"/>',
    minus: '<path d="M5 12h14"/>',
    x: '<path d="M6 6l12 12M18 6L6 18"/>',
    check: '<path d="M5 12.5l4.5 4.5L19 7"/>',
    search: '<circle cx="11" cy="11" r="6.5"/><path d="M16 16l4.5 4.5"/>',
    settings:
      '<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .34 1.87l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.7 1.7 0 0 0-1.87-.34 1.7 1.7 0 0 0-1.03 1.56V21a2 2 0 1 1-4 0v-.09A1.7 1.7 0 0 0 8.95 19.3a1.7 1.7 0 0 0-1.87.34l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.7 1.7 0 0 0 .34-1.87 1.7 1.7 0 0 0-1.56-1.03H3a2 2 0 1 1 0-4h.09A1.7 1.7 0 0 0 4.7 8.95a1.7 1.7 0 0 0-.34-1.87l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.7 1.7 0 0 0 1.87.34h.04a1.7 1.7 0 0 0 1.03-1.56V3a2 2 0 1 1 4 0v.09a1.7 1.7 0 0 0 1.03 1.56 1.7 1.7 0 0 0 1.87-.34l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.7 1.7 0 0 0-.34 1.87v.04a1.7 1.7 0 0 0 1.56 1.03H21a2 2 0 1 1 0 4h-.09a1.7 1.7 0 0 0-1.51 1.03z"/>',
    terminal:
      '<rect x="3" y="4.5" width="18" height="15" rx="2.5"/><path d="M7.5 9l3.5 3-3.5 3M13 15.5h4"/>',
    folder:
      '<path d="M3.5 7.5a2 2 0 0 1 2-2h4l2 2.2h7a2 2 0 0 1 2 2v7.8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z"/>',
    folderOpen:
      '<path d="M3.5 7.5a2 2 0 0 1 2-2h4l2 2.2h7a2 2 0 0 1 2 2v1.3"/><path d="M3.5 10.5h17.2a1.2 1.2 0 0 1 1.15 1.55l-1.3 5a2 2 0 0 1-1.93 1.45H5.2a2 2 0 0 1-1.95-1.6L2.5 11.8z"/>',
    file: '<path d="M6.5 3.5h7.5l4.5 4.5v11.5a1.5 1.5 0 0 1-1.5 1.5H6.5A1.5 1.5 0 0 1 5 19.5v-14.5A1.5 1.5 0 0 1 6.5 3.5z"/><path d="M14 3.5V8h4.5"/>',
    upload: '<path d="M12 16V4M7 9l5-5 5 5M4.5 16.5v2A1.5 1.5 0 0 0 6 20h12a1.5 1.5 0 0 0 1.5-1.5v-2"/>',
    download: '<path d="M12 4v12M7 11l5 5 5-5M4.5 16.5v2A1.5 1.5 0 0 0 6 20h12a1.5 1.5 0 0 0 1.5-1.5v-2"/>',
    refresh:
      '<path d="M20 11a8 8 0 0 0-14.9-3M4 4v4h4M4 13a8 8 0 0 0 14.9 3M20 20v-4h-4"/>',
    trash:
      '<path d="M4.5 7h15M9.5 7V4.5h5V7M6.8 7l.8 12.2a1.5 1.5 0 0 0 1.5 1.3h5.8a1.5 1.5 0 0 0 1.5-1.3L17.2 7"/><path d="M10 11v5.5M14 11v5.5"/>',
    edit: '<path d="M4.5 19.5l1-4.2L16.2 4.6a1.8 1.8 0 0 1 2.5 0l.7.7a1.8 1.8 0 0 1 0 2.5L8.7 18.5z"/><path d="M14 6.8l3.2 3.2"/>',
    copy: '<rect x="8.5" y="8.5" width="11" height="11" rx="2"/><path d="M15.5 8.5V6a1.5 1.5 0 0 0-1.5-1.5H6A1.5 1.5 0 0 0 4.5 6v8A1.5 1.5 0 0 0 6 15.5h2.5"/>',
    more: '<circle cx="5.5" cy="12" r="1.2" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.2" fill="currentColor" stroke="none"/><circle cx="18.5" cy="12" r="1.2" fill="currentColor" stroke="none"/>',
    chevronLeft: '<path d="M14.5 6l-6 6 6 6"/>',
    chevronRight: '<path d="M9.5 6l6 6-6 6"/>',
    chevronUp: '<path d="M6 14.5l6-6 6 6"/>',
    chevronDown: '<path d="M6 9.5l6 6 6-6"/>',
    home: '<path d="M4 11l8-7 8 7"/><path d="M6 9.5V19a1 1 0 0 0 1 1h3.2v-5.2h3.6V20H17a1 1 0 0 0 1-1V9.5"/>',
    eye: '<path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z"/><circle cx="12" cy="12" r="3"/>',
    eyeOff:
      '<path d="M4 4l16 16M9.5 9.7a3 3 0 0 0 4.8 3.6M6.3 6.8C4 8.5 2.5 12 2.5 12s3.5 6.5 9.5 6.5c1.7 0 3.2-.4 4.5-1M17.9 16.2c2.2-1.7 3.6-4.2 3.6-4.2s-3.5-6.5-9.5-6.5c-.8 0-1.5.1-2.2.3"/>',
    lock: '<rect x="5" y="10.5" width="14" height="10" rx="2.2"/><path d="M8 10.5V7.5a4 4 0 0 1 8 0v3M12 14.5v2.5"/>',
    key: '<circle cx="8" cy="15.5" r="3.5"/><path d="M10.5 13L19 4.5M15.5 8l2.5 2.5M13 10.5l2 2"/>',
    server:
      '<rect x="4" y="4" width="16" height="7" rx="2"/><rect x="4" y="13" width="16" height="7" rx="2"/><path d="M8 7.5h.01M8 16.5h.01M12 7.5h5M12 16.5h5"/>',
    warning: '<path d="M12 4l9 15.5H3z"/><path d="M12 9.5v4.5M12 17h.01"/>',
    info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v5.5M12 7.6h.01"/>',
    transfer: '<path d="M7.5 4v15M4 8l3.5-4L11 8M16.5 20V5M13 16l3.5 4L20 16"/>',
    sftp: '<path d="M3.5 7.5a2 2 0 0 1 2-2h4l2 2.2h7a2 2 0 0 1 2 2v7.8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z"/><path d="M9.5 13l2 2-2 2M13 17h2.5"/>',
    bolt: '<path d="M13 2.5L4.5 13.5H11l-1 8L19.5 10H13z"/>',
    palette:
      '<path d="M12 3.5a8.5 8.5 0 1 0 0 17c1.2 0 2.2-.9 2.2-2 0-.6-.2-1-.6-1.4-.3-.4-.5-.8-.5-1.3 0-1 .8-1.8 1.9-1.8h1.6a3.9 3.9 0 0 0 3.9-3.9c0-4-3.8-6.6-8.5-6.6z"/><circle cx="7.8" cy="11.3" r="1"/><circle cx="10.5" cy="7.6" r="1"/><circle cx="15" cy="8.7" r="1"/>',
    keyboard:
      '<rect x="2.5" y="6" width="19" height="12" rx="2.5"/><path d="M6.5 10h.01M10 10h.01M13.5 10h.01M17 10h.01M7 14h10"/>',
    clock: '<circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/>',
    link: '<path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1.4 1.4"/><path d="M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1.4-1.4"/>',
    play: '<path d="M8 5.5v13l10.5-6.5z"/>',
    stop: '<rect x="6" y="6" width="12" height="12" rx="2"/>',
    external: '<path d="M14 4.5h5.5V10M19.5 4.5L11 13M9.5 5.5H6.5A2 2 0 0 0 4.5 7.5v10a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-3"/>',
    zoomIn: '<circle cx="11" cy="11" r="6.5"/><path d="M16 16l4.5 4.5M8.5 11h5M11 8.5v5"/>',
    zoomOut: '<circle cx="11" cy="11" r="6.5"/><path d="M16 16l4.5 4.5M8.5 11h5"/>',
    panel: '<rect x="3" y="4.5" width="18" height="15" rx="2.5"/><path d="M14.5 4.5v15"/>',
    lockOpen: '<rect x="5" y="10.5" width="14" height="10" rx="2.2"/><path d="M8 10.5V7.5a4 4 0 0 1 7.5-1.9"/>',
    arrowUp: '<path d="M12 19V5M6 11l6-6 6 6"/>',
    arrowDown: '<path d="M12 5v14M6 13l6 6 6-6"/>',
    arrowLeft: '<path d="M19 12H5M11 6l-6 6 6 6"/>',
    arrowRight: '<path d="M5 12h14M13 6l6 6-6 6"/>',
    sort: '<path d="M8 4v16M4.5 16.5L8 20l3.5-3.5M16 20V4M12.5 7.5L16 4l3.5 3.5"/>',
    sliders:
      '<path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/>',
    plug: '<path d="M9 3v5M15 3v5M6 8h12v3a6 6 0 0 1-12 0zM12 17v4"/>',
    spark: '<path d="M12 3l1.9 5.6L19.5 10l-5.6 1.9L12 17.5l-1.9-5.6L4.5 10l5.6-1.4z"/><path d="M18.5 15.5l.8 2.2 2.2.8-2.2.8-.8 2.2-.8-2.2-2.2-.8 2.2-.8z"/>',
    maximize: '<path d="M9 4H4v5M15 4h5v5M9 20H4v-5M15 20h5v-5"/>',
    history: '<path d="M4 12a8 8 0 1 0 2.3-5.6L4 8.5"/><path d="M4 4.5v4h4M12 8v4.5l3 1.8"/>',
    shield: '<path d="M12 3l7 3v5c0 4.6-2.9 8.2-7 10-4.1-1.8-7-5.4-7-10V6z"/>',
    clipboard: '<rect x="8.5" y="4.5" width="7" height="3.5" rx="1.2"/><path d="M8.5 6.5H7A1.5 1.5 0 0 0 5.5 8v10A1.5 1.5 0 0 0 7 19.5h10a1.5 1.5 0 0 0 1.5-1.5V8A1.5 1.5 0 0 0 17 6.5h-1.5"/><path d="M9 12h6M9 15.5h4"/>',
    star: '<path d="M12 3.5l2.6 5.3 5.9.8-4.3 4.1 1 5.8L12 16.8l-5.2 2.7 1-5.8L3.5 9.6l5.9-.8z"/>',
    filter: '<path d="M4 6h16M7 12h10M10 18h4"/>',
    sortAsc: '<path d="M8 19V5M4.5 8.5L8 5l3.5 3.5M16 19l3.5-3.5M19.5 15.5L16 12"/>',
  };

  function icon(name, size) {
    const body = ICONS[name] || ICONS.info;
    const s = size || 16;
    return (
      '<svg class="ic" width="' + s + '" height="' + s + '" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
      body +
      '</svg>'
    );
  }

  function esc(s) {
    return String(s === undefined || s === null ? '' : s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  }

  function uid(prefix) {
    const s = Date.now().toString(36) + Math.random().toString(36).slice(2, 8);
    return (prefix || 'id') + '_' + s;
  }

  function clamp(n, a, b) {
    return Math.max(a, Math.min(b, n));
  }

  function fmtBytes(n) {
    if (n === null || n === undefined || isNaN(Number(n))) return '—';
    n = Number(n);
    if (n < 0) return '—';
    if (n < 1024) return n + ' B';
    const units = ['KB', 'MB', 'GB', 'TB'];
    let v = n / 1024;
    let i = 0;
    while (v >= 1024 && i < units.length - 1) {
      v /= 1024;
      i++;
    }
    return (v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2)) + ' ' + units[i];
  }

  function pad2(n) {
    return n < 10 ? '0' + n : '' + n;
  }

  function fmtTimeSmart(ms) {
    if (!ms) return '—';
    const d = new Date(Number(ms));
    if (isNaN(d.getTime())) return '—';
    const now = new Date();
    const diff = now.getTime() - d.getTime();
    if (diff >= 0 && diff < 60 * 1000) return '刚刚';
    if (diff >= 0 && diff < 60 * 60 * 1000) return Math.floor(diff / 60000) + ' 分钟前';
    const sameDay = d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate();
    const hm = pad2(d.getHours()) + ':' + pad2(d.getMinutes());
    if (sameDay) return hm;
    const y = new Date(now.getTime() - 86400000);
    if (d.getFullYear() === y.getFullYear() && d.getMonth() === y.getMonth() && d.getDate() === y.getDate()) return '昨天 ' + hm;
    if (d.getFullYear() === now.getFullYear()) return pad2(d.getMonth() + 1) + '-' + pad2(d.getDate()) + ' ' + hm;
    return d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate()) + ' ' + hm;
  }

  function fmtTimeFull(ms) {
    if (!ms) return '—';
    const d = new Date(Number(ms));
    if (isNaN(d.getTime())) return '—';
    return (
      d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate()) + ' ' + pad2(d.getHours()) + ':' + pad2(d.getMinutes()) + ':' + pad2(d.getSeconds())
    );
  }

  function fmtDuration(ms) {
    if (!ms || ms < 0) ms = 0;
    const total = Math.floor(ms / 1000);
    const h = Math.floor(total / 3600);
    const m = Math.floor((total % 3600) / 60);
    const s = total % 60;
    if (h > 0) return h + 'h ' + pad2(m) + 'm ' + pad2(s) + 's';
    return pad2(m) + ':' + pad2(s);
  }

  function fmtDurationShort(ms) {
    if (!ms || ms < 0) ms = 0;
    const total = Math.round(ms / 1000);
    if (total < 60) return total + ' 秒';
    const m = Math.floor(total / 60);
    if (m < 60) return m + ' 分 ' + (total % 60) + ' 秒';
    return Math.floor(m / 60) + ' 小时 ' + (m % 60) + ' 分';
  }

  /* ---------- Toast ---------- */
  let toastHost = null;
  function toast(msg, kind, ms) {
    if (!toastHost) toastHost = document.getElementById('toastHost');
    if (!toastHost) return;
    kind = kind || 'info';
    const el = document.createElement('div');
    el.className = 'toast toast-' + kind;
    const ic = kind === 'success' ? 'check' : kind === 'error' ? 'warning' : kind === 'warn' ? 'warning' : 'info';
    el.innerHTML = '<span class="toast-ic">' + icon(ic, 15) + '</span><span class="toast-tx"></span>';
    el.querySelector('.toast-tx').textContent = String(msg);
    toastHost.appendChild(el);
    while (toastHost.children.length > 4) toastHost.removeChild(toastHost.firstChild);
    requestAnimationFrame(() => el.classList.add('show'));
    const ttl = ms || (kind === 'error' ? 4200 : 2600);
    setTimeout(() => {
      el.classList.remove('show');
      setTimeout(() => {
        try { el.remove(); } catch (_) {}
      }, 220);
    }, ttl);
  }

  /* ---------- 模态框 ---------- */
  const modalStack = [];
  function openModal(opts) {
    opts = opts || {};
    const root = document.getElementById('modalRoot');
    const mask = document.createElement('div');
    mask.className = 'modal-mask' + (opts.className ? ' ' + opts.className : '');
    const box = document.createElement('div');
    box.className = 'modal-box' + (opts.boxClass ? ' ' + opts.boxClass : '');
    box.setAttribute('role', 'dialog');
    box.setAttribute('aria-modal', 'true');
    if (opts.width) box.style.width = 'min(' + opts.width + 'px, calc(100vw - 32px))';

    let headerHtml = '';
    if (opts.title) {
      headerHtml =
        '<div class="modal-head">' +
        (opts.icon ? '<span class="modal-head-ic">' + icon(opts.icon, 18) + '</span>' : '') +
        '<div class="modal-head-tx"><b>' + esc(opts.title) + '</b>' + (opts.subtitle ? '<small>' + esc(opts.subtitle) + '</small>' : '') + '</div>' +
        (opts.dismissable === false ? '' : '<button type="button" class="modal-x" data-modal-close aria-label="关闭" title="关闭">' + icon('x', 16) + '</button>') +
        '</div>';
    }
    box.innerHTML = headerHtml + '<div class="modal-body"></div>' + (opts.footer ? '<div class="modal-foot"></div>' : '');
    if (opts.body) {
      const bodyEl = box.querySelector('.modal-body');
      if (typeof opts.body === 'string') bodyEl.innerHTML = opts.body;
      else bodyEl.appendChild(opts.body);
    }
    if (opts.boxClass && opts.boxClass.indexOf('modal-flush') >= 0) {
      // 自定义布局
    }

    const modal = {
      el: box,
      mask,
      onClose: opts.onClose || null,
      dismissable: opts.dismissable !== false,
      closed: false,
      close(result) {
        if (this.closed) return;
        this.closed = true;
        const i = modalStack.indexOf(modal);
        if (i >= 0) modalStack.splice(i, 1);
        try {
          if (typeof this.onClose === 'function') this.onClose(result);
        } catch (_) {}
        mask.classList.remove('show');
        setTimeout(() => {
          try { mask.remove(); } catch (_) {}
        }, 160);
      },
      setBody(html) {
        const bodyEl = box.querySelector('.modal-body');
        if (typeof html === 'string') bodyEl.innerHTML = html;
        else {
          bodyEl.innerHTML = '';
          bodyEl.appendChild(html);
        }
      },
      query(sel) {
        return box.querySelector(sel);
      },
    };

    box.querySelectorAll('[data-modal-close]').forEach((el) => {
      el.addEventListener('click', (e) => {
        e.preventDefault();
        if (opts.dismissable !== false) modal.close(null);
      });
    });

    if (opts.footer && opts.footer.length) {
      const foot = box.querySelector('.modal-foot');
      opts.footer.forEach((b, idx) => {
        if (b.spacer) {
          const sp = document.createElement('span');
          sp.className = 'spacer';
          foot.appendChild(sp);
          return;
        }
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'btn ' + (b.kind === 'primary' ? 'primary' : b.kind === 'danger' ? 'danger' : b.kind === 'subtle' ? 'subtle' : 'ghost') + (b.small ? ' sm' : '');
        if (b.id) btn.id = b.id;
        if (b.icon) btn.innerHTML = icon(b.icon, 15) + '<span>' + esc(b.label || '') + '</span>';
        else btn.textContent = b.label || '';
        btn.disabled = !!b.disabled;
        btn.addEventListener('click', async () => {
          if (btn.disabled) return;
          if (typeof b.onClick === 'function') {
            const r = await b.onClick(modal, btn);
            if (r === false) return;
          }
          if (b.close !== false && b !== opts.footer.find((x) => x.cancel)) {
            modal.close(b.value);
          }
        });
        foot.appendChild(btn);
      });
    }

    if (opts.dismissable !== false) {
      mask.addEventListener('mousedown', (e) => {
        if (e.target === mask) modal.close(null);
      });
    }
    box.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && opts.submitOnEnter) {
        const target = e.target;
        if (target && (target.tagName === 'TEXTAREA' || target.tagName === 'BUTTON' || target.tagName === 'SELECT')) return;
        const primary = box.querySelector('.modal-foot .btn.primary');
        if (primary && !primary.disabled) {
          e.preventDefault();
          primary.click();
        }
      }
    });

    mask.appendChild(box);
    root.appendChild(mask);
    modalStack.push(modal);
    requestAnimationFrame(() => mask.classList.add('show'));
    const focusTarget = box.querySelector('[autofocus]') || box.querySelector('input:not([type=hidden]), textarea, select') || box.querySelector('.modal-foot .btn.primary');
    if (focusTarget) {
      setTimeout(() => {
        try { focusTarget.focus(); } catch (_) {}
        if (focusTarget.select && focusTarget.tagName === 'INPUT' && focusTarget.type !== 'checkbox') {
          try { focusTarget.select(); } catch (_) {}
        }
      }, 30);
    }
    return modal;
  }

  function confirmDialog(opts) {
    opts = opts || {};
    return new Promise((resolve) => {
      let answered = false;
      const modal = openModal({
        title: opts.title || '确认操作',
        icon: opts.icon || (opts.danger ? 'warning' : 'info'),
        width: opts.width || 440,
        className: opts.danger ? 'confirm-danger' : '',
        body: '<p class="confirm-msg">' + esc(opts.message || '') + '</p>',
        footer: [
          { label: opts.cancelText || '取消', kind: 'ghost', onClick: () => { answered = true; resolve(false); } },
          {
            label: opts.confirmText || '确定',
            kind: opts.danger ? 'danger' : 'primary',
            onClick: () => { answered = true; resolve(true); },
          },
        ],
        onClose: () => { if (!answered) resolve(false); },
      });
      modal.el.classList.add('modal-confirm');
    });
  }

  function promptDialog(opts) {
    opts = opts || {};
    return new Promise((resolve) => {
      let answered = false;
      const modal = openModal({
        title: opts.title || '输入',
        icon: opts.icon || 'edit',
        width: opts.width || 440,
        submitOnEnter: true,
        body:
          '<div class="form-field">' +
          (opts.label ? '<label class="field-label">' + esc(opts.label) + '</label>' : '') +
          '<input class="input" id="promptInput" type="text" autocomplete="off" spellcheck="false" placeholder="' + esc(opts.placeholder || '') + '" value="' + esc(opts.value || '') + '" autofocus />' +
          '<div class="field-err" id="promptErr" hidden></div>' +
          (opts.hint ? '<p class="field-hint">' + esc(opts.hint) + '</p>' : '') +
          '</div>',
        footer: [
          { label: '取消', kind: 'ghost', onClick: () => { answered = true; resolve(null); } },
          {
            label: opts.confirmText || '确定',
            kind: opts.danger ? 'danger' : 'primary',
            onClick: (m) => {
              const input = m.query('#promptInput');
              const val = input ? input.value : '';
              const trimmed = opts.trim === false ? val : val.trim();
              if (opts.validate) {
                const err = opts.validate(trimmed);
                if (err) {
                  const errEl = m.query('#promptErr');
                  errEl.textContent = err;
                  errEl.hidden = false;
                  if (input) input.focus();
                  return false;
                }
              }
              answered = true;
              resolve(trimmed);
            },
          },
        ],
        onClose: () => { if (!answered) resolve(null); },
      });
      const input = modal.query('#promptInput');
      if (input && opts.selectText) {
        setTimeout(() => { try { input.select(); } catch (_) {} }, 40);
      }
    });
  }

  /* ---------- 右键 / 下拉菜单 ---------- */
  let menuEl = null;
  let menuCleanup = null;
  function closeMenu() {
    if (menuEl) {
      try { menuEl.remove(); } catch (_) {}
      menuEl = null;
    }
    if (menuCleanup) {
      menuCleanup();
      menuCleanup = null;
    }
  }
  function showMenu(x, y, items) {
    closeMenu();
    const el = document.createElement('div');
    el.className = 'ctx-menu';
    el.setAttribute('role', 'menu');
    const render = () => {
      el.innerHTML = '';
      items.forEach((it, idx) => {
        if (it.separator) {
          const sep = document.createElement('div');
          sep.className = 'ctx-sep';
          el.appendChild(sep);
          return;
        }
        if (it.heading) {
          const h = document.createElement('div');
          h.className = 'ctx-heading';
          h.textContent = it.heading;
          el.appendChild(h);
          return;
        }
        const b = document.createElement('button');
        b.type = 'button';
        b.className = 'ctx-item' + (it.danger ? ' danger' : '') + (it.disabled ? ' disabled' : '');
        b.disabled = !!it.disabled;
        b.innerHTML =
          '<span class="ctx-ic">' + (it.icon ? icon(it.icon, 15) : '') + '</span>' +
          '<span class="ctx-label">' + esc(it.label) + '</span>' +
          (it.shortcut ? '<span class="ctx-keys">' + esc(it.shortcut) + '</span>' : '') +
          (it.submenuArrow ? '<span class="ctx-arrow">' + icon('chevronRight', 13) + '</span>' : '');
        b.addEventListener('click', (e) => {
          e.stopPropagation();
          if (it.disabled) return;
          closeMenu();
          if (typeof it.onClick === 'function') it.onClick(e);
        });
        el.appendChild(b);
      });
      posMenu();
    };
    const posMenu = () => {
      const vw = window.innerWidth;
      const vh = window.innerHeight;
      el.style.left = '0px';
      el.style.top = '0px';
      const r = el.getBoundingClientRect();
      let nx = x;
      let ny = y;
      if (nx + r.width > vw - 8) nx = Math.max(8, x - r.width);
      if (ny + r.height > vh - 8) ny = Math.max(8, vh - r.height - 8);
      el.style.left = nx + 'px';
      el.style.top = ny + 'px';
    };
    el.addEventListener('mousedown', (e) => e.stopPropagation());
    el.addEventListener('contextmenu', (e) => e.preventDefault());
    document.body.appendChild(el);
    render();
    menuEl = el;
    const onDown = (e) => {
      if (menuEl && !menuEl.contains(e.target)) closeMenu();
    };
    const onKey = (e) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        closeMenu();
      }
    };
    const onBlur = () => closeMenu();
    setTimeout(() => {
      document.addEventListener('mousedown', onDown, true);
      window.addEventListener('keydown', onKey, true);
      window.addEventListener('blur', onBlur);
      window.addEventListener('resize', onBlur);
    }, 0);
    menuCleanup = () => {
      document.removeEventListener('mousedown', onDown, true);
      window.removeEventListener('keydown', onKey, true);
      window.removeEventListener('blur', onBlur);
      window.removeEventListener('resize', onBlur);
    };
  }

  /* ---------- 文件类型 ---------- */
  const KIND_MAP = {
    code: ['js', 'mjs', 'cjs', 'ts', 'tsx', 'jsx', 'go', 'py', 'rb', 'php', 'java', 'kt', 'c', 'h', 'cc', 'cpp', 'hpp', 'cs', 'rs', 'swift', 'sh', 'bash', 'zsh', 'fish', 'ps1', 'bat', 'cmd', 'lua', 'pl', 'r', 'dart', 'scala', 'vue', 'svelte', 'css', 'scss', 'less', 'html', 'htm', 'xml', 'sql', 'graphql', 'proto'],
    config: ['json', 'jsonc', 'yaml', 'yml', 'toml', 'ini', 'cfg', 'conf', 'env', 'properties', 'editorconfig', 'nginx', 'service', 'socket'],
    text: ['txt', 'md', 'markdown', 'rst', 'log', 'rtf', 'csv', 'tsv', 'readme', 'license', 'changelog', 'gitignore', 'dockerignore'],
    image: ['png', 'jpg', 'jpeg', 'gif', 'svg', 'webp', 'bmp', 'ico', 'tiff', 'tif', 'avif', 'psd'],
    archive: ['zip', 'tar', 'gz', 'tgz', 'bz2', 'xz', '7z', 'rar', 'zst', 'lz4', 'jar', 'war', 'deb', 'rpm', 'apk', 'dmg', 'iso'],
    key: ['pem', 'key', 'pub', 'ppk', 'crt', 'cer', 'p12', 'pfx', 'asc', 'gpg', 'kdbx'],
    binary: ['exe', 'dll', 'so', 'dylib', 'bin', 'o', 'a', 'class', 'pyc', 'wasm', 'msi', 'sys', 'img'],
    doc: ['pdf', 'doc', 'docx', 'xls', 'xlsx', 'ppt', 'pptx', 'odt', 'ods', 'odp', 'epub', 'mobi'],
    db: ['db', 'sqlite', 'sqlite3', 'mdb', 'dump'],
  };
  const EXT_TO_KIND = {};
  for (const k of Object.keys(KIND_MAP)) for (const e of KIND_MAP[k]) EXT_TO_KIND[e] = k;
  const KIND_ICON = {
    code: '<path d="M9.5 7.5L5 12l4.5 4.5M14.5 7.5L19 12l-4.5 4.5M12.5 5.5l-1 13"/>',
    config: '<path d="M4 7h8M16 7h4M4 17h3M11 17h9"/><circle cx="14" cy="7" r="2"/><circle cx="9" cy="17" r="2"/>',
    text: '<path d="M6.5 3.5h7.5l4.5 4.5v11.5a1.5 1.5 0 0 1-1.5 1.5H6.5A1.5 1.5 0 0 1 5 19.5v-14.5A1.5 1.5 0 0 1 6.5 3.5z"/><path d="M8.5 11.5h7M8.5 15h7M8.5 18h4"/>',
    image: '<rect x="3.5" y="5" width="17" height="14" rx="2.5"/><circle cx="8.5" cy="9.5" r="1.4"/><path d="M4 17l5-4.5 4 3.5 3-2.5 4 3.5"/>',
    archive: '<path d="M4 7.5L12 4l8 3.5v9L12 20l-8-3.5z"/><path d="M4 7.5l8 3.5 8-3.5M12 11v9M10 7.3l1.5.7M12.5 7l1.5.6"/>',
    key: '<circle cx="8" cy="15.5" r="3.5"/><path d="M10.5 13L19 4.5M15.5 8l2.5 2.5M13 10.5l2 2"/>',
    binary: '<rect x="4" y="4" width="16" height="16" rx="3"/><path d="M9 9l-2 3 2 3M15 9l2 3-2 3M12.8 8l-1.6 8"/>',
    doc: '<path d="M6.5 3.5h7.5l4.5 4.5v11.5a1.5 1.5 0 0 1-1.5 1.5H6.5A1.5 1.5 0 0 1 5 19.5v-14.5A1.5 1.5 0 0 1 6.5 3.5z"/><path d="M8.5 12h7M8.5 15.5h5"/>',
    db: '<ellipse cx="12" cy="6" rx="7" ry="2.8"/><path d="M5 6v6c0 1.5 3.1 2.8 7 2.8s7-1.3 7-2.8V6M5 12v6c0 1.5 3.1 2.8 7 2.8s7-1.3 7-2.8v-6"/>',
    generic: '<path d="M6.5 3.5h7.5l4.5 4.5v11.5a1.5 1.5 0 0 1-1.5 1.5H6.5A1.5 1.5 0 0 1 5 19.5v-14.5A1.5 1.5 0 0 1 6.5 3.5z"/><path d="M14 3.5V8h4.5"/>',
  };

  function fileKind(name, isDir) {
    if (isDir) return 'dir';
    const base = String(name || '').toLowerCase();
    if (base === 'dockerfile' || base === 'makefile' || base.startsWith('.')) {
      if (/\.(json|ya?ml|toml|ini|cfg|conf|env|gitignore|properties)$/.test(base)) return 'config';
      if (base === 'dockerfile' || base === 'makefile') return 'code';
    }
    const dot = base.lastIndexOf('.');
    if (dot < 0) return 'generic';
    const ext = base.slice(dot + 1);
    return EXT_TO_KIND[ext] || 'generic';
  }

  function fileIcon(name, isDir) {
    const kind = fileKind(name, isDir);
    if (kind === 'dir') {
      return '<span class="fic fic-dir">' + icon('folder', 17) + '</span>';
    }
    const body = KIND_ICON[kind] || KIND_ICON.generic;
    return (
      '<span class="fic fic-' + kind + '"><svg class="ic" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
      body +
      '</svg></span>'
    );
  }

  global.KiteCore = {
    icon,
    esc,
    uid,
    clamp,
    fmtBytes,
    fmtTimeSmart,
    fmtTimeFull,
    fmtDuration,
    fmtDurationShort,
    toast,
    openModal,
    confirmDialog,
    promptDialog,
    showMenu,
    closeMenu,
    fileKind,
    fileIcon,
    modalStack,
    copyText: null, // 由 app.js 注入
  };
})(typeof window !== 'undefined' ? window : globalThis);
