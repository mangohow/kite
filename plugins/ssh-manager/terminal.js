/*!
 * KiteTerminal — 为 Kite SSH 插件内置的轻量终端模拟器（Canvas 渲染）
 * 支持：VT100/xterm 常用控制序列、16/256/真彩色、备用屏幕、滚动区域、
 * 回滚缓冲区、选区复制、终端内搜索、IME 组合输入、鼠标滚轮与区块光标。
 * 无任何外部依赖，遵循插件页面严格 CSP（不注入内联脚本）。
 */
(function (global) {
  'use strict';

  const FL = {
    BOLD: 1,
    DIM: 2,
    ITALIC: 4,
    UNDERLINE: 8,
    INVERSE: 16,
    STRIKE: 32,
    HIDDEN: 64,
    CONT: 128,
    WIDE: 256,
  };

  const DEFAULT_OPTS = {
    fontSize: 14,
    fontFamily: '"Cascadia Mono", "Cascadia Code", Consolas, "Courier New", monospace',
    cursorStyle: 'block',
    cursorBlink: true,
    copyOnSelect: false,
    scrollback: 3000,
    theme: null,
  };

  /* ---------- 字符宽度（CJK / 全角 / emoji 占 2 列） ---------- */
  function charWidth(cp) {
    if (cp === 0) return 0;
    if (cp < 32 || (cp >= 0x7f && cp < 0xa0)) return 0;
    // combining marks
    if (
      (cp >= 0x0300 && cp <= 0x036f) ||
      (cp >= 0x1ab0 && cp <= 0x1aff) ||
      (cp >= 0x1dc0 && cp <= 0x1dff) ||
      (cp >= 0x20d0 && cp <= 0x20ff) ||
      (cp >= 0xfe20 && cp <= 0xfe2f) ||
      (cp >= 0xfe00 && cp <= 0xfe0f) ||
      cp === 0x200d
    ) {
      return 0;
    }
    if (
      (cp >= 0x1100 && cp <= 0x115f) ||
      (cp >= 0x2e80 && cp <= 0x303e) ||
      (cp >= 0x3041 && cp <= 0x33ff) ||
      (cp >= 0x3400 && cp <= 0x4dbf) ||
      (cp >= 0x4e00 && cp <= 0x9fff) ||
      (cp >= 0xa000 && cp <= 0xa4cf) ||
      (cp >= 0xac00 && cp <= 0xd7a3) ||
      (cp >= 0xf900 && cp <= 0xfaff) ||
      (cp >= 0xfe30 && cp <= 0xfe4f) ||
      (cp >= 0xff00 && cp <= 0xff60) ||
      (cp >= 0xffe0 && cp <= 0xffe6) ||
      (cp >= 0x1f300 && cp <= 0x1faff) ||
      (cp >= 0x20000 && cp <= 0x3fffd)
    ) {
      return 2;
    }
    return 1;
  }

  function parseCsiParams(raw) {
    if (!raw) return [];
    const out = [];
    const parts = raw.split(';');
    for (let part of parts) {
      if (part.indexOf(':') >= 0) {
        const sub = part.split(':').map((s) => (s === '' ? 0 : Number(s) || 0));
        if (sub[0] === 38 || sub[0] === 48) {
          const rest = sub.slice(1);
          if (rest[0] === 2) {
            const vals = rest.length >= 5 ? rest.slice(2) : rest.slice(1);
            out.push(sub[0], 2, vals[0] || 0, vals[1] || 0, vals[2] || 0);
          } else if (rest[0] === 5) {
            out.push(sub[0], 5, rest[1] || 0);
          } else {
            out.push(sub[0]);
          }
        } else {
          out.push(sub[0]);
        }
      } else {
        out.push(part === '' ? 0 : Number(part) || 0);
      }
    }
    return out;
  }

  /* ---------- 行缓冲 ---------- */
  class Line {
    constructor(cols, bg) {
      this.ch = new Array(cols).fill(' ');
      this.fg = new Int32Array(cols).fill(-1);
      this.bg = new Int32Array(cols).fill(bg === undefined ? -1 : bg);
      this.fl = new Uint16Array(cols);
      this.wrap = false;
    }
  }

  class KiteTerminal {
    constructor(host, opts) {
      if (!host) throw new Error('KiteTerminal 需要挂载容器');
      this.host = host;
      this.opts = Object.assign({}, DEFAULT_OPTS, opts || {});
      this.onData = this.opts.onData || null;
      this.onResize = this.opts.onResize || null;
      this.onTitle = this.opts.onTitle || null;
      this.onCopy = this.opts.onCopy || null;
      this.onPaste = this.opts.onPaste || null; // () => Promise<string>
      this.onContextMenu = this.opts.onContextMenu || null;
      this.onScrollChange = this.opts.onScrollChange || null;
      this.onSelectionChange = this.opts.onSelectionChange || null;
      this.onBell = this.opts.onBell || null;

      this.root = document.createElement('div');
      this.root.className = 'kt-root';
      host.appendChild(this.root);

      this.canvas = document.createElement('canvas');
      this.canvas.className = 'kt-canvas';
      this.ctx = this.canvas.getContext('2d', { alpha: false });
      this.root.appendChild(this.canvas);

      this.sbar = document.createElement('div');
      this.sbar.className = 'kt-sbar';
      this.thumb = document.createElement('div');
      this.thumb.className = 'kt-thumb';
      this.sbar.appendChild(this.thumb);
      this.root.appendChild(this.sbar);

      this.ime = document.createElement('textarea');
      this.ime.className = 'kt-ime';
      this.ime.setAttribute('autocomplete', 'off');
      this.ime.setAttribute('autocorrect', 'off');
      this.ime.setAttribute('autocapitalize', 'off');
      this.ime.setAttribute('spellcheck', 'false');
      this.ime.setAttribute('aria-label', '终端输入');
      this.ime.rows = 1;
      this.root.appendChild(this.ime);

      this.imePreview = document.createElement('div');
      this.imePreview.className = 'kt-ime-preview';
      this.imePreview.hidden = true;
      this.root.appendChild(this.imePreview);

      // 尺寸 / 字体
      this.cols = 80;
      this.rows = 24;
      this.cellW = 8;
      this.lineH = 18;
      this.baseline = 14;
      this.cssW = 0;
      this.cssH = 0;
      this.dpr = 1;
      this.fontSize = this.opts.fontSize;
      this.fontFamily = this.opts.fontFamily;
      this.fontPx = this.fontSize + 'px ' + this.fontFamily;
      this.cursorStyle = this.opts.cursorStyle;
      this.cursorBlink = this.opts.cursorBlink;
      this.copyOnSelect = this.opts.copyOnSelect;
      this.scrollbackLimit = Math.max(200, Math.min(20000, this.opts.scrollback || 3000));

      // 屏幕缓冲
      this.screen = this._blankScreen();
      this.altLines = null;
      this.altActive = false;
      this.scrollback = [];
      this.scrollOffset = 0;
      this.scrollTop = 0;
      this.scrollBottom = this.rows - 1;

      // 光标
      this.cx = 0;
      this.cy = 0;
      this.savedCursor = null;
      this.pendingWrap = false;
      this.cursorVisible = true;

      // 模式
      this.autowrap = true;
      this.appCursor = false;
      this.bracketedPaste = false;
      this.insertMode = false;

      // 画笔
      this._fg = -1;
      this._bg = -1;
      this._flags = 0;

      // 解析器
      this._state = 0;
      this._csiBuf = '';
      this._oscBuf = '';
      this._combining = '';

      // 选区与搜索
      this._sel = null;
      this._dragging = false;
      this._dragAnchor = null;
      this._matches = [];
      this._matchByLine = new Map();
      this._matchIdx = -1;
      this._searchOpts = null;

      // 渲染 & 焦点
      this.focused = false;
      this.blinkOn = true;
      this.active = true;
      this._raf = 0;
      this._pendingRender = false;
      this._lastBell = 0;

      this._onMouseDown = this._handleMouseDown.bind(this);
      this._onMouseMove = this._handleMouseMove.bind(this);
      this._onMouseUp = this._handleMouseUp.bind(this);
      this._onWheel = this._handleWheel.bind(this);
      this._onKeyDown = this._handleKeyDown.bind(this);
      this._onContextMenu = this._handleContextMenu.bind(this);

      this.bgCss = '#0b0e14';
      this.fgCss = '#d6deeb';
      this.palCss = [];
      this.cursorCss = '#8b9cff';
      this.cursorAccentCss = '#0b0e14';
      this.selectionCss = 'rgba(123,140,255,0.34)';
      this.searchCss = 'rgba(250,204,21,0.28)';
      this.searchActiveCss = 'rgba(250,204,21,0.62)';

      this.setTheme(this.opts.theme || (global.KiteTermThemes ? global.KiteTermThemes.get('kite-dark') : null));

      this._bindEvents();
      this._measure();
      this._blinkTimer = setInterval(() => {
        if (this.focused && this.cursorBlink && this.cursorVisible) {
          this.blinkOn = !this.blinkOn;
          this._dirty();
        }
      }, 530);

      if (typeof ResizeObserver !== 'undefined') {
        this._ro = new ResizeObserver(() => this.resize());
        this._ro.observe(this.root);
      }
      if (document.fonts && document.fonts.ready) {
        document.fonts.ready.then(() => {
          if (this._disposed) return;
          this._measure();
          this.resize();
        }).catch(() => {});
      }
      requestAnimationFrame(() => this.resize());
    }

    /* ================= 主题 / 字体 ================= */

    setTheme(theme) {
      if (!theme) return;
      const t = theme;
      this.theme = t;
      this.bgCss = t.background;
      this.fgCss = t.foreground;
      this.cursorCss = t.cursor || t.foreground;
      this.cursorAccentCss = t.cursorAccent || t.background;
      this.selectionCss = t.selection || 'rgba(123,140,255,0.35)';
      this.searchCss = t.search || 'rgba(250,204,21,0.28)';
      this.searchActiveCss = t.searchActive || 'rgba(250,204,21,0.65)';
      const pal = new Array(256);
      for (let i = 0; i < 16; i++) pal[i] = t.palette[i] || '#888888';
      const levels = [0, 95, 135, 175, 215, 255];
      for (let i = 0; i < 216; i++) {
        const r = levels[Math.floor(i / 36) % 6];
        const g = levels[Math.floor(i / 6) % 6];
        const b = levels[i % 6];
        pal[16 + i] = 'rgb(' + r + ',' + g + ',' + b + ')';
      }
      for (let i = 0; i < 24; i++) {
        const v = 8 + i * 10;
        pal[232 + i] = 'rgb(' + v + ',' + v + ',' + v + ')';
      }
      this.palCss = pal;
      if (this.root) this.root.style.background = this.bgCss;
      this._dirty();
    }

    _measure() {
      const ctx = this.ctx;
      ctx.save();
      ctx.setTransform(1, 0, 0, 1, 0, 0);
      const px = this.fontSize + 'px ' + this.fontFamily;
      this.fontPx = px;
      ctx.font = px;
      const m = ctx.measureText('M');
      const w = m.width;
      this.cellW = w > 2 ? w : this.fontSize * 0.6;
      let asc = m.fontBoundingBoxAscent;
      let desc = m.fontBoundingBoxDescent;
      if (!asc || !desc) {
        const mm = ctx.measureText('Mg');
        asc = mm.actualBoundingBoxAscent || this.fontSize * 0.8;
        desc = mm.actualBoundingBoxDescent || this.fontSize * 0.2;
      }
      this.lineH = Math.max(this.fontSize + 4, Math.round(this.fontSize * 1.34));
      this.baseline = Math.round((this.lineH - (asc + desc)) / 2 + asc);
      ctx.restore();
    }

    setFontSize(size) {
      const n = Math.max(8, Math.min(32, Math.round(Number(size) || 14)));
      if (n === this.fontSize) return;
      this.fontSize = n;
      this._measure();
      this.resize();
    }

    setFontFamily(family) {
      if (!family || family === this.fontFamily) return;
      this.fontFamily = family;
      this._measure();
      this.resize();
    }

    setCursorStyle(style) {
      this.cursorStyle = style === 'bar' || style === 'underline' ? style : 'block';
      this._dirty();
    }

    setCursorBlink(on) {
      this.cursorBlink = !!on;
      this.blinkOn = true;
      this._dirty();
    }

    setCopyOnSelect(on) {
      this.copyOnSelect = !!on;
    }

    setScrollback(n) {
      this.scrollbackLimit = Math.max(200, Math.min(20000, Number(n) || 3000));
      while (this.scrollback.length > this.scrollbackLimit) this.scrollback.shift();
      this.scrollOffset = Math.min(this.scrollOffset, this.scrollback.length);
      this._dirty();
    }

    /* ================= 网格 / 尺寸 ================= */

    _blankLine(bg) {
      return new Line(this.cols, bg === undefined ? -1 : bg);
    }

    _blankScreen() {
      const arr = [];
      for (let i = 0; i < this.rows; i++) arr.push(new Line(this.cols, -1));
      return arr;
    }

    _fitLine(line, cols) {
      if (line.ch.length === cols) return;
      const nch = new Array(cols).fill(' ');
      const nfg = new Int32Array(cols).fill(-1);
      const nbg = new Int32Array(cols).fill(-1);
      const nfl = new Uint16Array(cols);
      const n = Math.min(cols, line.ch.length);
      for (let i = 0; i < n; i++) {
        nch[i] = line.ch[i];
        nfg[i] = line.fg[i];
        nbg[i] = line.bg[i];
        nfl[i] = line.fl[i];
      }
      const ln = new Line(cols);
      ln.ch = nch;
      ln.fg = nfg;
      ln.bg = nbg;
      ln.fl = nfl;
      ln.wrap = line.wrap;
      line.ch = ln.ch;
      line.fg = ln.fg;
      line.bg = ln.bg;
      line.fl = ln.fl;
    }

    _normalizeWide(line) {
      const cols = this.cols;
      for (let x = 0; x < cols; x++) {
        const fl = line.fl[x];
        if (fl & FL.CONT) {
          if (x === 0 || !(line.fl[x - 1] & FL.WIDE)) {
            line.ch[x] = ' ';
            line.fl[x] = 0;
            line.fg[x] = -1;
            line.bg[x] = -1;
          }
        } else if (fl & FL.WIDE) {
          if (x + 1 >= cols || !(line.fl[x + 1] & FL.CONT)) {
            line.ch[x] = ' ';
            line.fl[x] = 0;
            line.fg[x] = -1;
            line.bg[x] = -1;
          }
        }
      }
    }

    resize() {
      if (!this.root) return;
      const w = this.root.clientWidth;
      const h = this.root.clientHeight;
      if (w < 24 || h < 24) return;
      this._measure();
      const cols = Math.max(10, Math.floor(w / this.cellW));
      const rows = Math.max(2, Math.floor(h / this.lineH));
      const dpr = Math.max(1, Math.min(3, global.devicePixelRatio || 1));
      this.cssW = w;
      this.cssH = h;
      this.dpr = dpr;
      const cw = Math.round(w * dpr);
      const chh = Math.round(h * dpr);
      if (this.canvas.width !== cw || this.canvas.height !== chh) {
        this.canvas.width = cw;
        this.canvas.height = chh;
      }
      let changed = false;
      if (cols !== this.cols || rows !== this.rows) {
        if (this.altActive) this._applyGrid(cols, rows);
        else this._reflowGrid(cols, rows);
        changed = true;
      }
      this._dirty();
      if (changed && typeof this.onResize === 'function') {
        try { this.onResize(cols, rows); } catch (_) {}
      }
    }

    // 窗口宽度变化时对主缓冲区做重排（scrollback + 主屏按逻辑行重新折行），避免历史输出被截断。
    // 备用屏幕（全屏应用）由远端在 SIGWINCH 后自行重绘，不参与重排。
    _reflowGrid(newCols, newRows) {
      const oldRows = this.rows;
      const oldCols = this.cols;
      if (newCols === oldCols && newRows === oldRows) return;
      const combined = this.scrollback.concat(this.screen);
      const groups = [];
      const lineGroup = new Map();
      let cur = null;
      for (const line of combined) {
        if (!cur) {
          cur = { cells: [], offsets: new Map() };
          groups.push(cur);
        }
        const gi = groups.length - 1;
        lineGroup.set(line, gi);
        cur.offsets.set(line, cur.cells.length);
        for (let x = 0; x < oldCols; x++) {
          cur.cells.push({ ch: line.ch[x], fg: line.fg[x], bg: line.bg[x], fl: line.fl[x] });
        }
        if (!line.wrap) cur = null;
      }
      // 去掉每个逻辑行尾部的默认空白（保留内部空格与属性）
      for (const g of groups) {
        let n = g.cells.length;
        while (n > 0) {
          const c = g.cells[n - 1];
          if (c.ch === ' ' && c.fg === -1 && c.bg === -1 && c.fl === 0) n--;
          else break;
        }
        g.cells.length = n;
      }
      const makeLine = (cells, wrap) => {
        const ln = new Line(newCols, -1);
        ln.wrap = wrap;
        for (let x = 0; x < newCols && x < cells.length; x++) {
          const c = cells[x];
          ln.ch[x] = c.ch;
          ln.fg[x] = c.fg;
          ln.bg[x] = c.bg;
          ln.fl[x] = c.fl;
        }
        return ln;
      };
      const newLines = [];
      const meta = [];
      for (const g of groups) {
        const startRow = newLines.length;
        const cells = g.cells;
        let count = 0;
        if (!cells.length) {
          const ln = new Line(newCols, -1);
          newLines.push(ln);
          count = 1;
        } else {
          let chunk = [];
          let x = 0;
          for (let i = 0; i < cells.length; i++) {
            const c = cells[i];
            const isWide = !!(c.fl & FL.WIDE);
            if (isWide && x === newCols - 1) {
              newLines.push(makeLine(chunk, true));
              chunk = [];
              x = 0;
              count++;
            }
            chunk.push(c);
            x++;
            if (isWide && i + 1 < cells.length && cells[i + 1].fl & FL.CONT) {
              chunk.push(cells[++i]);
              x++;
            }
            if (x >= newCols) {
              newLines.push(makeLine(chunk, true));
              chunk = [];
              x = 0;
              count++;
            }
          }
          if (chunk.length) {
            newLines.push(makeLine(chunk, false));
            count++;
          } else if (count > 0) {
            newLines[newLines.length - 1].wrap = false;
          }
        }
        meta.push({ startRow, count, cellsLen: cells.length });
      }
      // 旧光标位置映射到重排后的行列
      let curAbs = newLines.length - 1;
      let curCol = newCols - 1;
      let curPending = false;
      const oldCurLine = this.screen[this.cy];
      if (oldCurLine && lineGroup.has(oldCurLine)) {
        const gi = lineGroup.get(oldCurLine);
        const g = groups[gi];
        const m = meta[gi];
        const off = g.offsets.get(oldCurLine) + this.cx;
        let relRow = Math.floor(off / newCols);
        let relCol = off % newCols;
        if (relRow >= m.count) {
          relRow = m.count - 1;
          relCol = Math.min(newCols - 1, Math.max(0, off - relRow * newCols));
        } else if (off > 0 && off % newCols === 0 && relRow > 0) {
          // 光标正好位于折行边界：落在上一行末列并保留 pendingWrap 语义
          relRow--;
          relCol = newCols - 1;
          curPending = true;
        }
        curAbs = m.startRow + relRow;
        curCol = relCol;
      }
      // 行数变化：变高则在底部补空行；整体视口锚定底部
      while (newLines.length < newRows) newLines.push(new Line(newCols, -1));
      const screenStart = Math.max(0, newLines.length - newRows);
      let screen = newLines.slice(screenStart, screenStart + newRows);
      while (screen.length < newRows) screen.push(new Line(newCols, -1));
      let scrollback = newLines.slice(0, screenStart);
      if (scrollback.length > this.scrollbackLimit) scrollback = scrollback.slice(scrollback.length - this.scrollbackLimit);
      this.cols = newCols;
      this.rows = newRows;
      this.screen = screen;
      this.scrollback = scrollback;
      this.cy = Math.max(0, Math.min(newRows - 1, curAbs - screenStart));
      this.cx = Math.max(0, Math.min(newCols - 1, curCol));
      this.pendingWrap = curPending && this.cy === curAbs - screenStart;
      this.scrollTop = 0;
      this.scrollBottom = newRows - 1;
      this.scrollOffset = 0;
      this._sel = null;
      this._dragging = false;
      this._matches = [];
      this._matchByLine.clear();
      this._matchIdx = -1;
      this._emitSelection();
      this._emitScroll();
    }

    _applyGrid(cols, rows) {
      const oldRows = this.rows;
      // 先按新列宽修剪所有现有行
      const fit = (l) => this._fitLine(l, cols);
      for (const l of this.screen) fit(l);
      for (const l of this.scrollback) fit(l);
      if (this.altLines) for (const l of this.altLines) fit(l);
      const oldScrollTop = this.scrollTop;
      const oldScrollBottom = this.scrollBottom;
      this.cols = cols;
      this.rows = rows;

      if (rows !== oldRows) {
        if (rows > oldRows) {
          while (this.screen.length < rows) this.screen.push(new Line(cols, -1));
          if (this.altLines) while (this.altLines.length < rows) this.altLines.push(new Line(cols, -1));
        } else {
          const removed = [];
          while (this.screen.length > rows) removed.push(this.screen.shift());
          if (!this.altActive) {
            for (const l of removed) {
              this.scrollback.push(l);
              if (this.scrollback.length > this.scrollbackLimit) this.scrollback.shift();
            }
          }
          if (this.altLines) while (this.altLines.length > rows) this.altLines.pop();
        }
      }
      while (this.scrollback.length > this.scrollbackLimit) this.scrollback.shift();
      this.cx = Math.max(0, Math.min(cols - 1, this.cx));
      this.cy = Math.max(0, Math.min(rows - 1, this.cy));
      // 重置滚动区域为全屏
      this.scrollTop = 0;
      this.scrollBottom = rows - 1;
      this.scrollOffset = 0;
      this.pendingWrap = false;
      this._sel = null;
      this._dragging = false;
      this._matches = [];
      this._matchByLine.clear();
      this._matchIdx = -1;
      this._emitSelection();
      this._emitScroll();
    }

    /* ================= 行访问 ================= */

    _curLines() {
      return this.altActive && this.altLines ? this.altLines : this.screen;
    }

    _curLine() {
      return this._curLines()[this.cy];
    }

    _lineAtRow(y) {
      if (this.altActive && this.altLines) return this.altLines[y] || null;
      if (this.scrollOffset <= 0) return this.screen[y] || null;
      const total = this.scrollback.length + this.rows;
      const end = total - this.scrollOffset;
      const start = Math.max(0, end - this.rows);
      const idx = start + y;
      if (idx < 0 || idx >= end) return null;
      return idx < this.scrollback.length ? this.scrollback[idx] : this.screen[idx - this.scrollback.length];
    }

    _rowBaseAbs() {
      if (this.altActive) return 0;
      if (this.scrollOffset <= 0) return this.scrollback.length;
      const total = this.scrollback.length + this.rows;
      const end = total - this.scrollOffset;
      return Math.max(0, end - this.rows);
    }

    _absIndex(line) {
      if (!line) return -1;
      if (this.altActive && this.altLines) return this.altLines.indexOf(line);
      const si = this.screen.indexOf(line);
      if (si >= 0) return this.scrollback.length + si;
      return this.scrollback.indexOf(line);
    }

    _lineAtAbs(abs) {
      if (abs < 0) return null;
      if (this.altActive && this.altLines) return this.altLines[abs] || null;
      if (abs < this.scrollback.length) return this.scrollback[abs];
      const i = abs - this.scrollback.length;
      return this.screen[i] || null;
    }

    /* ================= 滚动 ================= */

    _scrollUp(n) {
      const lines = this._curLines();
      const top = this.scrollTop;
      const bottom = Math.min(this.scrollBottom, this.rows - 1);
      const full = !this.altActive && top === 0 && bottom === this.rows - 1;
      for (let k = 0; k < n; k++) {
        let removed = null;
        if (top === 0 && bottom === this.rows - 1) {
          removed = lines.shift();
          lines.push(new Line(this.cols, this._bg));
        } else {
          removed = lines.splice(top, 1)[0];
          lines.splice(bottom, 0, new Line(this.cols, this._bg));
        }
        if (full) {
          this.scrollback.push(removed);
          if (this.scrollback.length > this.scrollbackLimit) this.scrollback.shift();
          if (this.scrollOffset > 0) {
            this.scrollOffset = Math.min(this.scrollOffset + 1, this.scrollback.length);
          }
        }
      }
      this._dirty();
    }

    _scrollDown(n) {
      const lines = this._curLines();
      const top = this.scrollTop;
      const bottom = Math.min(this.scrollBottom, this.rows - 1);
      for (let k = 0; k < n; k++) {
        if (top === 0 && bottom === this.rows - 1) {
          lines.pop();
          lines.unshift(new Line(this.cols, this._bg));
        } else {
          lines.splice(bottom, 1);
          lines.splice(top, 0, new Line(this.cols, this._bg));
        }
      }
      this._dirty();
    }

    scrollBy(delta) {
      const max = this.altActive ? 0 : this.scrollback.length;
      const next = Math.max(0, Math.min(max, this.scrollOffset + delta));
      if (next !== this.scrollOffset) {
        this.scrollOffset = next;
        this._sel = null;
        this._emitSelection();
        this._dirty();
        this._emitScroll();
      }
    }

    scrollToBottom() {
      if (this.altActive || this.scrollOffset === 0) return;
      this.scrollOffset = 0;
      this._sel = null;
      this._emitSelection();
      this._dirty();
      this._emitScroll();
    }

    pageUp() {
      if (this.altActive) {
        this._sendAltArrows('up', Math.max(1, this.rows - 2));
        return;
      }
      this.scrollBy(Math.max(1, this.rows - 1));
      this._dirty();
    }

    pageDown() {
      if (this.altActive) {
        this._sendAltArrows('down', Math.max(1, this.rows - 2));
        return;
      }
      this.scrollBy(-Math.max(1, this.rows - 1));
      this._dirty();
    }

    _sendAltArrows(dir, times) {
      const app = this.appCursor;
      const seq = dir === 'up' ? (app ? '\x1bOA' : '\x1b[A') : app ? '\x1bOB' : '\x1b[B';
      let out = '';
      for (let i = 0; i < times; i++) out += seq;
      if (out) this._reply(out);
    }

    _dirty() {
      this._pendingRender = true;
      if (!this.active) return;
      if (this._raf) return;
      this._raf = requestAnimationFrame(() => {
        this._raf = 0;
        if (this._pendingRender && this.active) {
          this._pendingRender = false;
          this.render();
        }
      });
    }

    _emitScroll() {
      if (typeof this.onScrollChange === 'function') {
        try { this.onScrollChange(this.scrollOffset, this.altActive ? 0 : this.scrollback.length); } catch (_) {}
      }
    }

    _emitSelection() {
      if (typeof this.onSelectionChange === 'function') {
        try { this.onSelectionChange(!!this._sel); } catch (_) {}
      }
    }

    /* ================= 字符写入 ================= */

    _clearCellPair(line, col) {
      const cols = this.cols;
      const fl = line.fl[col];
      if (fl & FL.CONT) {
        if (col > 0) {
          line.ch[col - 1] = ' ';
          line.fl[col - 1] = 0;
          line.fg[col - 1] = -1;
          line.bg[col - 1] = -1;
        }
      } else if (fl & FL.WIDE) {
        if (col + 1 < cols && line.fl[col + 1] & FL.CONT) {
          line.ch[col + 1] = ' ';
          line.fl[col + 1] = 0;
          line.fg[col + 1] = -1;
          line.bg[col + 1] = -1;
        }
      }
    }

    _writeChar(cp) {
      const w = charWidth(cp);
      const str = String.fromCodePoint(cp);
      if (w === 0) {
        // 组合字符：附加到前一个非续接单元
        const line = this._curLine();
        let x = this.pendingWrap ? this.cx : this.cx - 1;
        for (; x >= 0; x--) {
          if (line.ch[x] !== '' && line.ch[x] !== undefined && !(line.fl[x] & FL.CONT)) {
            line.ch[x] = String(line.ch[x]) + str;
            break;
          }
        }
        this._dirty();
        return;
      }
      if (this.pendingWrap) {
        if (this.autowrap) {
          this._curLine().wrap = true;
          this.cx = 0;
          this._lineFeed();
        }
        this.pendingWrap = false;
      }
      if (w === 2 && this.cx === this.cols - 1) {
        if (this.autowrap) {
          this._curLine().wrap = true;
          this.cx = 0;
          this._lineFeed();
        } else {
          return;
        }
      }
      const line = this._curLine();
      const col = this.cx;
      this._clearCellPair(line, col);
      if (w === 2 && col + 1 < this.cols) this._clearCellPair(line, col + 1);
      line.ch[col] = str;
      line.fg[col] = this._fg;
      line.bg[col] = this._bg;
      line.fl[col] = this._flags | (w === 2 ? FL.WIDE : 0);
      if (w === 2) {
        line.ch[col + 1] = '';
        line.fg[col + 1] = this._fg;
        line.bg[col + 1] = this._bg;
        line.fl[col + 1] = this._flags | FL.CONT;
      }
      const next = col + w;
      if (next >= this.cols) {
        this.cx = this.cols - 1;
        if (this.autowrap) this.pendingWrap = true;
      } else {
        this.cx = next;
      }
      this._dirty();
    }

    /* ================= 控制序列执行 ================= */

    _lineFeed() {
      this.pendingWrap = false;
      if (this.cy === this.scrollBottom) {
        this._scrollUp(1);
      } else if (this.cy < this.rows - 1) {
        this.cy++;
      }
    }

    _reverseIndex() {
      this.pendingWrap = false;
      if (this.cy === this.scrollTop) {
        this._scrollDown(1);
      } else if (this.cy > 0) {
        this.cy--;
      }
    }

    _carriageReturn() {
      this.cx = 0;
      this.pendingWrap = false;
    }

    _backspace() {
      if (this.pendingWrap) {
        this.pendingWrap = false;
        return;
      }
      if (this.cx > 0) this.cx--;
    }

    _tab() {
      this.pendingWrap = false;
      const next = Math.min(this.cols - 1, (Math.floor(this.cx / 8) + 1) * 8);
      this.cx = next;
    }

    _backTab() {
      this.pendingWrap = false;
      this.cx = Math.max(0, Math.floor((this.cx - 1) / 8) * 8);
    }

    _cup(row, col) {
      const r = Math.max(1, Math.min(this.rows, row)) - 1;
      const c = Math.max(1, Math.min(this.cols, col)) - 1;
      this.cy = r;
      this.cx = c;
      this.pendingWrap = false;
    }

    _saveCursor() {
      this.savedCursor = { x: this.cx, y: this.cy, fg: this._fg, bg: this._bg, flags: this._flags, wrap: this.pendingWrap };
    }

    _restoreCursor() {
      const s = this.savedCursor;
      if (!s) {
        this.cx = 0;
        this.cy = 0;
        return;
      }
      this.cx = Math.max(0, Math.min(this.cols - 1, s.x));
      this.cy = Math.max(0, Math.min(this.rows - 1, s.y));
      this._fg = s.fg;
      this._bg = s.bg;
      this._flags = s.flags;
      this.pendingWrap = false;
    }

    _setAlt(on, mode) {
      if (on === this.altActive) {
        if (on && (mode === 1049 || mode === 1047)) this.altLines = this._blankScreen();
        return;
      }
      if (on) {
        const keep = mode === 47;
        const sx = this.cx;
        const sy = this.cy;
        this.altLines = this._blankScreen();
        this.altActive = true;
        this.scrollOffset = 0;
        this.scrollTop = 0;
        this.scrollBottom = this.rows - 1;
        this.pendingWrap = false;
        if (keep) {
          this.cx = sx;
          this.cy = sy;
        } else {
          this.cx = 0;
          this.cy = 0;
        }
        this._sel = null;
        this._emitSelection();
        this._emitScroll();
      } else {
        this.altActive = false;
        this.altLines = null;
        this.scrollTop = 0;
        this.scrollBottom = this.rows - 1;
        this.scrollOffset = 0;
        this.pendingWrap = false;
        this._sel = null;
        this._emitSelection();
        this._emitScroll();
      }
      this._dirty();
    }

    _setPrivateMode(modes, on) {
      for (const m of modes) {
        switch (m) {
          case 1: this.appCursor = on; break;
          case 7: this.autowrap = on; break;
          case 25: this.cursorVisible = on; break;
          case 47: this._setAlt(on, 47); break;
          case 1047: this._setAlt(on, 1047); break;
          case 1048:
            if (on) this._saveCursor(); else this._restoreCursor();
            break;
          case 1049:
            if (on) {
              this._saveCursor();
              this._setAlt(true, 1049);
            } else {
              this._setAlt(false, 1049);
              this._restoreCursor();
            }
            break;
          case 2004: this.bracketedPaste = on; break;
          default: break;
        }
      }
      this._dirty();
    }

    _clearRange(line, a, b, bg) {
      if (!line) return;
      const cols = this.cols;
      const from = Math.max(0, a);
      const to = Math.min(cols - 1, b);
      if (to < from) return;
      const useBg = bg === undefined ? this._bg : bg;
      for (let x = from; x <= to; x++) {
        line.ch[x] = ' ';
        line.fg[x] = -1;
        line.bg[x] = useBg;
        line.fl[x] = 0;
      }
      this._normalizeWide(line);
    }

    _clearLineObj(line, bg) {
      this._clearRange(line, 0, this.cols - 1, bg);
    }

    _eraseDisplay(mode) {
      const lines = this._curLines();
      if (mode === 0) {
        this._clearRange(lines[this.cy], this.cx, this.cols - 1);
        for (let y = this.cy + 1; y < this.rows; y++) this._clearLineObj(lines[y]);
      } else if (mode === 1) {
        for (let y = 0; y < this.cy; y++) this._clearLineObj(lines[y]);
        this._clearRange(lines[this.cy], 0, this.cx);
      } else if (mode === 2) {
        for (let y = 0; y < this.rows; y++) this._clearLineObj(lines[y]);
      } else if (mode === 3) {
        this.scrollback = [];
        this.scrollOffset = 0;
        for (let y = 0; y < this.rows; y++) this._clearLineObj(lines[y]);
        this._emitScroll();
      }
      this._dirty();
    }

    _eraseLine(mode) {
      const line = this._curLine();
      if (!line) return;
      if (mode === 0) this._clearRange(line, this.cx, this.cols - 1);
      else if (mode === 1) this._clearRange(line, 0, this.cx);
      else if (mode === 2) this._clearLineObj(line);
      this._dirty();
    }

    _eraseChars(n) {
      const line = this._curLine();
      if (!line) return;
      this._clearRange(line, this.cx, Math.min(this.cols - 1, this.cx + n - 1));
      this._dirty();
    }

    _insertCells(line, col, n) {
      n = Math.min(n, this.cols - col);
      if (n <= 0) return;
      for (let x = this.cols - 1; x >= col + n; x--) {
        line.ch[x] = line.ch[x - n];
        line.fg[x] = line.fg[x - n];
        line.bg[x] = line.bg[x - n];
        line.fl[x] = line.fl[x - n];
      }
      for (let x = col; x < col + n; x++) {
        line.ch[x] = ' ';
        line.fg[x] = -1;
        line.bg[x] = this._bg;
        line.fl[x] = 0;
      }
      this._normalizeWide(line);
    }

    _deleteCells(line, col, n) {
      n = Math.min(n, this.cols - col);
      if (n <= 0) return;
      for (let x = col; x < this.cols - n; x++) {
        line.ch[x] = line.ch[x + n];
        line.fg[x] = line.fg[x + n];
        line.bg[x] = line.bg[x + n];
        line.fl[x] = line.fl[x + n];
      }
      for (let x = this.cols - n; x < this.cols; x++) {
        line.ch[x] = ' ';
        line.fg[x] = -1;
        line.bg[x] = this._bg;
        line.fl[x] = 0;
      }
      this._normalizeWide(line);
    }

    _insertLines(n) {
      const lines = this._curLines();
      const top = this.cy;
      const bottom = Math.min(this.scrollBottom, this.rows - 1);
      if (top > bottom) return;
      for (let k = 0; k < n; k++) {
        lines.splice(bottom, 1);
        lines.splice(top, 0, new Line(this.cols, this._bg));
      }
      this.cx = 0;
      this.pendingWrap = false;
      this._dirty();
    }

    _deleteLines(n) {
      const lines = this._curLines();
      const top = this.cy;
      const bottom = Math.min(this.scrollBottom, this.rows - 1);
      if (top > bottom) return;
      for (let k = 0; k < n; k++) {
        lines.splice(top, 1);
        lines.splice(bottom, 0, new Line(this.cols, this._bg));
      }
      this.cx = 0;
      this.pendingWrap = false;
      this._dirty();
    }

    _extColor(params, i) {
      const mode = params[i + 1];
      if (mode === 5 && i + 2 < params.length) {
        const idx = Math.max(0, Math.min(255, params[i + 2] | 0));
        return { enc: -(idx + 2), next: i + 2 };
      }
      if (mode === 2 && i + 4 < params.length) {
        const r = Math.max(0, Math.min(255, params[i + 2] | 0));
        const g = Math.max(0, Math.min(255, params[i + 3] | 0));
        const b = Math.max(0, Math.min(255, params[i + 4] | 0));
        return { enc: (r << 16) | (g << 8) | b, next: i + 4 };
      }
      return null;
    }

    _sgr(params) {
      if (!params.length) params = [0];
      for (let i = 0; i < params.length; i++) {
        const p = params[i];
        if (p === 0) {
          this._fg = -1;
          this._bg = -1;
          this._flags = 0;
        } else if (p === 1) this._flags |= FL.BOLD;
        else if (p === 2) this._flags |= FL.DIM;
        else if (p === 3) this._flags |= FL.ITALIC;
        else if (p === 4) this._flags |= FL.UNDERLINE;
        else if (p === 5 || p === 6) { /* blink: 忽略 */ }
        else if (p === 7) this._flags |= FL.INVERSE;
        else if (p === 8) this._flags |= FL.HIDDEN;
        else if (p === 9) this._flags |= FL.STRIKE;
        else if (p === 21 || p === 22) this._flags &= ~(FL.BOLD | FL.DIM);
        else if (p === 23) this._flags &= ~FL.ITALIC;
        else if (p === 24) this._flags &= ~FL.UNDERLINE;
        else if (p === 25) { /* 取消 blink */ }
        else if (p === 27) this._flags &= ~FL.INVERSE;
        else if (p === 28) this._flags &= ~FL.HIDDEN;
        else if (p === 29) this._flags &= ~FL.STRIKE;
        else if (p >= 30 && p <= 37) this._fg = -(p - 30) - 2;
        else if (p === 38) {
          const r = this._extColor(params, i);
          if (r) {
            this._fg = r.enc;
            i = r.next;
          }
        } else if (p === 39) this._fg = -1;
        else if (p >= 40 && p <= 47) this._bg = -(p - 40) - 2;
        else if (p === 48) {
          const r = this._extColor(params, i);
          if (r) {
            this._bg = r.enc;
            i = r.next;
          }
        } else if (p === 49) this._bg = -1;
        else if (p >= 90 && p <= 97) this._fg = -(p - 90 + 8) - 2;
        else if (p >= 100 && p <= 107) this._bg = -(p - 100 + 8) - 2;
      }
    }

    _reply(str) {
      if (!str) return;
      if (typeof this.onData === 'function') {
        try { this.onData(str); } catch (_) {}
      }
    }

    _finishOsc() {
      const raw = this._oscBuf;
      this._oscBuf = '';
      const idx = raw.indexOf(';');
      const code = idx >= 0 ? raw.slice(0, idx) : raw;
      const rest = idx >= 0 ? raw.slice(idx + 1) : '';
      if ((code === '0' || code === '2') && rest && typeof this.onTitle === 'function') {
        try { this.onTitle(rest.slice(0, 200)); } catch (_) {}
      }
    }

    _dispatchCSI(final, buf) {
      let i = 0;
      let priv = '';
      while (i < buf.length && '?><=!'.indexOf(buf[i]) >= 0) {
        priv += buf[i];
        i++;
      }
      let rest = buf.slice(i).replace(/[ !"'*+\-.\/]/g, '');
      const params = parseCsiParams(rest);
      const p = (idx, def) => {
        const v = params[idx];
        return v === undefined || v === 0 ? def : v;
      };
      const n0 = params[0] === undefined ? 0 : params[0];

      switch (final) {
        case 'A':
          this.cy = Math.max(0, this.cy - p(0, 1));
          this.pendingWrap = false;
          break;
        case 'B':
          this.cy = Math.min(this.rows - 1, this.cy + p(0, 1));
          this.pendingWrap = false;
          break;
        case 'C':
          this.cx = Math.min(this.cols - 1, this.cx + p(0, 1));
          this.pendingWrap = false;
          break;
        case 'D':
          this.cx = Math.max(0, this.cx - p(0, 1));
          this.pendingWrap = false;
          break;
        case 'E':
          this.cy = Math.min(this.rows - 1, this.cy + p(0, 1));
          this.cx = 0;
          this.pendingWrap = false;
          break;
        case 'F':
          this.cy = Math.max(0, this.cy - p(0, 1));
          this.cx = 0;
          this.pendingWrap = false;
          break;
        case 'G':
        case '`':
          this.cx = Math.max(0, Math.min(this.cols - 1, p(0, 1) - 1));
          this.pendingWrap = false;
          break;
        case 'H':
        case 'f':
          this._cup(p(0, 1), p(1, 1));
          break;
        case 'd':
          this.cy = Math.max(0, Math.min(this.rows - 1, p(0, 1) - 1));
          this.pendingWrap = false;
          break;
        case 'e':
          this.cy = Math.min(this.rows - 1, this.cy + p(0, 1));
          break;
        case 'J':
          this._eraseDisplay(n0);
          break;
        case 'K':
          this._eraseLine(n0);
          break;
        case 'X':
          this._eraseChars(p(0, 1));
          break;
        case '@':
          this._insertCells(this._curLine(), this.cx, p(0, 1));
          this._dirty();
          break;
        case 'P':
          this._deleteCells(this._curLine(), this.cx, p(0, 1));
          this._dirty();
          break;
        case 'L':
          this._insertLines(Math.min(p(0, 1), this.rows));
          break;
        case 'M':
          this._deleteLines(Math.min(p(0, 1), this.rows));
          break;
        case 'S': {
          const n = Math.min(p(0, 1), this.rows);
          // 区域滚动：不进入回滚缓冲（仅整屏滚动进历史）
          const top = this.scrollTop;
          const bottom = this.scrollBottom;
          if (top === 0 && bottom === this.rows - 1 && !this.altActive) {
            this._scrollUp(n);
          } else {
            const lines = this._curLines();
            for (let k = 0; k < n; k++) {
              lines.splice(top, 1);
              lines.splice(bottom, 0, new Line(this.cols, this._bg));
            }
          }
          break;
        }
        case 'T': {
          const n = Math.min(p(0, 1), this.rows);
          this._scrollDown(n);
          break;
        }
        case 'm':
          this._sgr(params);
          break;
        case 'r': {
          const top = params[0] === undefined || params[0] === 0 ? 1 : params[0];
          const bottom = params[1] === undefined || params[1] === 0 ? this.rows : params[1];
          const t = Math.max(1, Math.min(this.rows, top));
          const b = Math.max(1, Math.min(this.rows, bottom));
          if (t < b) {
            this.scrollTop = t - 1;
            this.scrollBottom = b - 1;
          } else {
            this.scrollTop = 0;
            this.scrollBottom = this.rows - 1;
          }
          this._cup(1, 1);
          break;
        }
        case 's':
          if (!params.length) this._saveCursor();
          break;
        case 'u':
          this._restoreCursor();
          break;
        case 'h':
        case 'l': {
          const on = final === 'h';
          if (priv.indexOf('?') >= 0) {
            this._setPrivateMode(params, on);
          } else {
            for (const m of params) {
              if (m === 4) this.insertMode = on;
            }
          }
          break;
        }
        case 'c':
          if (priv.indexOf('>') >= 0) this._reply('\x1b[>0;276;0c');
          else this._reply('\x1b[?1;2c');
          break;
        case 'n': {
          if (n0 === 6) {
            this._reply((priv.indexOf('?') >= 0 ? '\x1b[?' : '\x1b[') + (this.cy + 1) + ';' + (this.cx + 1) + 'R');
          } else if (n0 === 5) {
            this._reply('\x1b[0n');
          }
          break;
        }
        case 'Z':
          this._backTab();
          break;
        case 'g':
        case 'q':
        case 't':
          break;
        default:
          break;
      }
      this._dirty();
    }

    /* ================= 解析状态机 ================= */

    _normal(code) {
      if (code >= 0x20 && code !== 0x7f) {
        if (code === 0x9b) {
          this._state = 2;
          this._csiBuf = '';
          return;
        }
        if (code >= 0x80 && code < 0xa0) return;
        if (code === 0x200b || code === 0xfeff) return; // 零宽字符
        this._writeChar(code);
        return;
      }
      switch (code) {
        case 0x1b:
          this._state = 1;
          break;
        case 0x0a:
        case 0x0b:
        case 0x0c:
          this._lineFeed();
          break;
        case 0x0d:
          this._carriageReturn();
          break;
        case 0x08:
          this._backspace();
          break;
        case 0x09:
          this._tab();
          break;
        case 0x07: {
          const now = Date.now();
          if (now - this._lastBell > 250) {
            this._lastBell = now;
            if (typeof this.onBell === 'function') {
              try { this.onBell(); } catch (_) {}
            }
          }
          break;
        }
        default:
          break;
      }
    }

    _esc(code) {
      this._state = 0;
      switch (code) {
        case 0x5b: // [
          this._state = 2;
          this._csiBuf = '';
          break;
        case 0x5d: // ]
          this._state = 3;
          this._oscBuf = '';
          break;
        case 0x50: // P (DCS)
        case 0x5e: // ^ (PM)
        case 0x5f: // _ (APC)
          this._state = 5;
          break;
        case 0x28:
        case 0x29:
        case 0x2a:
        case 0x2b:
        case 0x23:
          this._state = 6;
          break;
        case 0x37: // 7
          this._saveCursor();
          break;
        case 0x38: // 8
          this._restoreCursor();
          break;
        case 0x44: // D index
          this._lineFeed();
          break;
        case 0x45: // E next line
          this._carriageReturn();
          this._lineFeed();
          break;
        case 0x4d: // M reverse index
          this._reverseIndex();
          break;
        case 0x63: // c reset
          this.reset();
          break;
        default:
          break;
      }
      this._dirty();
    }

    _csi(code) {
      if (code >= 0x40 && code <= 0x7e) {
        const final = String.fromCharCode(code);
        const buf = this._csiBuf;
        this._csiBuf = '';
        this._state = 0;
        this._dispatchCSI(final, buf);
        return;
      }
      if (code === 0x1b) {
        this._csiBuf = '';
        this._state = 1;
        return;
      }
      if (code === 0x18 || code === 0x1a) {
        this._csiBuf = '';
        this._state = 0;
        return;
      }
      if (this._csiBuf.length < 512) this._csiBuf += String.fromCodePoint(code);
    }

    _osc(code) {
      if (code === 0x07) {
        this._finishOsc();
        this._state = 0;
        return;
      }
      if (code === 0x1b) {
        this._state = 4;
        return;
      }
      if (this._oscBuf.length < 4096) this._oscBuf += String.fromCodePoint(code);
    }

    _oscEsc(code) {
      this._state = 0;
      if (code === 0x5c) this._finishOsc();
      else this._oscBuf = '';
    }

    _string(code) {
      if (code === 0x1b) this._state = 7;
    }

    _stringEsc(code) {
      this._state = code === 0x5c ? 0 : 5;
    }

    write(data) {
      if (data === undefined || data === null) return;
      const s = typeof data === 'string' ? data : String(data);
      if (!s) return;
      for (let i = 0; i < s.length; i++) {
        const code = s.codePointAt(i);
        if (code > 0xffff) i++;
        switch (this._state) {
          case 0: this._normal(code); break;
          case 1: this._esc(code); break;
          case 2: this._csi(code); break;
          case 3: this._osc(code); break;
          case 4: this._oscEsc(code); break;
          case 5: this._string(code); break;
          case 6: this._state = 0; break;
          case 7: this._stringEsc(code); break;
          default: this._state = 0; break;
        }
      }
      this._dirty();
    }

    reset() {
      this._state = 0;
      this._csiBuf = '';
      this._oscBuf = '';
      this.screen = [];
      for (let i = 0; i < this.rows; i++) this.screen.push(new Line(this.cols, -1));
      this.altLines = null;
      this.altActive = false;
      this.scrollback = [];
      this.scrollOffset = 0;
      this.scrollTop = 0;
      this.scrollBottom = this.rows - 1;
      this.cx = 0;
      this.cy = 0;
      this.savedCursor = null;
      this.pendingWrap = false;
      this._fg = -1;
      this._bg = -1;
      this._flags = 0;
      this.autowrap = true;
      this.appCursor = false;
      this.bracketedPaste = false;
      this.insertMode = false;
      this.cursorVisible = true;
      this._sel = null;
      this._dragging = false;
      this._matches = [];
      this._matchByLine.clear();
      this._matchIdx = -1;
      this._emitSelection();
      this._emitScroll();
      this._dirty();
    }

    clear() {
      // 清屏但保留回滚历史
      this.screen = [];
      for (let i = 0; i < this.rows; i++) this.screen.push(new Line(this.cols, -1));
      if (this.altActive && this.altLines) {
        this.altLines = [];
        for (let i = 0; i < this.rows; i++) this.altLines.push(new Line(this.cols, -1));
      }
      this.cx = 0;
      this.cy = 0;
      this.pendingWrap = false;
      this._sel = null;
      this._emitSelection();
      this._dirty();
    }

    /* ================= 渲染 ================= */

    _cssOf(enc, def) {
      if (enc === -1) return def;
      if (enc >= 0) {
        const v = enc & 0xffffff;
        return '#' + (v < 0x100000 ? '0' : '') + v.toString(16).padStart(6, '0');
      }
      const idx = (-enc - 2) & 255;
      return this.palCss[idx] || def;
    }

    render() {
      if (!this.cssW || !this.cssH || !this.cols || !this.rows) return;
      const ctx = this.ctx;
      const dpr = this.dpr;
      const cols = this.cols;
      const rows = this.rows;
      const cw = this.cellW;
      const lh = this.lineH;
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.fillStyle = this.bgCss;
      ctx.fillRect(0, 0, this.cssW, this.cssH);
      ctx.textBaseline = 'alphabetic';

      // 计算可见行
      let view;
      let baseAbs;
      if (this.altActive && this.altLines) {
        view = this.altLines;
        baseAbs = 0;
      } else if (this.scrollOffset <= 0) {
        view = this.screen;
        baseAbs = this.scrollback.length;
      } else {
        const total = this.scrollback.length + this.rows;
        const end = total - this.scrollOffset;
        const start = Math.max(0, end - this.rows);
        view = new Array(rows);
        for (let r = 0; r < rows; r++) {
          const idx = start + r;
          if (idx >= end || idx < 0) view[r] = null;
          else view[r] = idx < this.scrollback.length ? this.scrollback[idx] : this.screen[idx - this.scrollback.length] || null;
        }
        baseAbs = start;
      }

      const selRange = this._selRange();
      const hasSearch = this._matches.length > 0 && this._matchByLine.size > 0;
      const activeMatch = hasSearch && this._matchIdx >= 0 ? this._matches[this._matchIdx] : null;
      const cssOf = (enc, def) => this._cssOf(enc, def);
      const fgDef = this.fgCss;
      const bgDef = this.bgCss;

      for (let r = 0; r < rows; r++) {
        const line = view[r];
        if (!line) continue;
        const y = r * lh;
        const abs = baseAbs + r;

        // ---- 选区列范围 ----
        let selFrom = -1;
        let selTo = -1;
        if (selRange && abs >= selRange.sAbs && abs <= selRange.eAbs) {
          selFrom = abs === selRange.sAbs ? Math.max(0, selRange.sCol) : 0;
          selTo = abs === selRange.eAbs ? Math.min(cols - 1, selRange.eCol) : cols - 1;
          if (selTo < selFrom) {
            selFrom = -1;
            selTo = -1;
          }
        }

        // ---- 背景色块 ----
        let bStart = 0;
        let bCss = null;
        for (let x = 0; x <= cols; x++) {
          let css = null;
          if (x < cols) {
            const fl = line.fl[x];
            let bg = cssOf(line.bg[x], bgDef);
            if (fl & FL.INVERSE) bg = cssOf(line.fg[x], fgDef);
            if (bg !== bgDef) css = bg;
          }
          if (css !== bCss) {
            if (bCss) {
              const x0 = Math.round(bStart * cw);
              const x1 = Math.round(x * cw);
              if (x1 > x0) {
                ctx.fillStyle = bCss;
                ctx.fillRect(x0, y, x1 - x0, lh);
              }
            }
            bStart = x;
            bCss = css;
          }
        }

        // ---- 选区高亮 ----
        if (selFrom >= 0) {
          const x0 = Math.round(selFrom * cw);
          const x1 = Math.round((selTo + 1) * cw);
          ctx.fillStyle = this.selectionCss;
          ctx.fillRect(x0, y, x1 - x0, lh);
        }

        // ---- 搜索高亮 ----
        if (hasSearch) {
          const arr = this._matchByLine.get(line);
          if (arr) {
            for (const m of arr) {
              const x0 = Math.round(m.col * cw);
              const x1 = Math.round(Math.min(cols, m.col + m.len) * cw);
              ctx.fillStyle = m === activeMatch ? this.searchActiveCss : this.searchCss;
              ctx.fillRect(x0, y, Math.max(2, x1 - x0), lh);
            }
          }
        }

        // ---- 文本 ----
        let curFont = '';
        let curFg = '';
        let curUnderline = false;
        let curStrike = false;
        let text = '';
        let tStart = 0;
        const baselineY = y + this.baseline;
        const flush = (endX) => {
          if (!text) return;
          ctx.font = curFont;
          ctx.fillStyle = curFg;
          const px = Math.round(tStart * cw);
          ctx.fillText(text, px, baselineY);
          const pw = Math.max(1, Math.round(endX * cw) - px);
          if (curUnderline) ctx.fillRect(px, y + lh - 2, pw, 1);
          if (curStrike) ctx.fillRect(px, y + Math.round(lh * 0.56), pw, 1);
          text = '';
        };
        for (let x = 0; x < cols; x++) {
          const fl = line.fl[x];
          if (fl & FL.CONT) continue;
          const ch = line.ch[x];
          if (ch === '' || ch === undefined) continue;
          let fg = cssOf(line.fg[x], fgDef);
          const bg = cssOf(line.bg[x], bgDef);
          if (fl & FL.INVERSE) fg = bg;
          if (fl & FL.HIDDEN) fg = fl & FL.INVERSE ? cssOf(line.fg[x], fgDef) : bg;
          const bold = fl & FL.BOLD;
          const italic = fl & FL.ITALIC;
          const underline = (fl & FL.UNDERLINE) !== 0;
          const strike = (fl & FL.STRIKE) !== 0;
          const fontKey = (bold ? 'bold ' : '') + (italic ? 'italic ' : '') + this.fontPx;
          const wide = (fl & FL.WIDE) !== 0;
          if (wide) {
            flush(x);
            ctx.font = fontKey;
            ctx.fillStyle = fg;
            const px = Math.round(x * cw);
            ctx.fillText(String(ch), px, baselineY);
            const px1 = Math.round((x + 2) * cw);
            if (underline) ctx.fillRect(px, y + lh - 2, px1 - px, 1);
            if (strike) ctx.fillRect(px, y + Math.round(lh * 0.56), px1 - px, 1);
            tStart = x + 2;
            continue;
          }
          if (!text) {
            tStart = x;
            curFont = fontKey;
            curFg = fg;
            curUnderline = underline;
            curStrike = strike;
            text = String(ch);
          } else if (fg === curFg && fontKey === curFont && underline === curUnderline && strike === curStrike) {
            text += String(ch);
          } else {
            flush(x);
            tStart = x;
            curFont = fontKey;
            curFg = fg;
            curUnderline = underline;
            curStrike = strike;
            text = String(ch);
          }
        }
        flush(cols);
      }

      // ---- 光标 ----
      if (this.focused && this.cursorVisible && this.scrollOffset === 0 && this.blinkOn) {
        const lines = this._curLines();
        const cl = lines[this.cy];
        if (cl) {
          const x = this.cx;
          const y = this.cy * lh;
          const px = Math.round(x * cw);
          const pw = Math.max(1, Math.round((x + 1) * cw) - px);
          ctx.fillStyle = this.cursorCss;
          if (this.cursorStyle === 'bar') {
            ctx.fillRect(px, y, 2, lh);
          } else if (this.cursorStyle === 'underline') {
            ctx.fillRect(px, y + lh - 2, pw, 2);
          } else {
            const isWide = (cl.fl[x] & FL.WIDE) !== 0;
            const bw = isWide ? Math.max(1, Math.round((x + 2) * cw) - px) : pw;
            ctx.fillRect(px, y, bw, lh);
            const ch = cl.ch[x];
            if (ch !== undefined && ch !== '' && ch !== ' ') {
              ctx.font = this.fontPx;
              ctx.fillStyle = this.cursorAccentCss;
              ctx.fillText(String(ch), px, y + this.baseline);
            }
          }
        }
      }

      this._updateScrollbar();
      if (this._imePreview && !this._imePreview.hidden) this._positionIme();
    }

    _updateScrollbar() {
      const sb = this.scrollback.length;
      if (this.altActive || sb === 0) {
        this.sbar.style.display = 'none';
        return;
      }
      this.sbar.style.display = 'block';
      const trackH = this.cssH || this.root.clientHeight;
      if (trackH <= 0) return;
      const ratio = this.rows / (sb + this.rows);
      const thumbH = Math.max(26, Math.round(trackH * ratio));
      const maxTop = Math.max(0, trackH - thumbH);
      const frac = Math.min(1, this.scrollOffset / sb);
      this.thumb.style.height = thumbH + 'px';
      this.thumb.style.transform = 'translateY(' + Math.round((1 - frac) * maxTop) + 'px)';
    }

    /* ================= 选区 ================= */

    _selRange() {
      const sel = this._sel;
      if (!sel) return null;
      let sa = this._absIndex(sel.sLine);
      let ea = this._absIndex(sel.eLine);
      if (sa < 0 || ea < 0) return null;
      let sc = sel.sCol;
      let ec = sel.eCol;
      if (sa > ea || (sa === ea && sc > ec)) {
        const ta = sa;
        const tc = sc;
        sa = ea;
        sc = ec;
        ea = ta;
        ec = tc;
      }
      return { sAbs: sa, sCol: sc, eAbs: ea, eCol: ec };
    }

    hasSelection() {
      return !!this._sel && !!this.getSelectionText();
    }

    getSelectionText() {
      const range = this._selRange();
      if (!range) return '';
      const out = [];
      for (let abs = range.sAbs; abs <= range.eAbs; abs++) {
        const line = this._lineAtAbs(abs);
        if (!line) continue;
        const from = abs === range.sAbs ? range.sCol : 0;
        const to = abs === range.eAbs ? range.eCol : this.cols - 1;
        let s = '';
        for (let x = from; x <= to && x < this.cols; x++) {
          if (x < 0) continue;
          const fl = line.fl[x];
          if (fl & FL.CONT) continue;
          const ch = line.ch[x];
          if (ch === undefined) continue;
          s += String(ch);
        }
        const isLast = abs === range.eAbs;
        if (!isLast) {
          const next = this._lineAtAbs(abs + 1);
          const wrapped = line.wrap && next;
          if (wrapped) out.push(s);
          else out.push(s.replace(/\s+$/g, ''));
        } else {
          out.push(s.replace(/\s+$/g, ''));
        }
      }
      // 软换行连接：用 \n 连接非 wrap 行，wrap 行直接拼接
      let result = '';
      let prevWrapped = false;
      for (let i = 0; i < out.length; i++) {
        if (i === 0) result = out[i];
        else result += (prevWrapped ? '' : '\n') + out[i];
        const abs = range.sAbs + i;
        const line = this._lineAtAbs(abs);
        const next = this._lineAtAbs(abs + 1);
        prevWrapped = !!(line && line.wrap && next && abs < range.eAbs);
      }
      return result;
    }

    clearSelection() {
      if (!this._sel) return;
      this._sel = null;
      this._emitSelection();
      this._dirty();
    }

    selectAll() {
      if (this.altActive && this.altLines) {
        if (!this.altLines.length) return;
        this._sel = { sLine: this.altLines[0], sCol: 0, eLine: this.altLines[this.altLines.length - 1], eCol: this.cols - 1 };
      } else {
        const first = this.scrollback.length ? this.scrollback[0] : this.screen[0];
        const last = this.screen[this.rows - 1] || this.screen[this.screen.length - 1];
        if (!first || !last) return;
        this._sel = { sLine: first, sCol: 0, eLine: last, eCol: this.cols - 1 };
      }
      this._emitSelection();
      this._dirty();
    }

    copySelection() {
      const text = this.getSelectionText();
      if (!text) return '';
      if (typeof this.onCopy === 'function') {
        try { this.onCopy(text); } catch (_) {}
      }
      return text;
    }

    _cellFromEvent(e) {
      const rect = this.canvas.getBoundingClientRect();
      let x = Math.floor((e.clientX - rect.left) / this.cellW);
      let y = Math.floor((e.clientY - rect.top) / this.lineH);
      x = Math.max(0, Math.min(this.cols - 1, x));
      y = Math.max(0, Math.min(this.rows - 1, y));
      return { x, y };
    }

    _wordSelect(line, col) {
      if (!line) return;
      const text = line.ch;
      const isWord = (i) => {
        if (i < 0 || i >= this.cols) return false;
        if (line.fl[i] & FL.CONT) return true;
        const ch = String(text[i] === undefined ? ' ' : text[i]);
        if (!ch || ch === '') return false;
        return !/[\s'"`()\[\]{}<>;,|&]/.test(ch);
      };
      let l = col;
      let r = col;
      if (isWord(col)) {
        while (l > 0 && isWord(l - 1)) l--;
        while (r < this.cols - 1 && isWord(r + 1)) r++;
      }
      this._sel = { sLine: line, sCol: l, eLine: line, eCol: r };
    }

    _handleMouseDown(e) {
      if (e.button === 2) return; // 右键菜单交给 contextmenu
      if (e.button !== 0) return;
      e.preventDefault();
      this.focus();
      const { x, y } = this._cellFromEvent(e);
      const line = this._lineAtRow(y);
      if (!line) return;
      if (e.detail >= 3) {
        this._sel = { sLine: line, sCol: 0, eLine: line, eCol: this.cols - 1 };
        this._emitSelection();
        this._dirty();
        return;
      }
      if (e.detail === 2) {
        this._wordSelect(line, x);
        this._emitSelection();
        this._dirty();
        if (this.copyOnSelect) this.copySelection();
        return;
      }
      this._dragging = true;
      this._dragAnchor = { line, col: x };
      this._sel = { sLine: line, sCol: x, eLine: line, eCol: x };
      this._emitSelection();
      document.addEventListener('mousemove', this._onMouseMove);
      document.addEventListener('mouseup', this._onMouseUp);
      this._dirty();
    }

    _handleMouseMove(e) {
      if (!this._dragging || !this._dragAnchor) return;
      const rect = this.canvas.getBoundingClientRect();
      let y = Math.floor((e.clientY - rect.top) / this.lineH);
      let x = Math.floor((e.clientX - rect.left) / this.cellW);
      y = Math.max(0, Math.min(this.rows - 1, y));
      x = Math.max(0, Math.min(this.cols - 1, x));
      const line = this._lineAtRow(y);
      if (!line) return;
      this._sel = { sLine: this._dragAnchor.line, sCol: this._dragAnchor.col, eLine: line, eCol: x };
      this._dirty();
    }

    _handleMouseUp() {
      this._dragging = false;
      this._dragAnchor = null;
      document.removeEventListener('mousemove', this._onMouseMove);
      document.removeEventListener('mouseup', this._onMouseUp);
      if (this._sel) {
        const range = this._selRange();
        if (range && range.sAbs === range.eAbs && range.sCol === range.eCol) {
          this._sel = null;
        }
      }
      this._emitSelection();
      if (this._sel && this.copyOnSelect) this.copySelection();
      this._dirty();
    }

    _handleWheel(e) {
      e.preventDefault();
      let lines = e.deltaY;
      if (e.deltaMode === 1) lines *= 3;
      else if (e.deltaMode === 2) lines *= this.rows;
      else lines = lines / Math.max(16, this.lineH);
      let n = Math.round(lines);
      if (n === 0) n = e.deltaY > 0 ? 1 : -1;
      if (this.altActive && !e.shiftKey) {
        this._sendAltArrows(n < 0 ? 'up' : 'down', Math.min(5, Math.max(1, Math.abs(n))));
        return;
      }
      this.scrollBy(-n);
    }

    _handleContextMenu(e) {
      e.preventDefault();
      if (typeof this.onContextMenu === 'function') {
        this.onContextMenu(e, { hasSelection: this.hasSelection() });
      }
    }

    /* ================= 输入 ================= */

    focus() {
      if (!this.ime) return;
      try { this.ime.focus({ preventScroll: true }); } catch (_) { try { this.ime.focus(); } catch (_) {} }
    }

    blur() {
      try { this.ime.blur(); } catch (_) {}
    }

    _resetBlink() {
      this.blinkOn = true;
      if (this._raf === 0) this._dirty();
    }

    _sendInput(data) {
      if (!data) return;
      this._resetBlink();
      if (this.scrollOffset > 0) this.scrollToBottom();
      if (typeof this.onData === 'function') {
        try { this.onData(data); } catch (_) {}
      }
    }

    paste(text) {
      if (text === undefined || text === null) return;
      let s = String(text);
      if (!s) return;
      if (this.bracketedPaste) {
        s = s.replace(/\x1b\[201~/g, '').replace(/\x1b\[200~/g, '');
        this._sendInput('\x1b[200~' + s + '\x1b[201~');
      } else {
        s = s.replace(/\r\n/g, '\r').replace(/\n/g, '\r');
        this._sendInput(s);
      }
    }

    _keySeqForArrow(key, letter, mod) {
      if (mod > 1) return '\x1b[1;' + mod + letter;
      if (this.appCursor) return '\x1bO' + letter;
      return '\x1b[' + letter;
    }

    _handleKeyDown(e) {
      if (this._composing) return;
      if (e.isComposing || e.keyCode === 229) return;
      const key = e.key;
      const ctrl = e.ctrlKey || e.metaKey;
      const shift = e.shiftKey;
      const alt = e.altKey;

      // Ctrl+Tab / Ctrl+Shift+Tab 切换标签页，交给应用层处理
      if (ctrl && key === 'Tab') return;
      // 让应用级快捷键冒泡（Ctrl+Shift+T/W/E/F/K/逗号 与缩放）
      if (ctrl && shift) {
        const up = key.length === 1 ? key.toUpperCase() : key;
        if (up === 'T' || up === 'W' || up === 'E' || up === 'F' || up === 'K') return;
        if (key === '=' || key === '+' || key === '-' || key === '_' || key === '0') return;
        if (up === 'C') {
          e.preventDefault();
          if (this.hasSelection()) this.copySelection();
          return;
        }
        if (up === 'V') {
          e.preventDefault();
          this._requestPaste();
          return;
        }
        if (up === 'A') {
          e.preventDefault();
          this.selectAll();
          return;
        }
      }

      if (ctrl && !shift && key === 'Insert') {
        e.preventDefault();
        this._requestPaste();
        return;
      }
      if (shift && !ctrl && key === 'Insert') {
        e.preventDefault();
        this._requestPaste();
        return;
      }

      // Ctrl+Shift+方向键 等带修饰的方向键
      const arrowMap = { ArrowUp: ['A', 'up'], ArrowDown: ['B', 'down'], ArrowRight: ['C', 'right'], ArrowLeft: ['D', 'left'] };
      if (arrowMap[key]) {
        const [letter, dir] = arrowMap[key];
        let mod = 1 + (shift ? 1 : 0) + (alt ? 2 : 0) + (ctrl ? 4 : 0);
        e.preventDefault();
        if (ctrl && shift && dir === 'up') {
          this.scrollBy(Math.max(1, Math.floor(this.rows / 2)));
          return;
        }
        if (ctrl && shift && dir === 'down') {
          this.scrollBy(-Math.max(1, Math.floor(this.rows / 2)));
          return;
        }
        this._sendInput(this._keySeqForArrow(key, letter, mod));
        return;
      }
      if (key === 'Home' || key === 'End') {
        let mod = 1 + (shift ? 1 : 0) + (alt ? 2 : 0) + (ctrl ? 4 : 0);
        e.preventDefault();
        this._sendInput(this._keySeqForArrow(key, key === 'Home' ? 'H' : 'F', mod));
        return;
      }
      if (key === 'PageUp') {
        e.preventDefault();
        if (shift) {
          this.pageUp();
        } else {
          this._sendInput('\x1b[5~');
        }
        return;
      }
      if (key === 'PageDown') {
        e.preventDefault();
        if (shift) {
          this.pageDown();
        } else {
          this._sendInput('\x1b[6~');
        }
        return;
      }
      if (key === 'Insert') {
        e.preventDefault();
        this._sendInput('\x1b[2~');
        return;
      }
      if (key === 'Delete') {
        e.preventDefault();
        this._sendInput('\x1b[3~');
        return;
      }
      if (key === 'Backspace') {
        e.preventDefault();
        if (ctrl) this._sendInput('\x17');
        else if (alt) this._sendInput('\x1b\x7f');
        else this._sendInput('\x7f');
        return;
      }
      if (key === 'Enter') {
        e.preventDefault();
        if (alt) this._sendInput('\x1b\r');
        else this._sendInput('\r');
        return;
      }
      if (key === 'Tab') {
        e.preventDefault();
        this._sendInput(shift ? '\x1b[Z' : '\t');
        return;
      }
      if (key === 'Escape') {
        e.preventDefault();
        this._sendInput('\x1b');
        return;
      }
      if (key === 'F1' || key === 'F2' || key === 'F3' || key === 'F4') {
        e.preventDefault();
        this._sendInput('\x1bO' + ({ F1: 'P', F2: 'Q', F3: 'R', F4: 'S' }[key]));
        return;
      }
      const fnMap = { F5: 15, F6: 17, F7: 18, F8: 19, F9: 20, F10: 21, F11: 23, F12: 24 };
      if (fnMap[key]) {
        e.preventDefault();
        this._sendInput('\x1b[' + fnMap[key] + '~');
        return;
      }

      // Ctrl 组合键
      if (ctrl && !alt && key.length === 1) {
        const lower = key.toLowerCase();
        if (lower >= 'a' && lower <= 'z') {
          if (lower === 'c' && !shift) {
            e.preventDefault();
            if (this.hasSelection()) this.copySelection();
            else this._sendInput('\x03');
            return;
          }
          if (lower === 'v' && !shift) {
            e.preventDefault();
            this._requestPaste();
            return;
          }
          e.preventDefault();
          this._sendInput(String.fromCharCode(lower.charCodeAt(0) - 96));
          return;
        }
        const ctrlPunct = { '@': '\x00', ' ': '\x00', '[': '\x1b', '\\': '\x1c', ']': '\x1d', '^': '\x1e', '_': '\x1f', '?': '\x7f' };
        if (ctrlPunct[key] !== undefined) {
          e.preventDefault();
          this._sendInput(ctrlPunct[key]);
          return;
        }
        if (key === '2') {
          e.preventDefault();
          this._sendInput('\x00');
          return;
        }
      }

      // Alt 组合（非 Ctrl）
      if (alt && !ctrl && key.length === 1) {
        e.preventDefault();
        this._sendInput('\x1b' + key);
        return;
      }

      // 可打印字符
      if (!ctrl && !alt && key.length === 1) {
        e.preventDefault();
        this._sendInput(key);
        return;
      }
      if (!ctrl && !alt && key === 'Dead') {
        return;
      }
    }

    async _requestPaste() {
      let text = '';
      if (typeof this.onPaste === 'function') {
        try {
          text = await this.onPaste();
        } catch (e) {
          return;
        }
      }
      if (typeof text === 'string' && text) this.paste(text);
    }

    /* ================= 搜索 ================= */

    search(query, opts) {
      const q = String(query || '');
      const caseSensitive = !!(opts && opts.caseSensitive);
      this._searchOpts = { query: q, caseSensitive };
      this._matches = [];
      this._matchByLine.clear();
      this._matchIdx = -1;
      if (!q) {
        this._dirty();
        return { count: 0, index: -1 };
      }
      const needle = caseSensitive ? q : q.toLowerCase();
      const lines = [];
      if (this.altActive && this.altLines) {
        for (const l of this.altLines) lines.push(l);
      } else {
        for (const l of this.scrollback) lines.push(l);
        for (const l of this.screen) lines.push(l);
      }
      outer: for (const line of lines) {
        let text = '';
        const colMap = [];
        for (let x = 0; x < this.cols; x++) {
          if (line.fl[x] & FL.CONT) continue;
          const ch = line.ch[x];
          if (ch === undefined || ch === '') continue;
          const s = String(ch);
          for (let k = 0; k < s.length; k++) colMap.push(x);
          text += s;
        }
        const hay = caseSensitive ? text : text.toLowerCase();
        let from = 0;
        while (from <= hay.length - needle.length) {
          const idx = hay.indexOf(needle, from);
          if (idx < 0) break;
          const endIdx = Math.min(colMap.length - 1, idx + needle.length - 1);
          const c0 = colMap[idx];
          const c1 = colMap[endIdx];
          const m = { line, col: c0, len: Math.max(1, c1 - c0 + 1) };
          this._matches.push(m);
          let arr = this._matchByLine.get(line);
          if (!arr) {
            arr = [];
            this._matchByLine.set(line, arr);
          }
          arr.push(m);
          if (this._matches.length >= 5000) break outer;
          from = idx + Math.max(1, needle.length);
        }
      }
      if (this._matches.length) {
        this._matchIdx = 0;
        this._gotoMatch(0);
      }
      this._dirty();
      return { count: this._matches.length, index: this._matchIdx };
    }

    searchNext(dir) {
      const total = this._matches.length;
      if (!total) return { count: 0, index: -1 };
      const d = dir < 0 ? -1 : 1;
      this._matchIdx = (this._matchIdx + d + total) % total;
      this._gotoMatch(this._matchIdx);
      this._dirty();
      return { count: total, index: this._matchIdx };
    }

    searchClear() {
      this._matches = [];
      this._matchByLine.clear();
      this._matchIdx = -1;
      this._searchOpts = null;
      this._dirty();
    }

    _gotoMatch(i) {
      const m = this._matches[i];
      if (!m) return;
      if (this.altActive) return;
      const abs = this._absIndex(m.line);
      if (abs < 0) return;
      const sb = this.scrollback.length;
      const targetTop = Math.max(0, Math.min(sb, abs - Math.floor(this.rows / 3)));
      const offset = sb - targetTop;
      if (offset !== this.scrollOffset) {
        this.scrollOffset = offset;
        this._emitScroll();
      }
    }

    /* ================= 对外辅助 ================= */

    getText(includeScrollback) {
      const lines = [];
      if (includeScrollback) {
        for (const l of this.scrollback) lines.push(this._lineToText(l));
      }
      const src = this.altActive && this.altLines ? this.altLines : this.screen;
      for (const l of src) lines.push(this._lineToText(l));
      return lines.join('\n');
    }

    _lineToText(line) {
      let s = '';
      for (let x = 0; x < this.cols; x++) {
        if (line.fl[x] & FL.CONT) continue;
        const ch = line.ch[x];
        if (ch !== undefined) s += String(ch);
      }
      return s.replace(/\s+$/g, '');
    }

    setActive(v) {
      this.active = !!v;
      if (this.active) {
        this.resize();
        if (this._pendingRender) {
          this._pendingRender = false;
          this._dirty();
        }
      } else {
        this.focused = false;
      }
    }

    /* ================= 事件绑定 ================= */

    _bindEvents() {
      this.canvas.addEventListener('mousedown', this._onMouseDown);
      this.canvas.addEventListener('wheel', this._onWheel, { passive: false });
      this.canvas.addEventListener('contextmenu', this._onContextMenu);
      this.ime.addEventListener('keydown', this._onKeyDown);
      this.ime.addEventListener('focus', () => {
        this.focused = true;
        this.blinkOn = true;
        this._dirty();
      });
      this.ime.addEventListener('blur', () => {
        this.focused = false;
        this._dirty();
      });

      // IME 组合输入
      this._composing = false;
      this.ime.addEventListener('compositionstart', () => {
        this._composing = true;
      });
      this.ime.addEventListener('compositionupdate', (e) => {
        this.imePreview.hidden = false;
        this.imePreview.textContent = e.data || '';
        this._positionIme();
      });
      this.ime.addEventListener('compositionend', (e) => {
        this._composing = false;
        this.imePreview.hidden = true;
        this.imePreview.textContent = '';
        this.ime.value = '';
        if (e.data) this._sendInput(e.data);
      });
      this.ime.addEventListener('input', () => {
        // 非 IME 输入（例如输入法直接提交、emoji 面板、拖入文本等）
        if (this._composing) return;
        const v = this.ime.value;
        this.ime.value = '';
        if (v) this._sendInput(v);
      });

      // 滚动条拖拽
      let sbDrag = false;
      const onSbMove = (ev) => {
        if (!sbDrag) return;
        const rect = this.sbar.getBoundingClientRect();
        const trackH = rect.height;
        const thumbH = this.thumb.getBoundingClientRect().height;
        const maxTop = Math.max(1, trackH - thumbH);
        const y = ev.clientY - rect.top - thumbH / 2;
        const frac = 1 - Math.max(0, Math.min(1, y / maxTop));
        const sb = this.scrollback.length;
        this.scrollOffset = Math.round(frac * sb);
        this._dirty();
        this._emitScroll();
      };
      const onSbUp = () => {
        sbDrag = false;
        document.removeEventListener('mousemove', onSbMove);
        document.removeEventListener('mouseup', onSbUp);
      };
      this.sbar.addEventListener('mousedown', (e) => {
        e.preventDefault();
        e.stopPropagation();
        sbDrag = true;
        onSbMove(e);
        document.addEventListener('mousemove', onSbMove);
        document.addEventListener('mouseup', onSbUp);
      });
      this._sbCleanup = () => {
        document.removeEventListener('mousemove', onSbMove);
        document.removeEventListener('mouseup', onSbUp);
      };

      this.root.addEventListener('mousedown', (e) => {
        if (e.target === this.root) this.focus();
      });
    }

    _positionIme() {
      const rect = this.root.getBoundingClientRect();
      const canvasRect = this.canvas.getBoundingClientRect();
      const x = canvasRect.left - rect.left + this.cx * this.cellW;
      const y = canvasRect.top - rect.top + this.cy * this.lineH;
      this.ime.style.left = Math.max(0, Math.round(x)) + 'px';
      this.ime.style.top = Math.max(0, Math.round(y)) + 'px';
      if (!this.imePreview.hidden) {
        this.imePreview.style.left = Math.max(0, Math.round(x)) + 'px';
        this.imePreview.style.top = Math.max(0, Math.round(y)) + 'px';
      }
    }

    dispose() {
      if (this._disposed) return;
      this._disposed = true;
      clearInterval(this._blinkTimer);
      if (this._raf) cancelAnimationFrame(this._raf);
      if (this._ro) {
        try { this._ro.disconnect(); } catch (_) {}
      }
      document.removeEventListener('mousemove', this._onMouseMove);
      document.removeEventListener('mouseup', this._onMouseUp);
      if (this._sbCleanup) this._sbCleanup();
      try { this.root.remove(); } catch (_) {}
    }
  }

  global.KiteTerminal = KiteTerminal;
})(typeof window !== 'undefined' ? window : globalThis);
