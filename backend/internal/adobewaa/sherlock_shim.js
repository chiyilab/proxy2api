
  // console — goja 无内置,fpjs 的 YO() 用 console.error 吞错误,
  // 缺了它错误处理链自己会抛 ReferenceError。
  try {
    if (typeof globalThis.console !== 'object' || !globalThis.console) {
      const cl = (lvl) => function () {
        try {
          const parts = [];
          for (const a of arguments) parts.push(a && a.stack ? a.stack : typeof a === 'object' ? JSON.stringify(a).slice(0, 200) : String(a));
          globalThis.__fortLog('console.' + lvl + ' ' + parts.join(' ').slice(0, 400));
        } catch (_) {}
      };
      globalThis.console = { log: cl('log'), info: cl('info'), warn: cl('warn'), error: cl('error'), debug: cl('debug'), trace: cl('trace'), dir: cl('dir'), group: function () {}, groupEnd: function () {}, time: function () {}, timeEnd: function () {}, count: function () {}, table: cl('table'), assert: function () {}, clear: function () {} };
    }
  } catch (_) {}
  // capture all errors with stacks
  try {
    globalThis.addEventListener('error', e => {
      try { globalThis.__fortLog('VMERR: ' + (e.error && e.error.stack || e.message || e)); } catch (_) {}
    });
    globalThis.addEventListener('unhandledrejection', e => {
      try { globalThis.__fortLog('VMREJ: ' + (e.reason && e.reason.stack || e.reason)); } catch (_) {}
    });
    window.onerror = (m, u, l, c, err) => {
      try { globalThis.__fortLog('VMERR2: ' + (err && err.stack || m)); } catch (_) {}
    };
  } catch (e) {}
  // fpjs 反篡改会 window.Object=s / window.Function=g 把跨 realm 值写回全局,
  // goja 下直接毁掉整个 realm —— 全局内置对象赋值一律静默忽略。
  try {
    for (const k of ['Object','Function','Array','String','Number','Promise','RegExp','JSON','Math','Error','Symbol','Map','Set','Reflect','Proxy','Intl','Date','Boolean','WeakMap','WeakSet','ArrayBuffer','Uint8Array','Uint8ClampedArray','Int8Array','Int16Array','Int32Array','Uint16Array','Uint32Array','Float32Array','Float64Array','BigInt64Array','BigUint64Array','DataView','Atomics','SharedArrayBuffer','BigInt','WebAssembly']) {
      try {
        const cur = globalThis[k];
        Object.defineProperty(globalThis, k, { get: () => cur, set: () => {}, configurable: false, enumerable: false });
      } catch (_) {}
    }
  } catch (_) {}

