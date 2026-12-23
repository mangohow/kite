(function () {
  "use strict";

  const TOKEN = new URLSearchParams(location.hash.slice(1) || location.search.slice(1)).get("token") || "";
  const $ = (sel) => document.querySelector(sel);
  const STORE_KEY = "json-editor.doc.v1";
  const DEFAULT_JSON = JSON.stringify(
    {
      username: "123",
      address: "杭州",
      tags: ["kite", "json"],
      active: true,
      profile: { level: 3, roles: ["admin", "dev"] },
    },
    null,
    2,
  );
  const COMMON_KEYS = [
    "id", "name", "title", "value", "data", "items", "list", "status", "message", "code",
    "count", "total", "page", "size", "type", "url", "enabled", "active", "createdAt", "updatedAt",
  ];

  function esc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  async function api(path, opts) {
    const res = await fetch(path, {
      method: (opts && opts.method) || "GET",
      headers: { "X-Kite-Token": TOKEN, "Content-Type": "application/json" },
      body: opts && opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
    });
    let data = null;
    try { data = await res.json(); } catch (_) {}
    if (!res.ok) throw new Error((data && data.error) || "请求失败：" + res.status);
    return data;
  }

  const store = {
    async get(key) {
      if (window.utools && window.utools.storage) {
        try { return await window.utools.storage.getItem(key); } catch (_) {}
      }
      try {
        const r = await api("/api/storage/kv?key=" + encodeURIComponent(key));
        return r && r.exists ? r.value : null;
      } catch (_) {
        return null;
      }
    },
    async set(key, value) {
      if (window.utools && window.utools.storage) {
        await window.utools.storage.setItem(key, value);
        return;
      }
      await api("/api/storage/kv?key=" + encodeURIComponent(key), { method: "PUT", body: { value } });
    },
  };

  let toastTimer = 0;
  function toast(msg, isError) {
    const el = $("#toast");
    el.textContent = msg;
    el.className = "toast" + (isError ? " error" : "");
    el.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => (el.hidden = true), 2400);
  }

  /* ============================================================
   * 一、this 表达式求值（安全子集，不依赖 eval / new Function，CSP 友好）
   * 支持：this / 属性访问 .x ?.x / 下标 [expr] / .length
   *       Object.keys/values/entries、JSON.stringify、Array.isArray、String/Number/Boolean
   *       字符串与数组的只读方法：slice / substring / toUpperCase / toLowerCase /
   *       trim / includes / indexOf / startsWith / endsWith / split / join / at 等
   *       运算：+ - * / % == === != !== < <= > >= && || ?? ! 及括号、字面量
   * ============================================================ */

  function exprErr(msg, pos) {
    const e = new Error(msg);
    e.exprPos = pos;
    return e;
  }

  function tokenizeExpr(src) {
    const toks = [];
    let i = 0;
    const isDigit = (c) => c >= "0" && c <= "9";
    const isIdentStart = (c) => /[A-Za-z_$]/.test(c);
    const isIdent = (c) => /[A-Za-z0-9_$]/.test(c);
    while (i < src.length) {
      const c = src[i];
      if (/\s/.test(c)) { i++; continue; }
      if (c === '"' || c === "'") {
        const q = c;
        let j = i + 1;
        let out = "";
        while (j < src.length && src[j] !== q) {
          if (src[j] === "\\") {
            const n = src[j + 1];
            if (n === undefined) throw exprErr("字符串转义不完整", j);
            if (n === "u") {
              const hex = src.slice(j + 2, j + 6);
              if (!/^[0-9a-fA-F]{4}$/.test(hex)) throw exprErr("无效的 \\u 转义", j);
              out += String.fromCharCode(parseInt(hex, 16));
              j += 6;
              continue;
            }
            const map = { n: "\n", t: "\t", r: "\r", b: "\b", f: "\f", v: "\v", "0": "\0", "\\": "\\", '"': '"', "'": "'", "/": "/" };
            out += Object.prototype.hasOwnProperty.call(map, n) ? map[n] : n;
            j += 2;
            continue;
          }
          out += src[j];
          j++;
        }
        if (j >= src.length) throw exprErr("字符串缺少结束引号", i);
        toks.push({ t: "str", v: out, pos: i });
        i = j + 1;
        continue;
      }
      if (isDigit(c) || (c === "." && isDigit(src[i + 1] || ""))) {
        let j = i;
        while (j < src.length && /[0-9._]/.test(src[j])) j++;
        if (src[j] === "e" || src[j] === "E") {
          j++;
          if (src[j] === "+" || src[j] === "-") j++;
          while (j < src.length && isDigit(src[j])) j++;
        }
        const raw = src.slice(i, j).replace(/_/g, "");
        const num = Number(raw);
        if (!Number.isFinite(num)) throw exprErr("无效的数字：" + raw, i);
        toks.push({ t: "num", v: num, pos: i });
        i = j;
        continue;
      }
      if (isIdentStart(c)) {
        let j = i + 1;
        while (j < src.length && isIdent(src[j])) j++;
        toks.push({ t: "ident", v: src.slice(i, j), pos: i });
        i = j;
        continue;
      }
      const three = src.slice(i, i + 3);
      if (three === "===" || three === "!==") {
        toks.push({ t: "op", v: three, pos: i });
        i += 3;
        continue;
      }
      const two = src.slice(i, i + 2);
      if (["==", "!=", "<=", ">=", "&&", "||", "??", "?."].includes(two)) {
        toks.push({ t: "op", v: two, pos: i });
        i += 2;
        continue;
      }
      if ("+-*/%()[].,?!<>".includes(c)) {
        toks.push({ t: "punct", v: c, pos: i });
        i++;
        continue;
      }
      throw exprErr("不支持的字符：" + c, i);
    }
    toks.push({ t: "eof", v: "", pos: src.length });
    return toks;
  }

  function parseExpr(src) {
    const toks = tokenizeExpr(src);
    let p = 0;
    const peek = (v) => toks[p] && (v === undefined || toks[p].v === v);
    const take = (v) => {
      const t = toks[p];
      if (v !== undefined && (!t || t.v !== v)) {
        throw exprErr('期望 "' + v + '"，但遇到 "' + (t ? t.t === "eof" ? "结尾" : t.v : "结尾") + '"', t ? t.pos : src.length);
      }
      p++;
      return t;
    };
    function parseOr() {
      let left = parseAnd();
      while (peek("||") || peek("??")) {
        const op = take().v;
        left = { k: "bin", op, l: left, r: parseAnd() };
      }
      return left;
    }
    function parseAnd() {
      let left = parseEquality();
      while (peek("&&")) {
        take();
        left = { k: "bin", op: "&&", l: left, r: parseEquality() };
      }
      return left;
    }
    function parseEquality() {
      let left = parseCompare();
      while (peek("==") || peek("===") || peek("!=") || peek("!==")) {
        const op = take().v;
        left = { k: "bin", op, l: left, r: parseCompare() };
      }
      return left;
    }
    function parseCompare() {
      let left = parseAdd();
      while (peek("<") || peek("<=") || peek(">") || peek(">=")) {
        const op = take().v;
        left = { k: "bin", op, l: left, r: parseAdd() };
      }
      return left;
    }
    function parseAdd() {
      let left = parseMul();
      while (peek("+") || peek("-")) {
        const op = take().v;
        left = { k: "bin", op, l: left, r: parseMul() };
      }
      return left;
    }
    function parseMul() {
      let left = parseUnary();
      while (peek("*") || peek("/") || peek("%")) {
        const op = take().v;
        left = { k: "bin", op, l: left, r: parseUnary() };
      }
      return left;
    }
    function parseUnary() {
      if (peek("!") || peek("-") || peek("+")) {
        const op = take().v;
        return { k: "unary", op, e: parseUnary() };
      }
      return parsePostfix();
    }
    function parsePostfix() {
      let node = parsePrimary();
      for (;;) {
        if (peek(".")) {
          take();
          const name = take();
          if (name.t !== "ident") throw exprErr("`.` 后面需要属性名", name.pos);
          node = { k: "member", obj: node, prop: name.v, optional: false };
        } else if (peek("?.")) {
          take();
          if (peek("[")) {
            take();
            const idx = parseOr();
            take("]");
            node = { k: "member", obj: node, index: idx, optional: true };
          } else if (peek("(")) {
            node = { k: "call", callee: node, args: parseArgs(), optional: true };
          } else {
            const name = take();
            if (name.t !== "ident") throw exprErr("`?.` 后面需要属性名", name.pos);
            node = { k: "member", obj: node, prop: name.v, optional: true };
          }
        } else if (peek("[")) {
          take();
          const idx = parseOr();
          take("]");
          node = { k: "member", obj: node, index: idx, optional: false };
        } else if (peek("(")) {
          node = { k: "call", callee: node, args: parseArgs(), optional: false };
        } else {
          break;
        }
      }
      return node;
    }
    function parseArgs() {
      take("(");
      const args = [];
      if (!peek(")")) {
        for (;;) {
          args.push(parseOr());
          if (peek(",")) { take(); continue; }
          break;
        }
      }
      take(")");
      return args;
    }
    function parsePrimary() {
      const tok = toks[p];
      if (!tok || tok.t === "eof") throw exprErr("表达式不完整", src.length);
      if (tok.v === "(") {
        take();
        const e = parseOr();
        take(")");
        return e;
      }
      if (tok.t === "str" || tok.t === "num") {
        p++;
        return { k: "lit", v: tok.v };
      }
      if (tok.t === "ident") {
        p++;
        if (tok.v === "this") return { k: "this" };
        if (tok.v === "true") return { k: "lit", v: true };
        if (tok.v === "false") return { k: "lit", v: false };
        if (tok.v === "null") return { k: "lit", v: null };
        if (tok.v === "undefined") return { k: "lit", v: undefined };
        return { k: "ident", name: tok.v, pos: tok.pos };
      }
      throw exprErr("无法解析的符号：" + tok.v, tok.pos);
    }
    const ast = parseOr();
    if (toks[p].t !== "eof") throw exprErr("多余的内容：" + toks[p].v, toks[p].pos);
    return ast;
  }

  const BLOCKED_PROPS = new Set(["__proto__", "prototype", "constructor"]);
  const GLOBAL_NS = {
    Object: {
      keys: (v) => (v && typeof v === "object" ? Object.keys(v) : []),
      values: (v) => (v && typeof v === "object" ? Object.values(v) : []),
      entries: (v) => (v && typeof v === "object" ? Object.entries(v) : []),
    },
    JSON: {
      stringify: (v, replacer, space) => JSON.stringify(v, null, typeof space === "number" || typeof space === "string" ? space : undefined),
    },
    Array: {
      isArray: (v) => Array.isArray(v),
    },
  };
  const SAFE_METHODS = new Set([
    "slice", "substring", "substr", "toUpperCase", "toLowerCase", "trim", "trimStart", "trimEnd",
    "includes", "indexOf", "lastIndexOf", "startsWith", "endsWith", "split", "join", "concat", "at",
    "toString", "reverse", "flat",
  ]);
  const ARR_ONLY_METHODS = new Set(["join", "reverse", "flat"]);
  const STR_ONLY_METHODS = new Set(["substring", "substr", "toUpperCase", "toLowerCase", "trim", "trimStart", "trimEnd", "startsWith", "endsWith", "split"]);

  function callSafeMethod(target, name, args) {
    if (!SAFE_METHODS.has(name)) throw new Error("不支持的方法：" + name);
    const isArr = Array.isArray(target);
    const isStr = typeof target === "string";
    if (ARR_ONLY_METHODS.has(name) && !isArr) throw new Error("当前值没有方法：" + name + "（仅数组可用）");
    if (STR_ONLY_METHODS.has(name) && !isStr) throw new Error("当前值没有方法：" + name + "（仅字符串可用）");
    const fn = target != null ? target[name] : undefined;
    if (typeof fn !== "function") throw new Error("当前值没有方法：" + name);
    if (name === "reverse" || name === "flat") return fn.apply(target.slice(), args);
    return fn.apply(target, args);
  }

  function evalAst(node, root) {
    switch (node.k) {
      case "lit":
        return node.v;
      case "this":
        return root;
      case "ident":
        throw new Error("未定义的标识符：" + node.name + "（访问 JSON 属性请写 this." + node.name + "）");
      case "unary": {
        const v = evalAst(node.e, root);
        if (node.op === "!") return !v;
        if (node.op === "-") return -Number(v);
        return Number(v);
      }
      case "bin": {
        if (node.op === "&&") {
          const l = evalAst(node.l, root);
          return l ? evalAst(node.r, root) : l;
        }
        if (node.op === "||") {
          const l = evalAst(node.l, root);
          return l ? l : evalAst(node.r, root);
        }
        if (node.op === "??") {
          const l = evalAst(node.l, root);
          return l === null || l === undefined ? evalAst(node.r, root) : l;
        }
        const l = evalAst(node.l, root);
        const r = evalAst(node.r, root);
        if (node.op === "+") return l + r;
        if (node.op === "-") return l - r;
        if (node.op === "*") return l * r;
        if (node.op === "/") return l / r;
        if (node.op === "%") return l % r;
        if (node.op === "==") return l == r; // eslint-disable-line eqeqeq
        if (node.op === "===") return l === r;
        if (node.op === "!=") return l != r; // eslint-disable-line eqeqeq
        if (node.op === "!==") return l !== r;
        if (node.op === "<") return l < r;
        if (node.op === "<=") return l <= r;
        if (node.op === ">") return l > r;
        if (node.op === ">=") return l >= r;
        throw new Error("不支持的运算符：" + node.op);
      }
      case "member": {
        const obj = evalAst(node.obj, root);
        if ((node.optional || node.optionalAccess) && (obj === null || obj === undefined)) return undefined;
        if (obj === null || obj === undefined) throw new Error("无法读取 null / undefined 的属性");
        let key;
        if (node.prop !== undefined) key = node.prop;
        else key = evalAst(node.index, root);
        if (BLOCKED_PROPS.has(String(key))) throw new Error("不允许访问属性：" + key);
        if (typeof obj === "string") {
          if (key === "length") return obj.length;
          if (/^\d+$/.test(String(key))) return obj[Number(key)];
          return undefined;
        }
        if (Array.isArray(obj)) {
          if (key === "length") return obj.length;
          if (typeof key === "number" || /^\d+$/.test(String(key))) return obj[Number(key)];
          return undefined;
        }
        if (typeof obj === "object") {
          return Object.prototype.hasOwnProperty.call(obj, key) ? obj[key] : undefined;
        }
        return undefined;
      }
      case "call": {
        const c = node.callee;
        const args = node.args.map((a) => evalAst(a, root));
        if (c.k === "ident") {
          if (c.name === "Number") return Number(args[0]);
          if (c.name === "String") return String(args[0]);
          if (c.name === "Boolean") return Boolean(args[0]);
          throw new Error("不支持的函数：" + c.name);
        }
        if (c.k === "member") {
          if (c.obj.k === "ident" && Object.prototype.hasOwnProperty.call(GLOBAL_NS, c.obj.name)) {
            const ns = GLOBAL_NS[c.obj.name];
            const prop = c.prop !== undefined ? c.prop : String(evalAst(c.index, root));
            if (!Object.prototype.hasOwnProperty.call(ns, prop)) {
              throw new Error("不支持的函数：" + c.obj.name + "." + prop);
            }
            return ns[prop](...args);
          }
          const target = evalAst(c.obj, root);
          if ((node.optional || c.optional) && (target === null || target === undefined)) return undefined;
          if (target === null || target === undefined) throw new Error("无法在 null / undefined 上调用方法");
          const name = c.prop !== undefined ? c.prop : String(evalAst(c.index, root));
          if (BLOCKED_PROPS.has(name)) throw new Error("不允许调用方法：" + name);
          return callSafeMethod(target, name, args);
        }
        throw new Error("该表达式不能被调用");
      }
      default:
        throw new Error("不支持的表达式");
    }
  }

  function evaluateExpr(expr, root) {
    if (!expr || !expr.trim()) throw new Error("请输入表达式，例如 this.address");
    const ast = parseExpr(expr);
    return evalAst(ast, root);
  }

  /* ============================================================
   * 二、JSON 校验 / 错误定位 / XML 转换 / 结果渲染
   * ============================================================ */

  function describeJsonError(raw) {
    if (/Unexpected end of JSON input|Unexpected end of input/i.test(raw)) return "JSON 不完整：可能缺少结尾的 } 或 ]";
    if (/Expected property name or '\}'|Expected double-quoted property name/i.test(raw)) return "期望用双引号包裹的属性名，或缺少右花括号 }";
    if (/Expected ':' after property name/i.test(raw)) return "属性名后缺少冒号 :";
    if (/Unterminated string/i.test(raw)) return "字符串没有闭合（缺少双引号）";
    if (/Expected ',' or '\}' after property value/i.test(raw)) return "缺少逗号 , 或右花括号 }";
    if (/Expected ',' or '\]' after array element/i.test(raw)) return "缺少逗号 , 或右方括号 ]";
    if (/Unexpected non-whitespace character after JSON/i.test(raw)) return "JSON 结束后还有多余内容";
    if (/Bad control character/i.test(raw)) return "字符串中含有未转义的控制字符";
    if (/Unexpected token/i.test(raw)) {
      const m = raw.match(/Unexpected token '?(.)'?/i);
      return "意外的字符" + (m ? " " + m[1] : "") + "（键名与字符串必须使用双引号）";
    }
    return raw;
  }

  function analyzeJson(text) {
    if (!text.trim()) return { empty: true };
    try {
      return { ok: true, value: JSON.parse(text) };
    } catch (err) {
      const raw = String((err && err.message) || err);
      let line = 0;
      let col = 0;
      const lm = raw.match(/line\s+(\d+)\s+column\s+(\d+)/i);
      if (lm) {
        line = Number(lm[1]);
        col = Number(lm[2]);
      } else {
        const pm = raw.match(/position\s+(\d+)/i);
        if (pm) {
          const pos = Math.min(Number(pm[1]), text.length);
          const before = text.slice(0, pos);
          line = before.split("\n").length;
          col = pos - before.lastIndexOf("\n");
        }
      }
      return { ok: false, line, col, raw, message: describeJsonError(raw) };
    }
  }

  function xmlEscape(s) {
    return String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
  }

  function xmlName(raw, fallback) {
    let s = String(raw == null ? fallback : raw).trim();
    s = s.replace(/[^A-Za-z0-9_.-]/g, "_");
    if (!s || /^[^A-Za-z_]/.test(s)) s = "_" + s;
    return s || fallback;
  }

  function xmlSingular(name) {
    if (/ies$/i.test(name)) return name.slice(0, -3) + "y";
    if (/s$/i.test(name) && name.length > 1) return name.slice(0, -1);
    return "item";
  }

  function toXml(value) {
    const lines = ['<?xml version="1.0" encoding="UTF-8"?>'];
    const build = (name, val, depth, inheritedAttrs) => {
      const pad = "  ".repeat(depth);
      const attrs = (inheritedAttrs || []).slice();
      if (val === null || val === undefined) {
        lines.push(pad + "<" + name + (attrs.length ? " " + attrs.join(" ") : "") + "/>");
        return;
      }
      if (Array.isArray(val)) {
        if (!val.length) {
          lines.push(pad + "<" + name + (attrs.length ? " " + attrs.join(" ") : "") + "/>");
          return;
        }
        const attrText = attrs.length ? " " + attrs.join(" ") : "";
        lines.push(pad + "<" + name + attrText + ">");
        const child = xmlSingular(name);
        for (const item of val) build(child, item, depth + 1, null);
        lines.push(pad + "</" + name + ">");
        return;
      }
      if (typeof val === "object") {
        let text = null;
        const children = [];
        for (const k of Object.keys(val)) {
          if (k.startsWith("@")) {
            attrs.push(xmlName(k.slice(1), "attr") + '="' + xmlEscape(val[k]) + '"');
          } else if (k === "#text") {
            text = val[k];
          } else {
            children.push([k, val[k]]);
          }
        }
        const attrText = attrs.length ? " " + attrs.join(" ") : "";
        const hasText = text !== null && text !== undefined && typeof text !== "object";
        if (!children.length) {
          if (hasText) lines.push(pad + "<" + name + attrText + ">" + xmlEscape(text) + "</" + name + ">");
          else lines.push(pad + "<" + name + attrText + "/>");
          return;
        }
        lines.push(pad + "<" + name + attrText + ">");
        if (hasText) lines.push(pad + "  " + xmlEscape(text));
        for (const [k, v] of children) build(xmlName(k, "item"), v, depth + 1, null);
        lines.push(pad + "</" + name + ">");
        return;
      }
      const attrText = attrs.length ? " " + attrs.join(" ") : "";
      lines.push(pad + "<" + name + attrText + ">" + xmlEscape(val) + "</" + name + ">");
    };
    let rootTag = "root";
    let rootVal = value;
    if (value && typeof value === "object" && !Array.isArray(value)) {
      const keys = Object.keys(value);
      if (keys.length === 1 && !keys[0].startsWith("@") && keys[0] !== "#text") {
        rootTag = xmlName(keys[0], "root");
        rootVal = value[keys[0]];
      }
    }
    build(rootTag, rootVal, 0, null);
    return lines.join("\n");
  }

  function hlJson(v) {
    const raw = JSON.stringify(v, null, 2);
    if (raw === undefined) return '<span class="j-undefined">undefined</span>';
    return esc(raw).replace(/("(?:\\u[a-fA-F0-9]{4}|\\[^u]|[^\\"])*"(\s*:)?|\b(?:true|false)\b|\bnull\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)/g, (m) => {
      let cls = "j-num";
      if (/^"/.test(m)) cls = /:$/.test(m) ? "j-key" : "j-str";
      else if (/true|false/.test(m)) cls = "j-bool";
      else if (/null/.test(m)) cls = "j-null";
      return '<span class="' + cls + '">' + m + "</span>";
    });
  }

  function describeValue(v) {
    if (v === undefined) return "undefined";
    if (v === null) return "null";
    if (Array.isArray(v)) return "数组 · " + v.length + " 项";
    if (typeof v === "string") return "字符串 · " + v.length + " 字符";
    if (typeof v === "number") return "数字";
    if (typeof v === "boolean") return "布尔值";
    if (typeof v === "object") return "对象 · " + Object.keys(v).length + " 个键";
    return typeof v;
  }

  /* ============================================================
   * 三、编辑器初始化
   * ============================================================ */

  let cm = null;
  let saveTimer = 0;
  let evalTimer = 0;
  let errorLine = -1;
  let parsedValue;
  let isValid = false;

  function jsonHint(cur) {
    const ctx = getHintContext(cur);
    if (!ctx) return null;
    if (ctx.kind === "key") {
      const q = ctx.prefix.toLowerCase();
      const docKeys = collectDocKeys(cur);
      const docSet = new Set(docKeys);
      const keys = docKeys.slice();
      for (const k of COMMON_KEYS) if (!docSet.has(k)) keys.push(k);
      const filtered = keys.filter((k) => !q || k.toLowerCase().startsWith(q));
      filtered.sort((a, b) => {
        const ad = docSet.has(a) ? 0 : 1;
        const bd = docSet.has(b) ? 0 : 1;
        if (ad !== bd) return ad - bd; // 文档里已有的键优先
        if (a.length !== b.length) return a.length - b.length;
        return a.localeCompare(b);
      });
      if (!filtered.length) return null;
      return { list: filtered.slice(0, 40), from: ctx.from, to: ctx.to };
    }
    const q = ctx.prefix.toLowerCase();
    const vals = ["true", "false", "null"].filter((v) => !q || v.startsWith(q));
    if (!vals.length) return null;
    return { list: vals, from: ctx.from, to: ctx.to };
  }

  function getHintContext(editor) {
    const cursor = editor.getCursor();
    const lineText = editor.getLine(cursor.line);
    const upto = lineText.slice(0, cursor.ch);
    let inStr = false;
    let strStart = -1;
    for (let i = 0; i < upto.length; i++) {
      if (upto[i] === '"') {
        if (inStr) inStr = false;
        else { inStr = true; strStart = i; }
      } else if (upto[i] === "\\" && inStr) {
        i++;
      }
    }
    // 扫描到光标前的括号栈，判断当前处于对象还是数组
    const full = editor.getValue();
    const idx = editor.indexFromPos(cursor);
    const stack = [];
    let str = false;
    for (let i = 0; i < idx; i++) {
      const ch = full[i];
      if (str) {
        if (ch === "\\") { i++; continue; }
        if (ch === '"') str = false;
        continue;
      }
      if (ch === '"') { str = true; continue; }
      if (ch === "{" || ch === "[") stack.push(ch);
      else if (ch === "}" || ch === "]") stack.pop();
    }
    const container = stack.length ? stack[stack.length - 1] : "";
    if (inStr && strStart >= 0) {
      if (container !== "{") return null;
      const before = upto.slice(0, strStart).replace(/\s+$/, "");
      const last = before.slice(-1);
      if (before !== "" && last !== "{" && last !== ",") return null;
      return {
        kind: "key",
        prefix: upto.slice(strStart + 1),
        from: { line: cursor.line, ch: strStart + 1 },
        to: { line: cursor.line, ch: cursor.ch },
      };
    }
    if (container !== "{" && container !== "[") return null;
    const m = upto.match(/([A-Za-z]+)$/);
    const prefix = m ? m[1] : "";
    const before = (m ? upto.slice(0, m.index) : upto).replace(/\s+$/, "");
    const last = before.slice(-1);
    if (last !== ":" && last !== "," && last !== "[") return null;
    if (last === "[" && !prefix) return null;
    return {
      kind: "value",
      prefix,
      from: { line: cursor.line, ch: cursor.ch - prefix.length },
      to: { line: cursor.line, ch: cursor.ch },
    };
  }

  // collectDocKeys 收集当前文档中出现过的对象键（解析成功时递归遍历，语法有误时用正则兜底）。
  function collectDocKeys(editor) {
    const text = editor.getValue();
    const set = new Set();
    try {
      const walk = (v) => {
        if (Array.isArray(v)) {
          for (const x of v) walk(x);
        } else if (v && typeof v === "object") {
          for (const k of Object.keys(v)) {
            set.add(k);
            walk(v[k]);
          }
        }
      };
      walk(JSON.parse(text));
    } catch (_) {
      const re = /"((?:[^"\\]|\\.)*)"\s*:/g;
      let m;
      while ((m = re.exec(text))) {
        try { set.add(JSON.parse('"' + m[1] + '"')); } catch (_) { set.add(m[1]); }
      }
    }
    return Array.from(set);
  }

  function showJsonHint(editor) {
    if (!CodeMirror || typeof CodeMirror.showHint !== "function") return;
    const ctx = getHintContext(editor);
    if (!ctx) return;
    CodeMirror.showHint(
      editor,
      (c) => jsonHint(c),
      { completeSingle: false, alignWithWord: false, closeOnUnfocus: true },
    );
  }

  function smartEnter(editor) {
    const cur = editor.getCursor();
    const line = editor.getLine(cur.line);
    const before = line.slice(0, cur.ch);
    const after = line.slice(cur.ch);
    const pair =
      (before.endsWith("{") && after.startsWith("}")) ||
      (before.endsWith("[") && after.startsWith("]"));
    if (!editor.somethingSelected() && pair) {
      const indent = (line.match(/^\s*/) || [""])[0];
      const inner = indent + "  ";
      editor.replaceRange("\n" + inner + "\n" + indent, cur, cur, "+input");
      editor.setCursor(cur.line + 1, inner.length);
      return;
    }
    editor.execCommand("newlineAndIndent");
  }

  function setStatus(kind, text, title) {
    const pill = $("#statusPill");
    pill.className = "status-pill" + (kind ? " " + kind : "");
    pill.title = title || "";
    $("#statusText").textContent = text;
  }

  function clearErrorLine() {
    if (cm && errorLine >= 0) {
      cm.removeLineClass(errorLine, "background", "cm-json-error-line");
      errorLine = -1;
    }
  }

  function renderResultEmpty() {
    $("#resultBox").hidden = true;
    $("#resultError").hidden = true;
    $("#resultEmpty").hidden = false;
    $("#resultMeta").textContent = "";
    $("#exprState").textContent = "";
    $("#exprState").className = "expr-state";
  }

  function showResultError(msg) {
    $("#resultEmpty").hidden = true;
    $("#resultBox").hidden = true;
    const box = $("#resultError");
    box.textContent = msg;
    box.hidden = false;
    $("#resultMeta").textContent = "";
  }

  function renderResultValue(v) {
    $("#resultEmpty").hidden = true;
    $("#resultError").hidden = true;
    const box = $("#resultBox");
    box.innerHTML = hlJson(v);
    box.hidden = false;
    $("#resultMeta").textContent = describeValue(v);
  }

  function renderPaths(value) {
    const box = $("#pathChips");
    const out = [];
    const seen = new Set();
    const push = (p) => {
      if (!p || seen.has(p) || out.length >= 10) return;
      seen.add(p);
      out.push(p);
    };
    const safeKey = (k) => (/^[A-Za-z_$][A-Za-z0-9_$]*$/.test(k) ? "." + k : "[" + JSON.stringify(k) + "]");
    const walk = (v, path, depth) => {
      if (!v || typeof v !== "object" || out.length >= 10) return;
      if (Array.isArray(v)) {
        push(path + ".length");
        if (v.length && depth < 2) walk(v[0], path + "[0]", depth + 1);
        return;
      }
      for (const k of Object.keys(v)) {
        const p = path + safeKey(k);
        push(p);
        const child = v[k];
        if (child && typeof child === "object" && depth < 2) walk(child, p, depth + 1);
        if (out.length >= 10) break;
      }
    };
    if (value !== null && typeof value === "object") walk(value, "this", 0);
    box.innerHTML = out
      .map((p) => '<button type="button" class="path-chip" title="' + esc(p) + '">' + esc(p) + "</button>")
      .join("");
  }

  function evaluateCurrent() {
    const expr = $("#exprInput").value.trim();
    if (!expr) {
      renderResultEmpty();
      return;
    }
    if (!isValid) {
      showResultError("JSON 语法错误，修正后即可求值");
      $("#exprState").textContent = "等待 JSON 合法";
      $("#exprState").className = "expr-state";
      return;
    }
    try {
      const v = evaluateExpr(expr, parsedValue);
      renderResultValue(v);
      $("#exprState").textContent = "✓ 已求值";
      $("#exprState").className = "expr-state";
    } catch (e) {
      const msg = String((e && e.message) || e);
      showResultError("表达式错误：" + msg);
      $("#exprState").textContent = "表达式错误";
      $("#exprState").className = "expr-state err";
    }
  }

  function revalidate() {
    const text = cm.getValue();
    const res = analyzeJson(text);
    const lines = text.split("\n").length;
    $("#docMeta").textContent = "JSON · " + lines + " 行 · " + text.length + " 字符";
    clearErrorLine();
    if (res.empty) {
      isValid = false;
      parsedValue = undefined;
      setStatus("", "等待输入");
      renderPaths(null);
      renderResultEmpty();
      $("#resultEmpty").hidden = false;
      return;
    }
    if (res.ok) {
      isValid = true;
      parsedValue = res.value;
      setStatus("ok", "JSON 合法");
      renderPaths(res.value);
      evaluateCurrent();
      return;
    }
    isValid = false;
    parsedValue = undefined;
    const pos = res.line ? "第 " + res.line + " 行第 " + res.col + " 列：" : "";
    setStatus("err", pos + res.message, res.raw);
    if (res.line >= 1 && res.line - 1 <= cm.lastLine()) {
      errorLine = res.line - 1;
      cm.addLineClass(errorLine, "background", "cm-json-error-line");
    }
    renderPaths(null);
    showResultError("JSON 语法错误 — " + pos + res.message);
    $("#exprState").textContent = "JSON 有误";
    $("#exprState").className = "expr-state err";
  }

  function onDocChanged() {
    revalidate();
    scheduleStore();
  }

  function scheduleStore() {
    clearTimeout(saveTimer);
    saveTimer = setTimeout(() => {
      saveTimer = 0;
      void store
        .set(STORE_KEY, { text: cm.getValue(), expr: $("#exprInput").value })
        .catch(() => {});
    }, 420);
  }

  function replaceDoc(text) {
    const doc = cm.getValue();
    const lastLine = doc.split("\n").length - 1;
    cm.replaceRange(
      text,
      { line: 0, ch: 0 },
      { line: lastLine, ch: cm.getLine(lastLine).length },
      "+paste",
    );
  }

  function requireValue() {
    revalidate();
    if (!isValid) {
      toast("JSON 语法错误，请先修正", true);
      return null;
    }
    return parsedValue;
  }

  async function copyToClipboard(text, okMsg) {
    try {
      await api("/api/clipboard", { method: "POST", body: { text } });
      toast(okMsg + "（" + text.length + " 字符）");
    } catch (e) {
      toast("复制失败：" + ((e && e.message) || e), true);
    }
  }

  function bindEvents() {
    $("#exprInput").addEventListener("input", () => {
      clearTimeout(evalTimer);
      evalTimer = setTimeout(() => {
        evalTimer = 0;
        evaluateCurrent();
      }, 120);
      scheduleStore();
    });
    $("#exprInput").addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        e.preventDefault();
        clearTimeout(evalTimer);
        evaluateCurrent();
      }
    });
    $("#pathChips").addEventListener("click", (e) => {
      const chip = e.target.closest(".path-chip");
      if (!chip) return;
      $("#exprInput").value = chip.textContent;
      evaluateCurrent();
      scheduleStore();
    });

    $("#btnFormat").addEventListener("click", () => {
      const v = requireValue();
      if (v === undefined && !isValid) return;
      const pretty = JSON.stringify(v, null, 2);
      if (pretty !== cm.getValue()) {
        replaceDoc(pretty);
        toast("已格式化");
      }
      cm.focus();
    });
    $("#btnFoldAll").addEventListener("click", () => {
      cm.execCommand("foldAll");
      cm.focus();
    });
    $("#btnUnfoldAll").addEventListener("click", () => {
      cm.execCommand("unfoldAll");
      cm.focus();
    });
    $("#btnPaste").addEventListener("click", async () => {
      try {
        const r = await api("/api/clipboard");
        const text = r && typeof r.text === "string" ? r.text : "";
        if (!text.trim()) return toast("剪贴板为空", true);
        replaceDoc(text);
        toast("已粘贴剪贴板内容");
      } catch (e) {
        toast("读取剪贴板失败：" + ((e && e.message) || e), true);
      }
    });
    $("#btnClear").addEventListener("click", () => {
      replaceDoc("");
      cm.focus();
    });

    $("#btnMinify").addEventListener("click", async () => {
      const v = requireValue();
      if (!isValid) return;
      const text = JSON.stringify(v);
      if (text === undefined) return toast("当前 JSON 无法压缩", true);
      await copyToClipboard(text, "已压缩并复制");
    });
    $("#btnEscape").addEventListener("click", async () => {
      const v = requireValue();
      if (!isValid) return;
      const compact = JSON.stringify(v);
      if (compact === undefined) return toast("当前 JSON 无法转义", true);
      const escaped = JSON.stringify(compact).slice(1, -1);
      await copyToClipboard(escaped, "已压缩转义并复制（不含首尾引号）");
    });
    $("#btnXml").addEventListener("click", async () => {
      const v = requireValue();
      if (!isValid) return;
      try {
        const xml = toXml(v);
        await copyToClipboard(xml, "已转 XML 并复制");
      } catch (e) {
        toast("转 XML 失败：" + ((e && e.message) || e), true);
      }
    });
    $("#btnCopyResult").addEventListener("click", async () => {
      const expr = $("#exprInput").value.trim();
      if (!expr || !isValid) return toast("没有可复制的求值结果", true);
      try {
        const v = evaluateExpr(expr, parsedValue);
        let text;
        if (typeof v === "string") text = v;
        else if (v !== null && typeof v === "object") text = JSON.stringify(v, null, 2);
        else text = String(v);
        await copyToClipboard(text, "已复制求值结果");
      } catch (e) {
        toast("求值失败：" + ((e && e.message) || e), true);
      }
    });

    window.addEventListener("keydown", (e) => {
      const mod = e.ctrlKey || e.metaKey;
      if (mod && e.shiftKey && e.key.toLowerCase() === "f") {
        e.preventDefault();
        $("#btnFormat").click();
      }
    });
  }

  function createEditor(initialText) {
    cm = CodeMirror.fromTextArea($("#code"), {
      mode: { name: "javascript", json: true },
      lineNumbers: true,
      lineWrapping: false,
      indentUnit: 2,
      tabSize: 2,
      smartIndent: true,
      matchBrackets: true,
      autoCloseBrackets: true,
      styleActiveLine: true,
      foldGutter: true,
      gutters: ["CodeMirror-linenumbers", "CodeMirror-foldgutter"],
      extraKeys: {
        "Ctrl-Space": (c) => showJsonHint(c),
        Tab: (c) => {
          if (c.somethingSelected()) c.execCommand("indentMore");
          else c.replaceSelection("  ", "end");
        },
        "Shift-Tab": "indentLess",
        Enter: smartEnter,
      },
    });
    cm.setValue(initialText);
    cm.on("changes", () => {
      onDocChanged();
    });
    cm.on("cursorActivity", () => {
      const cur = cm.getCursor();
      $("#cursorPos").textContent = "行 " + (cur.line + 1) + "，列 " + (cur.ch + 1);
    });
    cm.on("inputRead", (c, change) => {
      if (!change || !change.origin || change.origin.indexOf("+") !== 0) return;
      const typed = (change.text || []).join("");
      if (typed.indexOf('"') >= 0) {
        setTimeout(() => {
          const ctx = getHintContext(c);
          if (ctx && ctx.kind === "key") showJsonHint(c);
        }, 0);
      }
    });
  }

  async function init() {
    bindEvents();
    let saved = null;
    try { saved = await store.get(STORE_KEY); } catch (_) {}
    const text = saved && typeof saved.text === "string" ? saved.text : DEFAULT_JSON;
    const expr = saved && typeof saved.expr === "string" && saved.expr.trim() ? saved.expr : "this.address";
    createEditor(text);
    $("#exprInput").value = expr;
    revalidate();
    cm.focus();
  }

  void init();
})();