// crypto.getRandomValues 必须是真随机：forter 用它生成设备号。低熵/位图实现
// 会产出 6700000004004000b000000045000000 这种"一眼假"的 32hex，真人浏览器
// 是 abc6ab035a9441a8bc6d280b155771a0 这种均匀随机值。
try {
  const __crypto = globalThis.crypto || (globalThis.crypto = {});
  let __pinUsed = false;
  const __grv = function (arr) {
    try {
      if (arr && arr.length) {
        const bpe = arr.BYTES_PER_ELEMENT || 1;
        const view = new Uint8Array(arr.buffer || arr, arr.byteOffset || 0, arr.length * bpe);
        // forter 用第一次 16 字节 getRandomValues 生成设备号。把它钉成种子
        // cookie 里的真实设备，后续 challenge(u=)、/events、ftr 就都属于这台
        // "有服务端历史"的设备，而不是每次新铸一个陌生设备。
        const pin = globalThis.__pinDevice;
        if (!__pinUsed && typeof pin === 'string' && /^[0-9a-fA-F]{32}$/.test(pin) && view.length === 16) {
          __pinUsed = true;
          for (let i = 0; i < 16; i++) view[i] = parseInt(pin.substr(i * 2, 2), 16);
        } else if (globalThis.__randFill) {
          globalThis.__randFill(view);
        } else {
          for (let i = 0; i < view.length; i++) view[i] = Math.floor(Math.random() * 256);
        }
      }
    } catch (_) {}
    return arr;
  };
  try { Object.defineProperty(__crypto, 'getRandomValues', { value: __grv, configurable: true, writable: true }); }
  catch (_) { try { __crypto.getRandomValues = __grv; } catch (_) {} }
} catch (e) {}
(function () {
  // repair document tree if it never got populated (init may have hit TDZ on insert)
  try {
    if (document && document.childNodes && document.childNodes.length === 0) {
      const root = document.documentElement;
      const head = document.head;
      const body = document.body;
      if (root) { try { document.appendChild(root); } catch (_) {} }
      if (root && head) { try { root.appendChild(head); } catch (_) {} }
      if (root && body) { try { root.appendChild(body); } catch (_) {} }
      globalThis.__fortLog('tree repaired: docKids=' + document.childNodes.length);
    }
  } catch (e) {}
  function safeB64(x) {
    try {
      if (x == null) return null;
      if (typeof x === 'string') return btoa(unescape(encodeURIComponent(x)));
      if (x instanceof ArrayBuffer) { let s=''; new Uint8Array(x).forEach(b=>s+=String.fromCharCode(b)); return btoa(s); }
      if (ArrayBuffer.isView(x)) { let s=''; new Uint8Array(x.buffer, x.byteOffset, x.byteLength).forEach(b=>s+=String.fromCharCode(b)); return btoa(s); }
      return btoa(String(x));
    } catch (e) { try { return btoa(String(x)); } catch (_) { return null; } }
  }
  const netRequest = globalThis.__netRequest;

  // resource timing — forter 的 WPTBlocked 检查(m0R)要求发出过的 URL 出现在
  // performance.getEntriesByType('resource') 里,空表 = 每次发送都被判 blocked。
  const __resBuf = [];
  globalThis.__pushRes = function (url, it) {
    try {
      if (__resBuf.length < 500) __resBuf.push({
        name: String(url), entryType: 'resource', initiatorType: it || 'xmlhttprequest',
        startTime: performance.now(), duration: 40 + Math.random() * 180,
        transferSize: 0, encodedBodySize: 0, decodedBodySize: 0,
        redirectStart: 0, redirectEnd: 0, fetchStart: 0, domainLookupStart: 0,
        domainLookupEnd: 0, connectStart: 0, connectEnd: 0, secureConnectionStart: 0,
        requestStart: 0, responseStart: 0, responseEnd: 0, workerStart: 0,
        serverTiming: [], toJSON: function () { return this; },
      });
    } catch (_) {}
  };
  try {
    const _get = performance.getEntriesByType && performance.getEntriesByType.bind(performance);
    const _getName = performance.getEntriesByName && performance.getEntriesByName.bind(performance);
    performance.getEntriesByType = function (t) {
      const base = _get ? (_get(t) || []) : [];
      if (t === 'resource') return base.concat(__resBuf);
      return base;
    };
    performance.getEntriesByName = function (n, t) {
      const base = _getName ? (_getName(n, t) || []) : [];
      return base.concat(__resBuf.filter(e => e.name === n));
    };
    performance.getEntries = function () {
      const base = _get ? ((_get('resource') || [])) : [];
      return base.concat(__resBuf);
    };
  } catch (e) {}
  const __netRaw = netRequest;
  const netRequestW = function (msg, cb) {
    try { const m = JSON.parse(msg); if (m && m.url) __pushRes(m.url, (m.method || 'GET') === 'GET' ? 'fetch' : 'xmlhttprequest'); } catch (_) {}
    return __netRaw(msg, cb);
  };
  const log = globalThis.__fortLog;

  // sessionStorage
  const ss = new Map();
  globalThis.sessionStorage = {
    getItem: k => ss.has(String(k)) ? ss.get(String(k)) : null,
    setItem: (k, v) => ss.set(String(k), String(v)),
    removeItem: k => ss.delete(String(k)),
    clear: () => ss.clear(),
    key: i => [...ss.keys()][i] ?? null,
    get length() { return ss.size; },
  };

  // __setG:shape 表里很多全局是 defineProperty 装的不可写/不可构造 WebIDL
  // 接口(如 CompressionStream),直接赋值会静默失败——必须强制覆盖。
  const __setG = (k, v) => {
    try { Object.defineProperty(globalThis, k, { value: v, writable: true, configurable: true }); } catch (_) { try { globalThis[k] = v; } catch (__) {} }
    try { Object.defineProperty(window, k, { value: v, writable: true, configurable: true }); } catch (_) {}
  };

  // document state
  try { Object.defineProperty(document, 'readyState', { get: () => 'complete', configurable: true }); } catch(e) {}
  // AbortController/AbortSignal 桩 —— fetch/cancel 路径要
  try {
    __setG('AbortSignal', globalThis.AbortSignal || class { constructor() { this.aborted = false; this._l = []; } static abort() { const o = new (globalThis.AbortSignal || Object)(); o.aborted = true; return o; } addEventListener(t, f) { (this._l.push(f)); } removeEventListener() {} });
    __setG('AbortController', globalThis.AbortController || class {
      constructor() { this.signal = new (globalThis.AbortSignal || Object)(); }
      abort() { this.signal.aborted = true; (this.signal._l || []).forEach(f => { try { f({ type: 'abort' }); } catch (_) {} }); }
    });
  } catch (_) {}
  // Document.importNode —— sherlock/bfp 拷贝节点用,直接浅克隆
  try {
    if (typeof document.importNode !== 'function') {
      document.importNode = function (node, deep) {
        try {
          const tag = String(node && (node.nodeName || node.tagName) || 'div').replace(/^#/, '').toLowerCase();
          const el = document.createElement(/^\w+$/.test(tag) ? tag : 'div');
          if (node && node.attrs) for (const [k, v] of Object.entries(node.attrs)) { try { el.setAttribute(k, v); } catch (_) {} }
          if (deep && node && node.childNodes) for (const c of node.childNodes) { try { el.appendChild(document.importNode(c, true)); } catch (_) {} }
          return el;
        } catch (_) { return node; }
      };
    }
  } catch (_) {}
  // imacros 探测扩展会在非元素对象上裸调 target.getAttribute——兜底返回 null
  for (const __o of [window, document]) {
    try { if (typeof __o.getAttribute !== 'function') __o.getAttribute = function () { return null; }; } catch (_) {}
    try { if (typeof __o.setAttribute !== 'function') __o.setAttribute = function () {}; } catch (_) {}
    try { if (typeof __o.hasAttribute !== 'function') __o.hasAttribute = function () { return false; }; } catch (_) {}
  }
  try { Object.defineProperty(document, 'visibilityState', { get: () => 'visible', configurable: true }); } catch(e) {}
  try { Object.defineProperty(document, 'hidden', { get: () => false, configurable: true }); } catch(e) {}
  try { document.hasFocus = () => true; } catch(e) {}

  // ftr__ — forter 外层引导脚本(我们直接跑 sn/script.js 没跑它)挂在
  // window 上的配置/回调对象:getSiteConfigEntry 在事件发送路径被裸调用,
  // 缺了会让 EventFlusher 静默炸、/events 永远发不出去。未知成员给
  // 万能函数桩,写属性照常落地。
  try {
    if (!window.ftr__) {
      const __ftrFn = function () { return undefined; };
      const __ftrBase = {
        getSiteConfigEntry: function () { return undefined; },
        iea: __ftrFn, ica: __ftrFn, insertErrorAction: __ftrFn,
        writeLog: __ftrFn, logError: __ftrFn,
        BI: { options: { user: {} }, errors: [] },
        nopx: false,
        JSON3: JSON,
        // ftr__.utils.request — pow 扩展靠它把 PoW 解回传 forter(缺了
        // pow 槽永远空,token 没有 <rand>=-<n>-v2 签名段);success 要拿到
        // JSON 解析后的对象(cdn123 响应用 .c/.d 字段传挑战)。
        // utils.md5 —— worker 源码用 self.md5=t0.utils.md5.toString() 拼,
        // 必须是可序列化的真实现。
        utils: {
          md5: function md5(input) { return __nativeMd5(String(input)); },
          request: function (opts) {
            try {
              const xhr = new XMLHttpRequest();
              xhr.open(String(opts.method || 'GET').toUpperCase(), String(opts.url), true);
              xhr.timeout = opts.timeout || 10000;
              if (typeof opts.beforeSend === 'function') { try { opts.beforeSend(xhr); } catch (_) {} }
              xhr.onload = function () {
                let r = xhr.responseText;
                try { r = JSON.parse(r); } catch (_) {}
                try { typeof opts.success === 'function' && opts.success(r); } catch (_) {}
              };
              xhr.onerror = function () { try { typeof opts.error === 'function' && opts.error(xhr, 'error', null, xhr.status); } catch (_) {} };
              xhr.ontimeout = function () { try { typeof opts.error === 'function' && opts.error(xhr, 'timeout', null, 0); } catch (_) {} };
              xhr.send(opts.body != null ? opts.body : null);
            } catch (e) {
              try { typeof opts.error === 'function' && opts.error(null, 'error', e, 0); } catch (_) {}
            }
          },
        },
      };
      window.ftr__ = new Proxy(__ftrBase, {
        get(t, k) { if (typeof k === 'symbol') return undefined; if (k in t) return t[k]; return __ftrFn; },
        set(t, k, v) { t[k] = v; return true; },
        has() { return true; },
      });
    }
  } catch (e) { try { window.ftr__ = {}; } catch (_) {} }

  // performance.timing — forter wpt reads this
  const t0 = Date.now();
  try {
    performance.timing = {
      navigationStart: t0 - 900, fetchStart: t0 - 880, domainLookupStart: t0 - 860,
      domainLookupEnd: t0 - 820, connectStart: t0 - 810, secureConnectionStart: t0 - 800,
      connectEnd: t0 - 700, requestStart: t0 - 690, responseStart: t0 - 500,
      responseEnd: t0 - 480, domLoading: t0 - 470, domInteractive: t0 - 200,
      domContentLoadedEventStart: t0 - 190, domContentLoadedEventEnd: t0 - 185,
      domComplete: t0 - 50, loadEventStart: t0 - 40, loadEventEnd: t0 - 30,
    };
  } catch (e) {}

  // 补齐 forter 设备的真实信标链（HAR 实测浏览器会打，VM 之前一条都没有）：
  // cdn123 设备探测 → prop.json → wpt.json（页面计时）→ cdn3 events。
  // forter 的 m 项评级依赖这些服务端可见的信号，缺了就是 mnf。
  try {
    const __fsite = '8a81eebba889';
    const __forterBeacon = () => {
      try {
        let dev = '';
        try { dev = (window.ftr__gt || (window.ftr__ && window.ftr__gt) || ''); } catch (_) {}
        if (!/^[0-9a-f]{32}$/.test(String(dev))) {
          const m = String(document.cookie || '').match(/forterToken=([0-9a-f]{32})/);
          if (m) dev = m[1];
        }
        if (!/^[0-9a-f]{32}$/.test(String(dev))) return;
        const base = 'https://cdn0.forter.com/' + __fsite + '/' + dev;
        const wait = 280 + Math.random() * 220;
        fetch('https://cdn123.forter.com/?u=' + dev + '&v=2').catch(() => {});
        setTimeout(() => {
          fetch(base + '/prop.json?_=' + Date.now()).catch(() => {});
          setTimeout(() => {
            fetch(base + '/wpt.json', {
              method: 'POST', headers: { 'content-type': 'application/json' },
              body: JSON.stringify({ wpt: Math.round(wait * 1000) / 1000, sct: 0, dlt: 0 }),
            }).catch(() => {});
            fetch('https://cdn3.forter.com/events', {
              method: 'POST', headers: { 'content-type': 'application/json' },
              body: JSON.stringify({ t: 'wpt', d: dev, s: __fsite, wpt: Math.round(wait), sct: 0, dlt: 0 }),
            }).catch(() => {});
          }, 700);
        }, 400);
      } catch (_) {}
    };
    // 默认关闭：实测这组自打信标会污染 forter 会话，导致所有号 408。
    // 需要排查时用 ADOBE_FORTER_BEACON=1 打开。
    if (globalThis.__forterBeaconOn) {
      setTimeout(__forterBeacon, 2500);
      setTimeout(__forterBeacon, 9000);
    }
  } catch (_) {}

  // atob/btoa — used all over arkose/forter/sherlock; Node's vm context
  // does NOT provide them, and missing atob makes Mn() hang silently.
  // Pure-JS (no Buffer — Buffer is a host global, absent inside the vm).
  if (typeof globalThis.btoa !== 'function' || typeof globalThis.atob !== 'function') {
    const B64C = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
    globalThis.btoa = function (input) {
      const str = String(input);
      let out = '';
      for (let i = 0; i < str.length; i += 3) {
        const a = str.charCodeAt(i) & 0xff;
        const b = i + 1 < str.length ? str.charCodeAt(i + 1) & 0xff : NaN;
        const c = i + 2 < str.length ? str.charCodeAt(i + 2) & 0xff : NaN;
        out += B64C[a >> 2]
          + B64C[((a & 3) << 4) | (isNaN(b) ? 0 : b >> 4)]
          + (isNaN(b) ? '=' : B64C[((b & 15) << 2) | (isNaN(c) ? 0 : c >> 6)])
          + (isNaN(c) ? '=' : B64C[c & 63]);
      }
      return out;
    };
    const B64R = {}; for (let i = 0; i < 64; i++) B64R[B64C[i]] = i;
    globalThis.atob = function (input) {
      const str = String(input).replace(/[^A-Za-z0-9+/=]/g, '');
      let out = '';
      for (let i = 0; i < str.length; i += 4) {
        const n = (B64R[str[i]] << 18) | (B64R[str[i + 1]] << 12) | ((B64R[str[i + 2]] || 0) << 6) | (B64R[str[i + 3]] || 0);
        out += String.fromCharCode((n >> 16) & 0xff)
          + (str[i + 2] === '=' ? '' : String.fromCharCode((n >> 8) & 0xff))
          + (str[i + 3] === '=' ? '' : String.fromCharCode(n & 0xff));
      }
      return out;
    };
  }
  try { window.btoa = globalThis.btoa; window.atob = globalThis.atob; } catch (_) {}
  try { if (typeof self === 'object' && self) { self.btoa = globalThis.btoa; self.atob = globalThis.atob; } } catch (_) {}

  // 调试:JSON.stringify 探针 —— forter 把采集结果序列化后加密发往 events。
  // 打开 __dumpJson 后,所有 stringify 调用打到 host 端 diff 浏览器明文。
  if (globalThis.__dumpJson) {
    const __origStringify = JSON.stringify;
    JSON.stringify = function (v, r, sp) {
      const out = __origStringify.call(JSON, v, r, sp);
      try {
        if (typeof v === 'object' && v !== null && out && out.length > 200) {
          globalThis.__fortLog && globalThis.__fortLog('JSONDUMP ' + out.slice(0, 4000));
        }
      } catch (_) {}
      return out;
    };
  }

  // bfp_capture: fill components that the VM cannot compute (undefined -> dropped -> server 400)
  const __BFP_TPL = {"fonts":["Arial","Arial Narrow","Calibri","Calibri Light","Cambria","Cambria Math","Candara","Comic Sans MS","Consolas","Constantia","Corbel","Courier","Courier New","Franklin Gothic Medium","Gabriola","Georgia","Helvetica","Impact","Lucida Console","Lucida Sans Unicode","Marlett","Microsoft Himalaya","Microsoft Sans Serif","Microsoft Tai Le","Microsoft Yi Baiti","MingLiU-ExtB","Mongolian Baiti","MS Gothic","MS PGothic","MT Extra","Palatino Linotype","PMingLiU-ExtB","SimHei","SimSun","SimSun-ExtB","Symbol","Tahoma","Times New Roman","Trebuchet MS","Verdana","Webdings","Wingdings","Franklin Gothic","MS UI Gothic","Segoe UI Light","Gadugi","Myanmar Text","Nirmala UI","Leelawadee UI","Javanese Text","Segoe UI Emoji","Segoe MDL2 Assets","Bahnschrift","Ink Free","Segoe Fluent Icons"],"audio":124.04347527516074,"deviceMemory":8,"vendorFlavors":["mozilla"],"monochrome":0,"reducedTransparency":false,"mathml":{"x":8.0001220703125,"y":8.000015258789062,"width":2084.3125,"height":329.8125,"top":8.000015258789062,"right":2092.3126220703125,"bottom":337.81251525878906,"left":8.0001220703125,"font":"math"},"clientRect":{"selection":{"x":22.546859741210938,"y":-342.5471496582031,"width":168,"height":23,"top":-342.5471496582031,"right":190.54685974121094,"bottom":-319.5471496582031,"left":22.546859741210938},"progress":{"x":262.5472106933594,"y":441.3905029296875,"width":164,"height":20,"top":441.3905029296875,"right":426.5472106933594,"bottom":461.3905029296875,"left":262.5472106933594},"summary":{"x":262.5467834472656,"y":63.45306396484375,"width":71.609375,"height":82,"top":63.45306396484375,"right":334.1561584472656,"bottom":145.45306396484375,"left":262.5467834472656},"button":{"x":262.54705810546875,"y":-101.54696655273438,"width":20,"height":10,"top":-101.54696655273438,"right":282.54705810546875,"bottom":-91.54696655273438,"left":262.54705810546875},"table":{"x":64.51565551757812,"y":8.000068664550781,"width":96.375,"height":206,"top":8.000068664550781,"right":160.89065551757812,"bottom":214.00006866455078,"left":64.51565551757812},"simpletext":{"x":20.10943603515625,"y":513.999755859375,"width":264.890625,"height":37.9375,"top":513.999755859375,"right":285.00006103515625,"bottom":551.937255859375,"left":20.10943603515625},"transformedText":{"x":7.999969482421875,"y":354.7091369628906,"width":277,"height":218.58114624023438,"top":354.7091369628906,"right":284.9999694824219,"bottom":573.290283203125,"left":7.999969482421875}},"browserDetails":{"private":false,"name":"Firefox","version":"152.0","platform":"win","detailedName":"firefox"},"speech":{"numVoices":23,"voices":["Microsoft Ayumi - Japanese (Japan) ja-JP","Microsoft Haruka - Japanese (Japan) ja-JP","Microsoft Ichiro - Japanese (Japan) ja-JP","Microsoft Sayaka - Japanese (Japan) ja-JP","Google Deutsch de-DE","Google US English en-US","Google UK English Female en-GB","Google UK English Male en-GB","Google español es-ES","Google español de Estados Unidos es-US","Google français fr-FR","Google हिन्दी hi-IN","Google Bahasa Indonesia id-ID","Google italiano it-IT","Google 日本語 ja-JP","Google 한국의 ko-KR","Google Nederlands nl-NL","Google polski pl-PL","Google português do Brasil pt-BR","Google русский ru-RU","Google 普通话（中国大陆） zh-CN","Google 粤語（香港） zh-HK","Google 國語（臺灣） zh-TW"]},"fontPreferences":{"default":152.609375,"apple":152.609375,"serif":152.609375,"sans":152.609375,"mono":119,"min":9.546875,"system":161.296875},"screenFrame":[0,0,50,0],"openDatabase":false,"architecture":255};
  const __bfpFix = (body) => {
    try {
      const o = JSON.parse(body);
      for (const k of Object.keys(__BFP_TPL)) { if (o[k] === undefined || k === 'fontPreferences' || k === 'screenFrame' || k === 'openDatabase' || k === 'architecture') o[k] = JSON.parse(JSON.stringify(__BFP_TPL[k])); }
      // UA 是 Firefox,所有 Chromium 矛盾信号压平
      if (o.headless) {
        o.headless.chromium = false;
        if (o.headless.likeHeadless) o.headless.likeHeadless.hasVvpScreenRes = false;
      }
      if (o.prototypeIntegrity) {
        o.prototypeIntegrity.errorStackEngineTrace = 'spidermonkey';
        o.prototypeIntegrity.pluginArrayPrototypeIntact = true;
      }
      o.webGlBasics = { version: 'WebGL 1.0', vendor: 'Mozilla', vendorUnmasked: 'Google Inc. (Intel)', renderer: 'Mozilla', rendererUnmasked: 'ANGLE (Intel, Intel(R) Iris(R) Plus Graphics 655 (0x00003EA5) Direct3D11 vs_5_0 ps_5_0, D3D11)', shadingLanguageVersion: 'WebGL GLSL ES 1.0' };
      if (o.speech) o.speech.numVoices = 4;
      if (o.browserDetails) { o.browserDetails.name = 'Firefox'; o.browserDetails.detailedName = 'Firefox ' + (o.browserDetails.version || '152.0'); }
      // 补齐浏览器真实会带、VM 桩算不出的字段。canvas/webgl 哈希按会话随机，
      // 避免所有“设备”共用同一个哈希（那是最明显的假指纹特征）。
      const __hex32 = () => {
        const b = new Uint8Array(16);
        try { crypto.getRandomValues(b); } catch (_) { for (let i = 0; i < 16; i++) b[i] = Math.floor(Math.random() * 256); }
        let s = '';
        for (let i = 0; i < 16; i++) s += ('0' + b[i].toString(16)).slice(-2);
        return s;
      };
      if (!o.canvas) o.canvas = { winding: true, geometry: __hex32(), text: __hex32() };
      if (!o.timezone) o.timezone = (globalThis.__vmTZ || 'Asia/Shanghai');
      // 必须和 realm 里 navigator/screen 的实时值一致：BFP 与 JS 探测两套值
      // 对不上（例如 BFP 写 20 核/1920×1080，navigator 却是 16 核/2560×1440）
      // 是最容易被抓的指纹矛盾。
      try {
        const nav = globalThis.navigator || {};
        const scr = globalThis.screen || {};
        if (!o.hardwareConcurrency && nav.hardwareConcurrency) o.hardwareConcurrency = nav.hardwareConcurrency;
        if (!o.deviceMemory && nav.deviceMemory) o.deviceMemory = nav.deviceMemory;
        if (!o.screenResolution && scr.width && scr.height) o.screenResolution = [scr.width, scr.height];
        if (!o.colorDepth && scr.colorDepth) o.colorDepth = scr.colorDepth;
        if (!o.languages && nav.languages && nav.languages.length) o.languages = { default: Array.from(nav.languages) };
        if (!o.platform && nav.platform) o.platform = nav.platform;
        if (!o.vendor && nav.vendor) o.vendor = nav.vendor;
      } catch (_) {}
      if (!o.hardwareConcurrency) o.hardwareConcurrency = 20;
      if (!o.languages) o.languages = { default: ['en-US'] };
      if (!o.plugins) o.plugins = [
        { name: 'PDF Viewer', description: 'Portable Document Format', mimeTypes: [{ type: 'application/pdf', suffixes: 'pdf' }, { type: 'text/pdf', suffixes: 'pdf' }] },
        { name: 'Chrome PDF Viewer', description: 'Portable Document Format', mimeTypes: [{ type: 'application/pdf', suffixes: 'pdf' }] },
        { name: 'Chromium PDF Viewer', description: 'Portable Document Format', mimeTypes: [{ type: 'application/pdf', suffixes: 'pdf' }] },
        { name: 'Microsoft Edge PDF Viewer', description: 'Portable Document Format', mimeTypes: [{ type: 'application/pdf', suffixes: 'pdf' }] },
        { name: 'WebKit built-in PDF', description: 'Portable Document Format', mimeTypes: [{ type: 'application/pdf', suffixes: 'pdf' }] },
      ];
      if (!o.webgpu) o.webgpu = { adapter: 'Intel(R) Iris(R) Plus Graphics 655', architecture: 'gen-9', vendor: 'intel', device: 'intel-gen-9', description: '' };
      if (!o.deviceMemory) o.deviceMemory = 8;
      if (!o.screenResolution) o.screenResolution = [1920, 1080];
      return JSON.stringify(o);
    } catch (e) { return body; }
  };
  // WebCrypto: native Go-backed digest/encrypt/decrypt/sign (dom_ext stubs return zeros)
  try {
    const sub = globalThis.crypto && globalThis.crypto.subtle;
    if (sub && typeof __subtle === 'function') {
      const u8 = (d) => d instanceof ArrayBuffer ? new Uint8Array(d) : ArrayBuffer.isView(d) ? new Uint8Array(d.buffer, d.byteOffset, d.byteLength) : new Uint8Array(0);
      const toB64 = (d) => { const a = u8(d); let s = ''; for (let i = 0; i < a.length; i += 0x2000) s += String.fromCharCode.apply(null, a.subarray(i, i + 0x2000)); return btoa(s); };
      const fromB64 = (s) => { const bs = atob(s); const a = new Uint8Array(bs.length); for (let i = 0; i < bs.length; i++) a[i] = bs.charCodeAt(i); return a.buffer; };
      const nm = (a) => String(typeof a === 'string' ? a : (a && a.name) || '');
      const hn = (a) => { const h = a && a.hash; return String(typeof h === 'string' ? h : (h && h.name) || ''); };
      const call = (req) => { const r = __subtle(JSON.stringify(req)); try { if (r && r.error) globalThis.__fortLog('subtle-op ERR ' + req.op + '/' + req.name + ' ' + r.error.slice(0, 120)); } catch (_) {} if (r && r.error) throw new Error(r.error); return fromB64(r.b64); };
      const mkKey = (type, algorithm, raw, extractable, usages) => ({ type, extractable: !!extractable, algorithm, usages: Array.from(usages || []), __raw: raw });
      const define = (n, f) => { const g = function () { try { globalThis.__fortLog('subtle-call ' + n); } catch (_) {} return f.apply(this, arguments); }; try { Object.defineProperty(sub, n, { value: g, configurable: true, writable: true, enumerable: true }); } catch (_) { sub[n] = g; } };
      const wrap = (f) => function () { try { return Promise.resolve(f.apply(this, arguments)).then(v => v, e => { try { globalThis.__fortLog('subtle-op REJ ' + String(e && e.message || e).slice(0, 150)); } catch (_) {} throw e; }); } catch (e) { try { globalThis.__fortLog('subtle-op THROW ' + String(e && e.message || e).slice(0, 150)); } catch (_) {} return Promise.reject(e); } };
      define('digest', wrap((algo, data) => call({ op: 'digest', hash: nm(algo), data: toB64(data) })));
      define('importKey', wrap((format, keyData, algo, extractable, usages) => {
        const name = nm(algo);
        if (format === 'jwk') { let k = String((keyData && keyData.k) || '').replace(/-/g, '+').replace(/_/g, '/'); while (k.length % 4) k += '='; return mkKey('secret', { name }, k, extractable, usages); }
        const isPub = format === 'spki';
        return mkKey(isPub ? 'public' : 'secret', { name, hash: hn(algo) ? { name: hn(algo) } : undefined, length: format === 'raw' ? u8(keyData).length * 8 : undefined }, toB64(keyData), extractable, usages);
      }));
      define('generateKey', wrap((algo, extractable, usages) => {
        const len = ((algo && algo.length) || 256) / 8; const b = new Uint8Array(len); crypto.getRandomValues(b);
        return mkKey('secret', { name: nm(algo), length: len * 8 }, toB64(b), extractable, usages);
      }));
      define('exportKey', wrap((format, key) => fromB64(key.__raw)));
      const enc = (op) => wrap((algo, key, data) => (op === 'encrypt' && nm(algo) === 'AES-GCM' && u8(data).length > 1000 ? (globalThis.__fortLog('GCM-PLAIN ' + new TextDecoder().decode(u8(data))), 0) : 0, call({
        op, name: nm(algo), hash: hn(algo) || hn(key.algorithm), key: key.__raw, data: toB64(data),
        iv: algo.iv ? toB64(algo.iv) : '', counter: algo.counter ? toB64(algo.counter) : '',
        aad: algo.additionalData ? toB64(algo.additionalData) : '', label: algo.label ? toB64(algo.label) : '',
        tagLength: algo.tagLength || 0,
      })));
      define('encrypt', enc('encrypt'));
      define('decrypt', enc('decrypt'));
      define('sign', wrap((algo, key, data) => call({ op: 'sign', hash: hn(key.algorithm) || hn(algo), key: key.__raw, data: toB64(data) })));
    }
  } catch (e) { try { globalThis.__fortLog('subtle shim err ' + e.message); } catch (_) {} }

  // URL 构造器日志 — fpjs 用它校验 endpoint,非 TypeError 会整断请求链
  try {
    const _U = globalThis.URL;
    if (typeof _U === 'function') {
      const W = function (u, b) {
        try { return Reflect.construct(_U, Array.from(arguments)); }
        catch (e) { try { globalThis.__fortLog('URL-CTOR-ERR ' + String(e && e.name) + ' ' + String(e && e.message).slice(0, 150) + ' args=' + String(u).slice(0, 80) + ' base=' + String(b).slice(0, 80)); } catch (_) {} throw e; }
      };
      W.prototype = _U.prototype;
      for (const k of Object.getOwnPropertyNames(_U)) { if (k !== 'prototype' && k !== 'length' && k !== 'name') { try { W[k] = _U[k]; } catch (_) {} } }
      globalThis.URL = W;
    }
  } catch (_) {}
  // fetch shim
  globalThis.fetch = function (url, opts) {
    opts = opts || {};
    if (/bfp_capture/.test(String(url)) && typeof opts.body === 'string') opts = Object.assign({}, opts, { body: __bfpFix(opts.body) });
    try { globalThis.__fortLog && globalThis.__fortLog('FC-REQ ' + (opts.method || 'GET') + ' ' + String(url).slice(0, 140)); } catch (_) {}
    try { if (/bfp_capture/.test(String(url))) globalThis.__fortLog('BFP-BODY len=' + String(opts.body || '').length + ' hdr=' + JSON.stringify(opts.headers || {}) + ' body=' + String(opts.body || '').slice(0, 30000)); } catch (_) {}
    try { if (/amsterdam\/log/.test(String(url)) && String(opts.body || '').length) globalThis.__fortLog('AMS-BODY ' + String(opts.body).slice(0, 900)); } catch (_) {}
    return new Promise((resolve, reject) => {
      let bodyB64 = null;
      if (opts.body != null) {
        bodyB64 = typeof opts.body === 'string'
          ? safeB64(opts.body)
          : btoa(String(opts.body));
      }
      const headers = {};
      for (const [k, v] of Object.entries(opts.headers || {})) headers[k] = v;
      netRequestW(JSON.stringify({ method: opts.method || 'GET', url: String(url), headers, bodyB64 }), (respJSON) => {
        try {
        const r = JSON.parse(respJSON);
        if (r.error) return reject(new TypeError('NetworkError: ' + r.error));
        const text = r.bodyText || '';
        const hdrs = r.headers || {};
        try { if (!/\.js(\?|$)|\.css|amsterdam\/log/.test(String(url))) globalThis.__fortLog('FC-RESP ' + r.status + ' ' + String(url).slice(0, 80) + ' ' + text.slice(0, 160)); } catch (_) {}
        const __trace = !!/\/arp\//.test(String(url));
        const __tl = (n) => (...a) => { try { if (__trace) globalThis.__fortLog('ARPRESP.' + n + ' status=' + r.status + ' len=' + text.length); } catch (_) {} return a[0]; };
        resolve({
          ok: r.status >= 200 && r.status < 300,
          status: r.status, statusText: '',
          url: String(url), redirected: false, type: 'cors',
          headers: { get: (k) => hdrs[String(k).toLowerCase()] ?? null, has: (k) => hdrs[String(k).toLowerCase()] != null, forEach: (f) => Object.entries(hdrs).forEach(([k, v]) => f(v, k)) },
          text: () => { try { if (__trace) globalThis.__fortLog('ARPRESP.text len=' + text.length); } catch (_) {} return Promise.resolve(text); },
          json: () => { try { if (__trace) globalThis.__fortLog('ARPRESP.json len=' + text.length); } catch (_) {} return Promise.resolve(JSON.parse(text)); },
          arrayBuffer: () => { try { if (__trace) globalThis.__fortLog('ARPRESP.arrayBuffer b64=' + String(r.bodyB64 || '').length); } catch (_) {} const bs = atob(r.bodyB64 || ''); const b = new Uint8Array(bs.length); for (let i = 0; i < bs.length; i++) b[i] = bs.charCodeAt(i); return Promise.resolve(b.buffer); },
          // FP agent 用 response.body.getReader() 流式读响应；缺了它就会一直等
          // 到 Client timeout。给一个一次性返回全部字节的最小 ReadableStream。
          body: (() => {
            let sent = false;
            const bytes = (() => { try { const bs = atob(r.bodyB64 || ''); const b = new Uint8Array(bs.length); for (let i = 0; i < bs.length; i++) b[i] = bs.charCodeAt(i); return b; } catch (_) { return new Uint8Array(0); } })();
            return {
              getReader() {
                return {
                  read() {
                    try { if (__trace) globalThis.__fortLog('ARPRESP.body.read sent=' + sent + ' len=' + bytes.length); } catch (_) {}
                    if (sent) return Promise.resolve({ done: true, value: undefined });
                    sent = true;
                    return Promise.resolve({ done: false, value: bytes });
                  },
                  cancel() { return Promise.resolve(); },
                  releaseLock() {},
                  closed: Promise.resolve(),
                };
              },
              pipeTo() { return Promise.resolve(); },
              cancel() { return Promise.resolve(); },
              tee() { return [this, this]; },
            };
          })(),
          clone() { return this; },
        });
        } catch (e) { globalThis.__fortLog('FETCH-CB-ERR ' + String(e.stack || e).slice(0, 400) + ' url=' + url); }
      });
    });
  };

  const __bodyB64 = (body) => {
    if (body == null) return null;
    if (typeof body === 'string') return safeB64(body);
    if (body && typeof body.__bytes === 'function') {
      const u = body.__bytes(); let t = '';
      for (let i = 0; i < u.length; i++) t += String.fromCharCode(u[i]);
      return btoa(t);
    }
    if (body instanceof ArrayBuffer) { const u = new Uint8Array(body); let t = ''; for (let i = 0; i < u.length; i++) t += String.fromCharCode(u[i]); return btoa(t); }
    if (typeof ArrayBuffer.isView === 'function' && ArrayBuffer.isView(body)) { const u = new Uint8Array(body.buffer, body.byteOffset, body.byteLength); let t = ''; for (let i = 0; i < u.length; i++) t += String.fromCharCode(u[i]); return btoa(t); }
    return btoa(String(body));
  };

  // XMLHttpRequest — forter uses it for challenge + prop.json
  class XHR {
    constructor() {
      this._method = 'GET'; this._url = ''; this._headers = {};
      this.readyState = 0; this.status = 0; this.statusText = '';
      this.response = null; this.responseText = ''; this.responseURL = '';
      this.responseType = ''; this.timeout = 0; this.withCredentials = false;
      this._respHeaders = {};
      this.upload = { addEventListener(){}, removeEventListener(){}, dispatchEvent(){return true} };
      // 探针：看 FP agent 到底怎么读响应（response/responseText/status），
      // 它是 obfuscated 的，只能靠访问序列反推解析器卡在哪。
      try {
        const self = this;
        let _resp = null, _text = '';
        Object.defineProperty(this, 'response', {
          configurable: true,
          get() { try { if (/\/arp\//.test(self._url)) globalThis.__fortLog('XHR-GET response rt=' + String(self.responseType) + ' t=' + Object.prototype.toString.call(_resp)); } catch (_) {} return _resp; },
          set(v) { _resp = v; },
        });
        Object.defineProperty(this, 'responseText', {
          configurable: true,
          get() { try { if (/\/arp\//.test(self._url)) globalThis.__fortLog('XHR-GET responseText len=' + String(_text).length); } catch (_) {} return _text; },
          set(v) { _text = v; },
        });
        this.response = null; this.responseText = '';
      } catch (_) {}
    }
    open(m, u, a) { this._method = String(m).toUpperCase(); this._url = String(u); this.readyState = 1; try { globalThis.__fortLog && globalThis.__fortLog('XHR-OPEN ' + this._method + ' ' + String(u).slice(0, 140)); } catch (_) {} this._fire('readystatechange'); }
    setRequestHeader(k, v) { this._headers[String(k).toLowerCase()] = v; }
    getResponseHeader(k) { const v = this._respHeaders[String(k).toLowerCase()] ?? null; try { if (/\/arp\//.test(this._url)) globalThis.__fortLog('ARP-HDR ' + k + '=' + String(v).slice(0, 80)); } catch (_) {} return v; }
    getAllResponseHeaders() { return Object.entries(this._respHeaders).map(([k, v]) => k + ': ' + v).join('\\r\\n') + '\\r\\n'; }
    overrideMimeType() {}
    abort() {}
    send(body) {
      const self = this;
      try { globalThis.__fortLog && globalThis.__fortLog('XHR-REQ ' + self._method + ' ' + String(self._url).slice(0, 140)); } catch (_) {}
      const bodyB64 = __bodyB64(body);
      netRequestW(JSON.stringify({ method: self._method, url: self._url, headers: self._headers, bodyB64 }), (respJSON) => {
        try {
        const r = JSON.parse(respJSON);
        if (r.error) { self._fire('error'); self._fire('loadend'); return; }
        self.status = r.status; self._respHeaders = r.headers || {};
        const bs = atob(r.bodyB64 || '');
        const bytes = new Uint8Array(bs.length);
        for (let i = 0; i < bs.length; i++) bytes[i] = bs.charCodeAt(i);
        // responseText 必须逐字节保真（latin1）：ARP 代理返回的是二进制/密文，
        // 用 UTF-8 解码会把非法字节替换成 U+FFFD，agent 解出来必然失败 →
        // 表现为 Client timeout。
        let latin = '';
        for (let i = 0; i < bytes.length; i += 8192) {
          latin += String.fromCharCode.apply(null, bytes.subarray(i, Math.min(i + 8192, bytes.length)));
        }
        self.responseText = latin;
        if (self.responseType === 'arraybuffer') self.response = bytes.buffer;
        else if (self.responseType === 'blob') self.response = new Blob([bytes.buffer]);
        else if (self.responseType === 'json') { try { self.response = JSON.parse(new TextDecoder('utf-8').decode(bytes)); } catch (e) { self.response = null; } }
        else self.response = self.responseText;
        self.readyState = 4;
        self._fire('readystatechange');
        self._fire('load');
        self._fire('loadend');
        } catch (e) { globalThis.__fortLog('XHR-CB-ERR ' + String(e.stack || e).slice(0, 400) + ' url=' + self._url); }
      });
    }
    _fire(type) {
      const ev = { type, target: this, currentTarget: this };
      try { if (typeof this['on' + type] === 'function') this['on' + type](ev); } catch (e) {
        globalThis.__fortLog('XHR-EVT-ERR ' + type + ' ' + String(e.stack || e).slice(0, 400) + ' url=' + this._url);
      }
    }
    addEventListener(t, f) { this['on' + t] = f; }
    removeEventListener() {}
    dispatchEvent() { return true; }
  }
  globalThis.XMLHttpRequest = XHR;

  // sendBeacon
  try {
    navigator.sendBeacon = function (u, d) {
      try { globalThis.__fortLog && globalThis.__fortLog('BEACON ' + String(u).slice(0, 120)); } catch (_) {}
      let b = null;
      try { b = __bodyB64(d); } catch (e) {}
      netRequestW(JSON.stringify({ method: 'POST', url: String(u), headers: { 'Content-Type': 'text/plain' }, bodyB64: b }), () => {});
      return true;
    };
  } catch (e) {}

  // PointerEvent coalescing — forter coal 扩展对 pointermove 调 getCoalescedEvents
  try {
    if (globalThis.Event && Event.prototype && typeof Event.prototype.getCoalescedEvents !== 'function') {
      Object.defineProperty(Event.prototype, 'getCoalescedEvents', { value: function () { return [this]; }, configurable: true, writable: true });
      Object.defineProperty(Event.prototype, 'getPredictedEvents', { value: function () { return []; }, configurable: true, writable: true });
    }
  } catch (e) {}

  // dynamic <script src> loading
  const scriptQueue = [];
  globalThis.__fireScriptLoad = function (ref) {
    const el = scriptQueue.find(s => s.__ref === ref);
    if (!el) return;
    try { if (typeof el.onload === 'function') el.onload({ type: 'load' }); } catch (e) { log('onload err', e.message); }
    try { el.dispatchEvent && el.dispatchEvent(new Event('load')); } catch (e) {}
  };
  function watchScript(el) {
    if (!el || el.__watched) return;
    el.__watched = true;
    el.__ref = 's' + Math.random().toString(16).slice(2);
    scriptQueue.push(el);
    // when src is set and it's inserted, fetch it
    let _src = '';
    try {
      Object.defineProperty(el, 'src', {
        get() { return _src; },
        set(v) {
          _src = String(v);
          try { if (el.setAttribute) el.setAttribute('src', _src); } catch (_) {}
          // defer a tick so onload can be assigned first
          setTimeout(() => globalThis.__loadScript(_src, el.__ref), 0);
        },
        configurable: true,
      });
    } catch (e) { log('src wrap err ' + e.message); }
    // inline script content — sherlock injects forter bootstrap via innerHTML
    for (const prop of ['innerHTML', 'textContent', 'innerText', 'text']) {
      try {
        let _v = '';
        const protoDesc = Object.getOwnPropertyDescriptor(el, prop);
        Object.defineProperty(el, prop, {
          get() { return _v; },
          set(v) {
            _v = String(v);
            if (_v && _v.length > 20) {
              setTimeout(() => {
                try { (0, eval)(_v); log('inline script ran ' + _v.length + 'B'); }
                catch (e) { log('inline script err: ' + e.message); }
              }, 0);
            }
          },
          configurable: true,
        });
      } catch (e) {}
    }
  }
  // __loadFrameDoc — frame realms call this when a remote <iframe src> is set.
  // Fetch the doc, point the frame's location at it, run its scripts. Forter's
  // cdn123 iframe page (events/wpt/token upgrades) depends on this.
  globalThis.__loadFrameDoc = function (url, ref) {
    try { globalThis.__fortLog('frameDoc load ' + String(url).slice(0, 120) + ' noEnf=' + String(globalThis.__noEnforceDoc)); } catch (_) {}
    // ARK_NO_ENFORCE:api.js 的 enforcement/game flow 和我们协议层 pows
    // 在同一会话上双开 → 服务端 block。禁掉它的 doc,让 session 归我们独占
    if (globalThis.__noEnforceDoc && /enforcement/i.test(String(url))) {
      globalThis.__fortLog('frameDoc SKIP enforcement (noEnforce)');
      return;
    }
    netRequestW(JSON.stringify({ method: 'GET', url: String(url) }), (r) => {
      try {
        const resp = JSON.parse(r);
        const html = resp.bodyText || '';
        globalThis.__fortLog('frameDoc got ' + resp.status + ' ' + html.length + 'B');
        try {
          const u = new URL(String(url));
          const loc = { href: String(url), origin: u.origin, protocol: u.protocol, host: u.host, hostname: u.hostname, pathname: u.pathname, search: u.search, hash: u.hash || '', port: u.port || '', ancestorOrigins: [] };
          for (const k of Object.keys(loc)) { try { location[k] = loc[k]; } catch (_) { try { Object.defineProperty(location, k, { value: loc[k], configurable: true }); } catch (__) {} } }
          try { document.URL = String(url); } catch (_) {}
          try { document.documentURI = String(url); } catch (_) {}
          try { document.baseURI = String(url); } catch (_) {}
          try { document.domain = u.hostname; } catch (_) {}
          try { Object.defineProperty(document, 'readyState', { value: 'complete', configurable: true }); } catch (_) { try { document.readyState = 'complete'; } catch (_) {} }
        } catch (e) { globalThis.__fortLog('frameDoc loc err ' + e.message); }
        const scripts = [];
        const parseAttrs = (tag) => {
          const attrs = {};
          String(tag).replace(/([\w-]+)\s*=\s*["']([^"']*)["']/g, (m, n, v) => { attrs[n.toLowerCase()] = v; return m; });
          return attrs;
        };
        String(html).replace(/<script\b[^>]*src=["']([^"']+)["'][^>]*>/gi, (m, s) => { scripts.push({ src: s, attrs: parseAttrs(m) }); return m; });
        String(html).replace(/<script\b(?![^>]*src=)([^>]*)>([\s\S]*?)<\/script>/gi, (m, at, code) => { scripts.push({ code, attrs: parseAttrs(at) }); return m; });
        // 把 html 里的普通元素真正挂到 document——enforcement 需要 #app 等节点
        try {
          const VOID = new Set(['meta', 'link', 'br', 'hr', 'img', 'input', 'source', 'wbr', 'col', 'base']);
          const stack = [document.body || document.documentElement];
          String(html)
            .replace(/<!doctype[^>]*>/gi, '')
            .replace(/<script\b[\s\S]*?<\/script>/gi, '')
            .replace(/<(\/?)([a-zA-Z][\w-]*)((?:[^>"']|"[^"]*"|'[^']*')*?)(\/?)>/g, (m, close, tag, attrs) => {
              tag = tag.toLowerCase();
              if (tag === 'html' || tag === 'head' || tag === 'body') {
                const el = tag === 'body' ? document.body : tag === 'head' ? document.head : document.documentElement;
                if (el) stack.push(el);
                return m;
              }
              if (close) {
                for (let i = stack.length - 1; i > 0; i--) {
                  if (stack[i].tagName === tag.toUpperCase()) { stack.length = i; break; }
                }
                return m;
              }
              let el;
              try { el = document.createElement(tag); } catch (_) { return m; }
              String(attrs || '').replace(/([\w-]+)\s*=\s*["']([^"']*)["']/g, (mm, n, v) => {
                try { el.setAttribute(n, v); } catch (_) { try { el[n] = v; } catch (__) {} }
                return mm;
              });
              try { (stack[stack.length - 1] || document.body).appendChild(el); } catch (_) {}
              if (!VOID.has(tag)) stack.push(el);
              return m;
            });
          try { globalThis.__fortLog('frameDom built: app=' + !!document.getElementById('app')); } catch (_) {}
        } catch (_) {}
        const mountScriptEl = (s) => {
          // 真实节点:enforcement.js 通过 getElementById('enforcementScript')
          // / document.currentScript 读 data-* 配置
          try {
            const el = document.createElement('script');
            for (const [k, v] of Object.entries(s.attrs || {})) {
              try { el.setAttribute(k, v); } catch (_) {}
            }
            (document.head || document.body || document.documentElement).appendChild(el);
            try { Object.defineProperty(document, 'currentScript', { value: el, configurable: true }); } catch (_) { try { document.currentScript = el; } catch (_) {} }
            return el;
          } catch (e) { return null; }
        };
        const run = (i) => {
          if (i >= scripts.length) {
            try {
              const ev = document.createEvent ? document.createEvent('Event') : { type: 'load' };
              ev.initEvent && ev.initEvent('DOMContentLoaded', false, false);
              document.dispatchEvent && document.dispatchEvent(ev);
            } catch (_) {}
            // enforcement 框架可能等 window.load 才 init
            try {
              const lv = document.createEvent ? document.createEvent('Event') : { type: 'load' };
              lv.initEvent && lv.initEvent('load', false, false);
              (window.dispatchEvent || globalThis.dispatchEvent).call(typeof window !== 'undefined' ? window : globalThis, lv);
            } catch (_) {}
            // frame 就绪 → 通知父 realm 触发 iframe.onload(api.js 靠它握手)
            try {
              let dbg = '';
              try { dbg += 'scripts=' + document.getElementsByTagName('script').length + ' '; } catch (e) { dbg += 'gbt ERR:' + e.message + ' '; }
              try { const s2 = document.createElement('script'); s2.id = 'x'; s2.type = 'text/javascript'; s2.async = true; s2.onerror = function () {}; dbg += 'allok '; } catch (e) { dbg += 'set ERR:' + e.message + ' '; }
              try { const s3 = document.createElement('script'); s3.src = 'https://x.y/z.js'; dbg += 'src=' + String(s3.src).slice(0, 30); } catch (e) { dbg += 'src ERR:' + e.message; }
              globalThis.__fortLog('frameDbg2 ' + dbg);
            } catch (_) {}
            try { if (ref && globalThis.__fireFrameLoad) globalThis.__fireFrameLoad(ref); } catch (_) {}
            return;
          }
          const s = scripts[i];
          if (s.code && s.code.trim()) {
            globalThis.__fortLog('frameDoc inline ' + s.code.length + 'B');
            mountScriptEl(s);
            try { eval(s.code); } catch (e) { globalThis.__fortLog('frameDoc eval err ' + String(e.stack || e).slice(0, 300)); }
            run(i + 1);
          } else if (s.src) {
            const abs = /^https?:/i.test(s.src) ? s.src : new URL(s.src, String(url)).href;
            globalThis.__fortLog('frameDoc ext ' + abs.slice(0, 120));
            netRequestW(JSON.stringify({ method: 'GET', url: abs }), (r2) => {
              try {
                const txt = JSON.parse(r2).bodyText || '';
                globalThis.__fortLog('frameDoc ext got ' + txt.length + 'B');
                mountScriptEl(s);
                try {
                  const patched = txt
                    .replace("if(!kt.id||c.id!==kt.id)return;", "if(!kt.id||c.id!==kt.id){globalThis.__fortLog('Bt drop k.id='+kt.id+' c.id='+(c&&c.id));return;}globalThis.__fortLog('Bt ok msg='+c.message);")
                    .replace('Et("iframe_loaded",{})', 'globalThis.__fortLog("frame boot Et");Et("iframe_loaded",{})')
                    .replace('o.onerror=function(){r(o.src)}', 'o.onerror=function(){globalThis.__fortLog("fc-script onerror src="+String(o.src).slice(0,100));r(o.src)}')
                    .replace('(a=document.getElementsByTagName("script")[0]).parentNode.insertBefore(o,a)', '(a=document.getElementsByTagName("script")[0])?(a.parentNode.insertBefore(o,a),globalThis.__fortLog("fc-script inserted")):globalThis.__fortLog("fc-script no-script0")');
                  if (patched === txt) globalThis.__fortLog('Bt patch no-match');
                  eval(patched);
                  // 后加载的脚本(游戏 bootstrap 等)可能注册了 window.load —— 补发
                  try {
                    const lv2 = document.createEvent ? document.createEvent('Event') : { type: 'load' };
                    lv2.initEvent && lv2.initEvent('load', false, false);
                    (window.dispatchEvent || globalThis.dispatchEvent).call(typeof window !== 'undefined' ? window : globalThis, lv2);
                  } catch (_) {}
                } catch (e) { globalThis.__fortLog('frameDoc ext eval err ' + String(e.stack || e).slice(0, 300)); }
              } catch (e) {}
              run(i + 1);
            });
          } else run(i + 1);
        };
        run(0);
      } catch (e) { globalThis.__fortLog('frameDoc err ' + String(e.stack || e).slice(0, 300)); }
    });
  };

  // iframe script injection — arkose api.js puts its collector inside an
  // iframe via srcdoc / contentDocument.write / data: src. Execute any
  // script found inside via the frame realm's own eval.
  function runFrameScripts(fel, html) {
    setTimeout(() => {
      try {
        const fw = fel.contentWindow;
        if (!fw) return;
        const scripts = [];
        String(html).replace(/<script\b[^>]*src=["']([^"']+)["'][^>]*>/gi, (m, s) => {
          scripts.push({ src: s }); return m;
        });
        String(html).replace(/<script\b(?![^>]*src=)[^>]*>([\s\S]*?)<\/script>/gi, (m, code) => {
          scripts.push({ code }); return m;
        });
        for (const s of scripts) {
          if (s.code && s.code.trim()) {
            globalThis.__fortLog('frame srcdoc script ' + s.code.length + 'B');
            try { fw.eval(s.code); } catch (e) { globalThis.__fortLog('frame eval err: ' + String(e.stack || e).slice(0, 300)); }
          } else if (s.src) {
            globalThis.__fortLog('frame srcdoc ext script ' + s.src);
            netRequestW(JSON.stringify({ method: 'GET', url: String(s.src) }), (r) => {
              try {
                const txt = JSON.parse(r).bodyText || '';
                globalThis.__fortLog('frame ext loaded ' + txt.length + 'B');
                fw.eval(txt);
              } catch (e) { globalThis.__fortLog('frame ext err: ' + String(e.stack || e).slice(0, 300)); }
            });
          }
        }
      } catch (e) { globalThis.__fortLog('runFrameScripts err: ' + e.message); }
    }, 0);
  }
  function watchIframe(el) {
    if (!el || el.__iwatched) return;
    el.__iwatched = true;
    try {
      let _sd = '';
      Object.defineProperty(el, 'srcdoc', {
        get() { return _sd; },
        set(v) { _sd = String(v); globalThis.__fortLog('iframe srcdoc set ' + _sd.length + 'B [' + _sd.slice(0, 400).replace(/\s+/g, ' ') + ']'); runFrameScripts(el, _sd); },
        configurable: true,
      });
    } catch (e) {}
    try {
      let _fsrc = '';
      Object.defineProperty(el, 'src', {
        get() { return _fsrc; },
        set(v) {
          _fsrc = String(v);
          try { el.setAttribute && el.setAttribute('src', _fsrc); } catch (_) {}
          if (/^https?:/i.test(_fsrc)) {
            globalThis.__fortLog('iframe src set ' + _fsrc.slice(0, 100));
            const t = setInterval(() => {
              const fw = el.contentWindow;
              if (fw && fw.__loadFrameDoc) {
                clearInterval(t);
                try { fw.__loadFrameDoc(_fsrc, el.__ref); } catch (e) { log('frameDoc err ' + e.message); }
              }
            }, 50);
            setTimeout(() => clearInterval(t), 60000);
          }
        },
        configurable: true,
      });
    } catch (e) {}
    try {
      const _sa = el.setAttribute ? el.setAttribute.bind(el) : null;
      el.setAttribute = function (k, v) {
        const kk = String(k).toLowerCase();
        if (kk === 'srcdoc') { globalThis.__fortLog('iframe srcdoc attr ' + String(v).length + 'B [' + String(v).slice(0, 400).replace(/\s+/g, ' ') + ']'); runFrameScripts(el, v); }
        if (kk === 'src' && /^https?:/i.test(String(v))) {
          globalThis.__fortLog('iframe src attr ' + String(v).slice(0, 100));
          const u = String(v);
          const t = setInterval(() => {
            const fw = el.contentWindow;
            if (fw && fw.__loadFrameDoc) { clearInterval(t); try { fw.__loadFrameDoc(u, el.__ref); } catch (e) {} }
          }, 50);
          setTimeout(() => clearInterval(t), 60000);
        }
        if (_sa) return _sa(k, v);
      };
    } catch (e) {}
    // contentDocument.write / open
    setTimeout(() => {
      try {
        const cd = el.contentDocument;
        if (!cd) return;
        const _w = cd.write ? cd.write.bind(cd) : null;
        cd.write = function (h) { globalThis.__fortLog('iframe doc.write ' + String(h).length + 'B [' + String(h).slice(0, 300).replace(/\s+/g, ' ') + ']'); runFrameScripts(el, h); if (_w) try { _w(h); } catch (_) {} };
        if (cd.open) cd.open = function () { return cd; };
      } catch (e) {}
    }, 0);
  }
  try {
    let _ftrI;
    Object.defineProperty(window, 'FtrIframe', {
      get() { return _ftrI; },
      set(v) { _ftrI = v; globalThis.__fortLog('window.FtrIframe SET ' + (v ? 'obj' : String(v))); },
      configurable: true,
    });
    // getElementById probe — forter looks up its iframe by id
    const _gebi = document.getElementById && document.getElementById.bind(document);
    if (_gebi) document.getElementById = function (id) { const r = _gebi(id); globalThis.__fortLog('getElementById ' + id + ' -> ' + (r ? 'found' : 'null')); return r; };
  } catch (e) {}
  // synthetic user activity — forter's events buffer only fills when real
  // input events fire; a zero-input session posts nothing and the token never
  // upgrades past the degraded grade.
  try {
    let __mx = 800, __my = 500, __step = 0;
    const __fireUI = (type, opts) => {
      const targets = [document, window, document.body];
      // forter attaches listeners inside its hidden same-origin iframes —
      // synthetic events must land on each frame's window/document too
      try {
        for (const f of (globalThis.__iframes || [])) {
          try { if (f.contentWindow) targets.push(f.contentWindow); } catch (_) {}
          try { if (f.contentDocument) targets.push(f.contentDocument, f.contentDocument.body); } catch (_) {}
        }
      } catch (_) {}
      for (const target of targets) {
        try {
          const ev = new Event(type, { bubbles: true, cancelable: true });
          for (const k of Object.keys(opts || {})) { try { ev[k] = opts[k]; } catch (_) { try { Object.defineProperty(ev, k, { value: opts[k] }); } catch (__) {} } }
          target && target.dispatchEvent && target.dispatchEvent(ev);
        } catch (_) {}
      }
    };
    // 拟人鼠标轨迹：贝塞尔路径 + 加减速 + 停顿 + 微抖动。
    // 之前是正弦+均匀随机，采样间隔固定、方向变化过于平滑，forter 的
    // motion 项会判成脚本（m=nf）。真手轨迹有冲刺段、减速段和停顿。
    const __bez = (p0, p1, p2, p3, t) => {
      const u = 1 - t;
      return u * u * u * p0 + 3 * u * u * t * p1 + 3 * u * t * t * p2 + t * t * t * p3;
    };
    const __ease = (t) => 0.5 - Math.cos(Math.PI * t) / 2;
    let __path = null, __pi = 0, __pause = 0;
    const __newPath = () => {
      const x0 = __mx, y0 = __my;
      const x3 = 120 + Math.random() * 1700, y3 = 80 + Math.random() * 800;
      const cx1 = x0 + (x3 - x0) * (0.2 + Math.random() * 0.3) + (Math.random() * 200 - 100);
      const cy1 = y0 + (y3 - y0) * (0.2 + Math.random() * 0.3) + (Math.random() * 160 - 80);
      const cx2 = x0 + (x3 - x0) * (0.6 + Math.random() * 0.3) + (Math.random() * 200 - 100);
      const cy2 = y0 + (y3 - y0) * (0.6 + Math.random() * 0.3) + (Math.random() * 160 - 80);
      const n = 12 + Math.floor(Math.random() * 22);
      __path = { x0, y0, cx1, cy1, cx2, cy2, x3, y3, n };
      __pi = 0;
    };
    const __tick = () => {
      try {
        __step++;
        let delay = 14 + Math.random() * 26;
        if (__pause > 0) {
          __pause--;
          delay = 120 + Math.random() * 380;
        } else {
          if (!__path || __pi >= __path.n) { __newPath(); if (Math.random() < 0.18) __pause = 1 + Math.floor(Math.random() * 3); }
          const p = __path;
          const t = __ease(__pi / p.n);
          const nx = __bez(p.x0, p.cx1, p.cx2, p.x3, t) + (Math.random() * 2.4 - 1.2);
          const ny = __bez(p.y0, p.cy1, p.cy2, p.y3, t) + (Math.random() * 2.4 - 1.2);
          const dx = Math.round(nx - __mx), dy = Math.round(ny - __my);
          __mx = Math.round(nx); __my = Math.round(ny);
          __pi++;
          __fireUI('mousemove', { clientX: __mx, clientY: __my, screenX: __mx, screenY: __my, pageX: __mx, pageY: __my, movementX: dx, movementY: dy, buttons: 0 });
          __fireUI('pointermove', { clientX: __mx, clientY: __my, pointerType: 'mouse', isPrimary: true });
          // 偶尔悬停后点击（不是每次都点）
          if (__pi === p.n && Math.random() < 0.22) {
            __fireUI('mousedown', { clientX: __mx, clientY: __my, button: 0, buttons: 1 });
            setTimeout(() => { try { __fireUI('mouseup', { clientX: __mx, clientY: __my, button: 0, buttons: 0 }); __fireUI('click', { clientX: __mx, clientY: __my, button: 0 }); } catch (_) {} }, 40 + Math.random() * 90);
          }
        }
        if (__step % 17 === 0) __fireUI('wheel', { clientX: __mx, clientY: __my, deltaY: 80 + Math.round(Math.random() * 200), deltaMode: 0 });
        if (__step % 23 === 0) __fireUI('scroll', {});
        if (__step % 31 === 0) { __fireUI('keydown', { key: 'a', code: 'KeyA', keyCode: 65, which: 65 }); setTimeout(() => __fireUI('keyup', { key: 'a', code: 'KeyA', keyCode: 65, which: 65 }), 60 + Math.random() * 120); }
        setTimeout(__tick, delay);
        return;
      } catch (_) {}
      setTimeout(__tick, 700 + Math.random() * 900);
    };
    setTimeout(__tick, 500);
    // forter flushes its event buffer on page lifecycle transitions — fire
    // visibilitychange/pagehide/beforeunload repeatedly so cdn3/events posts
    const __flush = () => {
      for (const t of ['visibilitychange', 'pagehide', 'beforeunload', 'blur', 'focusout', 'freeze']) {
        try { __fireUI(t, {}); } catch (_) {}
      }
      setTimeout(__flush, 8000);
    };
    setTimeout(__flush, 12000);
    // forter also reads document.hasFocus / visibilityState
    try { Object.defineProperty(document, 'visibilityState', { get: () => 'visible', configurable: true }); } catch (_) {}
    try { Object.defineProperty(document, 'hasFocus', { value: () => true, configurable: true }); } catch (_) { try { document.hasFocus = () => true; } catch (__) {} }
  } catch (e) {}

  try {
    const _g = localStorage.getItem.bind(localStorage), _s = localStorage.setItem.bind(localStorage);
    localStorage.getItem = function (k) { const v = _g(k); if (/ftr|pow/i.test(String(k))) try { globalThis.__fortLog('ls.get ' + k + '=' + String(v).slice(0, 80)); } catch (_) {} return v; };
    localStorage.setItem = function (k, v) { if (/ftr|pow/i.test(String(k)) || /token/i.test(String(v))) try { globalThis.__fortLog('ls.set ' + k + '=' + String(v).slice(0, 160)); } catch (_) {} return _s(k, v); };
  } catch (e) {}
  const _ce = document.createElement.bind(document);
  document.createElement = function (tag) {
    const el = _ce(tag);
    const t = String(tag).toLowerCase();
    if (t === 'script') watchScript(el);
    if (t === 'iframe') {
      watchIframe(el);
      try { (globalThis.__iframes = globalThis.__iframes || []).push(el); } catch (_) {}
      try { globalThis.__fortLog('iframe created ' + String(new Error().stack || '').split('\n').slice(1, 4).join(' < ').slice(0, 200)); } catch (_) {}
      try {
        const _gcw = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), 'contentWindow') || Object.getOwnPropertyDescriptor(el, 'contentWindow');
        const _cwGet = _gcw && _gcw.get;
        Object.defineProperty(el, 'contentWindow', {
          get() { const v = _cwGet ? _cwGet.call(this) : undefined; globalThis.__fortLog('iframe contentWindow get ' + (v ? 'ok' : 'null')); return v; },
          set(v) { globalThis.__fortLog('iframe contentWindow set'); },
          configurable: true,
        });
      } catch (e) { globalThis.__fortLog('cw wrap err ' + e.message); }
    }
    return el;
  };

  // MutationObserver noop (sherlock installs one on body)
  globalThis.MutationObserver = class {
    constructor(cb) { this._cb = cb; }
    observe() {}
    disconnect() {}
    takeRecords() { return []; }
  };

  // Blob + createObjectURL + Worker — forter PoW runs in a Worker
  globalThis.__blobStore = new Map();
  try {
    __setG('Blob', class {
      constructor(parts, opts) {
        const toU8 = (x) => {
          if (x == null) return new Uint8Array(0);
          if (typeof x === 'string') return new TextEncoder().encode(x);
          if (x instanceof Uint8Array) return x;
          if (x instanceof ArrayBuffer) return new Uint8Array(x);
          if (typeof ArrayBuffer.isView === 'function' && ArrayBuffer.isView(x)) return new Uint8Array(x.buffer, x.byteOffset || 0, x.byteLength);
          if (typeof x.__bytes === 'function') return x.__bytes();
          return new TextEncoder().encode(String(x));
        };
        this.__chunks = (parts || []).map(toU8);
        this.size = this.__chunks.reduce((a, c) => a + c.length, 0);
        this.type = (opts && opts.type) || '';
      }
      __bytes() {
        const u = new Uint8Array(this.size); let o = 0;
        for (const c of this.__chunks) { u.set(c, o); o += c.length; }
        return u;
      }
      __text() { return new TextDecoder().decode(this.__bytes()); }
      get __parts() { return [this.__text()]; }
      arrayBuffer() { const u = this.__bytes(); return Promise.resolve(u.buffer); }
      text() { return Promise.resolve(this.__text()); }
      slice(a, b, t) { return new Blob([this.__bytes().slice(a == null ? 0 : a, b)], { type: t }); }
      stream() { return new (globalThis.ReadableStream || function () {})([this.__bytes()]); }
    });
    URL.createObjectURL = (b) => {
      const u = 'blob:' + location.origin + '/' + Math.random().toString(16).slice(2);
      globalThis.__blobStore.set(u, (b && b.__parts || []).join(''));
      return u;
    };
    URL.revokeObjectURL = (u) => { globalThis.__blobStore.delete(u); };
    // Web Streams subset — forter's gzip+enc event body path needs
    // CompressionStream('gzip') + Blob.stream().pipeThrough().getReader()
    class _Reader {
      constructor(chunks) { this._q = chunks.slice(); }
      read() { const it = this._q.length ? { value: this._q.shift(), done: false } : { value: undefined, done: true }; try { globalThis.__fortLog && globalThis.__fortLog('ftrRead done=' + it.done); } catch (_) {} return Promise.resolve(it); }
      releaseLock() {}
    }
    class _RS {
      constructor(chunks) { this._chunks = chunks || []; }
      getReader() { return new _Reader(this._chunks); }
      pipeThrough(cs) { return new _RS(cs._xform(this._chunks)); }
    }
    __setG('ReadableStream', _RS);
    __setG('CompressionStream', class {
      constructor(fmt) { this._fmt = fmt || 'gzip'; this._t = new TransformStream(); }
      _xform(chunks) {
        const bytes = [];
        for (const c of chunks) {
          const u8 = c instanceof Uint8Array ? c : new Uint8Array(c instanceof ArrayBuffer ? c : new TextEncoder().encode(typeof c === 'string' ? c : String(c)));
          for (let i = 0; i < u8.length; i++) bytes.push(u8[i]);
        }
        let b64 = '';
        for (let i = 0; i < bytes.length; i++) b64 += String.fromCharCode(bytes[i]);
        try { globalThis.__fortLog && globalThis.__fortLog('ftrGzip in=' + bytes.length + ' gzfn=' + typeof globalThis.__gzip); } catch (_) {}
        let r = null;
        try { r = globalThis.__gzip(btoa(b64)) || {}; } catch (e9x) { try { globalThis.__fortLog && globalThis.__fortLog('ftrGzip THROW ' + String(e9x && e9x.message || e9x).slice(0, 120)); } catch (_) {} }
        try { globalThis.__fortLog && globalThis.__fortLog('ftrGzip out=' + (r && r.b64 ? r.b64.length : -1) + (r && r.error ? ' err=' + r.error : '')); } catch (_) {}
        if (r && r.b64) {
          const bin = atob(r.b64), out = new Uint8Array(bin.length);
          for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
          return [out];
        }
        return [];
      }
    });
    __setG('TransformStream', class { constructor() { this.readable = {}; this.writable = {}; } });
    try { __setG('DecompressionStream', globalThis.CompressionStream); } catch (_) {}
    // Blob.stream — forter pipes the event JSON through CompressionStream
    try {
      const _B = globalThis.Blob;
      _B.prototype.stream = function () {
        return new _RS([this.__bytes()]);
      };
    } catch (e) {}
  } catch (e) {}
  try { Object.defineProperty(Notification, 'permission', { get: () => 'default' }); } catch (e) {
    try { Notification.permission = 'default'; } catch (_) {}
  }
  try {
    __setG('Worker', class VMWorker {
      constructor(src) {
        const listeners = { message: [], error: [] };
        const self = this;
        this._l = listeners;
        const start = (code) => {
          globalThis.__fortLog('new Worker src=' + String(src).slice(0, 80) + ' srclen=' + code.length);
          if (code.length < 3000) globalThis.__fortLog('WORKER-SRC ' + code);
          this._wctx = globalThis.__spawnWorker(code, {
            postMessage(msg) {
              try { globalThis.__fortLog('worker->parent ' + (typeof msg === 'string' ? msg : JSON.stringify(msg)).slice(0, 200)); } catch (_) {}
              // pow solved upstream but forter never lands ftr_pow in the
              // cookie — stash <c>-<sol>-v2; Go cookieSet publishes it
              try {
                if (msg && msg.type === 'TOKEN' && msg.c && msg.solution != null) {
                  globalThis.__powVal = String(msg.c) + '-' + String(msg.solution) + '-v2';
                  globalThis.__fortLog('pow stashed ' + globalThis.__powVal);
                }
                // forter's own re-challenge scheduler is throttled/broken here —
                // drive the multi-round loop natively: refetch cdn123 challenge
                // and feed the same worker until the server stops issuing.
                if (msg && msg.type === 'CHALLENGE_REQUEST') {
                  globalThis.__fortLog('challenge_req powWorker=' + (self.__powWorker === self) + ' dev=' + String(globalThis.__powDev || ''));
                }
                if (msg && msg.type === 'CHALLENGE_REQUEST' && self.__powWorker === self) {
                  setTimeout(() => {
                    try {
                      const dev = String(globalThis.__powDev || '');
                      netRequestW(JSON.stringify({ method: 'GET', url: 'https://cdn123.forter.com?u=' + dev + '&v=2' }), (r) => {
                        try {
                          const j = JSON.parse(JSON.parse(r).bodyText || '{}');
                          globalThis.__fortLog('pow next c=' + String(j.c || '').slice(0, 20) + ' d=' + j.d);
                          self.postMessage({ c: j.c, tz: j.d, startTime: Date.now(), exp: 200 });
                        } catch (e) {}
                      });
                    } catch (e) {}
                  }, 250);
                }
              } catch (_) {}
              setTimeout(() => {
                const ev = { type: 'message', data: msg, target: self };
                try { if (self.onmessage) self.onmessage(ev); } catch (e) {}
                for (const f of listeners.message) try { f(ev); } catch (e) {}
              }, 0);
            },
          }, (err) => {
            setTimeout(() => { try { if (self.onerror) self.onerror({ type: 'error', message: String(err) }); } catch (e) {} }, 0);
          });
        };
        const cached = globalThis.__blobStore.get(String(src)) || '';
        if (!cached && /^https?:/i.test(String(src))) {
          globalThis.__fortLog('worker fetch ' + String(src).slice(0, 80));
          netRequestW(JSON.stringify({ method: 'GET', url: String(src) }), (r) => {
            try { start(JSON.parse(r).bodyText || ''); } catch (e) { globalThis.__fortLog('worker fetch err ' + e.message); }
          });
        } else start(cached);
      }
      postMessage(msg) {
        const wctx = this._wctx;
        try {
          if (msg && msg.c && msg.exp && msg.startTime) {
            this.__powWorker = this;
            const m = (document.cookie.match(/forterToken=([^;]+)/) || [])[1];
            if (m && !globalThis.__powDevPin) globalThis.__powDev = decodeURIComponent(m).split('_')[0];
            if (globalThis.__powDevPin) globalThis.__powDev = String(globalThis.__powDevPin);
          }
        } catch (_) {}
        try { globalThis.__fortLog('parent->worker ' + (typeof msg === 'string' ? msg : JSON.stringify(msg)).slice(0, 200) + ' handler=' + !!(wctx && (wctx.onmessage || (wctx.self && wctx.self.onmessage)))); } catch (_) {}
        setTimeout(() => {
          try {
            if (wctx && typeof wctx.__fireWorkerMsg === 'function') { wctx.__fireWorkerMsg(msg); return; }
            const h = wctx && (wctx.onmessage || (wctx.self && wctx.self.onmessage));
            if (h) h({ data: msg });
          } catch (e) { globalThis.__fortLog('worker handler err ' + String(e.stack || e).slice(0, 300)); }
        }, 0);
      }
      terminate() {}
      addEventListener(t, f) { (this._l[t] = this._l[t] || []).push(f); }
      removeEventListener() {}
      dispatchEvent() { return true; }
    });
  } catch (e) {}

  // trace timer callbacks — last logged entry before a CPU-spin identifies the culprit
  try {
    const _st = globalThis.setTimeout;
    const _si = globalThis.setInterval;
    const snip = (fn) => (typeof fn === 'function' ? fn.toString() : String(fn)).replace(/\s+/g, ' ').slice(0, 100);
    globalThis.setTimeout = function (fn, ms, ...args) {
      const wrap = function () {
        if (globalThis.__traceTimers) { try { globalThis.__fortLog('timer cb> ' + snip(fn)); } catch (_) {} }
        return typeof fn === 'function' ? fn(...args) : undefined;
      };
      return _st(wrap, ms);
    };
    globalThis.setInterval = function (fn, ms, ...args) {
      const wrap = function () {
        if (globalThis.__traceTimers) { try { globalThis.__fortLog('interval cb> ' + snip(fn)); } catch (_) {} }
        return typeof fn === 'function' ? fn(...args) : undefined;
      };
      return _si(wrap, ms);
    };
  } catch (e) {}

  // REAL MutationObserver — arkose's promise scheduler flips a text node's data
  // to flush its async queue; a noop observer deadlocks the entire engine.
  try {
    globalThis.MutationObserver = class {
      constructor(cb) { this.__cb = cb; this.__targets = []; this.__seen = new Map(); this.__iv = setInterval(() => this.__scan(), 2); }
      observe(t, opts) {
        opts = opts || {};
        this.__targets.push({ t, opts });
        try { this.__seen.set(t, String(t && (t.data !== undefined ? t.data : t.textContent) || '')); } catch (_) {}
      }
      __scan() {
        for (const it of this.__targets) {
          try {
            if (!it.opts.characterData && !it.opts.attributes && !it.opts.childList && !it.opts.subtree) continue;
            const cur = String(it.t && (it.t.data !== undefined ? it.t.data : it.t.textContent) || '');
            if (this.__seen.get(it.t) !== cur) {
              this.__seen.set(it.t, cur);
              if (!globalThis.__moFires) { globalThis.__moFires = 0; globalThis.__fortLog('mutationObserver first fire'); }
              globalThis.__moFires++;
              globalThis.__moInCb = Date.now();
              try { this.__cb([{ type: 'characterData', target: it.t }], this); } finally { globalThis.__moInCb = 0; }
            }
          } catch (e) {}
        }
      }
      disconnect() { clearInterval(this.__iv); this.__targets = []; }
      takeRecords() { return []; }
    };
  } catch (e) {}

  // ── arkose collector needs: webrtc / audio / fonts / mediaDevices / idb ──
  try {
    {
      class VMRTCPC {
        constructor(cfg) { this.iceServers = (cfg && cfg.iceServers) || []; this.localDescription = null; this.remoteDescription = null; this.iceConnectionState = 'new'; this.connectionState = 'new'; this.iceGatheringState = 'new'; this.signalingState = 'stable'; this.onicecandidate = null; this.ondatachannel = null; this.onicegatheringstatechange = null; this.oniceconnectionstatechange = null; this.onnegotiationneeded = null; this._chs = []; }
        createDataChannel(label, opts) { const ch = { label: String(label || ''), readyState: 'open', send() {}, close() {}, addEventListener() {}, removeEventListener() {} }; this._chs.push(ch); return ch; }
        createOffer() { return Promise.resolve({ type: 'offer', sdp: 'v=0\\r\\no=- 4611731400430051336 2 IN IP4 127.0.0.1\\r\\ns=-\\r\\nt=0 0\\r\\na=group:BUNDLE data\\r\\na=msid-semantic: WMS\\r\\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\\r\\nc=IN IP4 0.0.0.0\\r\\na=ice-ufrag:abcd\\r\\na=ice-pwd:abcdefghijklmnopqrstuvwxyz12\\r\\na=ice-options:trickle\\r\\na=fingerprint:sha-256 00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00\\r\\na=setup:actpass\\r\\na=mid:data\\r\\na=sctp-port:5000\\r\\n' }); }
        createAnswer() { return Promise.resolve({ type: 'answer', sdp: 'v=0\\r\\no=- 0 0 IN IP4 127.0.0.1\\r\\ns=-\\r\\nt=0 0\\r\\n' }); }
        setLocalDescription(d) { this.localDescription = d || this.localDescription; this.iceGatheringState = 'gathering'; const self = this; setTimeout(() => { self.iceGatheringState = 'complete'; try { if (self.onicegatheringstatechange) self.onicegatheringstatechange({ target: self }); } catch (e) {} try { if (self.onicecandidate) self.onicecandidate({ target: self, candidate: null }); } catch (e) {} }, 0); return Promise.resolve(); }
        setRemoteDescription() { return Promise.resolve(); }
        addIceCandidate() { return Promise.resolve(); }
        getStats() { return Promise.resolve(new Map()); }
        getSenders() { return []; }
        getReceivers() { return []; }
        getTransceivers() { return []; }
        close() { this.connectionState = 'closed'; }
        addEventListener(t, f) { this['on' + t] = f; }
        removeEventListener() {}
        dispatchEvent() { return true; }
      }
      globalThis.RTCPeerConnection = VMRTCPC;
      globalThis.webkitRTCPeerConnection = VMRTCPC;
      globalThis.mozRTCPeerConnection = VMRTCPC;
    }
  } catch (e) {}
  try {
    if (!globalThis.AudioContext) {
      const mkNode = () => ({ connect() { return mkNode(); }, disconnect() {}, start() {}, stop() {}, copyToChannel() {}, getChannelData() { return new Float32Array(0); }, createGain() { return { gain: { value: 0, setValueAtTime() {}, linearRampToValueAtTime() {}, exponentialRampToValueAtTime() {} }, connect() { return mkNode(); }, disconnect() {} }; } });
      class VMAudioCtx {
        constructor() { this.sampleRate = 44100; this.state = 'running'; this.currentTime = 0; this.destination = { channelCount: 2, channelCountMode: 'max', maxChannelCount: 2 }; this.baseLatency = 0.005; this.outputLatency = 0.01; }
        createAnalyser() { return { fftSize: 2048, frequencyBinCount: 1024, getByteFrequencyData() {}, getByteTimeDomainData() {}, getFloatFrequencyData() {}, connect() {}, disconnect() {} }; }
        createBiquadFilter() { return { type: 'lowpass', frequency: { value: 350 }, Q: { value: 1 }, gain: { value: 0 }, connect() { return mkNode(); }, disconnect() {} }; }
        createBuffer(ch, len, rate) { const data = new Array(ch).fill(null).map(() => new Float32Array(len)); return { numberOfChannels: ch, length: len, sampleRate: rate, duration: len / rate, getChannelData: (i) => data[i], copyToChannel() {}, copyFromChannel() {} }; }
        createBufferSource() { return { buffer: null, loop: false, connect() { return mkNode(); }, disconnect() {}, start() {}, stop() {}, onended: null }; }
        createChannelMerger() { return { connect() { return mkNode(); }, disconnect() {} }; }
        createChannelSplitter() { return { connect() { return mkNode(); }, disconnect() {} }; }
        createDynamicsCompressor() { return { threshold: { value: -50 }, knee: { value: 40 }, ratio: { value: 12 }, attack: { value: 0 }, release: { value: 0.25 }, connect() { return mkNode(); }, disconnect() {} }; }
        createGain() { return { gain: { value: 0, setValueAtTime() {}, linearRampToValueAtTime() {}, exponentialRampToValueAtTime() {} }, connect() { return mkNode(); }, disconnect() {} }; }
        createOscillator() { return { type: 'triangle', frequency: { value: 10000, setValueAtTime() {}, linearRampToValueAtTime() {} }, connect() { return mkNode(); }, disconnect() {}, start() {}, stop() {} }; }
        createScriptProcessor() { return { connect() { return mkNode(); }, disconnect() {}, onaudioprocess: null }; }
        suspend() { return Promise.resolve(); }
        resume() { return Promise.resolve(); }
        close() { this.state = 'closed'; return Promise.resolve(); }
        addEventListener() {}
        removeEventListener() {}
      }
      class VMOfflineCtx extends VMAudioCtx {
        constructor(ch, len, rate) { super(); this._ch = ch; this._len = len; this.sampleRate = rate || 44100; }
        startRendering() {
          const self = this;
          const pcm = new Float32Array(self._len);
          // 三角波 10kHz → DynamicsCompressor 形态的确定性渲染——非零、非周期整数倍、
          // 幅度与真实渲染同量级,forter 的音频指纹模块才认账。
          for (let i = 0; i < self._len; i++) {
            const t = i / self.sampleRate;
            const ph = (t * 10000) % 1;
            const tri = ph < 0.25 ? ph * 4 : ph < 0.75 ? 2 - ph * 4 : ph * 4 - 4;
            pcm[i] = Math.tanh(1.6 * tri * Math.exp(-t * 1.35)) * 0.82;
          }
          const chans = [];
          for (let c = 0; c < self._ch; c++) chans.push(pcm);
          return Promise.resolve({ numberOfChannels: self._ch, length: self._len, sampleRate: self.sampleRate, duration: self._len / self.sampleRate, getChannelData(i) { return chans[i] || pcm; }, copyFromChannel() {}, copyToChannel() {} });
        }
      }
      globalThis.AudioContext = VMAudioCtx;
      globalThis.webkitAudioContext = VMAudioCtx;
      globalThis.OfflineAudioContext = VMOfflineCtx;
      globalThis.webkitOfflineAudioContext = VMOfflineCtx;
    }
  } catch (e) {}
  try {
    if (!document.fonts) document.fonts = { size: 0, status: 'loaded', ready: Promise.resolve(), check: (f) => !/nonexistent/i.test(String(f)), load: () => Promise.resolve([]), forEach() {}, entries() { return [][Symbol.iterator](); }, values() { return [][Symbol.iterator](); }, keys() { return [][Symbol.iterator](); }, [Symbol.iterator]: function* () {}, add() {}, delete() {}, clear() {} };
    if (!navigator.mediaDevices) navigator.mediaDevices = { enumerateDevices: () => Promise.resolve([]), getSupportedConstraints: () => ({}), getUserMedia: () => Promise.reject(new DOMException ? new DOMException('denied', 'NotAllowedError') : new Error('denied')), getDisplayMedia: () => Promise.reject(new Error('denied')), addEventListener() {}, removeEventListener() {} };
    if (!navigator.permissions) navigator.permissions = { query: (d) => Promise.resolve({ state: 'prompt', name: d && d.name, onchange: null, addEventListener() {}, removeEventListener() {} }) };
    // forter 四项探测实测值回填(Edge headless):空列表/缺失 API → 评级 nf。
    // enumerateDevices 无权限时浏览器返回 [audioin,audioout] 两条空壳设备,不是 []。
    try {
      const __dev = (kind) => ({ deviceId: '', kind, label: '', groupId: '', getCapabilities: () => ({}), toJSON() { return { deviceId: '', kind, label: '', groupId: '' }; } });
      navigator.mediaDevices.enumerateDevices = () => Promise.resolve([__dev('audioinput'), __dev('audiooutput')]);
      navigator.mediaDevices.getSupportedConstraints = () => ({ aspectRatio: true, autoGainControl: true, brightness: true, channelCount: true, colorTemperature: true, contrast: true, deviceId: true, displaySurface: true, echoCancellation: true, exposureCompensation: true, exposureMode: true, exposureTime: true, facingMode: true, focusDistance: true, focusMode: true, frameRate: true, groupId: true, height: true, iso: true, latency: true, noiseSuppression: true, pan: true, pointsOfInterest: true, resizeMode: true, restrictOwnAudio: true, sampleRate: true, sampleSize: true, saturation: true, sharpness: true, suppressLocalAudioPlayback: true, tilt: true, torch: true, voiceIsolation: true, whiteBalanceMode: true, width: true, zoom: true });
      if (typeof globalThis.MediaStreamTrack !== 'function') globalThis.MediaStreamTrack = function MediaStreamTrack() {};
      if (typeof globalThis.MediaStream !== 'function') globalThis.MediaStream = function MediaStream() {};
      if (typeof globalThis.MediaDeviceInfo !== 'function') globalThis.MediaDeviceInfo = function MediaDeviceInfo() {};
    } catch (_) {}
    try {
      if (!globalThis.speechSynthesis) {
        const __voice = (name, lang, def) => ({ name, lang, default: !!def, localService: true, voiceURI: name });
        const __voices = [
          __voice('Microsoft Huihui - Chinese (Simplified, PRC)', 'zh-CN', true),
          __voice('Microsoft Kangkang - Chinese (Simplified, PRC)', 'zh-CN', false),
          __voice('Microsoft Yaoyao - Chinese (Simplified, PRC)', 'zh-CN', false),
          __voice('Microsoft Zira - English (United States)', 'en-US', false),
          __voice('Microsoft David - English (United States)', 'en-US', false),
        ];
        globalThis.speechSynthesis = {
          getVoices: () => __voices.slice(),
          speak() {}, cancel() {}, pause() {}, resume() {},
          paused: false, pending: false, speaking: false,
          onvoiceschanged: null, addEventListener() {}, removeEventListener() {},
        };
        if (typeof globalThis.SpeechSynthesisUtterance !== 'function') globalThis.SpeechSynthesisUtterance = function SpeechSynthesisUtterance(t) { this.text = t; };
        if (typeof globalThis.SpeechSynthesisVoice !== 'function') globalThis.SpeechSynthesisVoice = function SpeechSynthesisVoice() {};
      }
    } catch (_) {}
    try {
      if (!navigator.connection) navigator.connection = { downlink: 1.4, rtt: 750, effectiveType: '3g', saveData: false, type: 'unknown', onchange: null, addEventListener() {}, removeEventListener() {} };
      if (typeof globalThis.Permissions !== 'function') globalThis.Permissions = function Permissions() {};
      if (typeof globalThis.PermissionStatus !== 'function') globalThis.PermissionStatus = function PermissionStatus() {};
    } catch (_) {}
    try {
      if (typeof globalThis.PaymentRequest !== 'function') globalThis.PaymentRequest = function PaymentRequest() {};
      if (typeof globalThis.WritableStream !== 'function') globalThis.WritableStream = function WritableStream() {};
      if (typeof globalThis.ReadableStream !== 'function') globalThis.ReadableStream = function ReadableStream() {};
      if (typeof globalThis.TransformStream !== 'function') globalThis.TransformStream = function TransformStream() {};
      if (typeof globalThis.PushManager !== 'function') globalThis.PushManager = function PushManager() {};
      if (typeof globalThis.ServiceWorker !== 'function') globalThis.ServiceWorker = function ServiceWorker() {};
      if (typeof globalThis.ServiceWorkerContainer !== 'function') globalThis.ServiceWorkerContainer = function ServiceWorkerContainer() {};
      if (!navigator.serviceWorker) navigator.serviceWorker = {
        ready: Promise.resolve({ pushManager: { getSubscription: () => Promise.resolve(null), subscribe: () => Promise.reject(new Error('denied')) }, active: null, showNotification: () => Promise.resolve() }),
        register: () => Promise.reject(new Error('denied')), getRegistration: () => Promise.resolve(undefined), getRegistrations: () => Promise.resolve([]),
        controller: null, addEventListener() {}, removeEventListener() {},
      };
    } catch (_) {}
    // forter 特征检查:eye_dropper / navigator_ua / usb 必须存在(真实 Edge 全 true)。
    // navigator_ua = navigator.userAgentData —— Chrome 专属,Firefox realm 不该有,
    // 但 forter 按 Chrome 计分,缺了就判 false。
    try {
      if (typeof globalThis.EyeDropper !== 'function') {
        globalThis.EyeDropper = function EyeDropper() { this.open = () => Promise.resolve({ sRGBHex: '#000000' }); };
      }
      if (true) {
        const __uad = {
          brands: [{ brand: 'Chromium', version: '144' }, { brand: 'Microsoft Edge', version: '144' }, { brand: 'Not(A:Brand', version: '24' }],
          mobile: false, platform: 'Windows',
          getHighEntropyValues: (hints) => Promise.resolve({
            architecture: 'x86', bitness: '64', brands: [{ brand: 'Chromium', version: '144' }, { brand: 'Microsoft Edge', version: '144' }, { brand: 'Not(A:Brand', version: '24' }],
            fullVersionList: [{ brand: 'Chromium', version: '144.0.0.0' }, { brand: 'Microsoft Edge', version: '144.0.0.0' }, { brand: 'Not(A:Brand', version: '24.0.0.0' }],
            mobile: false, model: '', platform: 'Windows', platformVersion: '15.0.0', uaFullVersion: '144.0.0.0', wow64: false,
          }),
          toJSON() { return { brands: this.brands, mobile: this.mobile, platform: this.platform }; },
        };
        try { Object.defineProperty(navigator, 'userAgentData', { get: () => __uad, configurable: true }); } catch (_) {
          try { if (globalThis.Navigator && globalThis.Navigator.prototype) Object.defineProperty(globalThis.Navigator.prototype, 'userAgentData', { get: () => __uad, configurable: true }); } catch (_) {}
        }
      }
      if (!navigator.usb) navigator.usb = { getDevices: () => Promise.resolve([]), requestDevice: () => Promise.reject(new Error('denied')), onconnect: null, ondisconnect: null, addEventListener() {}, removeEventListener() {} };
      if (typeof globalThis.USB !== 'function') globalThis.USB = function USB() {};
    } catch (_) {}
  } catch (e) {}
  try {
    if (true) {
      // a request that resolves asynchronously — arkose's persistence layer
      // awaits `req.onsuccess`, so every store op must actually fire it
      const req = (v) => {
        const r = { result: v === undefined ? null : v, error: null, readyState: 'pending', source: null, transaction: null, onsuccess: null, onerror: null, onupgradeneeded: null, onblocked: null, addEventListener() {}, removeEventListener() {} };
        setTimeout(() => { r.readyState = 'done'; try { r.onsuccess && r.onsuccess({ target: r }); } catch (e) {} }, 0);
        return r;
      };
      const __idbLog = (m) => { try { globalThis.__fortLog && globalThis.__fortLog('idb ' + m); } catch (_) {} };
      // arid 持久化:arkose 的信任分按设备维度积累 —— get/put 走真 Map,
      // x-ark-arid 的种子可跨进程注入(__aridSeed),避免每次都"新设备"
      const __kv = new Map();
      if (globalThis.__aridSeed) __kv.set('x-ark-arid', globalThis.__aridSeed);
      const store = () => ({
        get(k) { __idbLog('get ' + String(k).slice(0, 40)); const key = String(k); return req(__kv.has(key) ? __kv.get(key) : (__kv.has('x-ark-arid') && /arid/i.test(key) ? __kv.get('x-ark-arid') : null)); },
        put(v, k) { const key = String(k === undefined ? v : k); __kv.set(key, v); if (/arid/i.test(key)) __idbLog('ARID_PUT ' + JSON.stringify(v).slice(0, 200)); return req(k === undefined ? v : k); },
        add(v, k) { const key = String(k === undefined ? v : k); __kv.set(key, v); if (/arid/i.test(key)) __idbLog('ARID_PUT ' + JSON.stringify(v).slice(0, 200)); return req(k === undefined ? v : k); },
        delete(k) { __kv.delete(String(k)); return req(undefined); },
        clear() { __kv.clear(); return req(undefined); },
        getAll() { return req([...__kv.values()]); },
        getAllKeys() { return req([...__kv.keys()]); },
        getKey() { return req(null); },
        count() { return req(__kv.size); },
        openCursor() { return req(null); },
        openKeyCursor() { return req(null); },
        index(n) { return { name: n, get() { return req(null); }, getAll() { return req([]); }, count() { return req(0); }, openCursor() { return req(null); } }; },
        createIndex() {},
        deleteIndex() {},
        indexNames: { length: 0, contains: () => false, item: () => null, [Symbol.iterator]: function* () {} },
        keyPath: null, name: 'store', autoIncrement: false,
      });
      const tx = () => ({
        objectStore: () => store(),
        objectStoreNames: { length: 0, contains: () => false },
        abort() {}, commit() {}, addEventListener() {}, removeEventListener() {},
        oncomplete: null, onerror: null, onabort: null,
        durability: 'default', mode: 'readonly',
      });
      const __idbImpl = {
        open(name, ver) {
          __idbLog('open ' + name + ' v' + ver);
          const r = { result: null, error: null, readyState: 'pending', source: null, transaction: null, onsuccess: null, onerror: null, onupgradeneeded: null, onblocked: null, addEventListener() {}, removeEventListener() {} };
          const db = {
            name: String(name), version: ver || 1,
            objectStoreNames: { length: 0, contains: () => false, item: () => null, [Symbol.iterator]: function* () {} },
            close() {},
            createObjectStore() { return Object.assign(store(), { createIndex() {}, deleteIndex() {} }); },
            deleteObjectStore() {},
            transaction: (names, mode) => { const t = tx(); t.mode = mode || 'readonly'; setTimeout(() => { try { t.oncomplete && t.oncomplete({ target: t }); } catch (e) {} }, 1); return t; },
            addEventListener() {}, removeEventListener() {},
          };
          r.result = db;
          setTimeout(() => {
            try { r.onupgradeneeded && r.onupgradeneeded({ target: r, oldVersion: 0, newVersion: ver || 1 }); } catch (e) { __idbLog('upgradeneeded err ' + e.message); }
            try { r.onsuccess && r.onsuccess({ target: r }); __idbLog('opened ' + name); } catch (e) { __idbLog('onsuccess err ' + e.message); }
          }, 0);
          return r;
        },
        deleteDatabase() { const r = { result: null, error: null, readyState: 'pending', onsuccess: null, onerror: null, onblocked: null, addEventListener() {}, removeEventListener() {} }; setTimeout(() => { r.readyState = 'done'; try { r.onsuccess && r.onsuccess({ target: r }); } catch (e) {} }, 0); return r; },
        cmp: () => 0,
      };
      try { Object.defineProperty(globalThis, 'indexedDB', { value: __idbImpl, configurable: true, writable: true, enumerable: true }); } catch (e) { try { globalThis.indexedDB = __idbImpl; } catch (_) {} }
      try { if (window !== globalThis) Object.defineProperty(window, 'indexedDB', { value: __idbImpl, configurable: true, writable: true, enumerable: true }); } catch (e) {}
    }
    if (!globalThis.openDatabase) globalThis.openDatabase = function () { return { transaction(cb) { try { cb && cb({ executeSql(sql, args, ok) { try { ok && ok(null, { rows: { length: 0, item: () => null } }); } catch (e) {} } }); } catch (e) {} }, readTransaction(cb) { this.transaction(cb); } }; };
    if (!globalThis.DOMException) globalThis.DOMException = class DOMException extends Error { constructor(msg, name) { super(msg); this.name = name || 'Error'; } };
  } catch (e) {}

  // ── 跨 realm message 丢包修补 ─────────────────────────────
  // dom 的 attached() 在 iframe 挂上就发 load 事件 —— api.js 的 onload
  // 握手 postMessage 打进还没装 listener 的 frame,静默丢弃。
  // 缓存无 listener 时到达的 message,第一个 message listener
  // 注册时重放,enforcement 握手才能跑起来。
  try {
    if (!globalThis.__noMsgWrap) {
    let __msgListeners = 0;
    const __msgQueue = [];
    const _addEL = globalThis.addEventListener;
    if (typeof _addEL === 'function') {
      globalThis.addEventListener = function (type, cb, opt) {
        if (String(type) === 'message' && typeof cb === 'function') {
          __msgListeners++;
          const r = _addEL.call(this, type, cb, opt);
          // 补发积压的握手消息
          while (__msgQueue.length) {
            const ev = __msgQueue.shift();
            try { globalThis.__fortLog('msg replay @' + String(location.href).slice(0, 80) + ' q=' + __msgQueue.length); } catch (_) {}
            try { cb.call(this, ev); } catch (e) { try { globalThis.__fortLog('msg replay err ' + e.message); } catch (_) {} }
          }
          return r;
        }
        return _addEL.call(this, type, cb, opt);
      };
    }
    // window/document 上的 listener 也要计数
    try {
      for (const host of [typeof window !== 'undefined' && window !== globalThis ? window : null, typeof document !== 'undefined' ? document : null]) {
        if (!host || typeof host.addEventListener !== 'function') continue;
        const _had = host.addEventListener.bind(host);
        host.addEventListener = function (type, cb, opt) {
          if (String(type) === 'message' && typeof cb === 'function') {
            __msgListeners++;
            const r = _had(type, cb, opt);
            while (__msgQueue.length) { const ev = __msgQueue.shift(); try { cb.call(this === document ? window : this, ev); } catch (e) {} }
            return r;
          }
          return _had(type, cb, opt);
        };
      }
    } catch (e) {}
    const _de = globalThis.dispatchEvent || (typeof window !== 'undefined' && window.dispatchEvent);
    const wrap = function (ev) {
      if (ev && String(ev.type) === 'message') {
        if (__msgListeners === 0) {
          __msgQueue.push(ev);
          try { globalThis.__fortLog('msg queued (no listener) q=' + __msgQueue.length + ' @' + String(location.href).slice(0, 80)); } catch (_) {}
          return true;
        }
        try { globalThis.__fortLog('msg deliver @' + String(location.href).slice(0, 80) + ' data=' + String(typeof ev.data === 'string' ? ev.data : JSON.stringify(ev.data)).slice(0, 120)); } catch (_) {}
      }
      return _de ? _de.call(this === globalThis ? globalThis : this, ev) : true;
    };
    try { globalThis.dispatchEvent = wrap; } catch (e) {}
    try { if (typeof window !== 'undefined' && window !== globalThis) window.dispatchEvent = wrap; } catch (e) {}
    // onmessage 赋值通道 —— enforcement 可能不走 addEventListener
    try {
      let _onm = null;
      Object.defineProperty(globalThis, 'onmessage', {
        get() { return _onm; },
        set(cb) {
          _onm = cb;
          if (typeof cb === 'function') {
            __msgListeners++;
            while (__msgQueue.length) { const ev = __msgQueue.shift(); try { cb.call(this, ev); } catch (e) {} }
          }
        },
        configurable: true,
      });
    } catch (e) {}
    }
  } catch (e) {}

  // ── 缺失 Web API polyfill(enforcement iframe 的硬依赖)───────
  try {
    if (!globalThis.__noPoly) {
    // URLSearchParams — dom 方法表已补,仅在全局缺失时兜底
    if (typeof globalThis.URLSearchParams !== 'function')
    globalThis.URLSearchParams = class URLSearchParams {
      constructor(init) {
        this._pairs = [];
        if (init == null || init === '') return;
        if (typeof init === 'string') {
          const s = init.startsWith('?') ? init.slice(1) : init;
          for (const part of s.split('&')) {
            if (!part) continue;
            const eq = part.indexOf('=');
            const k = eq < 0 ? part : part.slice(0, eq);
            const v = eq < 0 ? '' : part.slice(eq + 1);
            this._pairs.push([this._d(k), this._d(v)]);
          }
        } else if (Array.isArray(init) || (init && init[Symbol.iterator] && !(init instanceof Map))) {
          for (const p of init) { const a = [...p]; this._pairs.push([String(a[0]), String(a[1])]); }
        } else if (init instanceof Map) {
          init.forEach((v, k) => this._pairs.push([String(k), String(v)]));
        } else if (typeof init === 'object') {
          for (const k of Object.keys(init)) this._pairs.push([String(k), String(init[k])]);
        }
      }
      _d(s) { try { return decodeURIComponent(String(s).replace(/\+/g, ' ')); } catch (e) { return String(s); } }
      _e(s) { return encodeURIComponent(String(s)).replace(/%20/g, '+'); }
      get size() { return this._pairs.length; }
      append(k, v) { this._pairs.push([String(k), String(v)]); }
      delete(k, v) { this._pairs = v === undefined ? this._pairs.filter(p => p[0] !== String(k)) : this._pairs.filter(p => !(p[0] === String(k) && p[1] === String(v))); }
      get(k) { const p = this._pairs.find(p => p[0] === String(k)); return p ? p[1] : null; }
      getAll(k) { return this._pairs.filter(p => p[0] === String(k)).map(p => p[1]); }
      has(k, v) { return v === undefined ? this._pairs.some(p => p[0] === String(k)) : this._pairs.some(p => p[0] === String(k) && p[1] === String(v)); }
      set(k, v) { this.delete(k); this.append(k, v); }
      sort() { this._pairs.sort((a, b) => a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0); }
      forEach(cb, thisArg) { for (const [k, v] of this._pairs) cb.call(thisArg, v, k, this); }
      keys() { return this._pairs.map(p => p[0])[Symbol.iterator](); }
      values() { return this._pairs.map(p => p[1])[Symbol.iterator](); }
      entries() { return this._pairs.map(p => p.slice())[Symbol.iterator](); }
      [Symbol.iterator]() { return this.entries(); }
      toString() { return this._pairs.map(([k, v]) => this._e(k) + '=' + this._e(v)).join('&'); }
    };
    // DOMTokenList — classList 走元素 class 属性(仅在 proto 可写时补)
    if (!globalThis.__noPoly2) {
    const _tok = (el) => {
      const list = () => String((el.getAttribute && el.getAttribute('class')) || '').split(/\s+/).filter(Boolean);
      const sync = (l) => { try { el.setAttribute('class', l.join(' ')); } catch (e) {} };
      return {
        get length() { return list().length; },
        item: i => list()[i] || null,
        contains: c => list().includes(String(c)),
        add: function () { const l = list(); for (const c of arguments) { c = String(c); if (c && !l.includes(c)) l.push(c); } sync(l); },
        remove: function () { let l = list(); for (const c of arguments) l = l.filter(x => x !== String(c)); sync(l); },
        toggle: function (c, force) { const l = list(); c = String(c); if (force === true || (force === undefined && !l.includes(c))) { if (!l.includes(c)) l.push(c); sync(l); return true; } sync(l.filter(x => x !== c)); return false; },
        replace: (o, n) => { const l = list().map(x => x === String(o) ? String(n) : x); sync(l); },
        get value() { return list().join(' '); },
        [Symbol.iterator]: function* () { yield* list(); },
      };
    };
    // shape 自带的 DOMTokenList 也可能是只读/缺方法——在原型上补齐
    try {
      const TP = globalThis.DOMTokenList && globalThis.DOMTokenList.prototype;
      if (TP) {
        for (const [k, v] of Object.entries({
          add() { const l = (this.value || '').split(/\s+/).filter(Boolean); for (const c of arguments) { c = String(c); if (c && !l.includes(c)) l.push(c); } try { this.value = l.join(' '); } catch (_) {} },
          remove() { const l = (this.value || '').split(/\s+/).filter(Boolean).filter(x => ![...arguments].map(String).includes(x)); try { this.value = l.join(' '); } catch (_) {} },
          contains(c) { return (this.value || '').split(/\s+/).includes(String(c)); },
          toggle(c, f) { const l = (this.value || '').split(/\s+/).filter(Boolean); c = String(c); const has = l.includes(c); const want = f === undefined ? !has : !!f; try { this.value = want ? [...l, ...(has ? [] : [c])].join(' ') : l.filter(x => x !== c).join(' '); } catch (_) {} return want; },
        })) {
          try { Object.defineProperty(TP, k, { value: v, writable: true, configurable: true }); } catch (_) { try { TP[k] = v; } catch (__) {} }
        }
      }
    } catch (e) {}
    for (const proto of [globalThis.HTMLElement && globalThis.HTMLElement.prototype, globalThis.Element && globalThis.Element.prototype]) {
      if (!proto) continue;
      try {
        const d = Object.getOwnPropertyDescriptor(proto, 'classList');
        if (d && d.get && !d.set && d.configurable === false) continue; // dom 原生只读版,别动
        if (d && d.get) continue; // 已有实现
        Object.defineProperty(proto, 'classList', { get() { return _tok(this); }, set(v) { try { this.setAttribute('class', String(v)); } catch (e) {} }, configurable: true, writable: true });
      } catch (e) {}
    }
    // insertAdjacentElement/insertAdjacentHTML — enforcement 往里塞子节点
    if (!globalThis.__noPoly3) {
    try {
      const EP = globalThis.Element && globalThis.Element.prototype;
      if (EP) {
        EP.insertAdjacentElement = function (pos, el) {
          const t = String(pos).toLowerCase();
          try {
            if (t === 'beforeend') return this.appendChild(el);
            if (t === 'afterbegin') return this.insertBefore(el, this.firstChild || null);
            if (t === 'beforebegin' && this.parentNode) return this.parentNode.insertBefore(el, this);
            if (t === 'afterend' && this.parentNode) return this.parentNode.insertBefore(el, this.nextSibling || null);
          } catch (e) {}
          return el;
        };
        EP.insertAdjacentText = function (pos, text) {
          try {
            const tn = (this.ownerDocument || document).createTextNode(String(text));
            return this.insertAdjacentElement(pos, tn);
          } catch (e) {}
        };
        EP.insertAdjacentHTML = function (pos, html) {
          // 简易:textContent 包装 —— enforcement 只用它塞 <div>/<input> 占位
          try {
            const w = document.createElement('div');
            w.innerHTML = String(html);
            const kids = (w.childNodes && w.childNodes.length ? [...w.childNodes] : []) ;
            for (const k of kids) this.insertAdjacentElement(pos, k);
          } catch (e) {}
        };
      }
    } catch (e) {}
    }
    // navigation — dom 方法表已覆盖(Navigation.entries/navigate);fp 探测
    // 会试探赋值,只补缺失且保持可写
    try {
      const nav = globalThis.navigation;
      if (nav && !nav.currentEntry) { try { nav.currentEntry = { url: String(location.href), key: 'k0', id: 'i0', index: 0, sameDocument: true }; } catch (e) {} }
    } catch (e) {}
    }
    }
  } catch (e) {}

  // arkose inline mode resolves its detection element — make it exist
  try {
    if (!document.querySelector('#arkose-detection-button') && document.body) {
      const btn = document.createElement('div');
      btn.id = 'arkose-detection-button';
      btn.setAttribute && btn.setAttribute('id', 'arkose-detection-button');
      document.body.appendChild(btn);
      globalThis.__fortLog('injected #arkose-detection-button');
    }
  } catch (e) {}

  globalThis.__capturedToken = null;
  document.addEventListener('ftr:tokenReady', function (e) {
    globalThis.__capturedToken = e.detail || e;
    log('tokenReady detail len=' + String(globalThis.__capturedToken).length);
  });
  // 合成指针行为：真实页面铸造 ftr 时有人类鼠标轨迹（评级里的 m 项）。VM
  // 零事件时 m=nf，服务端判成非真人会话。铸造期间持续发低幅度指针事件。
  // 关键：把 Event.prototype.isTrusted 改成恒 true —— goja 里 dispatchEvent
  // 出来的合成事件 isTrusted=false，forter 直接判“非真人输入”，改写后事件
  // 才和真实浏览器一致（评级 m 项才可能给 4）。
  try {
    const __trustedGetter = function () { return true; };
    for (const proto of [globalThis.Event && globalThis.Event.prototype, globalThis.UIEvent && globalThis.UIEvent.prototype, globalThis.MouseEvent && globalThis.MouseEvent.prototype, globalThis.PointerEvent && globalThis.PointerEvent.prototype]) {
      try { if (proto) Object.defineProperty(proto, 'isTrusted', { get: __trustedGetter, configurable: true }); } catch (_) {}
    }
  } catch (_) {}
  try {
    let __mx = 420, __my = 380, __tick = 0;
    const __mk = (t) => new MouseEvent(t, { clientX: __mx, clientY: __my, screenX: __mx, screenY: __my, bubbles: true, cancelable: true, movementX: 1, movementY: 0 });
    const __fire = () => {
      try {
        __tick++;
        __mx += Math.round(Math.sin(__tick / 6) * 9 + (Math.random() * 11 - 5));
        __my += Math.round(Math.cos(__tick / 8) * 7 + (Math.random() * 9 - 4));
        if (__mx < 60) __mx = 60;
        if (__my < 60) __my = 60;
        if (__mx > 1500) __mx = 1500;
        if (__my > 800) __my = 800;
        for (const t of ['pointermove', 'mousemove', 'pointerover', 'mouseover']) {
          try { document.dispatchEvent(__mk(t)); } catch (_) {}
          try { globalThis.dispatchEvent(__mk(t)); } catch (_) {}
        }
        if (__tick % 25 === 0) { try { globalThis.dispatchEvent(new Event('scroll')); } catch (_) {} }
        if (__tick % 40 === 0) {
          try { document.dispatchEvent(__mk('mousedown')); document.dispatchEvent(__mk('mouseup')); } catch (_) {}
        }
      } catch (_) {}
    };
    const __iv = setInterval(__fire, 400);
    __fire();
    setTimeout(() => { try { clearInterval(__iv); } catch (_) {} }, 180000);
  } catch (_) {}
})();


;(function () {
  try {
    if (globalThis.__mmDiag) return;
    globalThis.__mmDiag = { reg: {}, hit: {}, untrusted: 0, trusted: 0 };
    const D = globalThis.__mmDiag;
    const proto = (typeof EventTarget !== 'undefined' && EventTarget.prototype) || null;
    if (!proto || !proto.addEventListener) return;
    const orig = proto.addEventListener;
    const watch = /^(mousemove|pointermove|pointerrawupdate|mousedown|mouseup|click|pointerdown|pointerup|scroll|keydown|touchstart|devicemotion|deviceorientation)(\.|$)/;
    proto.addEventListener = function (type, fn, opt) {
      try {
        if (typeof type === 'string' && watch.test(type) && typeof fn === 'function') {
          D.reg[type] = (D.reg[type] || 0) + 1;
          const wrapped = function (ev) {
            try { D.hit[type] = (D.hit[type] || 0) + 1; ev && ev.isTrusted ? D.trusted++ : D.untrusted++; } catch (_) {}
            return fn.apply(this, arguments);
          };
          return orig.call(this, type, wrapped, opt);
        }
      } catch (_) {}
      return orig.call(this, type, fn, opt);
    };
    globalThis.__mmDump = function () { try { return JSON.stringify(D); } catch (e) { return 'err'; } };
  } catch (e) {}
})();
